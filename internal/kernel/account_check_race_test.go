package kernel

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarioJames/weaver/internal/engine"
	"github.com/MarioJames/weaver/internal/quota"
)

func TestPeriodicCheckDoesNotOverwriteEditedOpenCodeGoRoute(t *testing.T) {
	f := newFixture(t)
	// The real engine readiness function only checks for the installed binary;
	// provide an isolated executable fixture, never launch a model.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := f.k.AddAccount(AccountInput{ID: "go-api", Engine: "opencode", Kind: "api", APIKey: "oc_sk_test-fixture", Provider: "openai", Protocol: "openai-responses", BaseURL: "https://api.openai.com/v1"}); err != nil {
		t.Fatal(err)
	}
	batchEntered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	f.k.check = func(a engine.Account) (bool, string) {
		if a.ID != "go-api" {
			return true, ""
		}
		if a.Provider == "openai" {
			// This is the old snapshot already read by the periodic/initial all-account
			// check. Hold it while an edit and fresh single-account check commit.
			close(batchEntered)
			<-release
		}
		return engine.CheckAccount(a)
	}
	go func() { defer close(done); f.k.CheckAccounts() }()
	select {
	case <-batchEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("periodic check never entered")
	}
	provider, protocol, base := "opencode-go", "openai-completions", quota.OpenCodeGoBaseURL
	a, err := f.k.UpdateAccount("go-api", AccountPatch{Provider: &provider, Protocol: &protocol, BaseURL: &base})
	if err != nil || a == nil || !a.Ready {
		close(release)
		<-done
		t.Fatalf("fresh edited account not ready: %v", err)
	}
	close(release)
	<-done
	a, err = f.k.Account("go-api")
	if err != nil || !a.Ready || a.ReadyReason != "" {
		t.Fatalf("stale periodic check overwrote ready state; err=%v ready=%t", err, a != nil && a.Ready)
	}
	// The next genuine periodic probe still recognizes this exact official route.
	f.k.CheckAccounts()
	a, err = f.k.Account("go-api")
	if err != nil || !a.Ready {
		t.Fatal("current periodic check rejects official Go route")
	}
	if len(f.eng.runs()) != 0 {
		t.Fatal("readiness test launched a task")
	}
}
