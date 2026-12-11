package main

import (
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

type workerCatalogModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type workerModelCatalog struct {
	models []workerCatalogModel
	err    error
}

func (s *workerPageState) loadModelCatalogs(a *app) {
	if s.modelCatalogs == nil {
		s.modelCatalogs = make(map[string]workerModelCatalog)
	}
	for _, id := range s.accounts {
		key := "worker:models:" + id
		if _, loaded := s.modelCatalogs[id]; loaded || a.busy[key] {
			continue
		}
		// Each drawer owns its catalog map. A reply can outlive the drawer,
		// but cannot replace the model or the catalog of a later edit.
		catalogs := s.modelCatalogs
		var models []workerCatalogModel
		a.action(key, func() (string, error) {
			return "", a.client.call("account.models", map[string]any{
				"id": id, "forWorker": true,
			}, &models)
		}, func(_ string, err error) {
			catalogs[id] = workerModelCatalog{models: models, err: err}
		})
	}
}

func (s *workerPageState) modelOptions(configured []string) ([]field.AutoCompleteOption, bool, bool) {
	var offers map[string]string
	loading := false
	loadedAccounts := 0
	for _, id := range s.accounts {
		catalog, loaded := s.modelCatalogs[id]
		if !loaded {
			loading = true
			continue
		}
		if catalog.err != nil {
			continue
		}
		loadedAccounts++
		accountOffers := make(map[string]string, len(catalog.models))
		for _, m := range catalog.models {
			if m.ID == "" {
				continue
			}
			label := m.ID
			if m.Name != "" && m.Name != m.ID {
				label = m.Name + " · " + m.ID
			}
			accountOffers[m.ID] = label
		}
		if offers == nil {
			offers = accountOffers
			continue
		}
		for id := range offers {
			if _, available := accountOffers[id]; !available {
				delete(offers, id)
			}
		}
	}
	if loading {
		return nil, true, false
	}
	if loadedAccounts == 0 {
		offers = make(map[string]string, len(configured))
		for _, id := range configured {
			offers[id] = id
		}
	}
	options := make([]field.AutoCompleteOption, 0, len(offers))
	for id, label := range offers {
		options = append(options, field.AutoCompleteOption{Value: id, Label: label})
	}
	sort.Slice(options, func(i, j int) bool { return options[i].Value < options[j].Value })
	return options, false, loadedAccounts > 1 && len(options) == 0
}

func (s *workerPageState) modelPicker(a *app, c *ui.Context, configured []string) {
	options, loading, noCommon := s.modelOptions(configured)
	formRow(c, "模型", func(label ui.Element) {
		formFieldStack(c, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					field.AutoComplete(c, &s.model, field.AutoCompleteProps{
						Size: theme.Small, Options: options, Placeholder: "选择或输入模型 ID",
					}).FontSize(labelFontSize).Label("模型").LabelledBy(label)
				})
				if len(s.accounts) > 0 {
					if action.Button(c, "刷新模型", action.ButtonProps{Size: theme.Small}).Disabled(loading).Clicked() {
						s.modelCatalogs = nil
						s.loadModelCatalogs(a)
					}
				}
			})
			if loading {
				formHelp(c, "正在读取模型…")
			}
			if noCommon {
				formHelp(c, "所选账号没有共同列出的模型，可手动输入。")
			}
			if len(s.accounts) == 0 {
				formHelp(c, "选择账号后显示可用模型。")
			}
			for _, id := range s.accounts {
				catalog, loaded := s.modelCatalogs[id]
				if !loaded || catalog.err == nil && len(catalog.models) > 0 {
					continue
				}
				label := id
				for _, account := range a.snapshot.Accounts {
					if account.ID == id && account.Label != "" {
						label = account.Label
						break
					}
				}
				if catalog.err != nil {
					fieldError(c, label+"："+catalog.err.Error())
				} else if len(configured) == 0 {
					formHelp(c, label+"没有返回模型，可手动输入模型 ID。")
				}
			}
		})
	})
}
