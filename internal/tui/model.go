// Package tui 提供工作区终端界面，长耗时任务由 Bubble Tea 命令在界面循环外执行。
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
)

type screen int

const (
	browse screen = iota
	filter
	newName
	chooseBase
	preview
	chooseHooks
	confirmHook
	chooseTarget
	checkingSync
	confirmSync
	confirmUpdate
	hooksMenu
	message
)

type Model struct {
	ctx                  context.Context
	svc                  gwt.Service
	mode                 screen
	width, height        int
	color                bool
	rows                 []gitrepo.Worktree
	selected             int
	selectAfterRefresh   string
	query, previousQuery string
	info                 map[string]gwt.Status
	version              int
	reading              bool
	busy                 string
	note, title, body    string
	scroll               int
	candidate            gitrepo.Worktree
	plan                 gwt.Inspection
	ready                bool
	keep                 bool
	name                 string
	branches             []string
	branchAt             int
	settings             editor
	rerun                rerunPicker
	syncPlan             gitrepo.SyncPlan
	syncKind             string
	syncRequest          int
	afterSave            string
	entry                Entry
	result               string
	failure              error
	branchQuery          string
	typingBranch         bool
}

// 指定 Action 的交互子命令在确认或取消后直接返回调用终端。
type Entry struct{ Action, Name, Base string }

type checked struct {
	version int
	rows    []gitrepo.Worktree
	details []gwt.Status
	err     error
}
type completed struct {
	title, text, path string
	err               error
}
type inspected struct {
	result gwt.Inspection
	err    error
}
type logfile struct {
	tree string
	text string
	err  error
}
type tick struct{}

func New(ctx context.Context, svc gwt.Service, rows []gitrepo.Worktree, entry Entry) Model {
	m := Model{ctx: ctx, svc: svc, rows: rows, width: 96, height: 26, color: os.Getenv("NO_COLOR") == "", entry: entry}
	for i, w := range rows {
		if w.Current {
			m.selected = i
		}
	}
	switch entry.Action {
	case "path":
		m.note = "选择工作区后按 Enter 输出路径"
	case "delete":
		for i, w := range rows {
			if !w.Main && !w.Current {
				m.selected = i
				break
			}
		}
		m.note = "选中工作区，按 Enter 查看删除预检"
	case "create":
		m.mode = newName
		m.name = entry.Name
		if entry.Name != "" {
			// 用户已指定名称时，依然由核心决定挂载、复用还是校验基础分支。
			m.branches = []string{entry.Base}
			m.edit(true)
		}
	case "hooks":
		m.edit(false)
	}
	return m
}

func Run(ctx context.Context, svc gwt.Service, rows []gitrepo.Worktree, entry Entry, in io.Reader, out io.Writer) error {
	done, err := run(ctx, svc, rows, entry, in, out)
	if err == nil && done.result != "" {
		_, err = fmt.Fprintln(out, done.result)
	}
	return err
}

// Pick 只读选择目录。取消时返回零值，调用者可保留当前目录。
func Pick(ctx context.Context, svc gwt.Service, rows []gitrepo.Worktree, in io.Reader, ui io.Writer) (gitrepo.Worktree, error) {
	done, err := run(ctx, svc, rows, Entry{Action: "path"}, in, ui)
	return done.candidate, err
}

func run(ctx context.Context, svc gwt.Service, rows []gitrepo.Worktree, entry Entry, in io.Reader, ui io.Writer) (Model, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := New(runCtx, svc, rows, entry)
	final, err := tea.NewProgram(m, tea.WithContext(runCtx), tea.WithInput(in), tea.WithOutput(ui)).Run()
	if err != nil {
		return Model{}, err
	}
	done := final.(Model)
	return done, done.failure
}

func (m Model) visible() []gitrepo.Worktree {
	if m.query == "" {
		return m.rows
	}
	query := strings.ToLower(m.query)
	var filtered []gitrepo.Worktree
	for _, w := range m.rows {
		if strings.Contains(strings.ToLower(w.Name+" "+w.Branch), query) {
			filtered = append(filtered, w)
		}
	}
	return filtered
}

