package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarioJames/weaver/internal/kernel"
	"github.com/MarioJames/weaver/internal/quota"
	"github.com/MarioJames/weaver/internal/store"
)

func TestAccountQuotaMethod(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(filepath.Join(home, "weaver.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"five_hour":{"utilization":25},"seven_day":{"utilization":50}}`)
	}))
	defer server.Close()
	k := kernel.New(kernel.Options{DB: db, Home: home, QuotaClient: &quota.Client{ClaudeURL: server.URL, HTTP: server.Client()}})
	defer k.Close()
	credential, err := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{"accessToken": "daemon-quota-private-token", "expiresAt": time.Now().Add(time.Hour).UnixMilli()}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".credentials.json"), credential, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := k.AddAccount(kernel.AccountInput{ID: "sub", Engine: "claude", Kind: "subscription", AuthDir: home}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.AddAccount(kernel.AccountInput{ID: "api", Engine: "codex", Kind: "api", APIKey: "api-private-key"}); err != nil {
		t.Fatal(err)
	}
	s := &Server{kernel: k}
	for _, params := range []string{`{}`, `{"id":"sub"}`} {
		result, err := methods["account.quota"](s, context.Background(), json.RawMessage(params), nil)
		if err != nil {
			t.Fatal(err)
		}
		accounts, ok := result.([]*kernel.Account)
		if !ok || len(accounts) != 1 || accounts[0].ID != "sub" || accounts[0].Quota == nil || len(accounts[0].Quota.Windows) != 2 {
			t.Fatalf("unexpected result: %+v", result)
		}
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "private-token") || strings.Contains(string(raw), "api-private-key") {
			t.Fatal("secret leaked")
		}
	}
	if _, err := methods["account.quota"](s, context.Background(), json.RawMessage(`{"id":"api"}`), nil); err == nil || kernel.AsError(err).Code != "UNSUPPORTED" {
		t.Fatal(err)
	}
}

func TestOpenCodeGoAPIQuotaMethodAccountIsolation(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(filepath.Join(home, "weaver.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		calls = append(calls, key)
		w.Header().Set("Content-Type", "application/json")
		n := 12
		if key == "Bearer api-go-b" {
			n = 63
		}
		if key == "Bearer api-go-denied" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"type":"EntitlementError","message":"api-go-denied"}}`)
			return
		}
		reset := time.Now().Add(time.Hour).Format(time.RFC3339)
		fmt.Fprintf(w, `{"usage":{"rolling":{"status":"ok","percent":%d,"resetsAt":%q},"weekly":{"status":"ok","percent":20,"resetsAt":%q},"monthly":{"status":"ok","percent":30,"resetsAt":%q}}}`, n, reset, reset, reset)
	}))
	defer server.Close()
	k := kernel.New(kernel.Options{DB: db, Home: home, QuotaClient: &quota.Client{HTTP: server.Client(), OpenCodeGoURL: server.URL}})
	defer k.Close()
	for _, a := range []kernel.AccountInput{
		{ID: "go-a", Engine: "opencode", Kind: "api", Provider: "opencode-go", BaseURL: quota.OpenCodeGoBaseURL, Protocol: "openai-completions", APIKey: "api-go-a"},
		{ID: "go-b", Engine: "opencode", Kind: "api", Provider: "opencode-go", BaseURL: quota.OpenCodeGoBaseURL, Protocol: "openai-completions", APIKey: "api-go-b"},
		{ID: "other", Engine: "opencode", Kind: "api", Provider: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "api-other"},
	} {
		if _, err := k.AddAccount(a); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{kernel: k}
	for _, item := range []struct {
		id  string
		pct float64
	}{{"go-a", 12}, {"go-b", 63}} {
		params, _ := json.Marshal(map[string]string{"id": item.id})
		result, err := methods["account.quota"](s, context.Background(), params, nil)
		if err != nil {
			t.Fatal(err)
		}
		a := result.([]*kernel.Account)[0]
		if a.Quota == nil || len(a.Quota.Windows) != 3 || a.Quota.Windows[0].UsedPercent != item.pct || a.Quota.Windows[0].Status != "ok" {
			t.Fatal("wrong account result")
		}
		raw, _ := json.Marshal(a)
		if strings.Contains(string(raw), "api-go-") {
			t.Fatal("credential leak")
		}
	}
	if _, err := methods["account.quota"](s, context.Background(), json.RawMessage(`{"id":"other"}`), nil); err == nil {
		t.Fatal("unrelated API accepted")
	}
	if len(calls) != 2 || calls[0] != "Bearer api-go-a" || calls[1] != "Bearer api-go-b" {
		t.Fatal("cross-account request")
	}
	denied := "api-go-denied"
	if _, err := k.UpdateAccount("go-a", kernel.AccountPatch{APIKey: &denied}); err != nil {
		t.Fatal(err)
	}
	a, err := k.Account("go-a")
	if err != nil || a.Quota == nil || len(a.Quota.Windows) != 0 || a.Quota.Status != "unknown" {
		t.Fatal("old credential quota retained")
	}
	result, err := methods["account.quota"](s, context.Background(), json.RawMessage(`{"id":"go-a"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	a = result.([]*kernel.Account)[0]
	if a.Quota == nil || a.Quota.Status != "unknown" || a.Quota.Error == "" || len(a.Quota.Windows) != 0 || strings.Contains(a.Quota.Error, denied) {
		t.Fatal("unknown result not explicitly isolated")
	}
	b, err := k.Account("go-b")
	if err != nil || b.Quota.Windows[0].UsedPercent != 63 {
		t.Fatal("second account changed")
	}
}
