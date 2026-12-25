package tui

import (
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/hooks"
)

type editor struct {
	stages    []string
	stage     int
	cursor    int
	scripts   map[string][]hooks.Script
	original  config.Config
	selection map[string]config.Selection
}

func (m *Model) edit(first bool) {
	r, err := m.svc.Runner()
	if err != nil {
		m.show("无法加载配置", err.Error())
		return
	}
	e := editor{stages: []string{config.Create, config.Delete}, scripts: map[string][]hooks.Script{}, original: r.Config, selection: maps.Clone(r.Config.Selection)}
	if first {
		e.stages = e.stages[:1]
		m.afterSave = "create"
	}
	for _, stage := range e.stages {
		scripts, err := r.Scripts(stage)
		if err != nil {
			m.show("无法列出 Hook", err.Error())
			return
		}
		for _, s := range scripts {
			if !s.Project {
				e.scripts[stage] = append(e.scripts[stage], s)
			}
		}
	}
	m.mode = hooksMenu
	m.settings = e
}

func (e editor) selected(stage string, name string) bool {
	return e.selection[stage] == nil || slices.Contains(e.selection[stage], strings.ToLower(name))
}

func (m *Model) editKey(key string) tea.Cmd {
	e := &m.settings
	stage := e.stages[e.stage]
	items := e.scripts[stage]
	switch key {
	case "tab", "left", "right":
		e.stage = (e.stage + 1) % len(e.stages)
		e.cursor = 0
	case "a":
		e.selection[stage] = nil
	case "x":
		e.selection[stage] = config.Selection{}
	case "space", " ":
		selected := config.Selection{}
		for i, item := range items {
			if e.selected(stage, item.Name) != (e.cursor == i) {
				selected = append(selected, strings.ToLower(item.Name))
			}
		}
		e.selection[stage] = selected
	case "enter":
		changes := map[string]config.Selection{}
		for _, stage := range e.stages {
			if !e.selection[stage].SameSelection(e.original.Selection[stage]) || m.afterSave == "create" {
				changes[stage] = e.selection[stage]
			}
		}
		if err := e.original.SaveSelections(m.svc.Home, m.svc.Repo.Root, changes); err != nil {
			if m.entry.Action != "" {
				m.failure = err
				return tea.Quit
			}
			m.show("保存失败", err.Error())
			return nil
		}
		if m.afterSave == "create" {
			return m.create()
		}
		if m.entry.Action == "hooks" {
			m.result = "已保存当前项目的全局 Hook 清单"
			return tea.Quit
		}
		m.back()
		m.note = "已保存当前项目的全局 Hook 清单"
	default:
		e.cursor = move(e.cursor, len(items), key, m.pageHeight())
	}
	return nil
}
