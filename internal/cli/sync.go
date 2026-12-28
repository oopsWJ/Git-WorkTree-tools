package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
)

func syncBranch(ctx context.Context, svc gwt.Service, rows []gitrepo.Worktree, action string, args []string, jsonMode bool, out io.Writer) error {
	var names []string
	dry, noPush := false, false
	for _, arg := range args {
		switch {
		case arg == "--dry-run" && !dry:
			dry = true
		case arg == "--no-push" && action == "merge" && !noPush:
			noPush = true
		case strings.HasPrefix(arg, "-") || strings.TrimSpace(arg) == "":
			return fmt.Errorf("无法识别的参数 %q", arg)
		default:
			names = append(names, arg)
		}
	}
	var target gitrepo.Worktree
	var source, kind string
	var err error
	switch action {
	case "merge":
		if len(names) != 2 {
			return fmt.Errorf("用法 gwt merge <来源分支> <目标分支> [--dry-run] [--no-push]")
		}
		source = names[0]
		kind = gitrepo.MergePush
		if noPush {
			kind = gitrepo.MergeOnly
		}
		target, err = gitrepo.CheckedOut(rows, names[1])
	case "push":
		if len(names) > 1 {
			return fmt.Errorf("用法 gwt push [工作区|分支] [--dry-run]")
		}
		kind = gitrepo.PushOnly
		target, err = gitrepo.ResolveUpdate(rows, strings.Join(names, ""))
	default:
		if len(names) > 1 {
			return fmt.Errorf("用法 gwt update [工作区] [--dry-run]")
		}
		kind = gitrepo.UpdateOnly
		target, err = gitrepo.ResolveUpdate(rows, strings.Join(names, ""))
	}
	if err != nil {
		return err
	}
	p, err := svc.Repo.Plan(ctx, rows, target, source, kind)
	if err != nil {
		return err
	}
	if dry {
		if err := svc.Repo.CheckSync(ctx, p); err != nil {
			return err
		}
		if jsonMode {
			return json.NewEncoder(out).Encode(p)
		}
		_, err = fmt.Fprintln(out, "只读计划，尚未访问远端或执行变更。\n"+p.Text())
		return err
	}
	result, err := svc.Sync(ctx, p)
	if err != nil {
		return err
	}
	if jsonMode {
		return json.NewEncoder(out).Encode(result)
	}
	_, err = fmt.Fprintln(out, result.Summary())
	return err
}
