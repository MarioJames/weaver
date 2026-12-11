package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *app) localAccountFields(c *ui.Context, f *accountForm) {
	busy := a.busy["account:save"]
	ui.Column(c).Gap(12).Children(func() {
		formRow(c, "工具", func(label ui.Element) {
			engine := field.Select(c, &f.Engine, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{
				{Value: "claude", Label: "Claude Code"},
				{Value: "codex", Label: "Codex"},
				{Value: "agy", Label: "Antigravity"},
			}}).FontSize(labelFontSize).Label("工具").LabelledBy(label).Disabled(busy)
			if engine.Changed() {
				f.Err = ""
			}
		})
		formRow(c, "账号目录", func(label ui.Element) {
			source := field.Select(c, &f.LoginSource, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{
				{Value: "existing", Label: "使用本地目录"},
				{Value: "new", Label: "新建 Weaver 目录"},
			}}).FontSize(labelFontSize).Label("账号目录").LabelledBy(label).Disabled(busy)
			if source.Changed() {
				f.Err = ""
			}
		})
		if f.LoginSource == "existing" && f.Engine == "agy" {
			formRow(c, "独立目录", func(label ui.Element) {
				formFieldStack(c, func() {
					field.Input(c, &f.LocalDir, field.InputProps{Size: theme.Small, Placeholder: "留空使用当前本机登录"}).FontSize(labelFontSize).
						Label("独立目录").LabelledBy(label).Disabled(busy)
					formHelp(c, "分别填写已经登录的目录，可以接入多个 Antigravity 账号。")
				})
			})
		}
		formRow(c, "名称", func(label ui.Element) {
			placeholder := "留空使用工具名称"
			if f.LoginSource == "new" {
				placeholder = "例如：工作账号"
			}
			field.Input(c, &f.Label, field.InputProps{Size: theme.Small, Placeholder: placeholder}).FontSize(labelFontSize).
				Label("名称").LabelledBy(label).Disabled(busy)
		})
		if f.LoginSource == "new" {
			formHelp(c, "Weaver 会创建独立目录，并打开工具的登录窗口。")
		} else {
			formHelp(c, "复用原工具的登录和续期。重复导入同一个目录会使用已有账号。")
		}
	})
}

func (a *app) saveLocalAccountForm(f *accountForm) {
	f.Err = ""
	isNew := f.LoginSource == "new"
	label := strings.TrimSpace(f.Label)
	if isNew && label == "" {
		f.Err = "请为新账号填写名称"
		return
	}
	method := "account.import-local"
	params := map[string]string{"engine": f.Engine, "label": label}
	if isNew {
		method = "account.add"
		params["kind"] = "subscription"
	} else if f.Engine == "agy" {
		params["directory"] = strings.TrimSpace(f.LocalDir)
	}
	var imported account
	st := accountsFor(a)
	a.action("account:save", func() (string, error) {
		if err := a.client.call(method, params, &imported); err != nil {
			return "", err
		}
		a.refresh()
		return "", nil
	}, func(_ string, err error) {
		if st.form != f {
			return
		}
		if err != nil {
			f.Err = err.Error()
			return
		}
		st.form = nil
		if isNew {
			a.openLogin(imported)
			return
		}
		a.showToast("本地账号已接入")
		if imported.Quota != nil {
			a.write("account:quota:"+imported.ID, "account.quota", map[string]any{"id": imported.ID})
		}
	})
}
