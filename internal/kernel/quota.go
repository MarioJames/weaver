package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/MarioJames/weaver/internal/engine"
	"github.com/MarioJames/weaver/internal/quota"
)

// AccountQuota is the public, credential-free quota view.
type AccountQuota struct {
	Status       string              `json:"status"`
	Windows      []quota.Window      `json:"windows"`
	Credits      *quota.Credits      `json:"credits,omitempty"`
	ResetCredits *quota.ResetCredits `json:"resetCredits,omitempty"`
	Detail       string              `json:"detail,omitempty"`
	CheckedAt    int64               `json:"checkedAt,omitempty"`
	Error        string              `json:"error,omitempty"`
	Factor       float64             `json:"factor"`
}

func supportsQuota(engine, kind, provider, baseURL string) bool {
	if quota.IsOpenCodeGoAPI(engine, kind, provider, baseURL) {
		return true
	}
	return kind == "subscription" && (engine == "codex" || engine == "claude" || engine == "opencode" || engine == "agy")
}
func parseQuota(raw string) *quota.Snapshot {
	var s quota.Snapshot
	if raw == "" || json.Unmarshal([]byte(raw), &s) != nil {
		return nil
	}
	return &s
}
func quotaView(raw string, checked int64, message string, now time.Time) *AccountQuota {
	s := parseQuota(raw)
	v := &AccountQuota{Status: "unknown", Windows: []quota.Window{}, CheckedAt: checked, Error: message, Factor: quota.Factor(s, "", now)}
	if s != nil {
		v.Status, v.Windows, v.Credits, v.ResetCredits, v.Detail = s.Status, s.Windows, s.Credits, s.ResetCredits, s.Detail
	}
	return v
}

