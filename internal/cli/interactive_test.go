package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/tui"
)

func TestTerminalLifecycle(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":["sync-config.ps1"]}`)
	git(t, f.repo, "branch", "other")
	git(t, f.repo, "branch", "dev")
	git(t, f.repo, "switch", "dev")
	base := advance(t, f.repo, "dev only")
	git(t, f.repo, "switch", "master")
	repo, rows, err := gitrepo.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	svc := gwt.Service{Repo: repo, Home: f.home}
	var model tea.Model = tui.New(t.Context(), svc, rows, tui.Entry{})
	send := func(msg tea.Msg) tea.Cmd {
		var cmd tea.Cmd
		model, cmd = model.Update(msg)
		return cmd
	}
	send(tea.WindowSizeMsg{Width: 114, Height: 31})
	key := func(k rune) tea.Cmd {
		press := tea.KeyPressMsg{Code: k}
		if k < 128 && k >= 32 {
			press.Text = string(k)
		}
		return send(press)
	}
	text := func() string { return ansi.Strip(model.View().Content) }
	key('n')
	send(tea.PasteMsg{Content: "one"})
	key(tea.KeyEnter)
	key('/')
	key('e')
	key('v')
	if strings.Contains(text(), "other") || !strings.Contains(text(), "dev") {
		t.Fatal(text())
	}
	if cmd := key(tea.KeyEnter); cmd != nil {
		t.Fatal("查找分支尚未确认时执行创建")
	}
	create := key(tea.KeyEnter)
	if create == nil {
		t.Fatal(text())
	}
	reload := send(create())
	if reload == nil || !strings.Contains(text(), "已创建") {
		t.Fatal(text())
	}
	send(reload())
	if git(t, f.tree("one"), "rev-parse", "HEAD") != base {
		t.Fatal("未使用所选基础分支")
	}
	key(tea.KeyEscape)
	write(t, filepath.Join(f.tree("one"), "docs", "new.md"), "test")
	preview := key('d')
	if preview == nil {
		t.Fatal(text())
	}
	send(preview())
	if !strings.Contains(text(), "将删除本地分支") {
		t.Fatal(text())
	}
	key('b')
	if !strings.Contains(text(), "将保留本地分支") {
		t.Fatal(text())
	}
	if cmd := key(tea.KeyEnter); cmd != nil {
		t.Fatal("回车不应确认删除")
	}
	// 在用户核对删除预检时，另一个终端可能刚好禁用了备份。
	f.configure(t, `{"on-create":["sync-config.ps1"],"on-delete":[]}`)
	stale := key('y')
	if stale == nil {
		t.Fatal(text())
	}
	retry := send(stale())
	if retry == nil || !strings.Contains(text(), "重新预检") {
		t.Fatalf("配置已变化仍执行删除\n%s", text())
	}
	if _, err := os.Stat(filepath.Join(f.tree("one"), "docs", "new.md")); err != nil {
		t.Fatal("应保留源文档", err)
	}
	send(retry())
	f.configure(t, `{"on-create":["sync-config.ps1"]}`)
	key(tea.KeyEscape)
	send(key('d')())
	key('b')
	// 未跟踪条目数量没变，但从一个目录换成另一个时也要重新确认。
	empty := filepath.Join(f.tree("one"), "docs")
	if err := os.Rename(empty, filepath.Join(f.tree("one"), "drafts")); err != nil {
		t.Fatal(err)
	}
	next := send(key('y')())
	if !strings.Contains(text(), "重新预检") {
		t.Fatal(text())
	}
	if err := os.Rename(filepath.Join(f.tree("one"), "drafts"), empty); err != nil {
		t.Fatal(err)
	}
	send(next())
	key(tea.KeyEscape)
	send(key('d')())
	key('b')
	remove := key('y')
	if remove == nil {
		t.Fatal(text())
	}
	send(remove())
	if !strings.Contains(text(), "已移除工作区") {
		t.Fatal(text())
	}
	if _, err := os.Stat(f.tree("one")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if git(t, f.repo, "branch", "--list", "feature/one") == "" {
		t.Fatal("应保留分支")
	}
	if data, _ := os.ReadFile(filepath.Join(f.repo, "docs", "local", "new.md")); string(data) != "test" {
		t.Fatal("未归档")
	}
}

func TestMissingDefaultBranchSuggestsMain(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[]}`)
	git(t, f.repo, "branch", "-m", "main")
	git(t, f.repo, "branch", "aaa")
	if _, _, err := command(t, "create", "new"); err == nil || !strings.Contains(err.Error(), "-b main") {
		t.Fatalf("默认分支不存在时应提示指定 main，实际 %v", err)
	}
	if _, err := os.Stat(f.tree("new")); !os.IsNotExist(err) {
		t.Fatal("不应自动切换基础分支")
	}
	repo, rows, err := gitrepo.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var m tea.Model = tui.New(t.Context(), gwt.Service{Home: f.home, Repo: repo}, rows, tui.Entry{Action: "create"})
	m, _ = m.Update(tea.PasteMsg{Content: "new"})
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "› main") {
		t.Fatalf("默认分支缺失时手动选择应定位 main\n%s", view)
	}
	if out := run(t, "create", "new", "-b", "main"); !strings.Contains(out, "feature/new") {
		t.Fatal(out)
	}
}
