package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
)

const (
	accent   = "1;36"
	quiet    = "2"
	selected = "1;7"
	warning  = "1;33"
	danger   = "1;31"
)

func (m Model) style(code, s string) string {
	if !m.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func col(value string, width int) string {
	s := ansi.Truncate(cleanText(value), width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func branchName(w gitrepo.Worktree) string {
	if w.Bare {
		return "(bare)"
	}
	if w.Detached {
		return "(detached)"
	}
	return w.Branch
}

func changeText(s gwt.Status) string {
	switch {
	case s.Tree.Path == "":
		return "检查中"
	case s.Tree.Prunable:
		return "失效"
	case s.Tree.Locked:
		return "已锁定"
	case s.Problem != "":
		return "状态未知"
	case !s.Changes.Dirty():
		return "干净"
	}
	return fmt.Sprintf("+%d ~%d ?%d", s.Changes.Staged, s.Changes.Modified, s.Changes.Untracked)
}
func mergedText(s gwt.Status) string {
	if s.Tree.Branch == "master" {
		return "基准"
	}
	if s.Included == nil {
		return "—"
	}
	if *s.Included {
		return "已包含"
	}
	return "未包含"
}
func indexLabel(s gwt.Status) string {
	if s.Index.Mode == "snapshot-sync" && s.Index.Active() {
		return "同步中"
	}
	switch s.Index.Status {
	case "queued":
		return "排队"
	case "running":
		return "构建中"
	case "failed":
		return "失败"
	case "completed":
		return "就绪"
	case "interrupted":
		return "中断"
	}
	return "—"
}

func (m Model) listRows() []string {
	rows := m.visible()
	body := []string{}
	if len(rows) == 0 {
		return []string{"  没有匹配的工作区"}
	}
	w := m.width
	wide := w >= 88
	maxRows := max(1, m.pageHeight()-2)
	start := max(0, min(m.selected-maxRows/2, len(rows)-maxRows))
	format := func(name, branch, changes, inMaster, index string) string {
		if wide {
			nw := min(27, w/4)
			return col(name, nw) + col(branch, w-nw-43) + col(changes, 15) + col(inMaster, 11) + col(index, 10)
		}
		if w >= 59 {
			return col(branch, w-41) + col(changes, 14) + col(inMaster, 10) + col(index, 10)
		}
		if w >= 39 {
			return col(branch, w-19) + col(changes, 13)
		}
		return col(branch, max(1, w-6))
	}
	body = append(body, m.style(quiet, "    "+format("工作区", "分支", "本地变更", "master", "CodeGraph")))
	for i := start; i < min(len(rows), start+maxRows); i++ {
		t := rows[i]
		s := m.info[t.Path]
		name := t.Name
		if t.Main {
			name = "主 · " + name
		}
		branch := branchName(t)
		if t.Detached && !wide {
			branch = t.Name + " (detached)"
		}
		if s.Protected && !t.Main {
			branch = "[保护] " + branch
		}
		label := format(name, branch, changeText(s), mergedText(s), indexLabel(s))
		pointer := "  "
		if t.Current {
			pointer = "* "
		}
		line := "  " + pointer + label
		if i == m.selected {
			line = m.style(selected, "› "+pointer+label)
		}
		body = append(body, line)
	}
	cur := m.current()
	body = append(body, "", m.style(accent, "  "+cleanText(cur.Path)))
	if s, found := m.info[cur.Path]; found {
		text := fmt.Sprintf("  暂存 %d   修改 %d   未跟踪 %d   ·   master %s   ·   索引 %s", s.Changes.Staged, s.Changes.Modified, s.Changes.Untracked, mergedText(s), indexLabel(s))
		if s.Problem != "" {
			text = "  " + cleanText(s.Problem)
		}
		body = append(body, m.style(quiet, text))
	}
	return body
}

func (m Model) menu(items []string, at int) []string {
	var lines []string
	height := max(1, m.pageHeight()-1)
	start := max(0, min(at-height/2, len(items)-height))
	for i := start; i < min(len(items), start+height); i++ {
		line := "    " + cleanText(items[i])
		if at == i {
			line = m.style(selected, "  › "+cleanText(items[i])+" ")
		}
		lines = append(lines, line)
	}
	return lines
}

func (m Model) content() (title string, body []string, info, keys string) {
	if m.busy != "" {
		return "执行中", []string{"  " + m.busy + "…"}, "操作完成后将刷新列表", ""
	}
	switch m.mode {
	case newName:
		return "新建工作区", []string{"  工作区名称", "  " + m.style(accent, cleanText(m.name)+"▏"), "", "  若同名工作区已存在，会复用并补跑创建 Hook。"}, "", "Enter  选择基础分支    Esc  取消"
	case chooseBase, chooseTarget:
		branches := m.visibleBranches()
		body = m.menu(branches, m.branchAt)
		if len(branches) == 0 {
			body = []string{"  没有匹配的分支，Esc 清除搜索"}
		}
		info = "已有分支将直接挂载"
		keys = "↑↓  选择   /  搜索   Enter  继续   Esc  返回"
		title = "选择基础分支 · " + m.name
		if m.mode == chooseTarget {
			title = "将 " + m.candidate.Branch + " 合并到…（选择目标分支）"
			after := "合并后不推送，需要发布时再按 p"
			if m.syncKind == gitrepo.MergePush {
				after = "合并后推送目标分支到其上游"
			}
			info = "来源的提交进入目标，" + m.candidate.Branch + " 本身不变；" + after + "。Enter 先看计划"
		}
		if m.branchQuery != "" || m.typingBranch {
			info = "搜索  " + m.branchQuery
		}
		if m.typingBranch {
			info += "▏"
			keys = "Enter  应用筛选    Esc  清除搜索"
		}
		return title, body, cleanText(info), keys
	case chooseHooks:
		var entries []string
		for i, s := range m.rerun.scripts {
			box, scope := "[ ] ", "全局 "
			if m.rerun.checked[i] {
				box = "[x] "
			}
			if s.Project {
				scope = "项目 "
			}
			desc := "  执行 PowerShell 脚本"
			if s.Path == "" {
				switch s.Name {
				case "sync-config.ps1":
					desc = "  补齐配置链接和文件"
				case "init-codegraph.ps1":
					desc = "  调度后台索引"
				}
			}
			entries = append(entries, box+scope+s.Name+desc)
		}
		info = fmt.Sprintf("已选 %d 项，仅本次生效，不修改设置", len(m.rerun.ids()))
		if m.note != "" {
			info = m.note
		}
		return "补跑创建 Hook · " + m.candidate.Name, m.menu(entries, m.rerun.cursor), info, "空格 勾选  a 全选  x 清空  Enter 看计划  Esc 取消"
	case hooksMenu:
		e := m.settings
		stage := e.stages[e.stage]
		title = "全局 Hook · " + stage
		if m.afterSave == "create" {
			title = "首次创建 · " + stage + " · " + m.name
			if bs := m.visibleBranches(); len(bs) > 0 && bs[m.branchAt] != "" {
				title += " ← " + bs[m.branchAt]
			}
		}
		if e.selection[stage] == nil {
			title += " · all"
		}
		var entries []string
		for _, s := range e.scripts[stage] {
			box := "[ ] "
			if e.selected(stage, s.Name) {
				box = "[x] "
			}
			kind := "Go"
			if s.Path != "" {
				kind = "PowerShell"
			}
			entries = append(entries, box+col(s.Name, 28)+"  "+kind)
		}
		info = "all 包含未来新增脚本，项目脚本不受这份清单影响"
		if stage == "on-delete" && !e.selected(stage, "backup-files.ps1") {
			info = m.style(warning, "已关闭默认文件备份，请先确认自定义归档策略")
		}
		keys = "空格  切换   a  全部   x  清空   Enter  保存   Esc  取消"
		if len(e.stages) > 1 {
			keys = "Tab  阶段   " + keys
		}
		return title, m.menu(entries, e.cursor), info, keys
	case preview, message, checkingSync, confirmHook, confirmSync, confirmUpdate:
		title = m.title
		keys = "↑↓ / PgUp PgDn  滚动   Esc  返回"
		lines := m.detailLines()
		start := min(m.scroll, max(0, len(lines)-m.pageHeight()))
		body = make([]string, 0, m.pageHeight())
		for _, line := range lines[start:min(len(lines), start+m.pageHeight())] {
			body = append(body, "  "+line)
		}
		if len(lines) > m.pageHeight() {
			info = fmt.Sprintf("第 %d 至 %d 行，共 %d 行", start+1, start+len(body), len(lines))
		}
		switch m.mode {
		case confirmHook:
			keys = "y 执行所选脚本   Esc 返回勾选   Enter 取消"
		case confirmSync, confirmUpdate:
			keys = "y 确认更新   Enter / Esc 取消   ↑↓ 滚动"
			if m.mode == confirmSync && m.syncPlan.Source != nil {
				keys = "y 确认合并（不推送）   Enter / Esc 取消   ↑↓ 滚动"
				info = "合并结果保留在 " + cleanText(m.syncPlan.Target.Branch) + " 本地分支，需要发布时按 p"
				if m.syncPlan.Kind == gitrepo.MergePush {
					keys = "y 确认合并并推送   Enter / Esc 取消   ↑↓ 滚动"
					info = m.style(warning, "将写入远端 "+cleanText(m.syncPlan.Upstream.Remote+" "+m.syncPlan.Upstream.Ref))
				}
			}
			if m.mode == confirmSync && m.syncPlan.Kind == gitrepo.PushOnly {
				keys = "y 确认推送   Enter / Esc 取消   ↑↓ 滚动"
				info = m.style(warning, "将写入远端 "+cleanText(m.syncPlan.Upstream.Remote+" "+m.syncPlan.Upstream.Ref))
			}
		case preview:
			title = "删除预检（只读） · " + m.candidate.Name
			if m.plan.Blocked != "" {
				info = m.style(warning, "禁止删除  "+cleanText(m.plan.Blocked))
			}
			if m.ready {
				info = "将强制移除工作区和分支，未备份的改动会丢失"
				if m.keep || m.candidate.Branch == "" {
					info = "将强制移除工作区，保留分支，未备份的改动会丢失"
				}
				info = m.style(danger, info)
				keys = "y  确认删除   b  切换保留分支   Esc  取消"
			}
		}
		return
	default:
		title = "工作区   " + m.counter()
		keys = "↑↓ 选择  / 搜索  i 详情  n 新建  d 删除预检  h Hook设置  c 选跑Hook  l 日志  ? 帮助  q 退出"
		info = m.note
		if m.width < 96 {
			keys = "↑↓ 选择  / 搜索  n 新建  d 删除预检  c 选跑Hook  ? 帮助  q 退出"
		}
		if m.width < 66 {
			keys = "? 帮助  d 删除预检  c 选跑Hook  q 退出"
		}
		if m.entry.Action == "path" {
			title = "选择路径   " + m.counter()
			keys = "↑↓  选择   /  搜索   Enter  输出路径   Esc  取消"
		}
		if m.entry.Action == "delete" {
			keys = "↑↓  选择   /  搜索   Enter  删除预检（只读）   Esc  取消"
		}
		if m.mode == filter || m.query != "" {
			info = "搜索  " + cleanText(m.query)
		}
		if m.mode == filter {
			info += "▏"
			keys = "Enter  应用   Esc  取消"
		}
		if m.reading && info == "" {
			info = "正在刷新…"
		}
		if info == "" {
			info = "* 当前工作区    + 已暂存   ~ 已修改   ? 未跟踪"
			if m.entry.Action == "" {
				info = "u 更新所选（仅快进）  m 只合并  M 合并并推送  p 推送  U 更新master  r 刷新本地状态"
				if m.width < 70 {
					info = "u 更新  m 合并  M 合并推送  p 推送  r 刷新"
				}
			}
		}
		return title, m.listRows(), info, keys
	}
}

func (m Model) View() tea.View {
	title, body, note, help := m.content()
	rule := m.style(quiet, strings.Repeat("─", max(1, m.width-2)))
	heading := " " + m.style(accent, "GWT") + "   " + cleanText(filepath.Base(m.svc.Repo.Root)) + "   " + cleanText(title)
	rows := []string{heading, " " + rule}
	bodyHeight := max(1, m.height-5)
	rows = append(rows, body[:min(bodyHeight, len(body))]...)
	for len(rows) < bodyHeight+2 {
		rows = append(rows, "")
	}
	rows = append(rows, "  "+note, " "+rule, "  "+help)
	for i, row := range rows {
		rows[i] = ansi.Truncate(row, max(1, m.width-1), "…")
	}
	view := tea.NewView(strings.Join(rows[:min(m.height, len(rows))], "\n"))
	view.AltScreen = true
	return view
}
