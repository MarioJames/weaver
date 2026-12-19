package kernel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarioJames/weaver/internal/engine"
)

func TestImportLocalAccountReusesOneRecordAndRoutesIt(t *testing.T) {
	f := newFixture(t)
	f.k.check = func(a engine.Account) (bool, string) {
		return a.Engine == "codex" && a.UsesLocalLogin(), "本机没有可用登录"
	}

	first, err := f.k.ImportLocalAccount("codex", "本机订阅", "")
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := f.k.ImportLocalAccount("codex", "另一个名字", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != repeat.ID || repeat.Label != "本机订阅" || !repeat.Ready || !repeat.LocalLogin {
		t.Fatalf("重复导入应该复用原账号：%+v / %+v", first, repeat)
	}
	encoded, err := json.Marshal(repeat)
	if err != nil {
		t.Fatal(err)
	}
	if repeat.AuthDir != "" || strings.Contains(string(encoded), engine.LocalLoginRef) {
		t.Fatalf("账号视图不应返回内部引用：%s", encoded)
	}
	account, err := f.k.EngineAccount(repeat.ID)
	if err != nil || !account.UsesLocalLogin() {
		t.Fatalf("加载账号丢失本机登录：%+v, %v", account, err)
	}
	if err := f.k.RemoveAccount(repeat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.k.Account(repeat.ID); err == nil {
		t.Fatal("移除后账号仍存在")
	}
}

func TestImportLocalAccountRequiresSupportedNativeLogin(t *testing.T) {
	f := newFixture(t)
	f.k.check = func(a engine.Account) (bool, string) { return false, "请在 Antigravity 登录后重试" }
	if _, err := f.k.ImportLocalAccount("agy", "", ""); err == nil || !strings.Contains(err.Error(), "请在 Antigravity 登录") {
		t.Fatalf("未登录应给出恢复提示，实际为 %v", err)
	}
	if _, err := f.k.ImportLocalAccount("opencode", "", ""); err == nil {
		t.Fatal("不支持的工具不应被导入")
	}
	var count int
	if err := f.k.db.QueryRow("SELECT count(*) FROM accounts WHERE auth_dir=?", engine.LocalLoginRef).Scan(&count); err != nil || count != 0 {
		t.Fatalf("失败的导入不应写入账号，实际为 %d / %v", count, err)
	}
}

func TestCopyLocalAccountCreatesReadyPrivateSubscription(t *testing.T) {
	for _, tc := range []struct {
		kind, name, body, want string
	}{
		{"claude", ".credentials.json", `{"claudeAiOauth":{"accessToken":"fixture"},"mcpOAuth":{"accessToken":"other"}}`, `{"claudeAiOauth":{"accessToken":"fixture"}}`},
		{"codex", "auth.json", `{"auth_mode":"chatgpt","tokens":{"access_token":"fixture"}}`, `{"auth_mode":"chatgpt","tokens":{"access_token":"fixture"}}`},
		{"agy", ".gemini/antigravity-cli/antigravity-oauth-token", `{"token":{"access_token":"fixture"}}`, `{"token":{"access_token":"fixture"}}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f := newFixture(t)
			profile, bin := t.TempDir(), t.TempDir()
			t.Setenv("CLAUDE_CONFIG_DIR", profile)
			t.Setenv("CODEX_HOME", profile)
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			if err := os.WriteFile(filepath.Join(bin, tc.kind), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			sourceFile := filepath.Join(profile, tc.name)
			if err := os.MkdirAll(filepath.Dir(sourceFile), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sourceFile, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profile, "unrelated"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			var sourceDir string
			if tc.kind == "agy" {
				sourceDir = profile
			}
			account, err := f.k.CopyLocalAccount(tc.kind, "", sourceDir)
			if err != nil {
				t.Fatal(err)
			}
			if !account.Ready || account.LocalLogin || account.AuthDir != filepath.Join(f.home, "accounts", account.ID) {
				t.Fatalf("未创建就绪的独立账号：%+v", account)
			}
			dstFile := filepath.Join(account.AuthDir, tc.name)
			if b, err := os.ReadFile(dstFile); err != nil || string(b) != tc.want {
				t.Fatalf("登录副本与预期不符：%v", err)
			}
			if b, err := os.ReadFile(sourceFile); err != nil || string(b) != tc.body {
				t.Fatalf("来源文件发生变化：%v", err)
			}
			for path, mode := range map[string]os.FileMode{account.AuthDir: 0o700, dstFile: 0o600} {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != mode {
					t.Fatalf("副本权限与预期不符：%v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(account.AuthDir, "unrelated")); !os.IsNotExist(err) {
				t.Fatalf("无关文件不应进入新目录：%v", err)
			}
		})
	}
}

func TestCopyLocalAccountDoesNotKeepFailedImport(t *testing.T) {
	f := newFixture(t)
	profile := t.TempDir()
	f.k.check = func(a engine.Account) (bool, string) { return true, "" }
	before, err := f.k.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.k.CopyLocalAccount("agy", "缺少凭据", profile); err == nil || !strings.Contains(err.Error(), "使用本地目录") {
		t.Fatalf("缺少文件的导入应给出恢复办法：%v", err)
	}
	after, err := f.k.Accounts()
	if err != nil || len(after) != len(before) {
		t.Fatalf("失败的复制不应留下新账号：%v", err)
	}
	entries, err := os.ReadDir(filepath.Join(f.home, "accounts"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("失败的复制不应留下新目录：%v", err)
	}
}

func TestImportIndependentAntigravityDirectoriesRoutesDistinctAccounts(t *testing.T) {
	f := newFixture(t)
	firstDir, secondDir := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "same-profile")
	if err := os.Symlink(firstDir, alias); err != nil {
		t.Fatal(err)
	}
	first, err := f.k.ImportLocalAccount("agy", "第一个", firstDir)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := f.k.ImportLocalAccount("agy", "同一个目录", alias)
	if err != nil || repeat.ID != first.ID {
		t.Fatalf("目录别名不应成为新账号：%+v / %v", repeat, err)
	}
	second, err := f.k.ImportLocalAccount("agy", "第二个", secondDir)
	if err != nil || second.ID == first.ID {
		t.Fatalf("独立目录应注册独立账号：%+v / %v", second, err)
	}

	score := 5.0
	for _, a := range []*Account{first, second} {
		if _, err := f.k.SetWorker(WorkerInput{ID: a.ID, Engine: "agy", Model: "gemini", Intelligence: &score, Accounts: []string{a.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	mission := f.mission()
	f.submit(mission,
		PackageInput{Key: "one", Title: "One", Instruction: "Synthetic", Intelligence: 5, Worker: first.ID},
		PackageInput{Key: "two", Title: "Two", Instruction: "Synthetic", Intelligence: 5, Worker: second.ID},
	)
	seen := map[string]string{}
	for _, run := range f.eng.runs() {
		if run.Account.UsesLocalLogin() {
			seen[run.Account.ID] = run.Account.LocalLoginDir()
		}
	}
	if seen[first.ID] != firstDir || seen[second.ID] != secondDir {
		t.Fatalf("调度必须使用各自的目录：%+v", seen)
	}
}

func TestImportAndCopyLocalClaudeFromIsolatedDirectory(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	defaultDir := filepath.Join(home, ".claude")
	ccDir := filepath.Join(home, ".cc-switch", "claude-accounts", "slot1", "config")
	for _, dir := range []string{defaultDir, ccDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ccDir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"cc-token"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	f := newFixture(t)
	f.k.check = func(a engine.Account) (bool, string) { return true, "" }

	defA, err := f.k.ImportLocalAccount("claude", "默认", "")
	if err != nil {
		t.Fatal(err)
	}
	defB, err := f.k.ImportLocalAccount("claude", "默认路径", defaultDir)
	if err != nil || defB.ID != defA.ID {
		t.Fatalf("传入默认目录应复用默认本地账号：%+v / %+v / %v", defA, defB, err)
	}
	ccAcc, err := f.k.ImportLocalAccount("claude", "CC Switch 账号", ccDir)
	if err != nil || ccAcc.ID == defA.ID || ccAcc.AuthDir != ccDir {
		t.Fatalf("隔离目录应注册独立本地账号：%+v / %v", ccAcc, err)
	}

	copied, err := f.k.CopyLocalAccount("claude", "CC 副本", ccDir)
	if err != nil {
		t.Fatal(err)
	}
	if copied.LocalLogin || !copied.Ready {
		t.Fatalf("复制隔离目录应创建独立托管账号：%+v", copied)
	}
	got, err := os.ReadFile(filepath.Join(copied.AuthDir, ".credentials.json"))
	if err != nil || !strings.Contains(string(got), "cc-token") {
		t.Fatalf("复制凭据不符：got=%q err=%v", string(got), err)
	}
}
