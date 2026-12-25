package gitrepo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
)

func TestReuseBranchWithoutMovingIt(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "demo")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "empty"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	ctx := t.Context()
	git("init", "--initial-branch=master", repo)
	id := git("-C", repo, "-c", "user.name=gwt", "-c", "user.email=gwt@example.invalid", "commit-tree", git("-C", repo, "write-tree"), "-m", "initial")
	git("-C", repo, "update-ref", "HEAD", id)
	r, _, err := gitrepo.Open(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	op, err := r.Create(ctx, "feature/one", "feature/", "master")
	if err != nil || op.Reused || op.Tree.Branch != "feature/one" || op.Tree.Name != "one" {
		t.Fatal(op, err)
	}
	existing, err := r.Create(ctx, "one", "feature/", "missing")
	if err != nil || !existing.Reused || existing.Tree.Path != op.Tree.Path {
		t.Fatal(existing, err)
	}
	git("-C", repo, "branch", "feature/two")
	attach, err := r.Create(ctx, "two", "feature/", "missing")
	if err != nil || attach.Reused || attach.Tree.Head != id {
		t.Fatal(attach, err)
	}
	git("-C", repo, "worktree", "add", "-b", "feature/three", filepath.Join(root, "external"))
	reused, err := r.Create(ctx, "three", "feature/", "missing")
	if err != nil || !reused.Reused || reused.Tree.Name != "external" {
		t.Fatal(reused, err)
	}
	if err := os.Mkdir(filepath.Join(root, "demo-worktrees", "busy"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"busy", ".", "..", "-bad", "./", "../x"} {
		if _, err := r.Create(ctx, name, "feature/", "master"); err == nil {
			t.Fatalf("意外允许创建 %q", name)
		}
	}
}