func (m Model) current() gitrepo.Worktree {
	rows := m.visible()
	if len(rows) == 0 {
		return gitrepo.Worktree{}
	}
	return rows[min(m.selected, len(rows)-1)]
}

func (m Model) Init() tea.Cmd { return tea.Batch(m.read(false), schedule()) }
func schedule() tea.Cmd       { return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tick{} }) }

func (m Model) read(refresh bool) tea.Cmd {
	return func() tea.Msg {
		rows := m.rows
		if refresh {
			var err error
			rows, err = m.svc.Repo.List(m.ctx)
			if err != nil {
				return checked{version: m.version, err: err}
			}
		}
		return checked{version: m.version, rows: rows, details: m.svc.Statuses(m.ctx, rows)}
	}
}
func (m *Model) reload() tea.Cmd {
	m.version++
	m.reading = true
	return m.read(true)
}

func (m *Model) show(title, text string) {
	m.mode = message
	m.title, m.body = title, text
	m.scroll = 0
}
func (m *Model) back() {
	m.mode = browse
	m.ready = false
	m.scroll = 0
	m.note = ""
	m.afterSave = ""
	m.keep = false
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, v.Width), max(1, v.Height)
	case checked:
		if v.version != m.version {
			return m, nil
		}
		m.reading = false
		if v.err != nil {
			m.note = v.err.Error()
			return m, nil
		}
		selectedPath := m.current().Path
		if m.selectAfterRefresh != "" {
			selectedPath = m.selectAfterRefresh
			m.selectAfterRefresh = ""
		}
		m.rows = v.rows
		m.info = map[string]gwt.Status{}
		for _, s := range v.details {
			m.info[s.Tree.Path] = s
		}
		visible := m.visible()
		m.selected = min(m.selected, max(0, len(visible)-1))
		for i, w := range visible {
			if w.Path == selectedPath {
				m.selected = i
			}
		}
	case tick:
		if m.busy == "" && !m.reading && m.mode == browse {
			for _, s := range m.info {
				if s.Index.Active() {
					return m, tea.Batch(m.reload(), schedule())
				}
			}
		}
		return m, schedule()
	case syncChecked:
		if m.mode != checkingSync || m.syncRequest != v.request {
			return m, nil
		}
		if v.err != nil {
			m.show("无法执行分支操作", v.err.Error())
			return m, nil
		}
		m.syncPlan = v.plan
		m.body = v.plan.Text()
		m.mode = confirmSync
	case inspected:
		if m.mode != preview || m.candidate.Path != v.result.Tree.Path {
			return m, nil
		}
		if v.err != nil {
			if m.entry.Action != "" {
				m.failure = v.err
				return m, tea.Quit
			}
			m.show("预检失败", v.err.Error())
			return m, nil
		}
		m.plan = v.result
		m.body = m.plan.Text()
		m.ready = v.result.Blocked == ""
	case logfile:
		if m.mode != message || m.title != "CodeGraph 日志" || m.current().Path != v.tree {
			return m, nil
		}
		if v.err != nil {
			m.body = v.err.Error()
		} else {
			m.body = v.text
		}
		m.scroll = max(0, len(m.detailLines())-m.pageHeight())
	case completed:
		m.busy = ""
		if m.entry.Action != "" {
			m.result, m.failure = v.text, v.err
			return m, tea.Quit
		}
		m.back()
		if v.err != nil {
			m.show("操作未完成", v.err.Error())
		} else {
			m.show(v.title, v.text)
		}
		if v.path != "" {
			m.query = ""
		}
		m.selectAfterRefresh = v.path
		cmd := m.reload()
		return m, cmd
	case tea.PasteMsg:
		if m.busy == "" {
			m.appendText(v.Content)
		}
	case tea.KeyPressMsg:
		cmd := m.key(v)
		return m, cmd
	}
	return m, nil
}

