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
	dry := false
	for _, arg := range args {
		switch {
		case arg == "--dry-run" && !dry:
			dry = true
		case strings.HasPrefix(arg, "-") || strings.TrimSpace(arg) == "":
			return fmt.Errorf("无法识别的参数 %q", arg)
		default:
			names = append(names, arg)
		}
	}
	var target gitrepo.Worktree
	var source string
	var err error
	if action == "merge" {
		if len(names) != 2 {
			return fmt.Errorf("用法 gwt merge <来源分支> <目标分支> [--dry-run]")
		}
		source = names[0]
		target, err = gitrepo.CheckedOut(rows, names[1])
	} else {
		if len(names) > 1 {
			return fmt.Errorf("用法 gwt update [工作区] [--dry-run]")
		}
		var name string
		if len(names) == 1 {
			name = names[0]
		}
		target, err = gitrepo.ResolveUpdate(rows, name)
	}
	if err != nil {
		return err
	}
	p, err := svc.Repo.Plan(ctx, rows, target, source)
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
