package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *app) workersPage(c *ui.Context) {
	workers := a.executionWorkers()
	root := ui.Column(c).Key("workers-page").Gap(14)
	state := ui.Local(root, "workers", func() workerPageState { return workerPageState{} })
	root.Children(func() {
		a.pageHeader(c, "候选", fmt.Sprintf("%d 个候选", len(workers)), func() {
			if action.Button(c, "新建候选", action.ButtonProps{Variant: action.Primary}).Clicked() {
				state.open(a, nil)
			}
		})
		width, _ := c.Size()
		narrow := width < 1200
		switch {
		case len(workers) == 0:
			stateEmpty(c, lucide.Bot(), "还没有候选", "候选决定一个包交给哪个引擎、模型和账号。先从已在用的账号建一个。", "新建候选", func() {
				state.open(a, nil)
			})
		default:
			workerSummary(c, workers)
			if narrow {
				a.workerCards(c, state, workers)
			} else {
				a.workerTable(c, state, workers)
			}
		}
		a.debaterSection(c, state, width < 1120)
	})
	state.drawer(a, c)
}

func (a *app) workerTable(c *ui.Context, state *workerPageState, workers []worker) {
	tk := theme.TokensOf(c)
	ui.Column(c).Border(1, tk.BorderSecondary).Radius(10).Clip().Children(func() {
		ui.Row(c).Padding(10, 12).Gap(12).Background(tk.FillQuaternary).AlignItems(ui.Center).Children(func() {
			for i, label := range []string{"候选", "状态", "能力分", "首次采纳", "中位耗时", "账号", "在跑", "启用", "操作"} {
				workerCell(c, i, func() {
					display.Text(c, label, display.TextProps{Type: display.TextSecondary, Strong: true, FontSize: detailFontSize})
				})
			}
		})
		ui.Box(c).Height(1).AlignSelf(ui.Stretch).Background(tk.Split)
		for i, w := range workers {
			a.workerRow(c.Key(w.ID), w, state, i < len(workers)-1)
		}
	})
}

func (a *app) executionWorkers() []worker {
	workers := make([]worker, 0, len(a.snapshot.Workers))
	for _, w := range a.snapshot.Workers {
		if w.Role != "debater" {
			workers = append(workers, w)
		}
	}
	return workers
}

func debaterName(id string) string {
	switch id {
	case "debater_a":
		return "甲方"
	case "debater_b":
		return "乙方"
	case "debater_c":
		return "丙方"
	default:
		return id
	}
}

