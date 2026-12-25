package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
)

func TestProtectedWorktreeCannotBeRemoved(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[]}`)
	run(t, "create", "DEV")
	path := f.tree("DEV")
	write(t, filepath.Join(path, "docs", "important.md"), "keep")
	if out := run(t, "delete", "DEV", "--dry-run"); !strings.Contains(out, "protectedWorktrees") || strings.Contains(out, "将删除") {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"delete", "DEV"}, {"delete", path, "--keep-branch"}, {"hook", "DEV", "-s", "delete"}} {
		if _, _, err := command(t, args...); err == nil || !strings.Contains(err.Error(), "protectedWorktrees") {
			t.Fatal(args, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.repo, "docs", "local", "important.md")); !os.IsNotExist(err) {
		t.Fatal("受保护时不能执行归档", err)
	}
	f.configure(t, `{"protectedWorktrees":[]}`)
	repo, rows, err := gitrepo.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	svc := gwt.Service{Repo: repo, Home: f.home}
	preview, err := svc.Inspect(t.Context(), rows[1])
	if err != nil || preview.Blocked != "" {
		t.Fatal(preview, err)
	}
	f.configure(t, `{"protectedWorktrees":["feature/DEV"]}`)
	if _, err := svc.ConfirmDelete(t.Context(), preview); err == nil || !strings.Contains(err.Error(), "protectedWorktrees") {
		t.Fatal("预检后追加的保护无效", err)
	}
	if _, err := os.Stat(filepath.Join(path, "docs", "important.md")); err != nil {
		t.Fatal(err)
	}
}

func TestRerunOnlySelectedHooks(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[]}`)
	run(t, "create", "alpha")
	f.configure(t, `{"on-create":["sync-config.ps1"]}`)
	write(t, filepath.Join(f.repo, "AGENTS.md"), "example")
	write(t, filepath.Join(f.repo, ".gwt", "hooks", "on-create", "sync-config.ps1"), "throw 'unexpected'")
	for _, args := range [][]string{
		{"--only", "sync-config.ps1"}, {"--only", "global/sync-config.ps1", "--only", "missing.ps1"},
		{"--only", "init-codegraph.ps1"}, {"--only", "cleanup.ps1", "-s", "delete"}, {"--only"},
	} {
		if _, _, err := command(t, append([]string{"hook", "alpha"}, args...)...); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := os.Stat(filepath.Join(f.tree("alpha"), "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("错误选择执行了部分脚本", err)
	}
	out, diag, err := command(t, "hooks", "run", "alpha", "--only", "global/sync-config.ps1", "--json")
	if err != nil || diag != "" || !strings.Contains(out, `"hooks":["sync-config.ps1"]`) {
		t.Fatal(out, diag, err)
	}
	if b, err := os.ReadFile(filepath.Join(f.tree("alpha"), "AGENTS.md")); err != nil || string(b) != "example" {
		t.Fatal(err)
	}
}