func cleanText(text string) string {
	return strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) {
			return -1
		}
		return ch
	}, ansi.Strip(text))
}
func (m *Model) appendText(s string) {
	switch m.mode {
	case filter:
		m.query += cleanText(s)
		m.selected = 0
	case newName:
		m.name += cleanText(s)
	case chooseBase, chooseTarget:
		if m.typingBranch {
			m.branchQuery += cleanText(s)
			m.branchAt = 0
		}
	}
}

func (m Model) visibleBranches() []string {
	if m.branchQuery == "" {
		return m.branches
	}
	var matches []string
	query := strings.ToLower(m.branchQuery)
	for _, branch := range m.branches {
		if strings.Contains(strings.ToLower(branch), query) {
			matches = append(matches, branch)
		}
	}
	return matches
}

func pop(s string) string {
	chars := []rune(s)
	if len(chars) > 0 {
		chars = chars[:len(chars)-1]
	}
	return string(chars)
}

func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if m.busy != "" {
		return nil
	}
	if key == "ctrl+c" {
		return tea.Quit
	}
	if key == "esc" {
		if m.entry.Action != "" && (m.mode == newName || m.mode == hooksMenu || m.mode == browse && m.query == "" || m.mode == message) {
			return tea.Quit
		}
		switch m.mode {
		case filter:
			m.query = m.previousQuery
			m.selected = 0
		case chooseBase, chooseTarget:
			if m.typingBranch || m.branchQuery != "" {
				m.branchQuery = ""
				m.typingBranch = false
				m.branchAt = 0
				return nil
			}
			if m.mode == chooseTarget {
				m.back()
				return nil
			}
			m.mode = newName
			return nil
		case confirmHook:
			m.mode = chooseHooks
			m.scroll = 0
			return nil
		case browse:
			m.query = ""
			m.selected = 0
		}
		m.back()
		return nil
	}
	switch m.mode {
	case filter, newName:
		switch key {
		case "enter":
			if m.mode == filter {
				m.mode = browse
			} else if strings.TrimSpace(m.name) != "" {
				m.chooseBranch()
			}
		case "backspace", "ctrl+h":
			if m.mode == filter {
				m.query = pop(m.query)
				m.selected = 0
			} else {
				m.name = pop(m.name)
			}
		case "ctrl+u":
			if m.mode == filter {
				m.query = ""
				m.selected = 0
			} else {
				m.name = ""
			}
		default:
			m.appendText(k.Text)
		}
	case chooseBase, chooseTarget:
		if m.typingBranch {
			switch key {
			case "enter":
				m.typingBranch = false
			case "backspace", "ctrl+h":
				m.branchQuery = pop(m.branchQuery)
				m.branchAt = 0
			case "ctrl+u":
				m.branchQuery = ""
				m.branchAt = 0
			default:
				m.appendText(k.Text)
			}
			return nil
		}
		if key == "/" {
			m.typingBranch = true
			return nil
		}
		visible := m.visibleBranches()
		if len(visible) == 0 {
			return nil
		}
		if key == "enter" {
			if m.mode == chooseTarget {
				target, err := gitrepo.CheckedOut(m.rows, visible[m.branchAt])
				if err != nil {
					m.show("无法选择目标", err.Error())
					return nil
				}
				return m.prepareSync(target, m.candidate.Branch, m.syncKind)
			}
			r, err := m.svc.Runner()
			if err != nil {
				m.show("无法加载配置", err.Error())
				return nil
			}
			if r.Config.FirstCreate {
				m.edit(true)
				return nil
			}
			return m.create()
		}
		m.branchAt = move(m.branchAt, len(visible), key, m.pageHeight())
	case hooksMenu:
		return m.editKey(key)
	case chooseHooks:
		m.rerunKey(key)
	case message, preview, checkingSync:
		if key == "q" {
			m.back()
			return nil
		}
		if m.mode == preview && m.ready {
			if key == "b" {
				m.keep = !m.keep
				m.plan.DeleteBranch = !m.keep && m.candidate.Branch != ""
				m.body = m.plan.Text()
			}
			if key == "y" && !k.IsRepeat {
				return m.delete()
			}
		}
		if m.mode == message && key == "enter" {
			m.back()
			return nil
		}
		m.scroll = move(m.scroll, max(1, len(m.detailLines())-m.pageHeight()+1), key, m.pageHeight())
	case confirmUpdate, confirmHook, confirmSync:
		if key == "y" && !k.IsRepeat {
			return m.confirm()
		}
		if key == "n" || key == "q" || key == "enter" {
			m.back()
			return nil
		}
		m.scroll = move(m.scroll, max(1, len(m.detailLines())-m.pageHeight()+1), key, m.pageHeight())
	case browse:
		return m.browseKey(key)
	}
	return nil
}

