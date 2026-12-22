package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *app) workerAccounts(w worker) []account {
	var out []account
	for _, id := range w.Accounts {
		for _, acc := range a.snapshot.Accounts {
			if acc.ID == id {
				out = append(out, acc)
				break
			}
		}
	}
	return out
}

func (a *app) workerAccountNames(c *ui.Context, w worker) {
	accounts := a.workerAccounts(w)
	if len(accounts) == 0 {
		display.Text(c, "—", display.TextProps{Type: display.TextSecondary})
		return
	}
	for _, acc := range accounts {
		label := accountLabel(acc)
		display.Text(c, label, display.TextProps{FontSize: detailFontSize, Type: display.TextSecondary}).SingleLine().Tooltip(label)
	}
}

func (a *app) workerStatus(c *ui.Context, w worker) {
	name := debaterName(w.ID)
	label, items := a.workerStatusDetails(w, time.Now())
	availabilityTag(c, name, label, items)
}

// A candidate can use a different pool from other candidates sharing its accounts.
func (a *app) workerStatusDetails(w worker, now time.Time) (string, []statusItem) {
	switch {
	case !w.Enabled:
		return "已停用", nil
	case w.Available:
		if w.MaxParallel > 0 && w.Running >= w.MaxParallel {
			return "已满载", []statusItem{{"并发上限", fmt.Sprintf("%d 个任务", w.MaxParallel)}}
		}
		if w.Role != "debater" && w.Intelligence == 0 {
			return "仅指定", nil
		}
		return "可用", nil
	}
	var items []statusItem
	var common string
	accounts := a.workerAccounts(w)
	for i, acc := range accounts {
		label, rows := a.accountDetailsFor(acc, now, []worker{w})
		if label == "就绪" || label == "读取失败" {
			continue
		}
		if common == "" {
			common = label
		} else if common != label {
			common = "不可用"
		}
		items = append(items, statusItem{fmt.Sprintf("账号 %d", i+1), accountLabel(acc) + " · " + label})
		for _, row := range rows {
			if row.label == "受限候选" || (row.label == "停止原因" && row.value == label) {
				continue
			}
			items = append(items, row)
		}
	}
	if common != "" {
		if common == "已停用" {
			common = "不可用"
		}
		return common, items
	}
	reason := strings.TrimSpace(w.Reason)
	if reason == "" {
		reason = "没有可用账号"
	}
	return "不可用", []statusItem{{"停止原因", reason}}
}

func workerSummary(c *ui.Context, workers []worker) {
	var auto, pinned, disabled, limited int
	var rated []worker
	for _, w := range workers {
		switch {
		case !w.Enabled:
			disabled++
		case !w.Available || (w.MaxParallel > 0 && w.Running >= w.MaxParallel):
			limited++
		case w.Intelligence == 0:
			pinned++
		default:
			auto++
		}
		if w.Enabled && w.Intelligence > 0 {
			rated = append(rated, w)
		}
	}
	sort.SliceStable(rated, func(i, j int) bool { return rated[i].Intelligence < rated[j].Intelligence })
	var scores []string
	for _, w := range rated {
		scores = append(scores, fmt.Sprintf("%g · %s", w.Intelligence, w.ID))
	}
	tk := theme.TokensOf(c)
	ui.Row(c).Gap(16).AlignItems(ui.Center).Wrap().Children(func() {
		metric := func(label string, n int, color ui.Color) {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(color)
				display.Text(c, fmt.Sprintf("%s %d", label, n), display.TextProps{FontSize: labelFontSize})
			})
		}
		metric("自动调度", auto, tk.Success)
		if pinned > 0 {
			metric("仅指定", pinned, tk.Info)
		}
		if limited > 0 {
			metric("不可用", limited, tk.Warning)
		}
		if disabled > 0 {
			metric("已停用", disabled, tk.TextTertiary)
		}
		ui.Box(c).Grow(1)
		ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
			display.Text(c, "调度规则", display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
			items := []statusItem{
				{"自动调度", "能力分达到任务要求、账号可用且未达到并发上限的候选参与调度。"},
				{"仅指定", "未评分的候选只接受明确指定给它的任务。"},
				{"分配方式", "符合条件的候选按权重轮流接单。首次采纳率、剩余额度、中位耗时、在跑数量和能力分与需求分的差距都会影响权重。"},
				{"退回重试", "自动调度的任务被退回后，优先选择能力分更高的候选。"},
			}
			if len(scores) > 0 {
				items = append(items, statusItem{"能力分", strings.Join(scores, "\n")})
			}
			statusHelp(c, "调度规则", items)
		})
	})
	if len(scores) == 0 {
		display.Text(c, "为已启用的候选填写能力分，即可参与自动调度。", display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
	}
}
