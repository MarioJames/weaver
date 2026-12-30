package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarioJames/weaver/internal/kernel"
	"github.com/MarioJames/weaver/internal/store"
)

func TestMissionOwnerRPC(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	db, err := store.Open(filepath.Join(home, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO missions(id,title,workspace,created_at) VALUES('m_test','test',?,1)`, home); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(home, ".claude/projects/test/s.jsonl")
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, []byte(`{"type":"user","message":{"content":"hello"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	k := kernel.New(kernel.Options{DB: db, Home: home})
	defer k.Close()
	s := &Server{kernel: k}
	result, err := methods["mission.owner"](s, context.Background(), json.RawMessage(`{"mission":"m_test","engine":"claude","session":"s"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := result.(*kernel.Mission)
	if m.Owner == nil || m.Owner.Engine != "claude" || m.Owner.Session != "s" {
		t.Fatalf("%+v", m)
	}
	items, err := k.SessionItems("claude", "s", 0, 0)
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %v", items, err)
	}
	if _, err = methods["mission.owner"](s, context.Background(), json.RawMessage(`{"mission":"m_test","engine":"other","session":"s"}`), nil); err == nil {
		t.Fatal("invalid owner accepted")
	}
}

func TestMissionListAutoArchivesOverdueClosed(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(filepath.Join(home, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO settings(key,value) VALUES('archive_after_days','1')`); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	closed := time.Now().Add(-47 * time.Hour).UnixMilli()
	mk := func(id string, closedAt any, pkgState string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO missions(id,title,workspace,created_at,closed_at) VALUES(?,?,?,?,?)`, id, "test", home, old, closedAt); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO packages(id,mission_id,key,title,instruction,workspace,state,created_at,updated_at,position) VALUES(?,?,?,?,?,?,?,?,?,0)`, "p_"+id, id, "test", "test", "test", home, pkgState, old, old); err != nil {
			t.Fatal(err)
		}
	}
	mk("m_overdue", closed, kernel.StateAccepted) // closed, idle past the 1d rolling window
	mk("m_running", nil, kernel.StateRunning)     // unclosed and running: never auto-archived
	mk("m_settled", nil, kernel.StateAccepted)    // packages done but parent never closed: not auto-archived

	k := kernel.New(kernel.Options{DB: db, Home: home})
	defer k.Close()
	s := &Server{kernel: k}
	list := func(raw string) []*kernel.Mission {
		t.Helper()
		result, err := methods["mission.list"](s, context.Background(), json.RawMessage(raw), nil)
		if err != nil {
			t.Fatal(err)
		}
		missions, ok := result.([]*kernel.Mission)
		if !ok {
			t.Fatalf("mission.list returned %T", result)
		}
		return missions
	}
	has := func(missions []*kernel.Mission, id string) bool {
		for _, m := range missions {
			if m.ID == id {
				return true
			}
		}
		return false
	}
	// The query sweeps first: the overdue closed mission leaves the
	// active list and appears under archived, the other two stay put.
	if active := list(`{"all":true}`); has(active, "m_overdue") || !has(active, "m_running") || !has(active, "m_settled") {
		t.Fatalf("active list after sweep: %+v", active)
	}
	if archived := list(`{"all":true,"archived":true}`); !has(archived, "m_overdue") || has(archived, "m_running") || has(archived, "m_settled") {
		t.Fatalf("archived list after sweep: %+v", archived)
	}
	for id, wantArchived := range map[string]bool{"m_overdue": true, "m_running": false, "m_settled": false} {
		m, err := k.Mission(id)
		if err != nil {
			t.Fatal(err)
		}
		if (m.ArchivedAt != 0) != wantArchived {
			t.Fatalf("%s archived_at=%d, wantArchived=%v", id, m.ArchivedAt, wantArchived)
		}
	}
}

// A failed pre-list sweep must surface as an error (the GUI poll stores it
// in s.error, shows "没能读取任务" and retries on the next poll; the CLI
// exits with it) instead of silently returning a stale list as success.
func TestMissionListAutoArchiveFailureReturnsError(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(filepath.Join(home, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO settings(key,value) VALUES('archive_after_days','1')`); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	closed := time.Now().Add(-47 * time.Hour).UnixMilli()
	if _, err := db.Exec(`INSERT INTO missions(id,title,workspace,created_at,closed_at) VALUES('m_overdue','test',?,?,?)`, home, old, closed); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO packages(id,mission_id,key,title,instruction,workspace,state,created_at,updated_at,position) VALUES('p_m_overdue','m_overdue','test','test','test',?,?,?,?,0)`, home, kernel.StateAccepted, old, old); err != nil {
		t.Fatal(err)
	}

	k := kernel.New(kernel.Options{DB: db, Home: home})
	defer k.Close()
	s := &Server{kernel: k}

	// Break AutoArchive's first read so the sweep itself fails.
	if _, err := db.Exec(`ALTER TABLE settings RENAME TO settings_hidden`); err != nil {
		t.Fatal(err)
	}
	result, err := methods["mission.list"](s, context.Background(), json.RawMessage(`{"all":true}`), nil)
	if err == nil {
		t.Fatalf("mission.list succeeded despite the failed sweep, result=%v", result)
	}
	if result != nil {
		t.Fatalf("mission.list returned a stale list alongside the sweep error: %T", result)
	}
	if !strings.Contains(err.Error(), "自动归档失败") {
		t.Fatalf("error does not identify the failed sweep: %v", err)
	}

	// Restoring the table and re-calling (the GUI's next poll / retry)
	// succeeds again with the unchanged contract, and the overdue
	// closed mission is swept out of the active list.
	if _, err := db.Exec(`ALTER TABLE settings_hidden RENAME TO settings`); err != nil {
		t.Fatal(err)
	}
	result, err = methods["mission.list"](s, context.Background(), json.RawMessage(`{"all":true}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	missions, ok := result.([]*kernel.Mission)
	if !ok {
		t.Fatalf("mission.list returned %T", result)
	}
	for _, m := range missions {
		if m.ID == "m_overdue" {
			t.Fatalf("overdue closed mission still in active list after successful retry: %+v", missions)
		}
	}
	m, err := k.Mission("m_overdue")
	if err != nil {
		t.Fatal(err)
	}
	if m.ArchivedAt == 0 {
		t.Fatal("overdue closed mission not archived by the successful retry")
	}
}
