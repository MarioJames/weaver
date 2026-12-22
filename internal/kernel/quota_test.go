package kernel

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarioJames/weaver/internal/engine"
	"github.com/MarioJames/weaver/internal/quota"
)

const quotaTestToken = "quota-private-test-token"

var quotaTestNow = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

func quotaCredential(t *testing.T, dir string, expires time.Time) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": quotaTestToken, "refreshToken": "quota-private-refresh-token", "expiresAt": expires.UnixMilli(),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
func quotaFixture(t *testing.T, handler http.HandlerFunc) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	f.k.now = func() time.Time { return quotaTestNow }
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	f.k.quotaClient = &quota.Client{HTTP: server.Client(), ClaudeURL: server.URL, ClaudeTokenURL: server.URL}
	dir := t.TempDir()
	quotaCredential(t, dir, quotaTestNow.Add(time.Hour))
	_, err := f.k.AddAccount(AccountInput{ID: "subscription", Label: "订阅", Engine: "claude", Kind: "subscription", AuthDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	score := 5.0
	_, err = f.k.SetWorker(WorkerInput{ID: "sub-worker", Engine: "claude", Model: "sonnet", Intelligence: &score, Accounts: []string{"subscription"}})
	if err != nil {
		t.Fatal(err)
	}
	return f, dir
}
func quotaResponse(w http.ResponseWriter, used float64) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"five_hour":{"utilization":%g,"resets_at":%q},"seven_day":{"utilization":0,"resets_at":%q},"ignored":%q}`,
		used, quotaTestNow.Add(5*time.Hour).Format(time.RFC3339), quotaTestNow.Add(7*24*time.Hour).Format(time.RFC3339), quotaTestToken)
}
func assertQuotaPrivate(t *testing.T, f *fixture) {
	t.Helper()
	rows, err := f.k.db.Query("SELECT quota || quota_error FROM accounts UNION ALL SELECT message FROM events")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, quotaTestToken) || strings.Contains(text, "quota-private-refresh-token") {
			t.Fatal("credential leaked into persisted quota or events")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	accounts, err := f.k.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(accounts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), quotaTestToken) {
		t.Fatal("credential leaked into account output")
	}
}
func TestRefreshQuotaSuccessUnsupportedAndPrivacy(t *testing.T) {
	f, _ := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+quotaTestToken {
			t.Error("missing bearer")
		}
		quotaResponse(w, 70)
	})
	a, err := f.k.RefreshQuota("subscription")
	if err != nil {
		t.Fatal(err)
	}
	if a.Quota == nil || len(a.Quota.Windows) != 2 || a.Quota.CheckedAt != quotaTestNow.UnixMilli() ||
		math.Abs(a.Quota.Factor-0.3) > 1e-9 || a.Quota.Error != "" {
		t.Fatalf("unexpected view: %+v", a.Quota)
	}
	for _, id := range []string{"acct-alpha", "dsh-sub"} {
		if id == "dsh-sub" {
			if _, err := f.k.AddAccount(AccountInput{ID: id, Engine: "dsh", Kind: "subscription"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.k.RefreshQuota(id); err == nil || AsError(err).Code != "UNSUPPORTED" ||
			AsError(err).Message != "只有 Codex、Claude、OpenCode、Antigravity 的订阅账号有额度窗口" {
			t.Fatalf("unsupported %s: %v", id, err)
		}
	}
	if _, err := f.k.RefreshQuota("missing"); err == nil || AsError(err).Code != "NOT_FOUND" {
		t.Fatal(err)
	}
	assertQuotaPrivate(t, f)
}

func TestImportedClaudeQuotaReadsWithoutOwningNativeLogin(t *testing.T) {
	f := newFixture(t)
	f.k.now = func() time.Time { return quotaTestNow }
	f.k.check = func(a engine.Account) (bool, string) { return a.UsesLocalLogin(), "" }
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	quotaCredential(t, dir, quotaTestNow.Add(time.Hour))
	var renewals atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			renewals.Add(1)
			t.Error("额度读取不应替本地工具续期")
			http.Error(w, "unexpected renewal", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+quotaTestToken {
			t.Error("额度查询未使用所导入的账号")
		}
		quotaResponse(w, 42)
	}))
	t.Cleanup(server.Close)
	f.k.quotaClient = &quota.Client{HTTP: server.Client(), ClaudeURL: server.URL, ClaudeTokenURL: server.URL}
	imported, err := f.k.ImportLocalAccount("claude", "本机订阅", "")
	if err != nil {
		t.Fatal(err)
	}
	refreshed, err := f.k.refreshQuotas(t.Context(), "", true)
	if err != nil || len(refreshed) != 1 || refreshed[0].ID != imported.ID {
		t.Fatalf("自动刷新应包含尚未绑定候选的本地订阅：%+v / %v", refreshed, err)
	}
	got, err := f.k.Account(imported.ID)
	if err != nil || got.Quota == nil || len(got.Quota.Windows) != 2 ||
		got.Quota.Windows[0].UsedPercent != 42 || got.Quota.Factor != 1 {
		t.Fatalf("本地账号应显示读到的额度：%+v / %v", got, err)
	}
	quotaCredential(t, dir, quotaTestNow.Add(-time.Hour))
	got, err = f.k.RefreshQuota(imported.ID)
	if err != nil || got.Quota.Error == "" || got.Quota.Windows[0].UsedPercent != 42 || !got.Ready || renewals.Load() != 0 {
		t.Fatalf("到期后应保留历史额度和登录状态，等待原工具续期：%+v / %v", got, err)
	}
	assertQuotaPrivate(t, f)
}
func TestRefreshQuotaAutoRenewsWhenIdleAndSkipsWhenActive(t *testing.T) {
	var refreshed int
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshed++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"quota-renewed-token","refresh_token":"quota-renewed-refresh","expires_in":28800}`)
	}))
	defer tokenServer.Close()

	var lastAuth string
	f, dir := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		quotaResponse(w, 70)
	})
	f.k.quotaClient.ClaudeTokenURL = tokenServer.URL

	before, err := f.k.RefreshQuota("subscription")
	if err != nil {
		t.Fatal(err)
	}

	// Expire the token while the account is idle: RefreshQuota automatically renews it.
	quotaCredential(t, dir, quotaTestNow.Add(-time.Minute))
	f.k.now = func() time.Time { return quotaTestNow.Add(time.Minute) }
	after, err := f.k.RefreshQuota("subscription")
	if err != nil {
		t.Fatal(err)
	}
	if refreshed != 1 || lastAuth != "Bearer quota-renewed-token" || after.Quota.Error != "" || len(after.Quota.Windows) != 2 || after.Quota.CheckedAt <= before.Quota.CheckedAt {
		t.Fatalf("refreshed=%d auth=%q quota=%+v", refreshed, lastAuth, after.Quota)
	}

	// Now launch an attempt so the account has active > 0, then expire the token again:
	// RefreshQuota must skip refresh to avoid racing with the running engine.
	m := f.mission()
	p := pkg("renewal")
	p.Worker = "sub-worker"
	id := f.submit(m, p)["renewal"]
	if got := f.state(id); got != StateLaunch {
		t.Fatal(got)
	}
	quotaCredential(t, dir, quotaTestNow.Add(-time.Minute))
	f.k.now = func() time.Time { return quotaTestNow.Add(2 * time.Minute) }
	whileActive, err := f.k.RefreshQuota("subscription")
	if err != nil {
		t.Fatal(err)
	}
	if refreshed != 1 || whileActive.Quota.CheckedAt != after.Quota.CheckedAt ||
		whileActive.Quota.Error != "访问令牌已到期，等待运行中的引擎续期" {
		t.Fatalf("refreshed=%d quota=%+v", refreshed, whileActive.Quota)
	}
	assertQuotaPrivate(t, f)
}

