package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/gwt"
)

func environment(t *testing.T) (fixture, string, string) {
	t.Helper()
	f := project(t)
	remote := filepath.Join(f.root, "upstream.git")
	git(t, f.root, "init", "--bare", remote)
	git(t, f.repo, "remote", "add", "central", remote)
	git(t, f.repo, "push", "central", "HEAD:refs/heads/dev")
	dev := filepath.Join(f.root, "集成 环境")
	git(t, f.repo, "worktree", "add", "-b", "dev", "--track", dev, "central/dev")
	git(t, f.repo, "worktree", "add", "-b", "feature/order", f.tree("order"), "master")
	return f, dev, remote
}

func expectStopped(t *testing.T, want string, args ...string) {
	t.Helper()
	out, _, err := command(t, args...)
	if err == nil || out != "" || !strings.Contains(err.Error(), want) {
		t.Fatalf("gwt %v 应因 %s 停止，得到 %q %v", args, want, out, err)
	}
}

func TestWorktreeUpdateAndMerge(t *testing.T) {
	f, dev, remote := environment(t)
	source := f.tree("order")
	base := git(t, dev, "rev-parse", "HEAD")
	write(t, filepath.Join(source, "order.txt"), "order")
	git(t, source, "add", "order.txt")
	order := advance(t, source, "order")
	advance(t, f.repo, "from central")
	first := git(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "push", "central", "HEAD:refs/heads/dev")
	t.Chdir(source)
	if out := run(t, "update", "dev", "--dry-run"); !strings.Contains(out, "central") || git(t, dev, "rev-parse", "HEAD") != base {
		t.Fatal(out)
	}
	if out := run(t, "update", "dev", "--json"); !json.Valid([]byte(out)) || !strings.Contains(out, first) || git(t, dev, "rev-parse", "HEAD") != first {
		t.Fatal(out)
	}
	t.Chdir(dev)
	if out := run(t, "update"); !strings.Contains(out, "一致") {
		t.Fatal(out)
	}
	next := advance(t, f.repo, "more changes")
	git(t, f.repo, "push", "central", "HEAD:refs/heads/dev")
	if out := run(t, "merge", "feature/order", "dev", "--dry-run", "--json"); !json.Valid([]byte(out)) || !strings.Contains(out, order) || git(t, dev, "rev-parse", "HEAD") != first {
		t.Fatal(out)
	}
	git(t, dev, "config", "push.followTags", "true")
	git(t, dev, "config", "branch.dev.mergeOptions", "--squash")
	git(t, source, "tag", "-a", "local-only", "-m", "local only")
	out := run(t, "merge", "feature/order", "dev", "--json")
	merged := git(t, dev, "rev-parse", "HEAD")
	if !strings.Contains(out, `"pushed":true`) || git(t, remote, "rev-parse", "dev") != merged || git(t, dev, "show", "-s", "--format=%P", "HEAD") != next+" "+order {
		t.Fatal(out, merged)
	}
	if git(t, remote, "tag") != "" || git(t, remote, "branch", "--format=%(refname:short)") != "dev" || git(t, source, "rev-parse", "HEAD") != order {
		t.Fatal("误推送标签、其他分支或修改来源")
	}
	if out := run(t, "merge", "feature/order", "dev"); !strings.Contains(out, "无需推送") {
		t.Fatal(out)
	}
}

