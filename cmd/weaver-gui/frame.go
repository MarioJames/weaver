// 应用外框：左侧导航照 Lobe MyGo desktop 示例的 sidebar/navitem 做，
// 窄窗口时导航收到内容上方；每页标题区由 pageHeader 统一。
package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var navPages = []struct {
	name string
	icon func() *ui.SVG
}{
	{"概览", lucide.House},
	{"任务", lucide.ListTodo},
	{"账号", lucide.Users},
	{"候选", lucide.Bot},
	{"设置", lucide.Settings},
}

// Keep room for the account and worker tables before restoring the sidebar.
const sidebarMinWidth = 1100

func pageIcon(page string) *ui.SVG {
	for _, p := range navPages {
		if p.name == page {
			return p.icon()
		}
	}
	return lucide.House()
}

// navItem is the sidebar row: an icon and a label, with a resting, hover and
// selected surface taken from the theme. It reports a click, as the desktop
// example's navItem does.
func navItem(c *ui.Context, icon *ui.SVG, label string, active, compact bool, wide float32) bool {
	tk := theme.TokensOf(c)
	height := 36 + 14*wide
	padX, gap := 6+8*wide, 8+4*wide
	glyph, fontSize := 18+6*wide, tk.FontSize+4*wide
	iconBox := 26 + 10*wide
	if compact {
		height, padX, gap, glyph, fontSize = 32, 8, 5, 16, labelFontSize
		iconBox = 20
	}
	row := ui.ButtonBase(c).Label(label).Row().Height(height).PaddingX(padX).Gap(gap).
		AlignItems(ui.Center).Justify(ui.Start).Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	text, glyphColor := tk.TextSecondary, tk.TextTertiary
	switch {
	case active && hovered:
		row.Background(tk.FillSecondary)
	case active, hovered:
		row.Background(tk.FillTertiary)
	}
	if active {
		text, glyphColor = tk.Text, tk.Text
	}
	row.Children(func() {
		ui.Row(c).Size(iconBox, iconBox).Shrink(0).Center().TextColor(glyphColor).Children(func() {
			ui.Icon(c, icon).FontSize(glyph)
		})
		ui.Text(c, label).FontSize(fontSize).TextColor(text).SingleLine()
	})
	return row.Clicked()
}

// navigation draws the sidebar or the top bar in compact windows.
func (a *app) navigation(c *ui.Context, compact bool, wide float32) {
	if compact {
		ui.Row(c).FillWidth().Shrink(0).Padding(4, 6).Gap(4).AlignItems(ui.Center).Children(func() {
			brand(c, compact)
			ui.Box(c).Width(4)
			for _, page := range navPages {
				if navItem(c.Key("nav:"+page.name), page.icon(), page.name, a.page == page.name, true, 0) {
					a.navigateTo(page.name)
				}
			}
		})
		return
	}
	ui.Column(c).Width(212 + 90*wide).Shrink(0).Padding(4 + 4*wide).Children(func() {
		ui.Column(c).Padding(8, 8, 12, 8).Children(func() { brand(c, false) })
		ui.Column(c).Gap(2 + 4*wide).Children(func() {
			for _, page := range navPages {
				if navItem(c.Key("nav:"+page.name), page.icon(), page.name, a.page == page.name, false, wide) {
					a.navigateTo(page.name)
				}
			}
		})
		ui.Box(c).Grow(1)
		if a.loaded && a.snapshot.Version != "" {
			display.Text(c, "版本 "+a.snapshot.Version, display.TextProps{Type: display.TextSecondary, FontSize: detailFontSize}).Padding(12, 8)
		}
	})
}

func (a *app) navigateTo(page string) {
	a.page = page
}

// pageContentWidth sets the maximum width of each page inside the workspace.
// Tables have more room for data and row actions than summaries and settings.
func pageContentWidth(page string) float32 {
	switch page {
	case "概览":
		return 1088
	case "设置":
		return 992
	case "任务":
		return 1320
	default:
		return 1360
	}
}

// pageHeader aligns the title, subtitle, and
// page's actions, aligned to the same baseline on every page.
func (a *app) pageHeader(c *ui.Context, title, subtitle string, actions func()) {
	tk := theme.TokensOf(c)
	width, _ := c.Size()
	titleSize := float32(pageTitleFontSize)
	subtitleSize := float32(labelFontSize)
	if width < 900 {
		titleSize, subtitleSize = compactTitleFontSize, detailFontSize
	}
	ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(titleSize).FontWeight(600).TextColor(tk.Text).SingleLine()
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(subtitleSize).TextColor(tk.TextSecondary).SingleLine()
			}
		})
		if actions != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Wrap().Children(actions)
		}
	})
}
