package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

type localLoginSource struct {
	Path   string `json:"path"`
	Label  string `json:"label"`
	Origin string `json:"origin"`
}

func (a *app) openImportLocal() {
	f := &accountForm{
		Mode:         "import",
		Engine:       "claude",
		Kind:         "subscription",
		LoginSource:  "existing",
		LocalSources: map[string][]localLoginSource{},
	}
	accountsFor(a).form = f
	a.loadLocalSources(f, f.Engine)
}

func (a *app) loadLocalSources(f *accountForm, engine string) {
	if f == nil || engine == "" {
		return
	}
	if f.LocalSources == nil {
		f.LocalSources = map[string][]localLoginSource{}
	}
	if _, loaded := f.LocalSources[engine]; loaded {
		return
	}
	key := "account:local-sources:" + engine
	if a.busy[key] {
		return
	}
	sources := f.LocalSources
	var list []localLoginSource
	a.action(key, func() (string, error) {
		if err := a.client.call("account.local-sources", map[string]string{"engine": engine}, &list); err != nil {
			return "", nil
		}
		return "", nil
	}, func(_ string, _ error) {
		if list == nil {
			list = []localLoginSource{}
		}
		sources[engine] = list
	})
}

const customLocalDirOption = "__custom__"

func (a *app) localAccountFields(c *ui.Context, f *accountForm) {
	busy := a.busy["account:save"]
	a.loadLocalSources(f, f.Engine)
	sources := f.LocalSources[f.Engine]
	selectOptions := make([]field.SelectOption, 0, len(sources)+1)
	hasCCSwitch := false
	trimmedDir := strings.TrimSpace(f.LocalDir)
	matchedPreset := ""
	for _, src := range sources {
		if src.Path == "" {
			continue
		}
		if src.Origin == "cc-switch" {
			hasCCSwitch = true
		}
		if trimmedDir != "" && trimmedDir == src.Path {
			matchedPreset = src.Path
		}
		selectOptions = append(selectOptions, field.SelectOption{
			Value: src.Path,
			Label: src.Label,
		})
	}
	selectOptions = append(selectOptions, field.SelectOption{
		Value: customLocalDirOption,
		Label: "手动输入其他目录",
	})
	selectedSource := customLocalDirOption
	switch {
	case matchedPreset != "":
		selectedSource = matchedPreset
	case trimmedDir == "" && !f.LocalDirCustom && len(sources) > 0:
		selectedSource = sources[0].Path
	}

	ui.Column(c).Gap(12).Children(func() {
		formRow(c, "工具", func(label ui.Element) {
			engine := field.Select(c, &f.Engine, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{
				{Value: "claude", Label: "Claude Code"},
				{Value: "codex", Label: "Codex"},
				{Value: "agy", Label: "Antigravity"},
			}}).FontSize(labelFontSize).Label("工具").LabelledBy(label).Disabled(busy)
			if engine.Changed() {
				f.Err = ""
				f.LocalDir = ""
				f.LocalDirCustom = false
				a.loadLocalSources(f, f.Engine)
			}
		})
		formRow(c, "账号目录", func(label ui.Element) {
			source := field.Select(c, &f.LoginSource, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{
				{Value: "existing", Label: "使用本地目录"},
				{Value: "copy", Label: "复制到新目录"},
			}}).FontSize(labelFontSize).Label("账号目录").LabelledBy(label).Disabled(busy)
			if source.Changed() {
				f.Err = ""
			}
		})
		formRow(c, "来源目录", func(label ui.Element) {
			formFieldStack(c, func() {
				if len(sources) > 0 {
					sel := field.Select(c, &selectedSource, field.SelectProps{
						Size:    theme.Small,
						Options: selectOptions,
					}).FontSize(labelFontSize).Label("选择来源目录").LabelledBy(label).Disabled(busy)
					if sel.Changed() {
						f.Err = ""
						if selectedSource == customLocalDirOption {
							f.LocalDirCustom = true
							if matchedPreset != "" {
								f.LocalDir = ""
							}
						} else {
							f.LocalDirCustom = false
							f.LocalDir = selectedSource
						}
					}
				}
				placeholder := "输入已登录账号的绝对路径，留空使用默认目录"
				if len(sources) > 0 && !f.LocalDirCustom && trimmedDir == "" {
					placeholder = sources[0].Path
				}
				input := field.Input(c, &f.LocalDir, field.InputProps{
					Size:        theme.Small,
					Placeholder: placeholder,
				}).FontSize(labelFontSize).Label("来源目录路径").LabelledBy(label).Disabled(busy)
				if input.Changed() {
					f.Err = ""
					next := strings.TrimSpace(f.LocalDir)
					matched := false
					for _, src := range sources {
						if src.Path != "" && next == src.Path {
							matched = true
							break
						}
					}
					f.LocalDirCustom = next != "" && !matched
				}
				if hasCCSwitch {
					formHelp(c, "可直接选择工具默认目录或 CC Switch 隔离目录，也可在下方输入框手动填写绝对路径。")
				} else {
					formHelp(c, "可选择工具默认目录，或在下方输入框手动填写已登录的绝对路径；留空使用默认目录。")
				}
			})
		})
		formRow(c, "名称", func(label ui.Element) {
			placeholder := "留空使用工具名称"
			if f.LoginSource == "copy" {
				placeholder = "留空使用默认副本名称"
			}
			field.Input(c, &f.Label, field.InputProps{Size: theme.Small, Placeholder: placeholder}).FontSize(labelFontSize).
				Label("名称").LabelledBy(label).Disabled(busy)
		})
		if f.LoginSource == "copy" {
			formHelp(c, "Weaver 会把已有的订阅登录复制到独立目录，导入后可以直接使用。")
		} else {
			formHelp(c, "复用原工具的登录和续期。重复导入同一个目录会使用已有账号。")
		}
	})
}

func (a *app) saveLocalAccountForm(f *accountForm) {
	f.Err = ""
	copyLogin := f.LoginSource == "copy"
	label := strings.TrimSpace(f.Label)
	dir := strings.TrimSpace(f.LocalDir)
	method := "account.import-local"
	params := map[string]string{"engine": f.Engine, "label": label, "directory": dir}
	if copyLogin {
		method = "account.copy-local"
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
		if copyLogin {
			a.showToast("本地登录已复制到新目录")
		} else {
			a.showToast("本地账号已接入")
		}
		if imported.Quota != nil {
			a.write("account:quota:"+imported.ID, "account.quota", map[string]any{"id": imported.ID})
		}
	})
}
