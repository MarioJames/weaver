package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (s snapshot) availableCounts() (accounts, workers int) {
	for _, a := range s.Accounts {
		if a.Enabled && a.Ready && a.PausedUntil <= time.Now().UnixMilli() {
			accounts++
		}
	}
	for _, w := range s.Workers {
		if w.Enabled && w.Available {
			workers++
		}
	}
	return
}
func (s snapshot) warnings() []string {
	used := map[string]bool{}
	positive := false
	for _, w := range s.Workers {
		for _, id := range w.Accounts {
			used[id] = true
		}
		if w.Intelligence > 0 {
			positive = true
		}
	}
	var warnings []string
	unused := 0
	for _, a := range s.Accounts {
		if !used[a.ID] {
			unused++
		}
		if !a.Ready {
			warnings = append(warnings, a.Label+" 未就绪")
		}
		if a.Usage != nil && a.Usage.Low {
			threshold := 0.0
			if a.Usage.AlertBelow != nil {
				threshold = *a.Usage.AlertBelow
			}
			warnings = append(warnings, fmt.Sprintf("%s 估算剩余低于 $%g", a.Label, threshold))
		}
	}
	if unused > 0 {
		warnings = append([]string{fmt.Sprintf("%d 个账号没有候选在用", unused)}, warnings...)
	}
	if !positive {
		warnings = append(warnings, "没有能力分大于 0 的候选")
	}
	return warnings
}

func (a *app) overviewPage(c *ui.Context) {
	s := a.snapshot
	uptime := time.Since(time.UnixMilli(s.StartedAt))
	if uptime < 0 {
		uptime = 0
	}
	a.pageHeader(c, "概览", fmt.Sprintf("版本 %s · 运行时长 %d 小时 %d 分钟", s.Version, int(uptime.Hours()), int(uptime.Minutes())%60), nil)

	ac, wc := s.availableCounts()
	ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
		metrics := []struct{ label, value string }{
			{"并行占用", fmt.Sprintf("%d / %d", s.Overview.Active, s.Overview.Capacity)},
			{"开放的主任务", fmt.Sprint(s.Overview.Missions)},
			{"定时器", fmt.Sprint(s.Overview.Timers)},
			{"可用账号", fmt.Sprintf("%d / %d", ac, len(s.Accounts))},
			{"可用候选", fmt.Sprintf("%d / %d", wc, len(s.Workers))},
		}
		for _, metric := range metrics {
			a.metricCard(c, metric.label, metric.value)
		}
	})

	a.overviewMissionBoard(c, s.Overview.MissionBoard)

	section(c, "要注意", func() {
		warnings := s.warnings()
		if len(warnings) == 0 {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.CircleCheck()).FontSize(15).TextColor(theme.TokensOf(c).Success)
				ui.Text(c, "没有要注意的事项").FontSize(labelFontSize).TextColor(theme.TokensOf(c).TextSecondary)
			})
			return
		}
		for _, warning := range warnings {
			ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Icon(c, lucide.CircleAlert()).FontSize(14).TextColor(theme.TokensOf(c).Warning).Margin(2, 0, 0, 0).Shrink(0)
				ui.Text(c, warning).FontSize(labelFontSize).TextColor(theme.TokensOf(c).TextSecondary)
			})
		}
	})
}

func overviewBoardSummary(board []overviewMission) string {
	if len(board) == 0 {
		return ""
	}
	runningMissions, runningWorkers, totalAttempts, decided, accepted := 0, 0, 0, 0, 0
	for _, m := range board {
		if m.RunningCount > 0 {
			runningMissions++
			runningWorkers += m.RunningCount
		}
		totalAttempts += m.TotalAttempts
		decided += m.DecidedCount
		accepted += m.AcceptedTrials
	}
	parts := []string{}
	if runningWorkers > 0 {
		parts = append(parts, fmt.Sprintf("%d 个任务在跑（%d 个候选并发）", runningMissions, runningWorkers))
	} else {
		parts = append(parts, fmt.Sprintf("最近 %d 个任务", len(board)))
	}
	if totalAttempts > 0 {
		parts = append(parts, fmt.Sprintf("累计 %d 次调用", totalAttempts))
	}
	if decided > 0 {
		pct := int(math.Round(float64(accepted) * 100 / float64(decided)))
		parts = append(parts, fmt.Sprintf("整体采纳率 %d%%（%d/%d）", pct, accepted, decided))
	}
	return strings.Join(parts, " · ")
}

func (a *app) overviewMissionBoard(c *ui.Context, board []overviewMission) {
	tk := theme.TokensOf(c)
	width, _ := c.Size()
	padding, gap := float32(16), float32(10)
	if width < 900 {
		padding, gap = 14, 8
	}
	now := time.Now()
	ui.Column(c).Padding(padding).Gap(gap).Radius(12).Border(1, tk.BorderSecondary).Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "任务看板").FontSize(sectionTitleFontSize).FontWeight(600).TextColor(tk.Text).SingleLine()
				if summary := overviewBoardSummary(board); summary != "" {
					ui.Text(c, summary).FontSize(detailFontSize).TextColor(tk.TextSecondary).SingleLine()
				}
			})
			if action.Button(c, "查看全部任务", action.ButtonProps{Variant: action.Text, Size: theme.Small}).FontSize(detailFontSize).Clicked() {
				a.navigateTo("任务")
			}
		})
		if len(board) == 0 {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(4, 0).Children(func() {
				ui.Icon(c, lucide.ListTodo()).FontSize(14).TextColor(tk.TextTertiary)
				ui.Text(c, "当前没有未归档的主任务，创建主任务后会在这里展示实时候选与采纳率。").FontSize(labelFontSize).TextColor(tk.TextSecondary)
			})
			return
		}
		ui.Column(c).Gap(8).Children(func() {
			for _, m := range board {
				a.overviewMissionCard(c, m, now)
			}
		})
	})
}