func (a *app) debaterSection(c *ui.Context, state *workerPageState, narrow bool) {
	tk := theme.TokensOf(c)
	configured := make(map[string]worker, 3)
	for _, w := range a.snapshot.Workers {
		if w.Role == "debater" {
			configured[w.ID] = w
		}
	}
	var seats []worker
	var vacant []string
	for _, id := range []string{"debater_a", "debater_b", "debater_c"} {
		if w, ok := configured[id]; ok {
			seats = append(seats, w)
		} else {
			vacant = append(vacant, id)
		}
	}
	ui.Column(c).Gap(12).Padding(8, 0, 0, 0).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			display.Text(c, "对谈人", display.TextProps{Strong: true, FontSize: sectionTitleFontSize}).Grow(1)
			add := action.Button(c, "添加对谈人", action.ButtonProps{}).Disabled(len(vacant) == 0)
			if len(vacant) > 0 && add.Clicked() {
				state.openDebater(a, vacant[0], nil)
				state.debaterSlots = vacant
			}
		})
		display.Text(c, "默认由甲方和乙方互评，添加丙方后可进行三方对谈。", display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
		ui.Column(c).Border(1, tk.BorderSecondary).Radius(10).Clip().Children(func() {
			if len(seats) == 0 {
				ui.Column(c).Padding(18, 16).Children(func() {
					display.Text(c, "还没有对谈人", display.TextProps{Type: display.TextSecondary})
				})
				return
			}
			if !narrow {
				ui.Row(c).Padding(10, 12).Gap(16).Background(tk.FillQuaternary).Children(func() {
					for i, label := range []string{"席位", "状态", "引擎与模型", "思考力度", "账号", "操作"} {
						debaterCell(c, i, func() {
							display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize, Strong: true})
						})
					}
				})
			}
			for i, seat := range seats {
				id := seat.ID
				name := debaterName(id)
				deleteKey := "worker:" + id + ":delete"
				identity := func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						avoid := ""
						switch id {
						case "debater_b":
							avoid = "debater_a"
						case "debater_c":
							avoid = "debater_b"
						}
						taskAvatarAvoid(c, id, avoid, 24)
						display.Text(c, name, display.TextProps{Strong: true})
						if narrow {
							a.workerStatus(c, seat)
						}
					})
				}
				details := func(col int) {
					switch col {
					case 1:
						display.Text(c, seat.Engine+" · "+seat.Model, display.TextProps{FontSize: labelFontSize}).MaxLines(2)
					case 2:
						effort := seat.Effort
						if effort == "" {
							effort = "默认"
						}
						display.Text(c, effort, display.TextProps{Type: display.TextSecondary, FontSize: labelFontSize})
					case 3:
						a.workerAccountNames(c, seat)
					}
				}
				operation := func() {
					ui.Row(c).Gap(6).Children(func() {
						if action.Button(c, "编辑", action.ButtonProps{Size: theme.Small}).Label("编辑" + name).Disabled(a.busy[deleteKey]).Clicked() {
							state.openDebater(a, id, &seat)
						}
						if action.Button(c, "删除", action.ButtonProps{Size: theme.Small}).Label("删除" + name).Disabled(a.busy[deleteKey]).Clicked() {
							body := "删除后需补齐甲方和乙方，才能发起默认对谈。"
							if id == "debater_c" {
								body = "删除后，默认对谈由甲方和乙方进行。"
							}
							a.confirm("删除"+name+"对谈人", body, func() {
								a.write(deleteKey, "worker.remove", map[string]string{"id": id})
							})
						}
					})
				}
				if narrow {
					ui.Column(c).Key("debater:" + id).Padding(16).Gap(10).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() { identity(); operation() })
						for col := 1; col <= 3; col++ {
							details(col)
						}
					})
				} else {
					ui.Row(c).Key("debater:"+id).Padding(12, 12).Gap(16).AlignItems(ui.Center).Children(func() {
						debaterCell(c, 0, identity)
						debaterCell(c, 1, func() { a.workerStatus(c, seat) })
						for col := 1; col <= 3; col++ {
							debaterCell(c, col+1, func() { details(col) })
						}
						debaterCell(c, 5, operation)
					})
				}
				if err := a.errors[deleteKey]; err != "" {
					ui.Column(c).Padding(0, 12, 10, 12).Children(func() { fieldError(c, err) })
				}
				if i < len(seats)-1 {
					ui.Box(c).Height(1).AlignSelf(ui.Stretch).Background(tk.Split)
				}
			}
		})
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			display.Text(c, "默认互评轮数", display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
			key := "dialogue_rounds"
			f := a.fields[key]
			if f == nil {
				f = &settingField{}
				a.fields[key] = f
			}
			if !a.busy["config:"+key] {
				f.value = a.snapshot.Settings[key]
				if f.value == "" {
					f.value = "1"
				}
			}
			ui.Column(c).Width(80).Children(func() {
				if field.Select(c, &f.value, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{{Value: "1", Label: "1 轮"}, {Value: "2", Label: "2 轮"}, {Value: "3", Label: "3 轮"}}}).Label("默认互评轮数").Disabled(a.busy["config:"+key]).Changed() {
					a.saveSetting(key, f.value)
				}
			})
			fieldError(c, f.err)
		})
	})
}

func debaterCell(c *ui.Context, col int, body func()) {
	e := ui.Column(c).MinWidth(0)
	switch col {
	case 0:
		e.Width(92)
	case 1:
		e.Width(94)
	case 2:
		e.Grow(1).Basis(0).MinWidth(180)
	case 3:
		e.Width(80)
	case 4:
		e.Grow(1.3).Basis(0).MinWidth(180)
	case 5:
		e.Width(106)
	}
	e.Children(body)
}

func workerCell(c *ui.Context, i int, body func()) {
	sizes := []float32{0, 90, 66, 64, 62, 0, 36, 40, 104}
	e := ui.Column(c).MinWidth(0)
	switch i {
	case 0:
		e.Grow(1.3).Basis(0).MinWidth(178)
	case 5:
		e.Grow(1).Basis(0).MinWidth(145)
	default:
		e.Width(sizes[i])
	}
	e.Children(body)
}

