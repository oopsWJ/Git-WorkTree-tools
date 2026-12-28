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

func TestTerminalRerunAndBranchConfirmation(t *testing.T) {
	f, dev, remote := environment(t)
	source := f.tree("order")
	tip := advance(t, source, "local")
	t.Chdir(source)
	repo, rows, err := gitrepo.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	svc := gwt.Service{Home: f.home, Repo: repo}
	var model tea.Model
	send := func(msg tea.Msg) tea.Cmd {
		var cmd tea.Cmd
		model, cmd = model.Update(msg)
		return cmd
	}
	key := func(k rune) tea.Cmd { return send(tea.KeyPressMsg{Code: k}) }
	view := func() string { return ansi.Strip(model.View().Content) }
	see := func(items ...string) {
		t.Helper()
		for _, item := range items {
			if !strings.Contains(view(), item) {
				t.Fatalf("没有展示 %q\n%s", item, view())
			}
		}
	}
	for _, action := range []string{"path", "delete"} {
		model = tui.New(t.Context(), svc, rows, tui.Entry{Action: action})
		for _, k := range []rune{'m', 'M', 'p', 'U', 'u', 'c'} {
			if key(k) != nil || strings.Contains(view(), "合并到…") || strings.Contains(view(), "确认更新") {
				t.Fatal(view())
			}
		}
	}
	model = tui.New(t.Context(), svc, rows, tui.Entry{})
	see("删除预检", "更新所选", "刷新本地状态", "帮助")
	key('?')
	see("不访问远端", "确认后运行删除 Hook", "只合并", "合并并推送", "仅推送所选分支")
	key(tea.KeyEscape)
	key('c')
	see("已选 0", "sync-config.ps1", "init-codegraph.ps1")
	key(tea.KeyEnter)
	see("至少一个")
	key('a')
	see("已选 2")
	key('x')
	key(tea.KeySpace)
	key(tea.KeyEnter)
	see("global/sync-config.ps1", "不修改项目设置")
	if strings.Contains(view(), "init-codegraph") {
		t.Fatal(view())
	}
	key(tea.KeyEscape)
	see("已选 1")
	key(tea.KeyEnter)
	if send(tea.KeyPressMsg{Code: 'y', IsRepeat: true}) != nil {
		t.Fatal("长按误执行")
	}
	runHook := key('y')
	if runHook == nil {
		t.Fatal(view())
	}
	send(runHook())
	see("成功执行", "sync-config.ps1")
	if _, err := os.Stat(filepath.Join(f.home, "config.json")); !os.IsNotExist(err) {
		t.Fatal("补跑写入了配置", err)
	}
	key(tea.KeyEscape)
	key('U')
	see("固定获取 master", "不删除、不推送")
	key(tea.KeyEnter)
	key('M')
	see("将 feature/order 合并到…", "合并后推送目标分支到其上游")
	key('/')
	send(tea.PasteMsg{Content: "dev"})
	key(tea.KeyEnter)
	preview := key(tea.KeyEnter)
	if preview == nil || key('y') != nil {
		t.Fatal("检查完成前不能执行")
	}
	send(preview())
	see("将 feature/order 合并到 dev", "central/dev", "确认合并并推送")
	if key(tea.KeyEnter) != nil || git(t, remote, "rev-parse", "dev") == tip {
		t.Fatal("回车应取消")
	}
	key('M')
	key('/')
	send(tea.PasteMsg{Content: "dev"})
	key(tea.KeyEnter)
	send(key(tea.KeyEnter)())
	merge := key('y')
	if merge == nil {
		t.Fatal(view())
	}
	reload := send(merge())
	see("已将 feature/order 合入 dev")
	if git(t, remote, "rev-parse", "dev") != tip || git(t, dev, "rev-parse", "HEAD") != tip {
		t.Fatal("合并目标错误")
	}
	send(reload())
	key(tea.KeyEscape)
	// m 只合并不推送：计划与确认键都应说明结果保留在本地
	key('m')
	see("将 feature/order 合并到…", "合并后不推送")
	key('/')
	send(tea.PasteMsg{Content: "dev"})
	key(tea.KeyEnter)
	send(key(tea.KeyEnter)())
	see("确认合并（不推送）", "合并后不推送")
	key(tea.KeyEscape)
	// p 仅推送所选分支
	key('/')
	send(tea.PasteMsg{Content: "dev"})
	key(tea.KeyEnter)
	push := key('p')
	if push == nil {
		t.Fatal(view())
	}
	send(push())
	see("推送 · dev", "已核对的本地提交")
	pushed := key('y')
	if pushed == nil {
		t.Fatal(view())
	}
	send(send(pushed())())
	see("已与上游一致")
	key(tea.KeyEscape)
	key(tea.KeyEscape)
	key(tea.KeyEscape)
	key('/')
	send(tea.PasteMsg{Content: "dev"})
	key(tea.KeyEnter)
	see("[保护]")
	stale := key('u')
	key(tea.KeyEscape)
	send(stale())
	if strings.Contains(view(), "确认更新") {
		t.Fatal("取消预检后不应打开确认页")
	}
	send(key('u')())
	see("更新所选工作区", "dev", "不推送")
	key(tea.KeyEscape)
	check := key('d')
	if check == nil {
		t.Fatal(view())
	}
	send(check())
	see("禁止删除", "protectedWorktrees")
	if key('y') != nil {
		t.Fatal("误删保护分支")
	}
}
