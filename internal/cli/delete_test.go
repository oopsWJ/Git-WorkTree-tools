package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

func TestPreflightAndKeepBranch(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":["sync-config.ps1"]}`)
	run(t, "create", "one")
	dir := f.tree("one")
	mainPath, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if out := run(t, "delete", "one", "--dry-run", "--keep-branch", "--json"); !strings.Contains(out, `"deleteBranch":false`) {
		t.Fatal(out)
	}
	worker := jobs.For(f.home, mainPath)
	before, err := os.ReadDir(worker.Dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(worker.Dir, "state.json"), "{")
	if out := run(t, "delete", "one", "--dry-run", "--json"); !strings.Contains(out, `"deleteBranch":true`) {
		t.Fatal(out)
	}
	if after, err := os.ReadDir(worker.Dir); err != nil || len(after) != len(before)+1 {
		t.Fatal("预检意外写入任务目录", after, err)
	}
	h, err := worker.LockWorker()
	if err != nil {
		t.Fatal(err)
	}
	if out := run(t, "delete", "one", "--dry-run", "--json"); !strings.Contains(out, `"blocked":`) {
		h.Close()
		t.Fatal("锁被占用时预检未报告", out)
	}
	if _, _, err := command(t, "delete", "one"); err == nil {
		h.Close()
		t.Fatal("未阻止有后台任务的删除")
	}
	h.Close()
	git(t, f.repo, "worktree", "lock", dir)
	if _, _, err := command(t, "delete", "one"); err == nil {
		t.Fatal("锁定工作区可删除")
	}
	git(t, f.repo, "worktree", "unlock", dir)
	if _, _, err := command(t, "delete", f.repo); err == nil {
		t.Fatal("不应允许通过绝对路径删除主工作区")
	}
	f.configure(t, `{"on-delete":["missing.ps1","backup-files.ps1"]}`)
	for _, args := range [][]string{{"delete", "one", "--dry-run"}, {"delete", "one"}} {
		if _, _, err := command(t, args...); err == nil || !strings.Contains(err.Error(), "missing.ps1") {
			t.Fatal("遗漏显式删除 hook", err)
		}
	}
	f.configure(t, `{"on-delete":["backup-files.ps1","cleanup.ps1"]}`)
	// t.Chdir 会为恢复目录保留旧句柄，在 Windows 上会阻止本测试随后移除该目录。
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := command(t, "delete", "one"); err == nil {
		t.Fatal("不能删除当前工作区")
	}
	write(t, filepath.Join(dir, "docs", "sample.md"), "temp")
	run(t, "hooks", "run", "--stage=delete")
	if _, err := os.Stat(filepath.Join(f.repo, "docs", "local", "sample.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(f.repo); err != nil {
		t.Fatal(err)
	}
	run(t, "delete", "one", "--keep-branch")
	if git(t, f.repo, "branch", "--list", "feature/one") == "" {
		t.Fatal("未保留分支")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("未移除工作区")
	}
}

func TestDeleteDoesNotGuessAmbiguousTarget(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[]}`)
	run(t, "create", "alpha")
	write(t, filepath.Join(f.tree("alpha"), "private.txt"), "keep")
	for _, name := range []string{"unrelated/alpha", "../alpha", "alpha.", " alpha", "alpha ", "feature/beta/alpha", "foo\\alpha"} {
		if _, _, err := command(t, "delete", name); err == nil {
			t.Fatalf("不应猜测目标 %q", name)
		}
	}
	if _, err := os.Stat(filepath.Join(f.tree("alpha"), "private.txt")); err != nil {
		t.Fatal(err)
	}
	run(t, "delete", "feature/alpha", "--dry-run")
	git(t, f.tree("alpha"), "switch", "-c", "other/topic")
	if _, _, err := command(t, "delete", "feature/alpha"); err == nil {
		t.Fatal("目录名相同但分支已变更")
	}
	if _, err := os.Stat(filepath.Join(f.tree("alpha"), "private.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestChangedFileRequiresAnotherPreview(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[],"on-delete":[]}`)
	run(t, "create", "one")
	dir := f.tree("one")
	file := filepath.Join(dir, "drafts", "same.txt")
	write(t, file, "draft 1")
	repo, rows, err := gitrepo.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	svc := gwt.Service{Home: f.home, Repo: repo}
	tree, err := repo.Resolve(rows, "one")
	if err != nil {
		t.Fatal(err)
	}
	for _, staged := range []bool{false, true} {
		if staged {
			git(t, dir, "add", "drafts/same.txt")
		}
		preview, err := svc.Inspect(t.Context(), tree)
		if err != nil || preview.Blocked != "" {
			t.Fatal(preview, err)
		}
		// 目录、文件名、字节数、Git 的状态列均不变。
		if staged {
			write(t, file, "draft 3")
			git(t, dir, "add", "drafts/same.txt")
		} else {
			write(t, file, "draft 2")
		}
		if _, err := svc.ConfirmDelete(t.Context(), preview); err == nil || !strings.Contains(err.Error(), "重新预检") {
			t.Fatalf("暂存=%v，文件在预检后更新仍被丢弃 %v", staged, err)
		}
		if _, err := os.Stat(file); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNestedWorktreeBlocksRemovalBeforeHooks(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":["sync-config.ps1"]}`)
	run(t, "create", "outer")
	outer := f.tree("outer")
	inner := filepath.Join(outer, "projects", "inner")
	git(t, f.repo, "worktree", "add", "-b", "feature/inner", inner)
	write(t, filepath.Join(inner, "draft"), "keep")
	write(t, filepath.Join(outer, "docs", "plan.md"), "keep")
	preview := run(t, "delete", "outer", "--dry-run", "--json")
	_, _, err := command(t, "delete", "outer")
	if err == nil || !strings.Contains(err.Error(), "inner") || !strings.Contains(preview, `"blocked"`) {
		t.Fatalf("外层删除应展示并保护嵌套目录，实际预检 %s，删除 %v", preview, err)
	}
	if data, err := os.ReadFile(filepath.Join(inner, "draft")); err != nil || string(data) != "keep" {
		t.Fatal("内层文件丢失", err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "docs", "local", "plan.md")); !os.IsNotExist(err) {
		t.Fatal("阻止删除前不应执行归档")
	}
	if git(t, f.repo, "branch", "--list", "feature/outer") == "" {
		t.Fatal("外层分支被删除")
	}
}

func TestDeleteNeverFollowsSharedJunction(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":["sync-config.ps1"],"on-delete":[]}`)
	shared := filepath.Join(f.repo, ".agents", "private", "file.txt")
	write(t, shared, "keep")
	run(t, "create", "one")
	link := filepath.Join(f.tree("one"), ".agents")
	if _, err := os.Lstat(link); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		out := run(t, "delete", "one", "--dry-run", "--json")
		if !strings.Contains(out, `"blocked"`) || !strings.Contains(out, ".agents") {
			t.Fatal("没有预告链接风险", out)
		}
	}
	_, _, err := command(t, "delete", "one")
	if runtime.GOOS == "windows" && err == nil {
		t.Fatal("Windows 不能删除带有未解绑 Junction 的工作区")
	}
	if data, readErr := os.ReadFile(shared); readErr != nil || string(data) != "keep" {
		t.Fatalf("关闭清理 Hook 后 Git 沿目录链接移除了主仓库文件 %v %v", err, readErr)
	}
	if err != nil {
		if !strings.Contains(err.Error(), ".agents") {
			t.Fatal("缺少未解绑目录的说明", err)
		}
		if _, e := os.Lstat(link); e != nil {
			t.Fatal("中止后保留原链接", e)
		}
		if git(t, f.repo, "branch", "--list", "feature/one") == "" {
			t.Fatal("中止后丢失分支")
		}
	}
}
