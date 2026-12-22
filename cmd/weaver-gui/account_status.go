package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

type statusItem struct{ label, value string }

func (a *app) accountStatus(c *ui.Context, acc account) {
	label, items := a.accountStatusDetails(acc, time.Now())
	availabilityTag(c, accountLabel(acc), label, items)
}

func availabilityTag(c *ui.Context, name, label string, items []statusItem) {
	color := display.TagWarning
	switch label {
	case "就绪", "可用":
		color = display.TagSuccess
	case "已停用", "仅指定":
		color = ""
	}
	ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
		display.Tag(c, label, display.TagProps{Color: color, Size: theme.Small})
		if len(items) > 0 {
			statusHelp(c, name, items)
		}
	})
}

func statusHelp(c *ui.Context, name string, items []statusItem) {
	button := action.ActionIcon(c, lucide.CircleQuestionMark(), action.ActionIconProps{Size: theme.Small}).Label("状态详情 " + name)
	statusDescriptions(c, button, items)
}

func (a *app) accountStatusDetails(acc account, now time.Time) (string, []statusItem) {
	return a.accountDetailsFor(acc, now, a.snapshot.Workers)
}

func (a *app) accountDetailsFor(acc account, now time.Time, workers []worker) (string, []statusItem) {
	var quotaError string
	if hasQuota(acc) {
		quotaError = a.errors["account:quota:"+acc.ID]
		if quotaError == "" && acc.Quota != nil {
			quotaError = acc.Quota.Error
		}
	}
	if !acc.Enabled {
		if quotaError != "" {
			return "已停用", []statusItem{{"额度读取失败", quotaError}}
		}
		return "已停用", nil
	}
	var items []statusItem
	add := func(label, value string) {
		if value != "" {
			items = append(items, statusItem{label, value})
		}
	}
	label, detail, reason := "就绪", "", ""
	until := acc.PausedUntil
	paused := until > now.UnixMilli()
	if paused || !acc.Ready {
		label, detail = "未就绪", strings.TrimSpace(acc.ReadyReason)
		reason = "账号检查未通过"
		if paused {
			label, detail = "已暂停", strings.TrimSpace(acc.PauseReason)
			reason = "手动暂停"
		}
		prefix, message, _ := strings.Cut(detail, "：")
		switch prefix {
		case "额度耗尽", "被限流", "账号认证失败":
			reason, detail = prefix, message
		default:
			if paused && detail != "" {
				reason, detail = detail, ""
			}
		}
		if paused && (reason == "额度耗尽" || (reason == "被限流" && acc.Engine == "agy" && strings.Contains(detail, "Individual quota reached"))) {
			label, reason = "额度耗尽", "额度耗尽"
		}
	}

	var blocked, windows []string
	var reset int64
	if acc.Engine == "agy" && acc.Ready && len(quotaWindows(acc)) > 0 {
		var available bool
		blocked, windows, reset, available = agyLimits(acc, workers, now)
		if len(blocked) > 0 && !available {
			label = "额度耗尽"
		} else if len(blocked) > 0 && !paused {
			label = "部分受限"
		}
	}
	if len(blocked) > 0 {
		add("停止原因", "额度耗尽")
		add("耗尽窗口", strings.Join(windows, "、"))
		add("受限候选", strings.Join(blocked, "、"))
		if paused && reason != "额度耗尽" {
			add("暂停原因", reason)
		}
		if paused && reset != until {
			add("暂停结束", time.UnixMilli(until).Format("2006-01-02 15:04:05"))
		}
		until = max(until, reset)
		if reset == 0 {
			until = 0
			add("恢复时间", "待额度刷新后确认")
		}
	} else {
		add("停止原因", reason)
	}
	if !acc.Ready {
		add("恢复条件", "账号检查通过")
	}
	if until > now.UnixMilli() {
		end := time.UnixMilli(until)
		add("恢复时间", end.Format("2006-01-02 15:04:05"))
		add("剩余时间", countdown(end.Sub(now)))
	}
	add("完整报错", detail)
	if quotaError != "" && label == "就绪" {
		label = "读取失败"
	}
	add("额度读取失败", quotaError)
	return label, items
}

// Only pools used by enabled candidates can stop dispatch on this account.
func agyLimits(acc account, workers []worker, now time.Time) (blocked, windows []string, reset int64, available bool) {
	var unknown bool
	for _, w := range workers {
		if !w.Enabled || !slices.Contains(w.Accounts, acc.ID) {
			continue
		}
		limited := false
		for _, window := range acc.Quota.Windows {
			if window.UsedPercent < 100 || !window.AppliesTo(w.Model, now) {
				continue
			}
			limited = true
			reset = max(reset, window.ResetsAt)
			unknown = unknown || window.ResetsAt == 0
			name := quotaWindowLabel(window)
			if !slices.Contains(windows, name) {
				windows = append(windows, name)
			}
		}
		if limited {
			blocked = append(blocked, w.ID)
		} else {
			available = true
		}
	}
	if unknown {
		reset = 0
	}
	return
}

// Unlike a text tooltip, the panel stays interactive for scrolling and selecting long messages.
func statusDescriptions(c *ui.Context, anchor ui.Element, items []statusItem) {
	type hover struct {
		open    bool
		closeAt time.Time
	}
	state := ui.Local(anchor, "details", func() hover { return hover{} })
	const grace = 180 * time.Millisecond
	active := anchor.Hovered() || anchor.FocusVisible() || anchor.Clicked()
	if !active && !state.open {
		return
	}
	tk := theme.TokensOf(c)
	width, height := c.Size()
	ui.Overlay(c, func() {
		panel := ui.Column(c).Absolute().AttachTo(anchor, ui.AnchorBottom, ui.AnchorTop).
			Width(min(440, width-24)).Padding(14).Radius(tk.BorderRadiusLG).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		tk.Elevate(panel, theme.BoxShadowSecondary)
		if panel.Hovered() || active {
			*state = hover{open: true}
		} else if state.closeAt.IsZero() {
			state.closeAt = c.Now().Add(grace)
			c.After(grace)
		} else if !c.Now().Before(state.closeAt) {
			state.open = false
			c.After(0)
			return
		}
		panel.Children(func() {
			ui.Scroll(c).MaxHeight(min(340, height*0.45)).Gap(10).Children(func() {
				for _, item := range items {
					ui.Row(c).Gap(12).AlignItems(ui.Start).Shrink(0).Children(func() {
						display.Text(c, item.label, display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize}).Width(80)
						display.Text(c, item.value, display.TextProps{FontSize: detailFontSize}).Grow(1).Basis(0).MinWidth(0).Selectable()
					})
				}
			})
		})
	})
}
