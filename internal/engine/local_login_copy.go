package engine

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const maxLocalLoginSize = 256 << 10

// CopyLocalLogin copies the subscription login into a freshly created directory.
// A bounded regular file is the only portable input; keyring data stays in the native tool.
func (a Account) CopyLocalLogin(destination string) error {
	dir, err := a.LocalLoginQuotaDir()
	if err != nil {
		return err
	}
	var name string
	switch a.Engine {
	case "claude":
		name = ".credentials.json"
	case "codex":
		name = "auth.json"
	case "agy":
		name = filepath.Join(".gemini", "antigravity-cli", "antigravity-oauth-token")
	default:
		return errors.New("此工具不支持复制本地登录")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("无法读取来源目录")
	}
	defer root.Close()
	input, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("来源没有可复制的登录文件，请选择「使用本地目录」")
	}
	if err != nil {
		return errors.New("无法安全读取来源登录文件")
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxLocalLoginSize {
		return errors.New("来源登录文件的类型或大小不受支持")
	}
	raw, err := io.ReadAll(io.LimitReader(input, maxLocalLoginSize+1))
	if err != nil || len(raw) == 0 || len(raw) > maxLocalLoginSize {
		return errors.New("无法读取完整的来源登录文件")
	}
	if a.Engine == "claude" {
		// This file can also contain third-party MCP logins. Keep the subscription only.
		var login struct {
			Subscription json.RawMessage `json:"claudeAiOauth"`
		}
		if json.Unmarshal(raw, &login) != nil || len(login.Subscription) == 0 {
			return errors.New("来源没有可复制的 Claude Code 订阅登录")
		}
		raw, err = json.Marshal(login)
		if err != nil {
			return errors.New("Claude Code 订阅登录格式不受支持")
		}
	}
	target := filepath.Join(destination, name)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return errors.New("无法创建登录文件目录")
	}
	output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("无法创建登录文件副本")
	}
	_, writeErr := output.Write(raw)
	closeErr := output.Close()
	if writeErr != nil || closeErr != nil {
		return errors.New("无法保存完整的登录文件副本")
	}
	return nil
}