func TestSyncStopsBeforeMerge(t *testing.T) {
	f, dev, remote := environment(t)
	source := f.tree("order")
	base := git(t, dev, "rev-parse", "HEAD")
	advance(t, source, "pending")
	expectStopped(t, "未配置", "update", "order")
	expectStopped(t, "没有对应", "merge", "dev", "order")
	expectStopped(t, "同一分支", "merge", "dev", "dev")
	expectStopped(t, "找不到", "merge", "feature/bad", "dev")
	expectStopped(t, "用法", "merge", "feature/order")
	expectStopped(t, "无法识别", "merge", "--force", "dev")
	write(t, filepath.Join(source, "temp"), "dirty")
	expectStopped(t, "未提交", "merge", "feature/order", "dev", "--dry-run")
	expectStopped(t, "未提交", "merge", "feature/order", "dev")
	if err := os.Remove(filepath.Join(source, "temp")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dev, "stage"), "dirty")
	git(t, dev, "add", "stage")
	expectStopped(t, "暂存 1", "update", dev, "--dry-run")
	expectStopped(t, "暂存 1", "update", dev)
	expectStopped(t, "未提交", "merge", "feature/order", "dev")
	local := advance(t, dev, "local")
	expectStopped(t, "领先", "merge", "feature/order", "dev")
	if out := run(t, "update", "dev"); !strings.Contains(out, "领先") || git(t, remote, "rev-parse", "dev") != base {
		t.Fatal(out)
	}
	tip := advance(t, f.repo, "another change")
	git(t, f.repo, "push", "central", "HEAD:refs/heads/dev")
	expectStopped(t, "分叉", "update", "dev")
	expectStopped(t, "分叉", "merge", "feature/order", "dev")
	if git(t, dev, "rev-parse", "HEAD") != local || git(t, remote, "rev-parse", "dev") != tip {
		t.Fatal("分叉时误更新或推送")
	}
}

func TestMergeLeavesConflict(t *testing.T) {
	f, dev, remote := environment(t)
	source := f.tree("order")
	for _, dir := range []string{source, f.repo} {
		write(t, filepath.Join(dir, "conflict.txt"), filepath.Base(dir))
		git(t, dir, "add", "conflict.txt")
		advance(t, dir, "change")
	}
	tip := git(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "push", "central", "HEAD:refs/heads/dev")
	expectStopped(t, "git merge --continue", "merge", "feature/order", "dev")
	if git(t, remote, "rev-parse", "dev") != tip || git(t, dev, "rev-parse", "HEAD") != tip || !strings.Contains(git(t, dev, "ls-files", "-u"), "conflict.txt") {
		t.Fatal("冲突应保留在目标工作区，且远端不变")
	}
	expectStopped(t, "未完成", "update", "dev")
}

func TestMergePushFailureAndChangedSource(t *testing.T) {
	f, dev, remote := environment(t)
	source := f.tree("order")
	base := git(t, dev, "rev-parse", "HEAD")
	repo, rows, err := gitrepo.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := gitrepo.CheckedOut(rows, "dev")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := repo.Plan(t.Context(), rows, tree, "feature/order")
	if err != nil {
		t.Fatal(err)
	}
	tip := advance(t, source, "changed")
	svc := gwt.Service{Repo: repo, Home: f.home}
	if _, err = svc.Sync(t.Context(), plan); err == nil || !strings.Contains(err.Error(), "来源") || git(t, dev, "rev-parse", "HEAD") != base {
		t.Fatal(err)
	}
	git(t, f.repo, "remote", "set-url", "--push", "central", filepath.Join(f.root, "missing.git"))
	expectStopped(t, "推送 dev", "merge", "feature/order", "dev")
	if git(t, dev, "rev-parse", "HEAD") != tip || git(t, remote, "rev-parse", "dev") != base {
		t.Fatal("推送失败后应保留本地合并")
	}
}

func TestRejectUnsafePushTargetsBeforeUpdating(t *testing.T) {
	f, dev, remote := environment(t)
	base := git(t, dev, "rev-parse", "HEAD")
	advance(t, f.repo, "new")
	git(t, f.repo, "push", "central", "HEAD:refs/heads/dev")
	git(t, dev, "config", "branch.dev.merge", "refs/heads/test")
	expectStopped(t, "同名远程", "merge", "feature/order", "dev")
	git(t, dev, "config", "branch.dev.merge", "refs/heads/dev")
	git(t, dev, "remote", "set-url", "--push", "central", remote)
	git(t, dev, "remote", "set-url", "--add", "--push", "central", filepath.Join(f.root, "duplicate.git"))
	expectStopped(t, "推送地址", "merge", "feature/order", "dev", "--dry-run")
	expectStopped(t, "推送地址", "merge", "feature/order", "dev")
	if got := git(t, dev, "rev-parse", "HEAD"); got != base {
		t.Fatal("地址不明确时不能先更新目标", got)
	}
}