func move(pos, count int, key string, page int) int {
	switch key {
	case "up", "k":
		pos--
	case "down", "j":
		pos++
	case "pgup":
		pos -= page
	case "pgdown":
		pos += page
	case "home", "g":
		pos = 0
	case "end", "G":
		pos = count - 1
	}
	return max(0, min(pos, count-1))
}

func (m *Model) browseKey(key string) tea.Cmd {
	w := m.current()
	m.note = ""
	if m.entry.Action == "path" {
		switch key {
		case "enter":
			if w.Path == "" {
				return nil
			}
			if w.Bare || w.Prunable {
				m.note = "工作区不可用"
				return nil
			}
			m.candidate = w
			return tea.Quit
		case "?":
			m.show("路径选择", "↑ ↓ / j k   选择工作区\n/   搜索名称或分支\ni   查看详情\nEnter   输出路径并退出\nEsc / q   取消")
			return nil
		case "n", "h", "c", "d", "u", "U", "m", "M", "p":
			m.note = "路径选择器只供浏览，按 Enter 确认"
			return nil
		}
	}
	if m.entry.Action == "delete" && (key == "n" || key == "h" || key == "c" || key == "u" || key == "U" || key == "m" || key == "M" || key == "p") {
		return nil
	}
	if key == "enter" && m.entry.Action == "delete" {
		key = "d"
	}
	switch key {
	case "q":
		return tea.Quit
	case "?":
		m.show("快捷键", help)
	case "/":
		m.previousQuery = m.query
		m.mode = filter
	case "r":
		m.note = "刷新本地列表、变更和索引状态，不拉取代码"
		return m.reload()
	case "n":
		m.name = ""
		m.mode = newName
	case "h":
		m.edit(false)
	case "u":
		if w.Path != "" {
			return m.prepareSync(w, "", gitrepo.UpdateOnly)
		}
	case "m":
		m.chooseMerge(w, gitrepo.MergeOnly)
	case "M":
		m.chooseMerge(w, gitrepo.MergePush)
	case "p":
		if w.Path != "" {
			return m.prepareSync(w, "", gitrepo.PushOnly)
		}
	case "U":
		m.show("更新 master", "固定获取 master 的上游，与选中行无关。\n仅快进本地 master，已检出时也会更新该目录的文件。\n列出本地 master 已包含的工作区，不删除、不推送。")
		m.mode = confirmUpdate
	case "enter", "i":
		if w.Path == "" {
			return nil
		}
		s := m.info[w.Path]
		protection := ""
		if s.Protected {
			protection = "受保护，禁止删除\n"
		}
		m.show("工作区详情", w.Path+"\n"+branchName(w)+"  "+w.Head+"\n"+protection+changeText(s)+"  ·  本地 master "+mergedText(s)+"\n"+s.Problem+"\n"+gwt.IndexText(s.Index))
	case "l":
		if w.Path == "" {
			return nil
		}
		m.show("CodeGraph 日志", "正在读取…")
		svc := m.svc
		return func() tea.Msg { text, err := svc.Logs(w); return logfile{w.Path, text, err} }
	case "c", "d":
		if w.Path == "" {
			return nil
		}
		if w.Main || w.Bare {
			m.note = "主工作区受保护"
			return nil
		}
		m.candidate = w
		if key == "c" {
			m.pickHooks()
			return nil
		}
		m.mode = preview
		m.plan = gwt.Inspection{}
		m.body = "只读检查分支、文件和后台任务，不执行删除 Hook，不删除任何内容…"
		m.ready = false
		svc, ctx := m.svc, m.ctx
		return func() tea.Msg { p, err := svc.Inspect(ctx, w); return inspected{p, err} }
	default:
		m.selected = move(m.selected, len(m.visible()), key, m.pageHeight())
	}
	return nil
}