func (a *app) workerRow(c *ui.Context, w worker, s *workerPageState, divider bool) {
	tk := theme.TokensOf(c)
	key := "worker:" + w.ID
	ui.Column(c).Children(func() {
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(12, 12)
		if row.Hovered() {
			row.Background(tk.FillQuaternary)
		}
		row.Children(func() {
			workerCell(c, 0, func() {
				display.Text(c, w.ID, display.TextProps{Strong: true}).SingleLine().Tooltip(w.ID)
				spec := strings.Join([]string{w.Engine, w.Model, w.Effort}, " · ")
				display.Text(c, spec, display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize}).SingleLine().Tooltip(spec)
			})
			workerCell(c, 1, func() { a.workerStatus(c, w) })
			workerCell(c, 2, func() {
				f := a.fields[key]
				if f == nil {
					f = &settingField{}
					a.fields[key] = f
				}
				if !f.dirty && !a.busy[key] {
					f.value = workerIntelligenceText(w.Intelligence)
				}
				ui.Column(c).Width(64).Children(func() {
					input := field.Input(c, &f.value, field.InputProps{Size: theme.Small, Placeholder: "未评分"}).Label(w.ID + " 能力分").Disabled(a.busy[key])
					if input.Changed() {
						f.dirty = true
						f.err = ""
					}
					if f.dirty && (input.Submitted() || input.FocusLeft()) {
						n, err := parseWorkerIntelligence(f.value)
						if err != nil || !validWorkerIntelligence(n) {
							f.err = "能力分只能为 0（未评分）或 1–10，步长 0.5"
						} else {
							a.action(key, func() (string, error) {
								err := a.client.call("worker.set", map[string]any{"id": w.ID, "intelligence": n}, nil)
								if err == nil {
									a.refresh()
								}
								return "", err
							}, func(_ string, err error) {
								f.dirty = false
								if err != nil {
									f.err = err.Error()
									f.value = workerIntelligenceText(w.Intelligence)
								}
							})
						}
					}
					fieldError(c, f.err)
				})
			})
			workerCell(c, 3, func() {
				if w.Stats.Samples == 0 {
					display.Text(c, "—", display.TextProps{Type: display.TextSecondary})
					return
				}
				display.Text(c, fmt.Sprintf("%.0f%%", w.Stats.FirstAcceptanceRate*100), display.TextProps{}).FontFeatures("tnum")
				display.Text(c, fmt.Sprintf("%d 次", w.Stats.Samples), display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
			})
			workerCell(c, 4, func() {
				if w.Stats.Samples == 0 {
					display.Text(c, "—", display.TextProps{Type: display.TextSecondary})
					return
				}
				display.Text(c, workerDurationText(w.Stats.MedianSeconds), display.TextProps{}).FontFeatures("tnum")
			})
			workerCell(c, 5, func() { a.workerAccountNames(c, w) })
			workerCell(c, 6, func() { display.Text(c, strconv.Itoa(w.Running), display.TextProps{}).FontFeatures("tnum") })
			workerCell(c, 7, func() {
				on := w.Enabled
				if choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small}).Label(w.ID + " 启用").Disabled(a.busy[key+":enabled"]).Changed() {
					a.write(key+":enabled", "worker.set", map[string]any{"id": w.ID, "enabled": on})
				}
			})
			workerCell(c, 8, func() {
				ui.Row(c).Gap(4).Children(func() {
					b := action.Button(c, "编辑", action.ButtonProps{Size: theme.Small})
					b.Label("编辑 " + w.ID)
					if b.Clicked() {
						s.open(a, &w)
					}
					d := action.Button(c, "删除", action.ButtonProps{Size: theme.Small})
					d.Label("删除 " + w.ID)
					if d.Clicked() {
						a.confirm("删除候选", w.ID, func() { a.write(key+":delete", "worker.remove", map[string]string{"id": w.ID}) })
					}
				})
			})
		})
		for _, key := range []string{key + ":enabled", key + ":delete"} {
			if message := a.errors[key]; message != "" {
				ui.Column(c).Padding(0, 12, 8, 12).Children(func() { fieldError(c, message) })
			}
		}
		if divider {
			ui.Box(c).Height(1).AlignSelf(ui.Stretch).Background(tk.Split)
		}
	})
}

