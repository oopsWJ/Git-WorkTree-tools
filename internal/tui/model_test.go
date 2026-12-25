package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/tui"
)

func TestKeyboardLayoutAndSafeSelection(t *testing.T) {
	rows := []gitrepo.Worktree{
		{Main: true, Current: true, Branch: "master", Name: "demo", Path: "D:/demo"},
		{Branch: "feature/价格", Name: "价格", Path: "D:/demo-worktrees/价格"},
		{Detached: true, Name: "demo-other", Path: "D:/demo-other"},
	}
	svc := gwt.Service{Home: t.TempDir(), Repo: gitrepo.Repo{Root: "D:/demo"}}
	var m tea.Model = tui.New(t.Context(), svc, rows, tui.Entry{})
	key := func(code rune) tea.Cmd {
		t.Helper()
		msg := tea.KeyPressMsg{Code: code}
		if code >= 32 && code < 0x10ffff && code != 127 {
			msg.Text = string(code)
		}
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		return cmd
	}
	view := func() string { return ansi.Strip(m.View().Content) }
	resize := func(w, h int) {
		t.Helper()
		m, _ = m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > h {
			t.Fatalf("%d 行放不下 %d 行窗口", len(lines), h)
		}
		for _, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Fatalf("宽 %d 溢出 %q", w, l)
			}
		}
	}
	resize(102, 27)
	if cmd := key('d'); cmd != nil || !strings.Contains(view(), "主工作区") {
		t.Fatal(view())
	}
	key('/')
	key('价')
	key(tea.KeyEnter)
	if strings.Contains(view(), "demo-other") || !strings.Contains(view(), "价格") {
		t.Fatal(view())
	}
	resize(64, 16)
	resize(34, 10)
	resize(95, 27)
	if cmd := key('d'); cmd == nil || !strings.Contains(view(), "预检") {
		t.Fatal(view())
	}
	if cmd := key(tea.KeyEnter); cmd != nil {
		t.Fatal("尚未预检不能删除")
	}
	key(tea.KeyEscape)
	key(tea.KeyEscape)
	if !strings.Contains(view(), "demo-other") {
		t.Fatal(view())
	}
	key('n')
	key('q')
	m, _ = m.Update(tea.PasteMsg{Content: "价格"})
	if !strings.Contains(view(), "q价格") {
		t.Fatal(view())
	}
	key(tea.KeyBackspace)
	if strings.Contains(view(), "q价格") {
		t.Fatal(view())
	}
	key(tea.KeyEscape)
	if cmd := key('q'); cmd == nil {
		t.Fatal("q 应退出")
	}
}

func TestDirectCreateAndHookCancellation(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "project")
	svc := gwt.Service{Home: home, Repo: gitrepo.Repo{Root: root}}
	rows := []gitrepo.Worktree{{Main: true, Current: true, Branch: "main", Name: "project", Path: root}}
	for _, entry := range []tui.Entry{{Action: "hooks"}, {Action: "create", Name: "demo", Base: "other"}, {Action: "delete"}} {
		var m tea.Model = tui.New(t.Context(), svc, rows, entry)
		if entry.Action == "create" {
			view := ansi.Strip(m.View().Content)
			if !strings.Contains(view, "on-create") || !strings.Contains(view, "other") || !strings.Contains(view, "demo") {
				t.Fatal(view)
			}
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		if cmd == nil {
			t.Fatalf("直接子命令 %s 取消后应退出", entry.Action)
		}
		if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
			t.Fatal("取消时不应写配置")
		}
	}
}

func TestHookEditorPreservesConcurrentChanges(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "demo")
	svc := gwt.Service{Home: home, Repo: gitrepo.Repo{Root: root}}
	open := func() func(rune) string {
		var m tea.Model = tui.New(t.Context(), svc, nil, tui.Entry{})
		press := func(key rune) string {
			m, _ = m.Update(tea.KeyPressMsg{Code: key})
			return ansi.Strip(m.View().Content)
		}
		press('h')
		return press
	}
	current := func() config.Config {
		cfg, err := config.Load(home, root)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	a, b := open(), open()
	a('x')
	b(tea.KeyTab)
	b('x')
	b(tea.KeyEnter)
	a(tea.KeyEnter)
	if cfg := current(); cfg.Enabled(config.Delete, "cleanup.ps1") || cfg.Enabled(config.Create, "sync-config.ps1") {
		t.Fatal("编辑创建阶段不应恢复另一个终端刚禁用的删除 Hook", cfg.Selection)
	}
	// 同一阶段的编辑冲突不能直接覆盖。保留已落盘版本并明确提示重试。
	a, b = open(), open()
	a('a')
	b(tea.KeySpace)
	b(tea.KeyEnter)
	if view := a(tea.KeyEnter); !strings.Contains(view, "重新打开") {
		t.Fatalf("没有提示重新加载配置\n%s", view)
	}
	if cfg := current(); !cfg.Enabled(config.Create, "sync-config.ps1") || cfg.Enabled(config.Create, "init-codegraph.ps1") {
		t.Fatal("丢失了已保存的选择", cfg.Selection)
	}
}
