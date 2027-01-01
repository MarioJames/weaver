package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExplicitOpenCodeGoAPI(t *testing.T) {
	for _, bad := range []string{"https://api.openai.com/v1", "https://opencode.ai.evil.test/inference/go/openai/v1", "http://opencode.ai/inference/go/openai/v1", "https://opencode.ai/inference/go/openai/v1?secret=x", "https://x@opencode.ai/inference/go/openai/v1", "https://opencode.ai/inference/v1"} {
		c, tr := offlineClient()
		_, err := c.Fetch(context.Background(), Source{Engine: "opencode", Kind: "api", Provider: "opencode-go", BaseURL: bad, APIKey: "oc_sk_fake"}, testNow)
		if err == nil || tr.calls != 0 {
			t.Fatal("unexpected network on invalid route")
		}
	}
	c, tr := offlineClient()
	_, err := c.Fetch(context.Background(), Source{Engine: "opencode", Kind: "api", Provider: "openai", BaseURL: OpenCodeGoBaseURL, APIKey: "oc_sk_fake"}, testNow)
	if err == nil || tr.calls != 0 {
		t.Fatal("key format or URL should not select provider implicitly")
	}
}

func TestOpenCodeGoAPICredentialScopeAndErrors(t *testing.T) {
	dir := t.TempDir()
	writeOpenCodeKey(t, dir, "native-secret-never-used")
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		key := r.Header.Get("Authorization")
		if key == "Bearer api-denied" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"type":"EntitlementError","message":"api-denied"}}`)
			return
		}
		if key == "Bearer api-unauth" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"api-unauth"}`)
			return
		}
		if key == "Bearer api-429" {
			w.WriteHeader(429)
			return
		}
		n := 1
		if key == "Bearer api-two" {
			n = 62
		}
		fmt.Fprintf(w, `{"usage":{"rolling":{"status":"ok","percent":%d,"resetsAt":%q},"weekly":{"status":"ok","percent":20,"resetsAt":%q},"monthly":{"status":"ok","percent":30,"resetsAt":%q}}}`, n, testNow.Add(time.Hour).Format(time.RFC3339), testNow.Add(24*time.Hour).Format(time.RFC3339), testNow.Add(10*24*time.Hour).Format(time.RFC3339))
	}))
	defer server.Close()
	c := Client{HTTP: server.Client(), OpenCodeGoURL: server.URL}
	src := Source{Engine: "opencode", Kind: "api", Provider: "opencode-go", BaseURL: OpenCodeGoBaseURL, AuthDir: dir}
	for _, item := range []struct {
		key     string
		percent float64
	}{{"api-one", 1}, {"api-two", 62}} {
		src.APIKey = item.key
		got, err := c.Fetch(context.Background(), src, testNow)
		if err != nil || got.Status != "available" || len(got.Windows) != 3 || got.Windows[0].UsedPercent != item.percent || got.Windows[0].Status != "ok" {
			t.Fatalf("unexpected snapshot: %+v %v", got, err)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), item.key) {
			t.Fatal("key leaked")
		}
	}
	for _, key := range []string{"api-denied", "api-unauth", "api-429", ""} {
		src.APIKey = key
		got, err := c.Fetch(context.Background(), src, testNow)
		if got != nil || err == nil || (key != "" && strings.Contains(err.Error(), key)) {
			t.Fatal("invalid failure view")
		}
	}
	if len(seen) != 5 || seen[0] != "Bearer api-one" || seen[1] != "Bearer api-two" {
		t.Fatal("wrong account auth")
	}
	for _, s := range seen {
		if strings.Contains(s, "native-secret") {
			t.Fatal("native fallback")
		}
	}
}
