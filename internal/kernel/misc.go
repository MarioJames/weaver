package kernel

import (
	"sort"
	"strings"

	"github.com/MarioJames/weaver/internal/engine"
)

// SaveResident implements engine.ResidentStore.
func (k *Kernel) SaveResident(r engine.ResidentRecord) error {
	return k.write(func(t *tx) error {
		_, err := t.Exec(`INSERT INTO residents(account_id, unit, port, secret, dir, started_at) VALUES(?,?,?,?,?,?)
			ON CONFLICT(account_id) DO UPDATE SET unit=excluded.unit, port=excluded.port, secret=excluded.secret, dir=excluded.dir, started_at=excluded.started_at`,
			r.AccountID, r.Unit, r.Port, r.Secret, r.Dir, r.StartedAt)
		return err
	})
}

// DeleteResident implements engine.ResidentStore.
func (k *Kernel) DeleteResident(accountID string) error {
	return k.write(func(t *tx) error {
		_, err := t.Exec(`DELETE FROM residents WHERE account_id=?`, accountID)
		return err
	})
}

// Residents implements engine.ResidentStore.
func (k *Kernel) Residents() ([]engine.ResidentRecord, error) {
	var out []engine.ResidentRecord
	err := k.read(func() error {
		rows, err := k.db.Query(`SELECT account_id, unit, port, secret, dir, started_at FROM residents`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r engine.ResidentRecord
			if err := rows.Scan(&r.AccountID, &r.Unit, &r.Port, &r.Secret, &r.Dir, &r.StartedAt); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// ResidentAccounts lists the accounts that should have a resident server:
// enabled, ready opencode subscriptions bound to an enabled candidate.
func (k *Kernel) ResidentAccounts() ([]engine.Account, error) {
	var out []engine.Account
	err := k.read(func() error {
		ids, err := queryStrings(k.db, `SELECT DISTINCT a.id FROM accounts a JOIN worker_accounts wa ON wa.account_id=a.id JOIN workers w ON w.id=wa.worker_id
			WHERE a.engine='opencode' AND a.kind='subscription' AND a.enabled=1 AND a.ready=1 AND w.enabled=1`)
		if err != nil {
			return err
		}
		for _, id := range ids {
			a, err := accountSecrets(k.db, id)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return nil
	})
	return out, err
}

// ResolvePackage turns a package reference into its ID. A reference is either
// an ID or "<mission>/<key>".
func (k *Kernel) ResolvePackage(ref string) (string, error) {
	mission, key, ok := strings.Cut(ref, "/")
	if !ok {
		return ref, nil
	}
	var id string
	err := k.read(func() error {
		return k.db.QueryRow(`SELECT id FROM packages WHERE mission_id=? AND key=?`, mission, key).Scan(&id)
	})
	if err != nil {
		return "", errf("NOT_FOUND", "主任务 %s 里没有 key 为 %s 的包", mission, key)
	}
	return id, nil
}

// OverviewWorkerCount is one worker's active or total attempt count within a mission.
type OverviewWorkerCount struct {
	Worker string `json:"worker"`
	Count  int    `json:"count"`
}

// OverviewMission summarizes one mission's live worker usage and acceptance rate
// for the Overview board.
type OverviewMission struct {
	ID             string                `json:"id"`
	Title          string                `json:"title"`
	State          string                `json:"state"`
	Activity       string                `json:"activity,omitempty"`
	LastActivityAt int64                 `json:"lastActivityAt,omitempty"`
	ClosedAt       int64                 `json:"closedAt,omitempty"`
	TotalPackages  int                   `json:"totalPackages"`
	AcceptedCount  int                   `json:"acceptedCount"`
	RunningCount   int                   `json:"runningCount"`
	RunningWorkers []OverviewWorkerCount `json:"runningWorkers,omitempty"`
	TotalAttempts  int                   `json:"totalAttempts"`
	UsedWorkers    []OverviewWorkerCount `json:"usedWorkers,omitempty"`
	DecidedCount   int                   `json:"decidedCount"`
	AcceptedTrials int                   `json:"acceptedTrials"`
}

// Overview is the service-wide summary shown by `weaver status`.
type Overview struct {
	Missions     int               `json:"openMissions"`
	Packages     map[string]int    `json:"packages"`
	Active       int               `json:"active"`
	Capacity     int               `json:"capacity"`
	Timers       int               `json:"timers"`
	MissionBoard []OverviewMission `json:"missionBoard,omitempty"`
}

func (k *Kernel) Overview() (*Overview, error) {
	out := &Overview{Packages: map[string]int{}}
	err := k.write(func(t *tx) error {
		if err := t.QueryRow(`SELECT COUNT(*) FROM missions WHERE closed_at IS NULL`).Scan(&out.Missions); err != nil {
			return err
		}
		rows, err := t.Query(`SELECT p.state, COUNT(*) FROM packages p JOIN missions m ON m.id=p.mission_id WHERE m.closed_at IS NULL GROUP BY p.state`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var state string
			var n int
			if err := rows.Scan(&state, &n); err != nil {
				rows.Close()
				return err
			}
			out.Packages[state] = n
		}
		rows.Close()
		rt, err := t.loadRouting()
		if err != nil {
			return err
		}
		out.Active, out.Capacity = rt.Active, rt.Cap
		if err := t.QueryRow(`SELECT COUNT(*) FROM timers WHERE fired_at IS NULL AND cancelled_at IS NULL`).Scan(&out.Timers); err != nil {
			return err
		}
		out.MissionBoard, err = loadOverviewMissionBoard(t)
		return err
	})
	return out, err
}

func loadOverviewMissionBoard(t *tx) ([]OverviewMission, error) {
	const recentClosedCap = 8
	rows, err := t.Query(`SELECT id, closed_at IS NULL AS is_open
		FROM missions
		WHERE archived_at IS NULL
		ORDER BY is_open DESC,
			COALESCE((SELECT MAX(at) FROM events WHERE mission_id=missions.id), created_at) DESC,
			created_at DESC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		var isOpen bool
		if err := rows.Scan(&id, &isOpen); err != nil {
			rows.Close()
			return nil, err
		}
		if isOpen || len(ids) < recentClosedCap {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}

	board := make([]OverviewMission, 0, len(ids))
	for _, id := range ids {
		m, err := getMission(t, id)
		if err != nil {
			return nil, err
		}
		item := OverviewMission{
			ID:             m.ID,
			Title:          m.Title,
			State:          m.State,
			Activity:       m.Activity,
			LastActivityAt: m.LastActivityAt,
			ClosedAt:       m.ClosedAt,
			TotalPackages:  m.Total,
			AcceptedCount:  m.Counts[StateAccepted],
		}
		aRows, err := t.Query(`SELECT worker, state, failure_kind FROM attempts WHERE mission_id=? AND worker<>''`, id)
		if err != nil {
			return nil, err
		}
		runningByWorker := map[string]int{}
		usedByWorker := map[string]int{}
		for aRows.Next() {
			var worker, state, failure string
			if err := aRows.Scan(&worker, &state, &failure); err != nil {
				aRows.Close()
				return nil, err
			}
			item.TotalAttempts++
			usedByWorker[worker]++
			if state == StateLaunch || state == StateRunning {
				item.RunningCount++
				runningByWorker[worker]++
			}
			infraFailure := failure == engine.FailQuota || failure == engine.FailRateLimit || failure == engine.FailAuth
			if state == StateAccepted || state == StateReturned || (state == StateFailed && !infraFailure) {
				item.DecidedCount++
				if state == StateAccepted {
					item.AcceptedTrials++
				}
			}
		}
		if err := aRows.Err(); err != nil {
			aRows.Close()
			return nil, err
		}
		aRows.Close()
		item.RunningWorkers = sortedWorkerCounts(runningByWorker)
		item.UsedWorkers = sortedWorkerCounts(usedByWorker)
		board = append(board, item)
	}
	sort.SliceStable(board, func(i, j int) bool {
		if (board[i].RunningCount > 0) != (board[j].RunningCount > 0) {
			return board[i].RunningCount > 0
		}
		if board[i].RunningCount != board[j].RunningCount {
			return board[i].RunningCount > board[j].RunningCount
		}
		if (board[i].ClosedAt == 0) != (board[j].ClosedAt == 0) {
			return board[i].ClosedAt == 0
		}
		return board[i].LastActivityAt > board[j].LastActivityAt
	})
	return board, nil
}

func sortedWorkerCounts(counts map[string]int) []OverviewWorkerCount {
	if len(counts) == 0 {
		return nil
	}
	out := make([]OverviewWorkerCount, 0, len(counts))
	for worker, count := range counts {
		out = append(out, OverviewWorkerCount{Worker: worker, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Worker < out[j].Worker
	})
	return out
}

// OpenWorkspaces lists the working directories of missions that are still open.
func (k *Kernel) OpenWorkspaces() ([]string, error) {
	var out []string
	err := k.read(func() (err error) {
		out, err = queryStrings(k.db, `SELECT workspace FROM missions WHERE closed_at IS NULL UNION SELECT p.workspace FROM packages p JOIN missions m ON m.id=p.mission_id WHERE m.closed_at IS NULL AND p.state IN (?,?)`, StatePending, StateLaunch)
		return
	})
	return out, err
}
