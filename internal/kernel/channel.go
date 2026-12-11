package kernel

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MarioJames/weaver/internal/engine"
)

// AccountConfig returns a channel's stored native configuration as a JSON
// object for editing. Every apiKey field is removed at any depth, and the two
// secret values themselves never appear in the result.
func (k *Kernel) AccountConfig(id string) (*AccountConfigView, error) {
	view := &AccountConfigView{}
	err := k.read(func() error {
		var configText string
		err := k.db.QueryRow(`SELECT id, engine, kind, provider, protocol, base_url, api_key<>'', config
			FROM accounts WHERE id=?`, id).
			Scan(&view.ID, &view.Engine, &view.Kind, &view.Provider, &view.Protocol, &view.BaseURL,
				&view.HasAPIKey, &configText)
		if err == sql.ErrNoRows {
			return errf("NOT_FOUND", "账号 %s 不存在", id)
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(configText) == "" {
			view.Config = nil
			return nil
		}
		var parsed any
		if err := json.Unmarshal([]byte(configText), &parsed); err != nil {
			return errf("INVALID", "账号 %s 的原生 JSON 配置无法解析", id)
		}
		scrubAPIKeys(parsed)
		view.Config = parsed
		return nil
	})
	if err != nil {
		return nil, err
	}
	return view, nil
}

// scrubAPIKeys removes keys named apiKey (case-insensitive) from every object
// in a decoded JSON document.
func scrubAPIKeys(v any) {
	switch value := v.(type) {
	case map[string]any:
		for key := range value {
			if strings.EqualFold(key, "apiKey") {
				delete(value, key)
				continue
			}
			scrubAPIKeys(value[key])
		}
	case []any:
		for _, item := range value {
			scrubAPIKeys(item)
		}
	}
}

// ModelFetchInput names either a stored account or a channel still being
// edited. Explicit fields win; a missing API key falls back to the stored one.
type ModelFetchInput struct {
	ID       string `json:"id,omitempty"`
	Engine   string `json:"engine,omitempty"`
	Provider string `json:"provider,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	BaseURL  string `json:"baseUrl,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
	// ForWorker returns identifiers as the chosen engine expects them. It is
	// only used with a saved account, never the unsaved account editor.
	ForWorker bool `json:"forWorker,omitempty"`
}

// FetchModels asks a channel's models endpoint for its list. It only reads;
// nothing is stored.
func (k *Kernel) FetchModels(in ModelFetchInput) ([]ModelInfo, error) {
	if in.ForWorker && (in.ID == "" || in.Engine != "" || in.Provider != "" || in.Protocol != "" || in.BaseURL != "" || in.APIKey != "") {
		return nil, errf("INVALID", "请选择一个已保存的账号")
	}
	var a engine.Account
	if in.ID != "" {
		var err error
		if a, err = k.EngineAccount(in.ID); err != nil {
			return nil, err
		}
	}
	if in.Engine != "" {
		a.Engine = in.Engine
	}
	if in.Provider != "" {
		a.Provider = in.Provider
	}
	if in.Protocol != "" {
		a.Protocol = in.Protocol
	}
	if in.BaseURL != "" {
		a.BaseURL = in.BaseURL
	}
	if in.APIKey != "" {
		a.APIKey = in.APIKey
	}
	if a.Engine == "" {
		return nil, errf("INVALID", "拉取模型需要账号或引擎")
	}
	if a.Kind == "subscription" && a.APIKey == "" && in.Engine == "" && in.Provider == "" && in.Protocol == "" && in.BaseURL == "" {
		return subscriptionModelCatalog(a)
	}
	if a.Engine == "dsh" && in.ForWorker && a.Config != "" {
		models, err := configuredDshModels(a.Config)
		if err != nil || len(models) != 0 {
			return models, err
		}
	}
	protocol := modelsProtocol(a)
	base := modelsBaseURL(a)
	if a.Engine == "dsh" && engine.DSHNative(a) {
		if !in.ForWorker {
			return nil, errf("INVALID", "DeepSeek 官方渠道的模型由 dsh 内置")
		}
		// The built-in DSH transport uses DeepSeek's Messages endpoint.
		// The catalog is exposed at the corresponding OpenAI-compatible root.
		protocol = "openai-completions"
		base = strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(base, "/"), "/anthropic/v1"), "/anthropic")
		if base == "" {
			base = "https://api.deepseek.com"
		}
	}
	if a.APIKey == "" {
		return nil, errf("INVALID", "拉取模型需要 API 密钥")
	}
	if base == "" {
		return nil, errf("INVALID", "拉取模型需要填写接口地址")
	}
	var endpoint string
	switch protocol {
	case "openai-completions", "openai-responses":
		endpoint = strings.TrimRight(base, "/") + "/models"
	case "anthropic-messages":
		base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
		endpoint = base + "/v1/models?limit=1000"
	default:
		return nil, errf("INVALID", "不支持的协议 %q", protocol)
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	switch protocol {
	case "anthropic-messages":
		req.Header.Set("x-api-key", a.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	default:
		req.Header.Set("Authorization", "Bearer "+a.APIKey)
	}
	status, body, err := apiGet(req, "模型")
	if err != nil {
		if in.ForWorker {
			return nil, errf("INVALID", "无法连接模型服务，请检查接口地址或重试")
		}
		return nil, errf("INVALID", "拉取模型失败：%s", err.Error())
	}
	if status < 200 || status >= 300 {
		if in.ForWorker {
			switch status {
			case http.StatusUnauthorized, http.StatusForbidden:
				return nil, errf("INVALID", "账号无法读取模型列表，请检查登录状态或密钥")
			case http.StatusNotFound:
				return nil, errf("INVALID", "找不到模型列表接口，请检查接口地址")
			case http.StatusTooManyRequests:
				return nil, errf("INVALID", "读取模型列表过于频繁，请稍后重试")
			default:
				return nil, errf("INVALID", "模型列表暂时无法读取（HTTP %d），请重试或手动输入", status)
			}
		}
		return nil, errf("INVALID", "拉取模型失败：%s", strings.ReplaceAll(upstreamMessage(status, body), a.APIKey, "[已隐藏]"))
	}
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		var list []map[string]any
		if json.Unmarshal(body, &list) != nil {
			return nil, errf("INVALID", "模型接口返回的不是合法 JSON")
		}
		payload.Data = list
	}
	out := make([]ModelInfo, 0, len(payload.Data))
	for _, item := range payload.Data {
		id, _ := item["id"].(string)
		if id == "" {
			continue
		}
		name, _ := item["name"].(string)
		if name == "" {
			name, _ = item["display_name"].(string)
		}
		if name == "" {
			name = id
		}
		if in.ForWorker && a.Engine == "opencode" {
			provider := a.Provider
			if provider == "" {
				provider = a.ID
			}
			id = provider + "/" + id
		}
		out = append(out, ModelInfo{
			ID:            id,
			Name:          name,
			ContextWindow: intField(item, "context_window", "context_length", "max_input_tokens", "input_token_limit"),
			MaxTokens:     intField(item, "max_tokens", "max_output_tokens", "output_token_limit"),
		})
	}
	return out, nil
}

