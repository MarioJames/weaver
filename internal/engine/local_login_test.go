package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalAntigravityKeepsIndependentProfilesSeparate(t *testing.T) {
	bin := t.TempDir()
	first := t.TempDir()
	second := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/desktop-keyring")
	t.Setenv("AGY_ADC_AUTH", "true")
	script := "#!/bin/sh\n" + `
test "$*" = "login --status" || exit 2
test "$DBUS_SESSION_BUS_ADDRESS" = "unix:path=/nonexistent" || exit 2
test -z "$AGY_ADC_AUTH" || exit 2
test "$XDG_CONFIG_HOME" = "$HOME/config" || exit 2
test -f "$HOME/signed-in"
`
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "signed-in"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		dir string
		ok  bool
	}{{first, true}, {second, false}} {
		a := Account{Engine: "agy", Kind: "subscription", AuthDir: LocalLoginRef + test.dir}
		if ready, why := CheckAccount(a); ready != test.ok {
			t.Fatalf("检查应反映自己的目录状态，得到 %t / %s", ready, why)
		}
		ctx := &launchCtx{run: Run{Account: a, RunDir: t.TempDir()}, env: map[string]string{}}
		if err := specs["agy"].prepare(ctx); err != nil {
			t.Fatal(err)
		}
		if ctx.env["HOME"] != test.dir || ctx.env["DBUS_SESSION_BUS_ADDRESS"] != "unix:path=/nonexistent" {
			t.Fatalf("调度未绑定所选 Antigravity 目录：%v", ctx.env)
		}
	}
}

func TestLocalCodexChecksChatGPTWithoutReplacingItsCredentialStore(t *testing.T) {
	bin, profile := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CODEX_HOME", profile)
	t.Setenv("OPENAI_API_KEY", "synthetic-key")
	t.Setenv("TEST_CODEX_STATUS", "Logged in using ChatGPT")
	script := "#!/bin/sh\n" + `
test "$*" = "login status" || exit 2
test -z "$OPENAI_API_KEY" || exit 2
test -d "$CODEX_HOME" || exit 2
printf '%s\n' "$TEST_CODEX_STATUS"
`
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	a := Account{Engine: "codex", Kind: "subscription", AuthDir: LocalLoginRef}
	if ready, why := CheckAccount(a); !ready {
		t.Fatalf("本机 ChatGPT 登录应可用：%s", why)
	}
	env, args := codexSubscriptionOptions(a)
	if env["CODEX_HOME"] != profile || strings.Contains(strings.Join(args, " "), "cli_auth_credentials_store") ||
		strings.Contains(strings.Join(args, " "), "forced_login_method") {
		t.Fatalf("本地账号应该使用原工具的登录方式：%v / %v", env, args)
	}
	t.Setenv("TEST_CODEX_STATUS", "Logged in using an API key (synthetic-redaction-test)")
	if ready, why := CheckAccount(a); ready || strings.Contains(why, "synthetic-redaction-test") {
		t.Fatalf("API 登录应被拒绝且不返回原始内容：%t / %s", ready, why)
	}
}

func TestDiscoverLocalLoginSourcesIncludesDefaultAndCCSwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

	ccClaudeDir := filepath.Join(home, ".cc-switch", "claude-accounts", "40a6179419464bc1838c176e95487b73", "config")
	if err := os.MkdirAll(ccClaudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := `{"version":1,"accounts":{"acc1:org1":{"localId":"40a6179419464bc1838c176e95487b73","email":"dev@example.com","plan":"max"}}}`
	if err := os.WriteFile(filepath.Join(home, ".cc-switch", "claude_accounts.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}

	claudeSources := DiscoverLocalLoginSources("claude")
	if len(claudeSources) != 2 {
		t.Fatalf("expected 2 claude sources, got %+v", claudeSources)
	}
	if claudeSources[0].Origin != "default" || claudeSources[0].Path != filepath.Join(home, ".claude") {
		t.Fatalf("unexpected default claude source: %+v", claudeSources[0])
	}
	if claudeSources[1].Origin != "cc-switch" || claudeSources[1].Path != ccClaudeDir || !strings.Contains(claudeSources[1].Label, "dev@example.com") {
		t.Fatalf("unexpected cc-switch claude source: %+v", claudeSources[1])
	}

	codexSources := DiscoverLocalLoginSources("codex")
	if len(codexSources) != 1 || codexSources[0].Origin != "default" || codexSources[0].Path != filepath.Join(home, ".codex") {
		t.Fatalf("unexpected codex sources: %+v", codexSources)
	}
	agySources := DiscoverLocalLoginSources("agy")
	if len(agySources) != 1 || agySources[0].Origin != "default" || agySources[0].Path != filepath.Join(home, ".gemini", "antigravity-cli") {
		t.Fatalf("unexpected agy sources: %+v", agySources)
	}
}

func TestResolveLocalLoginSupportsAllEnginesAndDefaultNormalization(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

	defaultClaude := filepath.Join(home, ".claude")
	customClaude := filepath.Join(home, ".cc-switch", "claude-accounts", "abc", "config")
	defaultCodex := filepath.Join(home, ".codex")
	customCodex := filepath.Join(home, "custom-codex")
	defaultAgy := filepath.Join(home, ".gemini", "antigravity-cli")
	isolatedAgy := filepath.Join(home, "agy-work")
	isolatedAgySub := filepath.Join(isolatedAgy, ".gemini", "antigravity-cli")
	for _, dir := range []string{defaultClaude, customClaude, defaultCodex, customCodex, defaultAgy, isolatedAgySub} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		kind, input, want string
	}{
		{"claude", "~/.claude", LocalLoginRef},
		{"claude", defaultClaude, LocalLoginRef},
		{"claude", "~/.cc-switch/claude-accounts/abc/config", LocalLoginRef + customClaude},
		{"codex", defaultCodex, LocalLoginRef},
		{"codex", customCodex, LocalLoginRef + customCodex},
		{"agy", "~", LocalLoginRef},
		{"agy", defaultAgy, LocalLoginRef},
		{"agy", isolatedAgy, LocalLoginRef + isolatedAgy},
		{"agy", isolatedAgySub, LocalLoginRef + isolatedAgy},
	} {
		got, err := ResolveLocalLogin(tc.kind, tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("ResolveLocalLogin(%q, %q) = (%q, %v), want %q", tc.kind, tc.input, got, err, tc.want)
		}
	}

	claudeEnv := localLoginEnv(Account{Engine: "claude", Kind: "subscription", AuthDir: LocalLoginRef + customClaude})
	if claudeEnv["CLAUDE_CONFIG_DIR"] != customClaude {
		t.Fatalf("claude isolated dir not bound to CLAUDE_CONFIG_DIR: %v", claudeEnv)
	}
	codexEnv := localLoginEnv(Account{Engine: "codex", Kind: "subscription", AuthDir: LocalLoginRef + customCodex})
	if codexEnv["CODEX_HOME"] != customCodex {
		t.Fatalf("codex isolated dir not bound to CODEX_HOME: %v", codexEnv)
	}
}