func (a *app) overviewMissionCard(c *ui.Context, m overviewMission, now time.Time) {
	tk := theme.TokensOf(c)
	title := strings.TrimSpace(m.Title)
	if title == "" {
		title = m.ID
	}
	card := ui.Column(c.Key("board:"+m.ID)).Padding(12, 14).Gap(8).Radius(10).
		Border(1, tk.BorderSecondary).Cursor(ui.CursorPointer).Label("查看任务 " + title)
	if card.Hovered() {
		card.Background(tk.FillQuaternary)
	}
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			taskAvatar(c, m.ID, 24)
			ui.Text(c, title).FontSize(bodyFontSize).FontWeight(500).TextColor(tk.Text).MaxLines(1).Grow(1).Basis(0).MinWidth(0)
			overviewMissionStatusTag(c, m.State)
			if m.LastActivityAt > 0 {
				ui.Text(c, taskActivity(m.LastActivityAt, now)).FontSize(detailFontSize).TextColor(tk.TextTertiary).SingleLine().Shrink(0)
			}
			ui.Icon(c, lucide.ChevronRight()).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
		})

		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
			runningColor := tk.TextSecondary
			runningWeight := 400
			if m.RunningCount > 0 {
				runningColor = tk.Primary
				runningWeight = 500
			}
			ui.Text(c, fmt.Sprintf("在跑 %d 个", m.RunningCount)).FontSize(detailFontSize).FontWeight(runningWeight).TextColor(runningColor).FontFeatures("tnum").SingleLine()

			if m.TotalAttempts > 0 {
				ui.Text(c, fmt.Sprintf("累计 %d 次（%d 个候选）", m.TotalAttempts, len(m.UsedWorkers))).FontSize(detailFontSize).TextColor(tk.TextSecondary).FontFeatures("tnum").SingleLine()
			} else {
				ui.Text(c, "尚未派发候选").FontSize(detailFontSize).TextColor(tk.TextTertiary).SingleLine()
			}

			if m.TotalPackages > 0 {
				ui.Text(c, fmt.Sprintf("包进度 %d / %d", m.AcceptedCount, m.TotalPackages)).FontSize(detailFontSize).TextColor(tk.TextSecondary).FontFeatures("tnum").SingleLine()
			}

			if m.DecidedCount > 0 {
				pct := int(math.Round(float64(m.AcceptedTrials) * 100 / float64(m.DecidedCount)))
				rateColor := tk.Success
				switch {
				case pct < 60:
					rateColor = tk.Error
				case pct < 80:
					rateColor = tk.Warning
				}
				ui.Text(c, fmt.Sprintf("采纳率 %d%%（%d/%d）", pct, m.AcceptedTrials, m.DecidedCount)).FontSize(detailFontSize).FontWeight(500).TextColor(rateColor).FontFeatures("tnum").SingleLine()
			} else {
				ui.Text(c, "采纳率 —").FontSize(detailFontSize).TextColor(tk.TextTertiary).SingleLine()
			}
		})

		if len(m.RunningWorkers) > 0 || len(m.UsedWorkers) > 0 {
			a.overviewMissionWorkers(c, m)
		}
	})
	if card.Clicked() {
		a.openTaskDetail(m.ID)
	}
}

func (a *app) overviewMissionWorkers(c *ui.Context, m overviewMission) {
	tk := theme.TokensOf(c)
	runningSet := map[string]int{}
	for _, w := range m.RunningWorkers {
		runningSet[w.Worker] = w.Count
	}
	const maxChips = 6
	shown := 0
	overflow := 0
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
		for _, w := range m.RunningWorkers {
			if shown >= maxChips {
				overflow++
				continue
			}
			label := "在跑 " + formatOverviewWorker(w)
			display.Tag(c, label, display.TagProps{Color: display.TagProcessing, Size: theme.Small})
			shown++
		}
		for _, w := range m.UsedWorkers {
			if runningSet[w.Worker] > 0 {
				continue
			}
			if shown >= maxChips {
				overflow++
				continue
			}
			display.Tag(c, formatOverviewWorker(w), display.TagProps{Size: theme.Small})
			shown++
		}
		if overflow > 0 {
			ui.Text(c, fmt.Sprintf("+%d 个候选", overflow)).FontSize(detailFontSize).TextColor(tk.TextTertiary).SingleLine()
		}
	})
}

func formatOverviewWorker(w overviewWorkerCount) string {
	if w.Count > 1 {
		return fmt.Sprintf("%s ×%d", w.Worker, w.Count)
	}
	return w.Worker
}

func overviewMissionStatusTag(c *ui.Context, state string) {
	color := display.TagColor("")
	switch state {
	case "attention", "dialogue_error", "blocked", "awaiting_verdict":
		color = display.TagWarning
	case "done":
		color = display.TagSuccess
	case "running", "settled":
		color = display.TagProcessing
	}
	display.Tag(c, taskMissionLabel(state), display.TagProps{Color: color, Size: theme.Small})
}

func (a *app) metricCard(c *ui.Context, label, value string) {
	tk := theme.TokensOf(c)
	ui.Column(c).Grow(1).Basis(148).MinWidth(148).Padding(14, 16).Gap(6).Radius(12).
		Background(tk.FillTertiary).Children(func() {
		ui.Text(c, label).FontSize(detailFontSize).TextColor(tk.TextTertiary).SingleLine()
		ui.Text(c, value).FontSize(22).FontWeight(600).TextColor(tk.Text).FontFeatures("tnum").SingleLine()
	})
}