func subscriptionModelCatalog(a engine.Account) ([]ModelInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	discover := engine.DiscoverSubscriptionModels
	if a.Engine == "opencode" {
		discover = engine.DiscoverOpenCodeModels
	}
	models, err := discover(ctx, a)
	if ctx.Err() != nil {
		return nil, errf("INVALID", "读取模型目录超时，请重试")
	}
	if err != nil {
		return nil, errf("INVALID", "%s", err)
	}
	out := make([]ModelInfo, 0, len(models))
	for _, m := range models {
		out = append(out, ModelInfo{ID: m.ID, Name: m.Name})
	}
	return out, nil
}

func configuredDshModels(config string) ([]ModelInfo, error) {
	var parsed struct {
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(config), &parsed); err != nil {
		return nil, errf("INVALID", "无法读取账号配置中的模型")
	}
	out := make([]ModelInfo, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		if m.ID != "" {
			out = append(out, ModelInfo{ID: m.ID, Name: m.Name})
		}
	}
	return out, nil
}

func modelsProtocol(a engine.Account) string {
	if a.Protocol == "anthropic" {
		return "anthropic-messages"
	}
	if a.Protocol != "" {
		return a.Protocol
	}
	switch a.Engine {
	case "codex":
		return "openai-responses"
	case "claude":
		return "anthropic-messages"
	}
	return engine.DSHAPI(a)
}

func modelsBaseURL(a engine.Account) string {
	if base := accountBaseURL(a); base != "" {
		return base
	}
	if _, base, ok := engine.DSHEndpoint(a.Provider); ok {
		return base
	}
	switch a.Engine {
	case "codex":
		return "https://api.openai.com/v1"
	case "claude":
		return "https://api.anthropic.com"
	}
	return ""
}

