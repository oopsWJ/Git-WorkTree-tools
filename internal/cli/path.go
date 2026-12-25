package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/tui"
)

// path 可直接用于 Set-Location。交互帧只发给终端，标准输出最多有一个经过复核的路径。
func printPath(ctx context.Context, svc gwt.Service, rows []gitrepo.Worktree, args []string, jsonMode bool, in io.Reader, out, diag io.Writer) error {
	var tree gitrepo.Worktree
	var err error
	switch {
	case len(args) == 0 && !jsonMode && terminal(in) && terminal(diag):
		tree, err = tui.Pick(ctx, svc, rows, in, diag)
		if err != nil || tree.Path == "" {
			return err
		}
	case len(args) == 1 && args[0] == "--main":
		tree = rows[0]
	case len(args) == 1 && strings.TrimSpace(args[0]) != "" && !strings.HasPrefix(args[0], "-"):
		tree, err = svc.Repo.Resolve(rows, args[0])
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("用法 gwt path <工作区名称或绝对路径> 或 gwt path --main，在终端内可省略参数选择")
	}
	if err := svc.Repo.CheckPath(ctx, tree); err != nil {
		return err
	}
	if jsonMode {
		return json.NewEncoder(out).Encode(tree)
	}
	if strings.ContainsAny(tree.Path, "\r\n") {
		return fmt.Errorf("路径含换行符，请使用 --json")
	}
	_, err = fmt.Fprintln(out, tree.Path)
	return err
}
