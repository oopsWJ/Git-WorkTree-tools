package tui

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/hooks"
)

const help = `浏览与查询 · 不拉取代码
↑↓ / j k   选择工作区，/ 搜索，Esc 取消，q 退出
Enter / i  查看目录、分支、提交、变更和索引状态
r          重读本地工作区、Git 状态和索引，不访问远端
l          读取所选工作区的 CodeGraph 日志末尾

工作区操作 · 下列操作会先展示计划，y 才执行
d  删除预检。检查变更、保护、备份和删除 Hook。b 切换保留本地分支。
   确认后运行删除 Hook、强制移除目录，默认删除本地分支，未备份文件会丢失。
c  勾选本次要补跑的创建 Hook。只执行选中项，不保存清单。
u  更新所选工作区。获取其上游并仅快进本地分支，不推送。
U  固定更新 master 并列出已合入的分支，不清理、不推送。
m  只合并：将所选分支（来源）合并到之后选择的目标分支，不推送。
   语义同 IDEA 的"将 'X' 合并到 'Y'"：来源的提交进入目标，来源分支保持不变。
   例：光标停在 feature/order 时按 m 并选择 dev，即把 feature/order 合并到 dev，
   feature/order 本身不变，dev 保留在本地，需要发布时再按 p 推送。
M  合并并推送：同 m，但合并成功后把目标分支推送到其上游远端。
p  仅推送所选分支：获取上游后，本地领先才推送已核对的提交；
   落后或分叉时停止，不强推。
   合并、更新、推送遇到无法安全执行的情况（冲突、已暂存未提交、分叉或推送失败）
   即停止，保留现场供手动处理。

创建与设置
n  选择基础分支后创建或复用工作区，并执行创建 Hook。
h  编辑项目的全局 Hook 清单，Enter 保存，影响后续创建和删除。`

func (m *Model) chooseMerge(w gitrepo.Worktree, kind string) {
	if w.Branch == "" || w.Bare || w.Prunable {
		m.note = "请先选中有效的来源分支"
		return
	}
	m.branches = nil
	for _, other := range m.rows {
		if other.Branch != "" && other.Branch != w.Branch && !other.Bare && !other.Prunable {
			m.branches = append(m.branches, other.Branch)
		}
	}
	if len(m.branches) == 0 {
		m.show("没有可选的目标分支", "请先在另一个工作区检出目标分支。")
		return
	}
	m.candidate = w
	m.syncKind = kind
	m.branchAt, m.branchQuery, m.typingBranch = 0, "", false
	m.mode = chooseTarget
}

type syncChecked struct {
	request int
	plan    gitrepo.SyncPlan
	err     error
}

func (m *Model) prepareSync(target gitrepo.Worktree, source, kind string) tea.Cmd {
	title := "更新所选工作区 · " + target.Branch
	switch kind {
	case gitrepo.MergeOnly:
		title = "合并 · 将 " + source + " 合并到 " + target.Branch
	case gitrepo.MergePush:
		title = "合并并推送 · 将 " + source + " 合并到 " + target.Branch
	case gitrepo.PushOnly:
		title = "推送 · " + target.Branch
	}
	m.show(title, "正在检查本地分支、工作区和上游配置，尚未访问远端…")
	m.mode = checkingSync
	m.syncRequest++
	request, repo, ctx, rows, from := m.syncRequest, m.svc.Repo, m.ctx, m.rows, m.candidate
	return func() tea.Msg {
		plan, err := repo.Plan(ctx, rows, target, source, kind)
		if err == nil && source != "" && (plan.Source.Path != from.Path || plan.Source.Head != from.Head) {
			err = errors.New("来源已变化，请刷新列表后重新选择来源")
		}
		if err == nil {
			err = repo.CheckSync(ctx, plan)
		}
		return syncChecked{request, plan, err}
	}
}

type rerunPicker struct {
	scripts []hooks.Script
	checked []bool
	cursor  int
}

func (p rerunPicker) ids() []string {
	ids := []string{}
	for i, s := range p.scripts {
		if p.checked[i] {
			ids = append(ids, s.ID())
		}
	}
	return ids
}

func (m *Model) pickHooks() {
	r, err := m.svc.Runner()
	if err != nil {
		m.show("无法加载配置", err.Error())
		return
	}
	scripts, err := r.Scripts(config.Create)
	if err != nil {
		m.show("无法加载创建 Hook", err.Error())
		return
	}
	p := rerunPicker{}
	for _, s := range scripts {
		if s.Enabled {
			p.scripts = append(p.scripts, s)
			p.checked = append(p.checked, false)
		}
	}
	if len(p.scripts) == 0 {
		m.show("没有可补跑的创建 Hook", "可在列表按 h 启用全局创建 Hook。")
		return
	}
	m.mode, m.rerun = chooseHooks, p
}

func (m *Model) rerunKey(key string) {
	p := &m.rerun
	m.note = ""
	switch key {
	case "space", " ":
		p.checked[p.cursor] = !p.checked[p.cursor]
	case "a", "x":
		for i := range p.checked {
			p.checked[i] = key == "a"
		}
	case "enter":
		ids := p.ids()
		if len(ids) == 0 {
			m.note = "请先按空格选择至少一个脚本"
			return
		}
		m.show("确认补跑创建 Hook", m.candidate.Path+"\n"+branchName(m.candidate)+"\n仅执行以下脚本，不修改项目设置。\n"+strings.Join(ids, "\n"))
		m.mode = confirmHook
	default:
		p.cursor = move(p.cursor, len(p.scripts), key, m.pageHeight())
	}
}
