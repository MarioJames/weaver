package engine

import (
	"github.com/MarioJames/weaver/internal/quota"
	"testing"
)

func TestOpenCodeGoAPIRouteRejectsMisdirectedKey(t *testing.T) {
	a := Account{Engine: "opencode", Kind: "api", Provider: "openai", APIKey: "oc_sk_fake", BaseURL: "https://api.openai.com/v1", Protocol: "openai-responses"}
	if err := validateOpenCodeAPIRoute(a); err == nil {
		t.Fatal("official key would be sent to wrong origin")
	}
	if _, err := opencodeEnv(a, "gpt", t.TempDir()); err == nil {
		t.Fatal("launch must defend route")
	}
	a.Provider = "opencode-go"
	a.BaseURL = quota.OpenCodeGoBaseURL
	a.Protocol = "openai-completions"
	if _, err := opencodeEnv(a, "opencode-go/deepseek-v4.1-flash", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	a.BaseURL = "https://other.invalid/v1"
	if err := validateOpenCodeAPIRoute(a); err == nil {
		t.Fatal("Go provider must not use other endpoint")
	}
}
