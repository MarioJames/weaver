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
	"sort"
	"strings"
	"time"
)

// LocalLoginRef in auth_dir denotes the tool's current login on this machine.
// An absolute path after the prefix denotes an existing isolated CLI home.
const LocalLoginRef = "local:"

// LocalLoginSource describes a selectable native or isolated login directory.
type LocalLoginSource struct {
	Path   string `json:"path"`
	Label  string `json:"label"`
	Origin string `json:"origin"` // "default" or "cc-switch"
}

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

func expandHomePath(dir, home string) string {
	dir = strings.TrimSpace(dir)
	if dir == "~" {
		return home
	}
	if strings.HasPrefix(dir, "~/") {
		return filepath.Join(home, dir[2:])
	}
	return dir
}

func shortenHomePath(path, home string) string {
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return "~" + string(filepath.Separator) + strings.TrimPrefix(path, prefix)
	}
	return path
}

func canonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(path)
}

// DefaultLocalLoginDir returns the engine's default native configuration directory.
func DefaultLocalLoginDir(kind string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("无法确定本机用户目录")
	}
	switch kind {
	case "claude":
		if override := expandHomePath(os.Getenv("CLAUDE_CONFIG_DIR"), home); override != "" {
			if filepath.IsAbs(override) {
				return filepath.Clean(override), nil
			}
			return filepath.Join(home, override), nil
		}
		return filepath.Join(home, ".claude"), nil
	case "codex":
		if override := expandHomePath(os.Getenv("CODEX_HOME"), home); override != "" {
			if filepath.IsAbs(override) {
				return filepath.Clean(override), nil
			}
			return filepath.Join(home, override), nil
		}
		return filepath.Join(home, ".codex"), nil
	case "agy":
		return filepath.Join(home, ".gemini", "antigravity-cli"), nil
	default:
		return "", errors.New("本地导入支持 Claude Code、Codex 和 Antigravity")
	}
}

// ResolveLocalLogin normalizes a native default or isolated login directory.
// Choosing or entering the engine's default directory resolves to LocalLoginRef
// so repeated imports reuse the same default account.
func ResolveLocalLogin(kind, dir string) (string, error) {
	if LocalLoginName(kind) == "" {
		return "", errors.New("本地导入支持 Claude Code、Codex 和 Antigravity")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("无法确定本机用户目录")
	}
	dir = expandHomePath(dir, home)
	if dir == "" {
		return LocalLoginRef, nil
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("来源目录请使用绝对路径")
	}
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errors.New("找不到来源目录，请检查路径")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", fmt.Errorf("请选择已登录的 %s 目录", LocalLoginName(kind))
	}
	path = filepath.Clean(path)
	if kind == "agy" && filepath.Base(path) == "antigravity-cli" && filepath.Base(filepath.Dir(path)) == ".gemini" {
		path = filepath.Dir(filepath.Dir(path))
	}
	canonHome := canonicalPath(home)
	if kind == "agy" {
		if path == canonHome {
			return LocalLoginRef, nil
		}
		return LocalLoginRef + path, nil
	}
	if defDir, err := DefaultLocalLoginDir(kind); err == nil && path == canonicalPath(defDir) {
		return LocalLoginRef, nil
	}
	return LocalLoginRef + path, nil
}

// DiscoverLocalLoginSources lists selectable native login directories for kind:
// the engine's default directory first, followed by CC Switch isolated account directories.
func DiscoverLocalLoginSources(kind string) []LocalLoginSource {
	name := LocalLoginName(kind)
	if name == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	out := []LocalLoginSource{}
	add := func(src LocalLoginSource) {
		if src.Path == "" {
			return
		}
		key := canonicalPath(src.Path)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, src)
	}
	if defDir, err := DefaultLocalLoginDir(kind); err == nil {
		add(LocalLoginSource{
			Path:   defDir,
			Label:  fmt.Sprintf("%s 默认目录 · %s", name, shortenHomePath(defDir, home)),
			Origin: "default",
		})
	}
	for _, src := range discoverCCSwitchSources(kind, home) {
		add(src)
	}
	return out
}