func (a *app) workerCards(c *ui.Context, state *workerPageState, workers []worker) {
	tk := theme.TokensOf(c)
	ui.Column(c).Gap(12).Children(func() {
		for _, w := range workers {
			w := w
			key := "worker:" + w.ID
			f := a.fields[key]
			if f == nil {
				f = &settingField{}
				a.fields[key] = f
			}
			ui.Column(c).Key("worker-card:"+w.ID).Gap(10).Padding(16).Radius(12).Border(1, tk.BorderSecondary).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						display.Text(c, w.ID, display.TextProps{Strong: true}).SingleLine().Tooltip(w.ID)
						spec := strings.Join([]string{w.Engine, w.Model, w.Effort}, " · ")
						display.Text(c, spec, display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize}).SingleLine().Tooltip(spec)
					})
					a.workerStatus(c, w)
					on := w.Enabled
					if choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small}).Label(w.ID + " 启用").Disabled(a.busy[key+":enabled"]).Changed() {
						a.write(key+":enabled", "worker.set", map[string]any{"id": w.ID, "enabled": on})
					}
				})
				ui.Row(c).Gap(20).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						display.Text(c, "能力分", display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
						if !f.dirty && !a.busy[key] {
							f.value = workerIntelligenceText(w.Intelligence)
						}
						ui.Column(c).Width(64).Children(func() {
							input := field.Input(c, &f.value, field.InputProps{Size: theme.Small, Placeholder: "未评分"}).Label(w.ID + " 能力分").Disabled(a.busy[key])
							if input.Changed() {
								f.dirty = true
								f.err = ""
							}
							if f.dirty && (input.Submitted() || input.FocusLeft()) {
								n, err := parseWorkerIntelligence(f.value)
								if err != nil || !validWorkerIntelligence(n) {
									f.err = "能力分只能为 0（未评分）或 1–10，步长 0.5"
								} else {
									a.action(key, func() (string, error) {
										err := a.client.call("worker.set", map[string]any{"id": w.ID, "intelligence": n}, nil)
										if err == nil {
											a.refresh()
										}
										return "", err
									}, func(_ string, err error) {
										f.dirty = false
										if err != nil {
											f.err = err.Error()
											f.value = workerIntelligenceText(w.Intelligence)
										}
									})
								}
							}
						})
					})
					display.Text(c, workerStatsText(w), display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
					display.Text(c, "在跑 "+strconv.Itoa(w.Running), display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize})
				})
				ui.Column(c).Gap(2).Children(func() {
					a.workerAccountNames(c, w)
				})
				fieldError(c, f.err)
				ui.Row(c).Gap(4).Children(func() {
					b := action.Button(c, "编辑", action.ButtonProps{Size: theme.Small})
					b.Label("编辑 " + w.ID)
					if b.Clicked() {
						state.open(a, &w)
					}
					d := action.Button(c, "删除", action.ButtonProps{Size: theme.Small})
					d.Label("删除 " + w.ID)
					if d.Clicked() {
						a.confirm("删除候选", w.ID, func() { a.write(key+":delete", "worker.remove", map[string]string{"id": w.ID}) })
					}
				})
				fieldError(c, a.errors[key+":enabled"])
				fieldError(c, a.errors[key+":delete"])
			})
		}
	})
}

func workerStatsText(w worker) string {
	if w.Intelligence == 0 {
		return "未评分：只在包指定它时使用"
	}
	if w.Stats.Samples == 0 {
		return "暂无数据"
	}
	return fmt.Sprintf("首次采纳 %.0f%% · 中位耗时 %.0f 分", w.Stats.FirstAcceptanceRate*100, w.Stats.MedianSeconds/60)
}

// An unrated candidate shows an empty field with a placeholder instead of a bare 0.
func workerIntelligenceText(n float64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func parseWorkerIntelligence(text string) (float64, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	return strconv.ParseFloat(text, 64)
}

func workerDurationText(seconds float64) string {
	if seconds < 90 {
		return fmt.Sprintf("%.0f 秒", seconds)
	}
	return fmt.Sprintf("%.0f 分", seconds/60)
}