func intField(m map[string]any, keys ...string) int {
	for _, key := range keys {
		switch value := m[key].(type) {
		case float64:
			if value > 0 {
				return int(value)
			}
		case json.Number:
			if n, err := value.Int64(); err == nil && n > 0 {
				return int(n)
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

var dshEfforts = []string{"off", "low", "high", "max"}

// validateDshEffort checks a candidate's effort against the model knowledge a
// dsh account carries. A model the account does not list is left to the
// runtime default and not checked.
func validateDshEffort(a engine.Account, model, effort string) error {
	if engine.DSHNative(a) {
		if effort == "" || oneOfString(effort, dshEfforts...) {
			return nil
		}
		return errf("INVALID", "模型 %s 的思考力度只有 %s", model, strings.Join(dshEfforts, "/"))
	}
	if a.Config == "" {
		return nil
	}
	var block struct {
		Models []map[string]any `json:"models"`
	}
	if json.Unmarshal([]byte(a.Config), &block) != nil {
		return nil
	}
	for _, m := range block.Models {
		id, _ := m["id"].(string)
		if id != model {
			continue
		}
		switch offered := m["reasoningEfforts"].(type) {
		case map[string]any:
			if len(offered) == 0 {
				return nil
			}
			if _, ok := offered[effort]; ok {
				return nil
			}
			names := make([]string, 0, len(offered))
			for name := range offered {
				names = append(names, name)
			}
			sort.Strings(names)
			return errf("INVALID", "模型 %s 的思考力度只有 %s", model, strings.Join(names, "/"))
		case bool:
			if !offered && effort != "" {
				return errf("INVALID", "模型 %s 不支持思考力度", model)
			}
		}
		return nil
	}
	return nil
}

func oneOfString(value string, allowed ...string) bool {
	for _, a := range allowed {
		if value == a {
			return true
		}
	}
	return false
}

func (k *Kernel) validateDshWorker(t *tx, id string) error {
	var model, effort string
	if err := t.QueryRow(`SELECT model, COALESCE(effort,'') FROM workers WHERE id=?`, id).Scan(&model, &effort); err != nil {
		return err
	}
	accounts, err := queryStrings(t, `SELECT account_id FROM worker_accounts WHERE worker_id=? ORDER BY position`, id)
	if err != nil {
		return err
	}
	for _, account := range accounts {
		a, err := accountSecrets(t, account)
		if err != nil {
			return err
		}
		if err := validateDshEffort(a, model, effort); err != nil {
			return err
		}
	}
	return nil
}

// accountBaseURL is the address the account will actually call: the explicit
// field wins, then the native config's baseURL.
func accountBaseURL(a engine.Account) string {
	if base := strings.TrimSpace(a.BaseURL); base != "" {
		return base
	}
	if a.Config == "" {
		return ""
	}
	var block map[string]any
	if json.Unmarshal([]byte(a.Config), &block) != nil {
		return ""
	}
	if base, _ := block["baseURL"].(string); strings.TrimSpace(base) != "" {
		return base
	}
	if env, _ := block["env"].(map[string]any); env != nil {
		for _, key := range []string{"ANTHROPIC_BASE_URL", "OPENAI_BASE_URL"} {
			if base, _ := env[key].(string); strings.TrimSpace(base) != "" {
				return base
			}
		}
	}
	return ""
}

var vendorHTTPClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// A channel's API key belongs to its configured endpoint. Go's
		// default redirect policy does not cover headers such as x-api-key.
		origin := via[0].URL
		if len(via) >= 10 || req.URL.Scheme != origin.Scheme || req.URL.Host != origin.Host {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// apiGet performs one vendor request with the shared 15 second timeout.
func apiGet(req *http.Request, what string) (int, []byte, error) {
	resp, err := vendorHTTPClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("请求%s接口失败：%v", what, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("读取%s接口响应失败：%v", what, err)
	}
	return resp.StatusCode, body, nil
}

// upstreamMessage keeps the vendor's own explanation, falling back to the HTTP
// status and a clipped body.
func upstreamMessage(status int, body []byte) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return parsed.Error.Message
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return fmt.Sprintf("HTTP %d", status)
	}
	return fmt.Sprintf("HTTP %d：%s", status, clip(text, 300))
}
