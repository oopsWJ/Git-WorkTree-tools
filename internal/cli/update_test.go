package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateMasterAgainstCustomUpstream(t *testing.T) {
	f := project(t)
	upstream, client := f.repo, filepath.Join(f.root, "client")
	git(t, upstream, "branch", "-m", "stable")
	git(t, f.root, "clone", "--origin", "central", upstream, client)
	git(t, client, "branch", "-m", "master")
	base := git(t, client, "rev-parse", "HEAD")
	linked := filepath.Join(f.root, "已合入 库")
	other := filepath.Join(f.root, "other")
	git(t, client, "worktree", "add", "-b", "feature/done", linked)
	write(t, filepath.Join(linked, "merged.txt"), "upstream")
	git(t, linked, "add", "merged.txt")
	advance(t, linked, "done")
	git(t, client, "worktree", "add", "-b", "feature/next", other, "feature/done")
	tip := advance(t, other, "pending")
	git(t, client, "worktree", "add", "--detach", filepath.Join(f.root, "detached"), "master")
	git(t, upstream, "fetch", "--no-tags", client, "refs/heads/feature/done")
	git(t, upstream, "merge", "--ff-only", "FETCH_HEAD")
	next := advance(t, upstream, "after")
	t.Chdir(other)
	write(t, filepath.Join(other, "draft"), "draft")
	local := filepath.Join(client, "merged.txt")
	write(t, local, "keep")
	fail := func(msg string) {
		t.Helper()
		out, _, err := command(t, "update-master", "--json")
		if err == nil || !strings.Contains(err.Error(), msg) || out != "" {
			t.Fatal(msg, out, err)
		}
	}
	fail("快进 master 失败")
	exclude := filepath.Join(f.root, "exclude")
	write(t, exclude, "merged.txt\n")
	git(t, client, "config", "core.excludesFile", exclude)
	fail("快进 master 失败")
	if b, _ := os.ReadFile(local); string(b) != "keep" || git(t, client, "rev-parse", "master") != base {
		t.Fatal("误覆盖了忽略文件或引用")
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	git(t, client, "config", "branch.master.mergeOptions", "--no-ff")
	var update struct {
		Status string
		Merged []struct{ Branch, Path string }
	}
	out := run(t, "update-master", "--json")
	if err := json.Unmarshal([]byte(out), &update); err != nil || update.Status != "fast-forward" || len(update.Merged) != 1 || update.Merged[0].Branch != "feature/done" {
		t.Fatal(out, err)
	}
	if git(t, other, "rev-parse", "HEAD") != tip || git(t, client, "rev-parse", "master") != next {
		t.Fatal("更新了错误的分支")
	}
	if b, _ := os.ReadFile(local); string(b) != "upstream" {
		t.Fatal("未更新 master 文件")
	}
	if out := run(t, "update-master"); !strings.Contains(out, "已与上游一致") {
		t.Fatal(out)
	}
	git(t, client, "switch", "--detach")
	next2 := advance(t, upstream, "next")
	run(t, "update-master")
	if git(t, client, "rev-parse", "HEAD") != next || git(t, client, "rev-parse", "master") != next2 {
		t.Fatal("未检出 master 时只应更新引用")
	}
	actual := filepath.Join(f.root, "实际 master")
	git(t, client, "worktree", "add", actual, "master")
	write(t, filepath.Join(upstream, "test"), "new file")
	git(t, upstream, "add", "test")
	advance(t, upstream, "linked")
	run(t, "update-master")
	if _, err := os.Stat(filepath.Join(actual, "test")); err != nil {
		t.Fatal("应更新附加工作区", err)
	}
	if _, err := os.Stat(filepath.Join(client, "test")); !os.IsNotExist(err) {
		t.Fatal("主目录应保留原样", err)
	}
	localTip := advance(t, actual, "local")
	if out := run(t, "update-master"); !strings.Contains(out, "领先上游 1") {
		t.Fatal(out)
	}
	advance(t, upstream, "diverged")
	fail("已分叉")
	if git(t, actual, "rev-parse", "HEAD") != localTip {
		t.Fatal("不应重置本地分支")
	}
	git(t, upstream, "branch", "-m", "retired")
	fail("获取 master 上游失败")
	git(t, client, "branch", "--unset-upstream", "master")
	fail("未配置")
}
