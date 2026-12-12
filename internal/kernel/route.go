package kernel

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/MarioJames/weaver/internal/engine"
	"github.com/MarioJames/weaver/internal/quota"
)

// routeWorker is one routing candidate with its live load.
type routeWorker struct {
	ID           string
	Engine       string
	Model        string
	Effort       string
	Intelligence float64
	MaxParallel  int
	Running      int
	Accounts     []*routeAccount
	Stats        *statBuckets
}
type routeAccount struct {
	Account  engine.Account
	Ready    bool
	Reason   string
	Running  int
	Snapshot *quota.Snapshot
}

// routing mutates counters so a batch spreads within one dispatch. credits
// is the smooth weighted round-robin state shared across dispatches through
// the kernel, so the long-run split follows the score ratio even when each
// dispatch arrives with nothing running. probe picks (availability checks
// that launch nothing) read the best score without recording a turn.
type routing struct {
	Now         time.Time
	Workers     []*routeWorker
	Active      int
	Cap         int
	Stats       *statSample
	WorkerStats map[string]*statBuckets
	credits     map[string]float64
	probe       bool
}

func (r *routing) pick(pinWorker, pinEngine string, requirement float64) (*routeWorker, *routeAccount, string) {
	if r.Cap > 0 && r.Active >= r.Cap {
		return nil, nil, fmt.Sprintf("已达到并行上限 %d，等待在跑的包结束", r.Cap)
	}
	type choice struct {
		w       *routeWorker
		account *routeAccount
		stats   PerformanceStats
		score   float64
		quota   float64
	}
	var choices []choice
	now := r.Now
	if now.IsZero() {
		now = time.Now()
	}
	var reasons []string
	// choices are the candidates that could take the package now.
	for _, w := range r.Workers {
		if pinWorker != "" {
			if w.ID != pinWorker {
				continue
			}
		} else {
			// Dialogue seats serve only packages pinned to them.
			if isDebater(w.ID) {
				continue
			}
			if pinEngine != "" && w.Engine != pinEngine {
				continue
			}
			if w.Intelligence == 0 {
				reasons = append(reasons, w.ID+"：未评分")
				continue
			}
			if w.Intelligence < requirement {
				reasons = append(reasons, fmt.Sprintf("%s：能力 %g，低于需求 %g", w.ID, w.Intelligence, requirement))
				continue
			}
		}
		if w.MaxParallel > 0 && w.Running >= w.MaxParallel {
			reasons = append(reasons, fmt.Sprintf("%s 已达到并行上限 %d", w.ID, w.MaxParallel))
			continue
		}
		var account *routeAccount
		var accountQuota float64
		var accountReasons []string
		for _, a := range w.Accounts {
			factor := quota.Factor(a.Snapshot, w.Model, now)
			if factor <= 0 {
				name := a.Account.Label
				if name == "" {
					name = a.Account.ID
				}
				accountReasons = append(accountReasons, quotaExhaustedReason(name, a.Snapshot, w.Model, now))
				continue
			}
			if !a.Ready {
				accountReasons = append(accountReasons, a.Reason)
				continue
			}
			if account == nil || factor > accountQuota || (factor == accountQuota && a.Running < account.Running) {
				account = a
				accountQuota = factor
			}
		}
		if account == nil {
			why := "没有绑定账号"
			if len(accountReasons) > 0 {
				why = strings.Join(accountReasons, "、")
			}
			reasons = append(reasons, w.ID+"："+why)
			continue
		}
		stats := w.Stats.performance(requirement, r.Stats)
		// Effective score at this pick: measured quality (acceptance and
		// quota over median duration) discounted by current load, so a
		// candidate with less running gets a proportional bonus and can
		// overtake a slightly better-scoring busy one; and weighted by
		// rating proximity, 1/(1+rating-requirement), so a candidate rated
		// just above the requirement outscores an equally measured one
		// rated far above it.
		proximity := 1.0
		if pinWorker == "" {
			proximity = 1 / (1 + math.Max(0, w.Intelligence-requirement))
		}
		score := proximity * stats.FirstAcceptanceRate * accountQuota / (math.Max(stats.MedianSeconds, 0.001) * float64(w.Running+1))
		choices = append(choices, choice{w, account, stats, score, accountQuota})
	}
	// One weighted score decides among everyone who qualifies — rating is
	// only the admission bar. Picks take smooth weighted round-robin turns
	// on the effective score: every qualifying candidate banks its score,
	// the richest credit wins and pays back the round's total. The credits
	// persist across dispatches, so sequential packages still split in
	// proportion to the measured scores when nothing is running (the
	// load discount is equal then), while concurrent packages also favour
	// whoever currently has less running.
	var best choice
	if pinWorker != "" || r.probe {
		for _, c := range choices {
			if best.w == nil || c.score > best.score {
				best = c
			}
		}
	} else {
		if r.credits == nil {
			r.credits = map[string]float64{}
		}
		var total float64
		for _, c := range choices {
			total += c.score
			r.credits[c.w.ID] += c.score
			if best.w == nil || r.credits[c.w.ID] > r.credits[best.w.ID] {
				best = c
			}
		}
		if best.w != nil {
			r.credits[best.w.ID] -= total
		}
	}
	if best.w == nil {
		if pinWorker != "" {
			return nil, nil, fmt.Sprintf("候选 %s 不存在、已停用或不可用（%s）", pinWorker, strings.Join(reasons, "；"))
		}
		return nil, nil, fmt.Sprintf("没有 intelligence ≥ %g 的可用候选（%s）", requirement, strings.Join(reasons, "；"))
	}
	note := fmt.Sprintf("包指定了候选 %s", best.w.ID)
	if pinWorker == "" {
		note = fmt.Sprintf("需求 %g → %s（能力 %g，加权轮询）：首次采纳 %.0f%%（%d 次）、中位耗时 %.0f 分、额度系数 %.2f", requirement, best.w.ID, best.w.Intelligence, best.stats.FirstAcceptanceRate*100, best.stats.Samples, best.stats.MedianSeconds/60, best.quota)
		if others := len(choices) - 1; others > 0 {
			note += fmt.Sprintf("；另有 %d 个候选参与轮询", others)
		}
	}
	if runes := []rune(note); len(runes) > 200 {
		note = string(runes[:199]) + "…"
	}
	best.w.Running++
	best.account.Running++
	r.Active++
	return best.w, best.account, note
}

// rated reports whether an enabled candidate is rated for a level, whatever its load.
func (r *routing) rated(pinEngine string, level float64) bool {
	for _, w := range r.Workers {
		if isDebater(w.ID) || (pinEngine != "" && w.Engine != pinEngine) {
			continue
		}
		if w.Intelligence > 0 && w.Intelligence >= level {
			return true
		}
	}
	return false
}
