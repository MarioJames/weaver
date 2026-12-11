package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// DiscoverSubscriptionModels reads the selected account's native model catalog.
// The streamed protocols only ask for metadata and never send a user message.
func DiscoverSubscriptionModels(ctx context.Context, a Account) ([]ModelOption, error) {
	if a.Kind != "subscription" || a.AuthDir == "" {
		return nil, errors.New("读取模型需要已配置的订阅账号")
	}
	if ready, why := CheckAccount(a); !ready {
		return nil, errors.New(why)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	dir := a.AuthDir
	if a.UsesLocalLogin() {
		dir, _ = os.UserHomeDir()
	}
	var models []ModelOption
	var err error
	switch a.Engine {
	case "codex":
		env, options := codexSubscriptionOptions(a)
		args := append([]string{"app-server", "--listen", "stdio://"}, options...)
		cmd := exec.CommandContext(ctx, "codex", args...)
		cmd.Dir = dir
		cmd.Env = CleanEnv(env)
		models, err = readModelProcess(cmd, codexModelCatalog)
	case "claude":
		cmd := exec.CommandContext(ctx, "claude", "-p", "--input-format", "stream-json", "--output-format", "stream-json",
			"--verbose", "--setting-sources", "", "--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands")
		env := map[string]string{"CLAUDE_CONFIG_DIR": a.AuthDir}
		if a.UsesLocalLogin() {
			env = localLoginEnv(a)
		}
		env["CLAUDE_CODE_ENTRYPOINT"] = "sdk-ts"
		cmd.Dir = dir
		cmd.Env = CleanEnv(env)
		models, err = readModelProcess(cmd, claudeModelCatalog)
	case "agy":
		env, envErr := agySubscriptionEnv(a)
		if envErr != nil {
			return nil, errors.New("无法准备 Antigravity 账号目录")
		}
		cmd := exec.CommandContext(ctx, "agy", "--output-format", "json", "models")
		cmd.Dir = dir
		cmd.Env = CleanEnv(env)
		var output []byte
		output, err = cmd.Output()
		if err == nil {
			models, err = parseAgyModelCatalog(output)
		}
	default:
		return nil, errors.New("此引擎没有订阅模型目录")
	}
	if ctx.Err() != nil {
		return nil, errors.New("读取模型列表超时")
	}
	if err != nil {
		// Native stderr and protocol errors may carry account or endpoint details.
		return nil, fmt.Errorf("无法从 %s 读取模型列表，请检查账号状态或手动填写", a.Engine)
	}
	return models, nil
}

func readModelProcess(cmd *exec.Cmd, query func(*json.Encoder, *bufio.Scanner) ([]ModelOption, error)) ([]ModelOption, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 16<<10), 1<<20)
	return query(json.NewEncoder(stdin), scanner)
}

func readCatalogReply[T any](scanner *bufio.Scanner, decode func([]byte) (T, bool)) (T, error) {
	for scanner.Scan() {
		if reply, match := decode(scanner.Bytes()); match {
			return reply, nil
		}
	}
	var empty T
	if err := scanner.Err(); err != nil {
		return empty, err
	}
	return empty, errors.New("模型目录未响应")
}

func codexModelCatalog(writer *json.Encoder, reader *bufio.Scanner) ([]ModelOption, error) {
	if err := writer.Encode(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"clientInfo": map[string]string{"name": "weaver", "version": "2"},
	}}); err != nil {
		return nil, err
	}
	type rpcReply struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	readResponse := func(id int) (json.RawMessage, error) {
		reply, err := readCatalogReply(reader, func(line []byte) (rpcReply, bool) {
			var reply rpcReply
			err := json.Unmarshal(line, &reply)
			return reply, err == nil && reply.ID == id
		})
		if err != nil {
			return nil, err
		}
		if len(reply.Result) == 0 || len(reply.Error) != 0 && string(reply.Error) != "null" {
			return nil, errors.New("Codex 模型接口返回错误")
		}
		return reply.Result, nil
	}
	if _, err := readResponse(1); err != nil {
		return nil, err
	}
	if err := writer.Encode(map[string]string{"method": "initialized"}); err != nil {
		return nil, err
	}

	models := []ModelOption{}
	cursor := ""
	for id := 2; ; id++ {
		params := map[string]any{"limit": 100, "includeHidden": false}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if err := writer.Encode(map[string]any{"id": id, "method": "model/list", "params": params}); err != nil {
			return nil, err
		}
		result, err := readResponse(id)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data []struct {
				Model string `json:"model"`
				Name  string `json:"displayName"`
			} `json:"data"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &page); err != nil {
			return nil, err
		}
		if page.Data == nil {
			return nil, errors.New("Codex 模型接口没有返回目录")
		}
		for _, model := range page.Data {
			if model.Model != "" {
				models = append(models, ModelOption{ID: model.Model, Name: model.Name})
			}
		}
		if page.NextCursor == "" {
			return models, nil
		}
		if page.NextCursor == cursor {
			return nil, errors.New("Codex 模型目录重复返回同一页")
		}
		cursor = page.NextCursor
	}
}

func claudeModelCatalog(writer *json.Encoder, reader *bufio.Scanner) ([]ModelOption, error) {
	const requestID = "weaver-models"
	if err := writer.Encode(map[string]any{"type": "control_request", "request_id": requestID,
		"request": map[string]string{"subtype": "initialize"}}); err != nil {
		return nil, err
	}
	type controlReply struct {
		Type     string `json:"type"`
		Response struct {
			ID      string `json:"request_id"`
			Subtype string `json:"subtype"`
			Body    struct {
				Models []struct {
					Value string `json:"value"`
					Name  string `json:"displayName"`
				} `json:"models"`
			} `json:"response"`
		} `json:"response"`
	}
	reply, err := readCatalogReply(reader, func(line []byte) (controlReply, bool) {
		var reply controlReply
		err := json.Unmarshal(line, &reply)
		return reply, err == nil && reply.Type == "control_response" && reply.Response.ID == requestID
	})
	if err != nil {
		return nil, err
	}
	if reply.Response.Subtype != "success" || reply.Response.Body.Models == nil {
		return nil, errors.New("Claude 模型接口返回错误")
	}
	models := make([]ModelOption, 0, len(reply.Response.Body.Models))
	for _, model := range reply.Response.Body.Models {
		if model.Value != "" {
			models = append(models, ModelOption{ID: model.Value, Name: model.Name})
		}
	}
	return models, nil
}

func parseAgyModelCatalog(output []byte) ([]ModelOption, error) {
	var payload struct {
		Status  string `json:"status"`
		Command struct {
			Name string `json:"name"`
			Data struct {
				Models []struct {
					ID   string `json:"id"`
					Name string `json:"label"`
				} `json:"models"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(output, &payload); err != nil {
		return nil, err
	}
	if payload.Status != "SUCCESS" || payload.Command.Name != "models" || payload.Command.Data.Models == nil {
		return nil, errors.New("Antigravity 模型接口没有返回目录")
	}
	models := make([]ModelOption, 0, len(payload.Command.Data.Models))
	for _, model := range payload.Command.Data.Models {
		if model.ID != "" {
			models = append(models, ModelOption{ID: model.ID, Name: model.Name})
		}
	}
	return models, nil
}
