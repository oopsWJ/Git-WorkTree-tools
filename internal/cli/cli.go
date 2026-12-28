// Package cli 将命令行参数映射到 GWT 操作，机器输出与交互界面相互独立。
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/config"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/hooks"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/tui"
)

func terminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}

func Run(ctx context.Context, args []string, in io.Reader, out, diag io.Writer) error {
	if len(args) > 0 && slices.Contains([]string{"help", "--help", "-h"}, args[0]) {
		_, err := fmt.Fprintln(out, helpText)
		return err
	}
	repo, rows, err := gitrepo.Discover(ctx)
	if err != nil {
		return err
	}
	jsonMode := slices.Contains(args, "--json")
	interactive := !jsonMode && terminal(in) && terminal(out)
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--json" })
	if len(args) == 0 {
		if interactive {
			args = []string{"tui"}
		} else {
			args = []string{"ls"}
		}
	}
	home, err := config.Home()
	if err != nil {
		return err
	}
	service := gwt.Service{Repo: repo, Home: home}
	action := strings.ToLower(args[0])
	if action == "hooks" && len(args) > 1 && args[1] == "run" {
		action = "hook"
		args = args[1:]
	}
	if action == "run-hook" || action == "run-hooks" {
		action = "hook"
	}
	if action == "codegraph" {
		if len(args) < 2 || args[1] != "status" {
			return fmt.Errorf("用法 gwt codegraph status [name]")
		}
		args = args[1:]
	}
	switch action {
	case "path":
		return printPath(ctx, service, rows, args[1:], jsonMode, in, out, diag)
	case "tui":
		if len(args) != 1 || !interactive {
			return fmt.Errorf("gwt tui 需要交互式终端，管道中请使用 gwt ls --json")
		}
		return tui.Run(ctx, service, rows, tui.Entry{}, in, out)
	case "hooks":
		if len(args) != 1 {
			return fmt.Errorf("用法 gwt hooks [--json] 或 gwt hooks run [name] [-s <stage>]")
		}
		if interactive {
			return tui.Run(ctx, service, rows, tui.Entry{Action: "hooks"}, in, out)
		}
		r, err := service.Runner()
		if err != nil {
			return err
		}
		stages := map[string][]hooks.Script{}
		for _, stage := range []string{config.Create, config.Delete} {
			scripts, err := r.Scripts(stage)
			if err != nil {
				return err
			}
			stages[stage] = scripts
			if !jsonMode {
				fmt.Fprintln(out, stage)
				for _, s := range scripts {
					mark := "[ ]"
					if s.Enabled {
						mark = "[x]"
					}
					source := "内置"
					if s.Path != "" {
						source = s.Path
					}
					fmt.Fprintln(out, " ", mark, s.Name, source)
				}
			}
		}
		if jsonMode {
			return json.NewEncoder(out).Encode(stages)
		}
		return nil
	case "update", "merge", "push":
		return syncBranch(ctx, service, rows, action, args[1:], jsonMode, out)
	case "update-master":
		if len(args) != 1 {
			return fmt.Errorf("用法 gwt update-master")
		}
		updated, err := repo.UpdateMaster(ctx)
		if err != nil {
			return err
		}
		if jsonMode {
			return json.NewEncoder(out).Encode(updated)
		}
		_, err = fmt.Fprintln(out, updated.Summary())
		return err
	case "ls", "list":
		if len(args) != 1 {
			return fmt.Errorf("用法 gwt ls [--json]")
		}
		if jsonMode {
			return json.NewEncoder(out).Encode(rows)
		}
		for _, row := range rows {
			marker := " "
			if row.Current {
				marker = "*"
			}
			branch := row.Branch
			if row.Detached {
				branch = "(detached)"
			}
			if row.Bare {
				branch = "(bare)"
			}
			fmt.Fprintf(out, "%s %-22s %-30s %s\n", marker, row.Name, branch, row.Path)
		}
		return nil
	case "branches":
		if len(args) != 1 {
			return fmt.Errorf("用法 gwt branches [--json]")
		}
		branches, err := repo.Branches(ctx)
		if err != nil {
			return err
		}
		if jsonMode {
			return json.NewEncoder(out).Encode(branches)
		}
		for _, b := range branches {
			fmt.Fprintln(out, b)
		}
		return nil
	case "create", "delete", "hook", "codegraph", "status":
		p, err := parseOptions(action, args[1:])
		if err != nil {
			return err
		}
		var op gwt.Operation
		if action == "status" && p.name == "" {
			all := service.Statuses(ctx, rows)
			if jsonMode {
				return json.NewEncoder(out).Encode(all)
			}
			for _, s := range all {
				label := ""
				if s.Protected {
					label = " [禁止删除]"
				}
				fmt.Fprintf(out, "%s  %s%s  暂存 %d 修改 %d 未跟踪 %d  CodeGraph %s  %s\n", s.Tree.Name, s.Tree.Branch, label, s.Changes.Staged, s.Changes.Modified, s.Changes.Untracked, s.Index.Status, s.Problem)
			}
			return nil
		}
		if action == "create" {
			if interactive {
				cfg, err := config.Load(home, repo.Root)
				if err != nil {
					return err
				}
				if p.name == "" || cfg.FirstCreate {
					return tui.Run(ctx, service, rows, tui.Entry{Action: action, Name: p.name, Base: p.base}, in, out)
				}
			}
			if p.name == "" {
				return fmt.Errorf("请指定工作区名称")
			}
			op, err = service.Create(ctx, p.name, p.base)
		} else {
			if action == "delete" && p.name == "" {
				if interactive && len(args) == 1 {
					return tui.Run(ctx, service, rows, tui.Entry{Action: action}, in, out)
				}
				return fmt.Errorf("请指定待删除的工作区")
			}
			w, resolveErr := repo.Resolve(rows, p.name)
			if resolveErr != nil {
				return resolveErr
			}
			switch {
			case action == "codegraph":
				state, err := jobs.For(home, w.Path).Status()
				if err != nil {
					return err
				}
				if jsonMode {
					return json.NewEncoder(out).Encode(state)
				}
				fmt.Fprintln(out, gwt.IndexText(state))
				return nil
			case action == "status" || p.dry:
				inspection, err := service.Inspect(ctx, w)
				if p.keep {
					inspection.DeleteBranch = false
				}
				if err != nil {
					return err
				}
				if jsonMode {
					return json.NewEncoder(out).Encode(inspection)
				}
				fmt.Fprintln(out, inspection.Text())
				return nil
			case action == "hook":
				op, err = service.Hook(ctx, w, p.stage, p.only...)
			case action == "delete":
				op, err = service.Delete(ctx, w, p.keep)
			}
		}
		for _, warning := range op.Warnings {
			fmt.Fprintln(diag, "警告", warning)
		}
		if err != nil {
			return err
		}
		if jsonMode {
			return json.NewEncoder(out).Encode(op)
		}
		fmt.Fprintln(out, op.Text(action))
		return nil
	}
	return fmt.Errorf("未知命令 %q，请运行 gwt help", args[0])
}

