package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// LocalLoginRef in auth_dir denotes the tool's current login on this machine.
// An absolute path after the prefix denotes an existing isolated CLI home.
const LocalLoginRef = "local:"

func (a Account) UsesLocalLogin() bool {
	return a.Kind == "subscription" && strings.HasPrefix(a.AuthDir, LocalLoginRef)
}

func (a Account) LocalLoginDir() string {
	return strings.TrimPrefix(a.AuthDir, LocalLoginRef)
}

func LocalLoginName(kind string) string {
	switch kind {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "agy":
		return "Antigravity"
	default:
		return ""
	}
}

// ResolveLocalLogin normalizes an existing independent Antigravity home. The
// desktop's default keyring is a separate source and always has one reference.
func ResolveLocalLogin(kind, dir string) (string, error) {
	if LocalLoginName(kind) == "" {
		return "", errors.New("本地导入支持 Claude Code、Codex 和 Antigravity")
	}
	if dir == "" {
		return LocalLoginRef, nil
	}
	if kind != "agy" || !filepath.IsAbs(dir) {
		return "", errors.New("只有 Antigravity 支持填写独立登录目录，请使用绝对路径")
	}
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errors.New("找不到独立登录目录，请检查路径")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", errors.New("请选择已登录的 Antigravity 独立目录")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("无法确定本机用户目录")
	}
	if canonical, err := filepath.EvalSymlinks(home); err == nil {
		home = canonical
	}
	if path == home {
		return "", errors.New("默认用户目录使用本机登录，请留空独立登录目录")
	}
	return LocalLoginRef + path, nil
}

// localLoginEnv reuses only the engine's native auth context after CleanEnv
// removes inherited credentials. An independent agy home cannot use the
// desktop keyring or inherit the default account's OAuth credentials.
func localLoginEnv(a Account) map[string]string {
	env := map[string]string{}
	switch a.Engine {
	case "claude":
		if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
			env["CLAUDE_CONFIG_DIR"] = dir
		}
	case "codex":
		if dir := os.Getenv("CODEX_HOME"); dir != "" {
			env["CODEX_HOME"] = dir
		}
	case "agy":
		if dir := a.LocalLoginDir(); dir != "" {
			env = agyIsolatedEnv(dir)
			env["AGY_ADC_AUTH"] = ""
			env["GOOGLE_APPLICATION_CREDENTIALS"] = ""
		}
		env["AGY_CLI_DISABLE_AUTO_UPDATE"] = "true"
	}
	return env
}

// LocalLoginQuotaDir resolves the active file-based login context for quota reads.
func (a Account) LocalLoginQuotaDir() (string, error) {
	if dir := a.LocalLoginDir(); dir != "" {
		return dir, nil
	}
	var override, fallback string
	env := localLoginEnv(a)
	switch a.Engine {
	case "claude":
		override, fallback = env["CLAUDE_CONFIG_DIR"], ".claude"
	case "codex":
		override, fallback = env["CODEX_HOME"], ".codex"
	default:
		return "", errors.New("此账号没有可直接读取的登录目录")
	}
	if filepath.IsAbs(override) {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("无法确定本机用户目录")
	}
	if override == "" {
		override = fallback
	}
	return filepath.Join(home, override), nil
}

// ReadLocalAgyUsage lets Antigravity use its own desktop login, including keyring accounts.
func (a Account) ReadLocalAgyUsage(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "agy", "usage", "--json")
	cmd.Dir, _ = os.UserHomeDir()
	cmd.Env = CleanEnv(localLoginEnv(a))
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, errors.New("读取 Antigravity 额度超时")
	}
	if err != nil {
		return nil, errors.New("无法读取 Antigravity 额度，请在原工具中检查登录和用量")
	}
	return out, nil
}

func checkLocalLogin(ctx context.Context, a Account) (bool, string) {
	name := LocalLoginName(a.Engine)
	if name == "" {
		return false, "此工具不支持导入本地账号"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch a.Engine {
	case "claude":
		cmd = exec.CommandContext(ctx, "claude", "auth", "status", "--json")
	case "codex":
		cmd = exec.CommandContext(ctx, "codex", "login", "status")
	case "agy":
		cmd = exec.CommandContext(ctx, "agy", "login", "--status")
	}
	cmd.Dir, _ = os.UserHomeDir()
	cmd.Env = CleanEnv(localLoginEnv(a))
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return false, "检查本机 " + name + " 登录超时，请重试"
	}

	if err == nil {
		switch a.Engine {
		case "claude":
			var status struct {
				LoggedIn    bool   `json:"loggedIn"`
				AuthMethod  string `json:"authMethod"`
				APIProvider string `json:"apiProvider"`
			}
			if json.Unmarshal(output, &status) == nil && status.LoggedIn && status.AuthMethod == "claude.ai" && (status.APIProvider == "" || status.APIProvider == "firstParty") {
				return true, ""
			}
		case "codex":
			for _, line := range bytes.Split(output, []byte("\n")) {
				if string(bytes.TrimSpace(line)) == "Logged in using ChatGPT" {
					return true, ""
				}
			}
		case "agy":
			return true, ""
		}
	}
	if a.LocalLoginDir() != "" {
		return false, "未检测到独立目录中的 Antigravity 登录，请检查目录和登录状态后重试"
	}
	return false, fmt.Sprintf("未检测到本机 %s 的账号登录，请在原工具登录后重试", name)
}