func (m *Model) chooseBranch() {
	branches, err := m.svc.Repo.Branches(m.ctx)
	if err != nil {
		m.show("无法加载分支", err.Error())
		return
	}
	if len(branches) == 0 {
		m.show("没有本地分支", "请先在主仓库中创建首个提交。")
		return
	}
	cfg, err := config.Load(m.svc.Home, m.svc.Repo.Root)
	if err != nil {
		m.show("无法加载配置", err.Error())
		return
	}
	m.mode = chooseBase
	m.branches = branches
	m.branchQuery = ""
	m.typingBranch = false
	if m.entry.Base != "" {
		cfg.Base = m.entry.Base
	}
	// 只改变光标初始位置，实际创建仍需确认所选分支。
	m.branchAt = slices.Index(branches, cfg.Base)
	if m.branchAt < 0 {
		m.branchAt = max(0, slices.Index(branches, "main"))
	}
}

func finish(op gwt.Operation, err error, action string) tea.Msg {
	text := op.Text(action)
	if len(op.Warnings) > 0 {
		text += "\n警告\n" + strings.Join(op.Warnings, "\n")
	}
	result := completed{title: "操作完成", text: text, err: err}
	if action == "create" && err == nil {
		result.path = op.Tree.Path
	}
	return result
}
func (m *Model) create() tea.Cmd {
	m.busy = "正在创建或复用工作区"
	svc, ctx, name, base := m.svc, m.ctx, m.name, m.visibleBranches()[m.branchAt]
	return func() tea.Msg { op, err := svc.Create(ctx, name, base); return finish(op, err, "create") }
}
func (m *Model) delete() tea.Cmd {
	m.busy = "正在执行删除前检查和归档"
	svc, ctx, plan := m.svc, m.ctx, m.plan
	return func() tea.Msg { op, err := svc.ConfirmDelete(ctx, plan); return finish(op, err, "delete") }
}
func (m *Model) confirm() tea.Cmd {
	svc, ctx, w := m.svc, m.ctx, m.candidate
	if m.mode == confirmHook {
		m.busy = "正在补跑创建 Hook"
		ids := m.rerun.ids()
		return func() tea.Msg { op, err := svc.Hook(ctx, w, config.Create, ids...); return finish(op, err, "hook") }
	}
	if m.mode == confirmSync {
		plan := m.syncPlan
		m.busy = "正在更新 " + plan.Target.Branch
		if plan.Source != nil {
			source := plan.Source.Branch
			if plan.Kind == gitrepo.MergePush {
				m.busy = "正在更新、合并并推送 " + plan.Target.Branch
			} else {
				m.busy = "正在将 " + source + " 合并到 " + plan.Target.Branch
			}
		}
		if plan.Kind == gitrepo.PushOnly {
			m.busy = "正在推送 " + plan.Target.Branch
		}
		return func() tea.Msg {
			result, err := svc.Sync(ctx, plan)
			return completed{title: "分支操作完成", text: result.Summary(), err: err}
		}
	}
	m.busy = "正在检查 master 上游"
	return func() tea.Msg {
		result, err := svc.Repo.UpdateMaster(ctx)
		return completed{title: "更新 master", text: result.Summary(), err: err}
	}
}

func (m Model) pageHeight() int { return max(1, m.height-7) }
func (m Model) detailLines() []string {
	text := strings.ReplaceAll(ansi.Strip(m.body), "\r", "")
	lines := strings.Split(text, "\n")
	for i, v := range lines {
		lines[i] = cleanText(v)
	}
	return strings.Split(ansi.Hardwrap(strings.Join(lines, "\n"), max(1, m.width-5), true), "\n")
}

func (m Model) counter() string {
	n := len(m.visible())
	return fmt.Sprintf("%d / %d", min(m.selected+1, n), n)
}