const helpText = `gwt · 管理 Git 工作区
  gwt / gwt tui                    打开交互界面，无终端时 gwt 输出工作区列表
  gwt path [name|--main]           输出路径，省略参数时打开只读选择器
  gwt create [name] [-b <base>]    创建或复用工作区
  gwt delete [name] [--dry-run] [--keep-branch]   删除工作区和分支，预检仅展示计划
  gwt hook [name] [-s on-create|on-delete]   执行 hook，on-delete 会实际备份、解绑
  gwt hook [name] --only <脚本名>   仅补跑选中的创建 Hook，可重复 --only，不改设置
  gwt hooks                        查看和编辑当前项目的全局 Hook 清单
  gwt hooks run [name] [-s <stage>]          同 gwt hook
  gwt status [name]                查询变更、合入情况、索引和删除计划
  gwt update [工作区] [--dry-run]    获取上游，仅快进指定或当前工作区，不推送
  gwt merge <来源分支> <目标分支> [--dry-run] [--no-push]   将来源分支合并到目标分支：更新目标 → 在目标合入来源 → 推送目标
  gwt push [工作区|分支] [--dry-run]   仅推送该分支已核对的提交；本地落后或分叉时停止，不强推
  gwt update-master                仅快进本地 master 并列出已包含的工作区，不推送
  gwt codegraph status [name]      查询后台任务与日志
  gwt ls [--json]        列出工作区
  gwt branches [--json]  列出本地分支
用户配置为 ~/.gwt/config.json。设置 GWT_HOME 后，读取该目录下的 config.json。
默认基础分支为 master，使用 main 的项目可以指定 -b main。protectedWorktrees 默认保护 dev、test、uat。
update / merge 带 --dry-run 只读本地计划，不访问远端。不带此参数直接执行，遇到冲突停止，请手动处理。
merge 方向同 IDEA 的"将 'X' 合并到 'Y'"：例 gwt merge feature/order dev 是把 feature/order 合并到 dev 并推送 dev，feature/order 不变。加 --no-push 只合并不推送。
工作区有未提交改动不再一律拦截：与合并不冲突时放行并保留；已暂存内容或冲突文件由 Git 拒绝，保留现场。
界面中 d 先看删除计划，y 才删除。u 更新所选，U 更新 master，m 只合并，M 合并并推送，p 仅推送，r 仅读取本地状态，? 查看帮助。
非交互查询和带名称的操作支持 --json。带名称的 delete 会强制删除，未备份的改动会丢失。`
