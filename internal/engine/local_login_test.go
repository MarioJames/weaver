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
