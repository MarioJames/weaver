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
	if first.ID != repeat.ID || repeat.Label != "本机订阅" || !repeat.Ready || !repeat.LocalLogin || repeat.Quota != nil {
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
	if _, err := f.k.RefreshQuota(repeat.ID); err == nil {
		t.Fatal("额度探测不应接管本机工具的凭据")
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