func TestRefreshQuotaInvalidGrantReportsReLogin(t *testing.T) {
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"error":"invalid_grant","detail":%q}`, quotaTestToken)
	}))
	defer tokenServer.Close()

	f, dir := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) { quotaResponse(w, 40) })
	f.k.quotaClient.ClaudeTokenURL = tokenServer.URL
	before, err := f.k.RefreshQuota("subscription")
	if err != nil {
		t.Fatal(err)
	}
	quotaCredential(t, dir, quotaTestNow.Add(-time.Minute))
	f.k.now = func() time.Time { return quotaTestNow.Add(time.Minute) }
	after, err := f.k.RefreshQuota("subscription")
	if err != nil {
		t.Fatal(err)
	}
	if after.Quota.CheckedAt != before.Quota.CheckedAt || len(after.Quota.Windows) != 2 ||
		after.Quota.Error != "登录已失效，自动续期失败，请重新登录" {
		t.Fatalf("quota=%+v", after.Quota)
	}
	assertQuotaPrivate(t, f)
}
func TestQuotaProbeFailuresDoNotBlockDispatch(t *testing.T) {
	for _, kind := range []string{"401", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			release := make(chan struct{})
			f, _ := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if kind == "timeout" {
					<-release
				}
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, quotaTestToken)
			})
			if kind == "timeout" {
				f.k.quotaClient.HTTP.Timeout = 10 * time.Millisecond
			}
			a, err := f.k.RefreshQuota("subscription")
			close(release)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "timeout" && !strings.Contains(a.Quota.Error, "超时") {
				t.Fatal(a.Quota.Error)
			}
			if a.Quota.Error == "" || a.Quota.Factor != 1 || a.Quota.CheckedAt != 0 {
				t.Fatalf("%+v", a.Quota)
			}
			m := f.mission()
			p := pkg("failure")
			p.Worker = "sub-worker"
			id := f.submit(m, p)["failure"]
			if got := f.state(id); got != StateLaunch {
				t.Fatal(got)
			}
			assertQuotaPrivate(t, f)
		})
	}
}
func TestQuotaExhaustionPendingFallbackAndReset(t *testing.T) {
	f, _ := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) { quotaResponse(w, 100) })
	if _, err := f.k.RefreshQuota("subscription"); err != nil {
		t.Fatal(err)
	}
	m := f.mission()
	p := pkg("blocked")
	p.Worker = "sub-worker"
	id := f.submit(m, p)["blocked"]
	blocked, err := f.k.Package(id)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.State != StatePending || !strings.Contains(blocked.Waiting, "额度已用完") || !strings.Contains(blocked.Waiting, "重置") {
		t.Fatalf("%+v", blocked)
	}
	// A refresh failure after the known reset still permits dispatch using the old snapshot.
	f.k.now = func() time.Time { return quotaTestNow.Add(6 * time.Hour) }
	if _, err := f.k.RefreshQuotas("subscription"); err != nil {
		t.Fatal(err)
	}
	if got := f.state(id); got != StateLaunch {
		t.Fatal(got)
	}

	f2, _ := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) { quotaResponse(w, 100) })
	if _, err := f2.k.RefreshQuota("subscription"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	quotaCredential(t, dir, quotaTestNow.Add(time.Hour))
	if _, err := f2.k.AddAccount(AccountInput{ID: "second", Engine: "claude", Kind: "subscription", AuthDir: dir}); err != nil {
		t.Fatal(err)
	}
	accounts := []string{"subscription", "second"}
	if _, err := f2.k.SetWorker(WorkerInput{ID: "sub-worker", Accounts: accounts}); err != nil {
		t.Fatal(err)
	}
	m2 := f2.mission()
	p2 := pkg("fallback")
	p2.Worker = "sub-worker"
	f2.submit(m2, p2)
	runs := f2.eng.runs()
	if len(runs) != 1 || runs[0].Account.ID != "second" {
		t.Fatalf("%+v", runs)
	}
	assertQuotaPrivate(t, f2)
}
func TestQuotaModelIsolationAndScoring(t *testing.T) {
	now := quotaTestNow
	snap := &quota.Snapshot{Status: "available", Windows: []quota.Window{{Scope: "model", Model: "sonnet", UsedPercent: 100, ResetsAt: now.Add(time.Hour).UnixMilli(), DurationMinutes: 60}}}
	a := candidate("sonnet", 8, 8, 600, 1)
	b := candidate("opus", 8, 8, 600, 1)
	a.Model, b.Model = "claude-sonnet-4", "claude-opus-4"
	shared := a.Accounts[0]
	shared.Snapshot = snap
	a.Accounts, b.Accounts = []*routeAccount{shared}, []*routeAccount{shared}
	r := &routing{Workers: []*routeWorker{a, b}, Now: now}
	chosen, _, _ := r.pick("", "", 7)
	if chosen != b {
		t.Fatal("model window affected other candidate")
	}
	if w, _, why := r.pick("sonnet", "", 7); w != nil || !strings.Contains(why, "额度已用完") {
		t.Fatal(why)
	}
	snap.Windows[0].UsedPercent = 70
	// A shared account's model-specific factor must not overwrite the other route.
	r = &routing{Workers: []*routeWorker{a, b}, Now: now}
	a.Running, b.Running = 0, 0
	chosen, _, note := r.pick("", "", 7)
	if chosen != b || !strings.Contains(note, "额度系数 1.00") {
		t.Fatal(note)
	}
	if quotaView("{broken", 0, "", now).Factor != 1 {
		t.Fatal("malformed cache blocked routing")
	}
}
func TestQuotaRefreshBatchContinuesAndFilters(t *testing.T) {
	f, _ := quotaFixture(t, func(w http.ResponseWriter, r *http.Request) { quotaResponse(w, 25) })
	dir := t.TempDir()
	if _, err := f.k.AddAccount(AccountInput{ID: "bad", Engine: "claude", Kind: "subscription", AuthDir: dir}); err != nil {
		t.Fatal(err)
	}
	accounts, err := f.k.RefreshQuotas("")
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("got %d accounts", len(accounts))
	}
	for _, a := range accounts {
		if a.ID == "subscription" && a.Quota.CheckedAt == 0 {
			t.Fatal("good account skipped")
		}
		if a.ID == "bad" && a.Quota.Error == "" {
			t.Fatal("bad account did not record error")
		}
	}
	assertQuotaPrivate(t, f)
}

func TestRefreshQuotaCodexCreditsAndResetCards(t *testing.T) {
	f := newFixture(t)
	f.k.now = func() time.Time { return quotaTestNow }
	usageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"rate_limit":{"allowed":true,"primary_window":{"used_percent":40,"reset_at":%d,"limit_window_seconds":604800}},"credits":{"has_credits":true,"balance":"1234.50"},"rate_limit_reset_credits":{"available_count":1}}`, quotaTestNow.Add(48*time.Hour).Unix())
	}))
	defer usageServer.Close()
	resetExpiry := quotaTestNow.Add(20 * 24 * time.Hour)
	resetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"available_count":1,"credits":[{"status":"available","expires_at":%q}]}`, resetExpiry.Format(time.RFC3339))
	}))
	defer resetServer.Close()
	f.k.quotaClient = &quota.Client{HTTP: usageServer.Client(), CodexURL: usageServer.URL, CodexResetCreditsURL: resetServer.URL}

	dir := t.TempDir()
	// Minimal JWT whose exp is in the future.
	header := "eyJhbGciOiJub25lIn0"
	claims := "eyJleHAiOjE5OTk5OTk5OTl9"
	tok := header + "." + claims + ".sig"
	data, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": tok, "account_id": "codex-acct-secret"}})
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.k.AddAccount(AccountInput{ID: "codex-sub", Label: "ChatGPT Pro", Engine: "codex", Kind: "subscription", AuthDir: dir}); err != nil {
		t.Fatal(err)
	}
	a, err := f.k.RefreshQuota("codex-sub")
	if err != nil {
		t.Fatal(err)
	}
	if a.Quota == nil || a.Quota.Credits == nil || !a.Quota.Credits.HasCredits || a.Quota.Credits.Balance != 1234.5 {
		t.Fatalf("credits = %+v", a.Quota)
	}
	if a.Quota.ResetCredits == nil || a.Quota.ResetCredits.AvailableCount != 1 || a.Quota.ResetCredits.NextExpiresAt != resetExpiry.UnixMilli() {
		t.Fatalf("resetCredits = %+v", a.Quota)
	}
	assertQuotaPrivate(t, f)
}

func TestQuotaUsableCreditsAllowDispatchWhenWindowExhausted(t *testing.T) {
	f := newFixture(t)
	f.k.now = func() time.Time { return quotaTestNow }
	usageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"rate_limit":{"allowed":false,"limit_reached":true,"primary_window":{"used_percent":100,"reset_at":%d,"limit_window_seconds":604800}},"credits":{"has_credits":true,"overage_limit_reached":false,"balance":"57500.5"},"spend_control":{"reached":false}}`, quotaTestNow.Add(48*time.Hour).Unix())
	}))
	defer usageServer.Close()
	f.k.quotaClient = &quota.Client{HTTP: usageServer.Client(), CodexURL: usageServer.URL}

	dir := t.TempDir()
	tok := "eyJhbGciOiJub25lIn0.eyJleHAiOjE5OTk5OTk5OTl9.sig"
	data, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": tok, "account_id": "codex-acct-secret"}})
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.k.AddAccount(AccountInput{ID: "codex-credits", Label: "ChatGPT Pro 5x", Engine: "codex", Kind: "subscription", AuthDir: dir}); err != nil {
		t.Fatal(err)
	}
	score := 8.0
	if _, err := f.k.SetWorker(WorkerInput{ID: "codex-w", Engine: "codex", Model: "gpt-6.2-astra", Intelligence: &score, Accounts: []string{"codex-credits"}}); err != nil {
		t.Fatal(err)
	}
	a, err := f.k.RefreshQuota("codex-credits")
	if err != nil {
		t.Fatal(err)
	}
	if a.Quota.Status != "available" || a.Quota.Factor <= 0 {
		t.Fatalf("expected available with positive factor, got %+v", a.Quota)
	}
	m := f.mission()
	p := pkg("credit-run")
	p.Worker = "codex-w"
	id := f.submit(m, p)["credit-run"]
	if got := f.state(id); got != StateLaunch {
		t.Fatalf("state = %s, want launching", got)
	}
	assertQuotaPrivate(t, f)
}