// RefreshQuota performs network I/O outside the kernel transaction. Probe errors
// are stored in the view; they never change credential readiness.
func (k *Kernel) RefreshQuota(id string) (*Account, error) {
	return k.refreshQuota(context.Background(), id)
}
func (k *Kernel) refreshQuota(ctx context.Context, id string) (*Account, error) {
	a, err := k.EngineAccount(id)
	if err != nil {
		return nil, err
	}
	if !supportsQuota(a.Engine, a.Kind, a.Provider, a.BaseURL) {
		return nil, errf("UNSUPPORTED", "只有支持的订阅账号或明确配置的 OpenCode Go 官方 API 账号有额度窗口")
	}
	var active int
	_ = k.read(func() error {
		return k.db.QueryRow(`SELECT COUNT(*) FROM attempts WHERE account_id=? AND state IN (?,?)`, id, StateLaunch, StateRunning).Scan(&active)
	})
	s, fetchErr := k.fetchAccountQuota(ctx, a, active > 0)
	message := ""
	if fetchErr != nil {
		message = "额度读取失败"
		var qe *quota.Error
		if errors.As(fetchErr, &qe) {
			message = qe.Message
			if qe.Kind == "renewal_pending" {
				switch {
				case a.UsesLocalLogin():
					message = "本地登录已到期，请在原工具中打开账号完成续期后刷新"
				case active > 0:
					message = "访问令牌已到期，等待运行中的引擎续期"
				default:
					message = "访问令牌已到期，等待引擎下次运行续期"
				}
			}
		}
	}
	var raw []byte
	if fetchErr == nil {
		raw, err = json.Marshal(s)
		if err != nil {
			return nil, err
		}
	}
	err = k.write(func(t *tx) error {
		// Network I/O preceded this transaction. Do not attach a stale probe
		// to a replaced API credential or a newly selected route.
		if a.Kind == "api" {
			latest, err := accountSecrets(t, id)
			if err != nil {
				return err
			}
			if latest != a {
				return errf("CONFLICT", "账号配置已变化，请重新读取额度")
			}
			if fetchErr != nil {
				_, err := t.Exec("UPDATE accounts SET quota='',quota_checked_at=0,quota_error=? WHERE id=?", message, id)
				return err
			}
		}
		if fetchErr != nil {
			_, err := t.Exec("UPDATE accounts SET quota_error=? WHERE id=?", message, id)
			return err
		}
		_, err := t.Exec("UPDATE accounts SET quota=?, quota_checked_at=?, quota_error='' WHERE id=?", string(raw), t.now, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return k.Account(id)
}

func (k *Kernel) fetchAccountQuota(ctx context.Context, a engine.Account, active bool) (*quota.Snapshot, error) {
	source := quota.Source{Engine: a.Engine, AuthDir: a.AuthDir, SkipRefresh: active, Kind: a.Kind, Provider: a.Provider, BaseURL: a.BaseURL, APIKey: a.APIKey}
	if a.UsesLocalLogin() {
		if a.Engine == "agy" && a.LocalLoginDir() == "" {
			output, err := a.ReadLocalAgyUsage(ctx)
			if err != nil {
				return nil, &quota.Error{Message: err.Error()}
			}
			return quota.ParseAgyUsage(output, k.now())
		}
		dir, err := a.LocalLoginQuotaDir()
		if err != nil {
			return nil, &quota.Error{Message: err.Error()}
		}
		source.AuthDir, source.SkipRefresh = dir, true
	}
	return k.quotaClient.Fetch(ctx, source, k.now())
}

// RefreshQuotas refreshes one account or all supported accounts, including
// disabled ones for an explicit request. One probe failure does not stop a batch.
func (k *Kernel) RefreshQuotas(id string) ([]*Account, error) {
	accounts, err := k.refreshQuotas(context.Background(), id, false)
	if err != nil {
		return nil, err
	}
	if err := k.Dispatch(); err != nil {
		return nil, err
	}
	return accounts, nil
}
func (k *Kernel) refreshQuotas(ctx context.Context, id string, enabledOnly bool) ([]*Account, error) {
	if id != "" {
		a, err := k.refreshQuota(ctx, id)
		if err != nil {
			return nil, err
		}
		return []*Account{a}, nil
	}
	accounts, err := k.Accounts()
	if err != nil {
		return nil, err
	}
	out := []*Account{}
	for _, a := range accounts {
		if !supportsQuota(a.Engine, a.Kind, a.Provider, a.BaseURL) || (enabledOnly && !a.Enabled) {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		refreshed, err := k.refreshQuota(ctx, a.ID)
		if err != nil {
			continue
		}
		out = append(out, refreshed)
	}
	return out, nil
}
func (k *Kernel) quotaLoop() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-k.stop:
			cancel()
		case <-done:
		}
	}()
	// The first read comes shortly after start. Later reads follow the
	// configured interval, re-read on every check so a change applies without
	// a restart and without waiting out the old interval.
	due := time.Now().Add(10 * time.Second)
	var last time.Time
	for {
		if !last.IsZero() {
			due = last.Add(k.quotaInterval())
		}
		if wait := time.Until(due); wait > 0 {
			timer := time.NewTimer(min(wait, quotaCheckEvery))
			select {
			case <-k.stop:
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		_, _ = k.refreshQuotas(ctx, "", true)
		if ctx.Err() != nil {
			return
		}
		if err := k.Dispatch(); err != nil {
			k.log.Error("quota dispatch failed", "err", err)
		}
		last = time.Now()
	}
}

const (
	defaultQuotaInterval = 5 * time.Minute
	quotaCheckEvery      = 15 * time.Second
)

// quotaInterval is how often enabled subscription accounts are read.
func (k *Kernel) quotaInterval() time.Duration {
	if n, err := strconv.Atoi(k.Setting("quota_refresh_minutes")); err == nil && n > 0 {
		return time.Duration(n) * time.Minute
	}
	return defaultQuotaInterval
}

func quotaExhaustedReason(name string, s *quota.Snapshot, model string, now time.Time) string {
	reason := fmt.Sprintf("账号「%s」额度已用完", name)
	var reset int64
	if s != nil {
		for _, w := range s.Windows {
			if w.UsedPercent < 100 || !w.AppliesTo(model, now) {
				continue
			}
			if w.ResetsAt == 0 {
				return reason
			}
			// All blocking windows must reset before this route can run.
			if w.ResetsAt > reset {
				reset = w.ResetsAt
			}
		}
	}
	if reset != 0 {
		reason += "，" + time.UnixMilli(reset).Local().Format("15:04") + " 重置"
	}
	return reason
}
