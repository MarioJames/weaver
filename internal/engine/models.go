package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// ModelOption is a model identifier accepted by the engine and its catalog label.
type ModelOption struct {
	ID   string
	Name string
}

// DiscoverOpenCodeModels uses the same account configuration as an OpenCode run.
// Standalone mode keeps discovery off the default shared OpenCode server.
func DiscoverOpenCodeModels(ctx context.Context, a Account) ([]ModelOption, error) {
	if ok, reason := CheckAccount(a); !ok {
		return nil, errors.New(reason)
	}
	dir, err := os.MkdirTemp("", "weaver-opencode-models-")
	if err != nil {
		return nil, errors.New("无法准备 OpenCode 模型探测")
	}
	defer os.RemoveAll(dir)
	env, err := opencodeEnv(a, "", dir)
	if err != nil {
		return nil, errors.New("无法读取 OpenCode 账号配置")
	}
	cmd := exec.CommandContext(ctx, "opencode", "models", "--standalone")
	cmd.Dir = dir
	cmd.Env = CleanEnv(env)
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("OpenCode 模型目录读取失败，请检查账号状态")
	}
	return openCodeCatalog(string(output)), nil
}

func openCodeCatalog(output string) []ModelOption {
	var models []ModelOption
	for _, line := range strings.Split(output, "\n") {
		id := strings.TrimSpace(line)
		provider, model, found := strings.Cut(id, "/")
		if found && provider != "" && model != "" && !strings.ContainsAny(id, " \t\r\n\x1b") {
			models = append(models, ModelOption{ID: id, Name: id})
		}
	}
	return models
}
