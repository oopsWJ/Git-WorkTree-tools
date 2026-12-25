package gwt

import (
	"fmt"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

func IndexText(s jobs.State) string {
	lines := []string{"CodeGraph  " + s.Status + " " + s.Mode}
	for _, item := range []string{s.Message, s.Log, s.Stderr, s.SyncLog} {
		if item != "" {
			lines = append(lines, item)
		}
	}
	return strings.Join(lines, "\n")
}

func (i Inspection) Text() string {
	included := "未知"
	if i.Included != nil {
		if *i.Included {
			included = "已包含"
		} else {
			included = "未包含"
		}
	}
	lines := []string{
		i.Tree.Path + "  " + i.Tree.Branch,
		fmt.Sprintf("已暂存 %d · 已修改 %d · 未跟踪 %d · 本地 master %s", i.Changes.Staged, i.Changes.Modified, i.Changes.Untracked, included),
		IndexText(i.Index),
	}
	if i.Blocked != "" {
		return strings.Join(append(lines, "禁止删除  "+i.Blocked), "\n")
	}
	if !i.Tree.Main {
		lines = append(lines, "只读预检，未执行 Hook。实际删除时先运行删除 Hook，再强制移除目录。")
		if i.DeleteBranch {
			lines = append(lines, "将删除本地分支  "+i.Tree.Branch)
		} else if i.Tree.Branch != "" {
			lines = append(lines, "将保留本地分支  "+i.Tree.Branch)
		}
		lines = append(lines, "删除前 Hook  "+strings.Join(i.Scripts, " → "))
		if len(i.Backups) == 0 {
			lines = append(lines, "没有启用内置文件备份，请核对自定义 Hook。")
		}
		for _, b := range i.Backups {
			lines = append(lines, "计划备份  "+b.Source+" → "+b.Target)
		}
		lines = append(lines, "强制删除会丢失未备份的本地文件、忽略文件和仅存于暂存区的版本。")
	}
	return strings.Join(lines, "\n")
}
func (op Operation) Text(action string) string {
	lines := append([]string{}, op.Output...)
	for _, path := range op.Archives {
		lines = append(lines, "已归档  "+path)
	}
	msg := "已创建"
	switch {
	case action == "hook":
		msg = "未成功执行任何 Hook"
		if len(op.Executed) > 0 {
			msg = "已执行 Hook"
			lines = append(lines, "成功执行  "+strings.Join(op.Executed, " → "))
		}
	case op.Removed:
		msg = "已移除工作区"
	case op.Reused:
		msg = "已复用"
	}
	lines = append(lines, msg+"  "+op.Tree.Path+"  "+op.Tree.Branch)
	if op.BranchDeleted {
		lines = append(lines, "已删除分支  "+op.Tree.Branch)
	}
	return strings.Join(lines, "\n")
}