func discoverCCSwitchSources(kind, home string) []LocalLoginSource {
	ccRoot := filepath.Join(home, ".cc-switch")
	switch kind {
	case "claude":
		return discoverCCSwitchClaudeSources(ccRoot, home)
	case "codex":
		return discoverCCSwitchDirEntries(filepath.Join(ccRoot, "codex-accounts"), home, true)
	case "agy":
		return discoverCCSwitchDirEntries(filepath.Join(ccRoot, "agy-accounts"), home, false)
	default:
		return nil
	}
}

func discoverCCSwitchClaudeSources(ccRoot, home string) []LocalLoginSource {
	meta := map[string]string{}
	if raw, err := os.ReadFile(filepath.Join(ccRoot, "claude_accounts.json")); err == nil {
		var store struct {
			Accounts map[string]struct {
				LocalID string `json:"localId"`
				Email   string `json:"email"`
				OrgName string `json:"orgName"`
				Plan    string `json:"plan"`
			} `json:"accounts"`
		}
		if json.Unmarshal(raw, &store) == nil {
			for key, acc := range store.Accounts {
				if acc.LocalID == "" {
					continue
				}
				display := strings.TrimSpace(acc.Email)
				if display == "" {
					display = strings.TrimSpace(acc.OrgName)
				}
				if display == "" {
					short := key
					if len(short) > 6 {
						short = short[:6]
					}
					display = "Claude (" + short + ")"
				}
				if plan := strings.TrimSpace(acc.Plan); plan != "" {
					display += " (" + plan + ")"
				}
				meta[acc.LocalID] = display
			}
		}
	}
	entries, err := os.ReadDir(filepath.Join(ccRoot, "claude-accounts"))
	if err != nil {
		return nil
	}
	out := make([]LocalLoginSource, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		localID := entry.Name()
		cfgDir := filepath.Join(ccRoot, "claude-accounts", localID, "config")
		info, err := os.Stat(cfgDir)
		if err != nil || !info.IsDir() {
			continue
		}
		shortID := localID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		display := meta[localID]
		if display == "" {
			display = shortID
		}
		out = append(out, LocalLoginSource{
			Path:   cfgDir,
			Label:  fmt.Sprintf("CC Switch · %s · %s", display, shortenHomePath(cfgDir, home)),
			Origin: "cc-switch",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

func discoverCCSwitchDirEntries(root, home string, preferConfigSubdir bool) []LocalLoginSource {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := make([]LocalLoginSource, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		dir := filepath.Join(root, id)
		if preferConfigSubdir {
			cfg := filepath.Join(dir, "config")
			if info, err := os.Stat(cfg); err == nil && info.IsDir() {
				dir = cfg
			}
		}
		shortID := id
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		out = append(out, LocalLoginSource{
			Path:   dir,
			Label:  fmt.Sprintf("CC Switch · %s · %s", shortID, shortenHomePath(dir, home)),
			Origin: "cc-switch",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// localLoginEnv reuses only the engine's native auth context after CleanEnv
// removes inherited credentials. An independent agy home cannot use the
// desktop keyring or inherit the default account's OAuth credentials.
func localLoginEnv(a Account) map[string]string {
	env := map[string]string{}
	switch a.Engine {
	case "claude":
		if dir := a.LocalLoginDir(); dir != "" {
			env["CLAUDE_CONFIG_DIR"] = dir
		} else if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
			env["CLAUDE_CONFIG_DIR"] = dir
		}
	case "codex":
		if dir := a.LocalLoginDir(); dir != "" {
			env["CODEX_HOME"] = dir
		} else if dir := os.Getenv("CODEX_HOME"); dir != "" {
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
	case "agy":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("无法确定本机用户目录")
		}
		return home, nil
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
		return false, fmt.Sprintf("未检测到独立目录中的 %s 登录，请检查目录和登录状态后重试", name)
	}
	return false, fmt.Sprintf("未检测到本机 %s 的账号登录，请在原工具登录后重试", name)
}