func TestQuotaRefreshIntervalIsConfigurable(t *testing.T) {
	f := newFixture(t)
	if got := f.k.quotaInterval(); got != 5*time.Minute {
		t.Fatalf("default interval = %s, want 5m", got)
	}
	for _, bad := range []string{"0", "-1", "abc", "1.5", "1441"} {
		if err := f.k.SetSetting("quota_refresh_minutes", bad); err == nil {
			t.Fatalf("quota_refresh_minutes=%q accepted", bad)
		}
	}
	if err := f.k.SetSetting("quota_refresh_minutes", "30"); err != nil {
		t.Fatal(err)
	}
	if got := f.k.quotaInterval(); got != 30*time.Minute {
		t.Fatalf("interval = %s, want 30m", got)
	}
}

// A setting the kernel no longer has, such as the retired claude standby,
// stays in old databases but is not listed.
func TestRetiredSettingIsNotListed(t *testing.T) {
	f := newFixture(t)
	if err := f.k.write(func(t *tx) error {
		_, err := t.Exec(`INSERT INTO settings(key, value) VALUES('standby','off')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	all, err := f.k.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := all["standby"]; ok {
		t.Fatalf("settings = %v", all)
	}
	if err := f.k.SetSetting("standby", "on"); err == nil {
		t.Fatal("the retired standby setting was accepted")
	}
}

func TestAgyLocalQuotaStopsOnlyMatchingRoutesUntilLastReset(t *testing.T) {
	f := newFixture(t)
	now := quotaTestNow
	f.k.now = func() time.Time { return now }
	a, err := f.k.ImportLocalAccount("agy", "本地", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	end := now.Add(26 * time.Hour)
	raw := fmt.Sprintf(`{"status":"available","windows":[
		{"scope":"model","model":"gemini","label":"5 小时额度","usedPercent":100,"resetsAt":%d},
		{"scope":"model","model":"gemini","label":"7 天额度","usedPercent":100,"resetsAt":%d},
		{"scope":"model","model":"claude/gpt","usedPercent":1}]}`, now.Add(time.Hour).UnixMilli(), end.UnixMilli())
	if _, err := f.k.db.Exec("UPDATE accounts SET quota=?, quota_checked_at=? WHERE id=?", raw, now.UnixMilli(), a.ID); err != nil {
		t.Fatal(err)
	}
	score := 5.0
	for _, model := range []string{"gemini-helium-xhigh", "claude-opus"} {
		if _, err := f.k.SetWorker(WorkerInput{ID: model, Engine: "agy", Model: model, Intelligence: &score, Accounts: []string{a.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	p, q := pkg("g"), pkg("c")
	p.Worker, q.Worker = "gemini-helium-xhigh", "claude-opus"
	ids := f.submit(f.mission(), p, q)
	if f.state(ids["g"]) != StatePending || f.state(ids["c"]) != StateLaunch {
		t.Fatal("only Gemini should be blocked")
	}
	now = end.Add(-time.Minute)
	if err := f.k.Dispatch(); err != nil || f.state(ids["g"]) != StatePending {
		t.Fatalf("weekly limit lost: %v", err)
	}
	now = end
	if err := f.k.Dispatch(); err != nil || f.state(ids["g"]) != StateLaunch {
		t.Fatalf("did not recover: %v", err)
	}
}
