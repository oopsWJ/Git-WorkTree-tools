package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/cli"
)

// 每次用独立的工作目录、用户配置和 Git 环境，不读取实际项目钩子。
type fixture struct{ root, repo, home string }

func TestMain(m *testing.M) {
	// 此包测试 CLI 服务，不能把 go test 二进制当作 gwt 自身重启。
	if len(os.Args) > 1 && os.Args[1] == "__codegraph-worker" {
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func project(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG_COUNT"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "empty.gitconfig"))
	t.Setenv("GIT_AUTHOR_NAME", "gwt-test")
	t.Setenv("GIT_AUTHOR_EMAIL", "gwt@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "gwt-test")
	t.Setenv("GIT_COMMITTER_EMAIL", "gwt@example.invalid")
	f := fixture{root, filepath.Join(root, "示例 [1] & app"), filepath.Join(root, "工具 it's gwt")}
	t.Setenv("GWT_HOME", f.home)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(gitPath)+string(os.PathListSeparator)+filepath.Join(os.Getenv("SystemRoot"), "System32"))
	git(t, root, "init", "--initial-branch=master", f.repo)
	advance(t, f.repo, "init")
	t.Chdir(f.repo)
	return f
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, stderr.String())
	}
	return strings.TrimSpace(string(b))
}

// 使用 Git plumbing 生成测试专用历史，测试仓库不连接外部远程。
func advance(t *testing.T, dir, msg string) string {
	t.Helper()
	tree := git(t, dir, "write-tree")
	args := []string{"commit-tree", tree, "-m", msg}
	if git(t, dir, "for-each-ref", "--format=%(HEAD)", "refs/heads/") != "" {
		args = append(args, "-p", "HEAD")
	}
	id := git(t, dir, args...)
	git(t, dir, "update-ref", "HEAD", id)
	return id
}

func command(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, diag bytes.Buffer
	err := cli.Run(context.Background(), args, strings.NewReader(""), &out, &diag)
	return out.String(), diag.String(), err
}
func run(t *testing.T, args ...string) string {
	t.Helper()
	out, diag, err := command(t, args...)
	if err != nil {
		t.Fatalf("gwt %v: %v\n%s\n%s", args, err, out, diag)
	}
	return out
}
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestListFromLinkedWorktree(t *testing.T) {
	f := project(t)
	other := filepath.Join(f.root, "挂载 [2]")
	git(t, f.repo, "worktree", "add", "--detach", other, "master")
	sub := filepath.Join(other, "sub")
	write(t, filepath.Join(sub, "local.txt"), "pending")
	t.Chdir(sub)
	out := run(t, "ls", "--json")
	var rows []struct {
		Path, Branch            string
		Main, Current, Detached bool
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err, out)
	}
	if len(rows) != 2 || !rows[0].Main || rows[0].Branch != "master" || !rows[1].Detached || !rows[1].Current || filepath.Base(rows[1].Path) != "挂载 [2]" {
		t.Fatal(out)
	}
	if _, err := os.Stat(f.home); !os.IsNotExist(err) {
		t.Fatal("只读命令不应初始化 GWT_HOME", err)
	}
}

func TestPipeAndMachineOutput(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":[]}`)
	run(t, "create", "alpha")
	if got := run(t); !strings.Contains(got, "feature/alpha") {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"ls"}, {"branches"}, {"hooks"}, {"codegraph", "status", "alpha"}, {"status"}, {"delete", "alpha", "--dry-run"}} {
		out, diag, err := command(t, append(args, "--json")...)
		if err != nil || !json.Valid([]byte(out)) || diag != "" {
			t.Fatalf("gwt %v: %s %s %v", args, out, diag, err)
		}
	}
	for _, args := range [][]string{{"delete"}, {"delete", "alpha", "--unknown"}, {"delete", "alpha", "-b"}, {"create"}, {"create", "two", "-b"}, {"tui"}, {"hook", "alpha", "-s", "invalid"}, {"bad-command"}} {
		if _, _, err := command(t, args...); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := os.Stat(f.tree("alpha")); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) configure(t *testing.T, settings string) {
	t.Helper()
	key, _ := json.Marshal(filepath.ToSlash(f.repo))
	write(t, filepath.Join(f.home, "config.json"), `{"projects":{`+string(key)+`:`+settings+`}}`)
}

func (f fixture) tree(name string) string { return filepath.Join(f.repo+"-worktrees", name) }

func TestCLIArchiveAndDelete(t *testing.T) {
	f := project(t)
	f.configure(t, `{"on-create":["sync-config.ps1"]}`)
	write(t, filepath.Join(f.repo, ".agents", "a"), "a")
	write(t, filepath.Join(f.repo, "AGENTS.md"), "main")
	out := run(t, "create", "alpha", "--json")
	if strings.Contains(out, "init-codegraph.ps1") {
		t.Fatalf("项目清单未命中 %s: %s", f.repo, out)
	}
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"branch":"feature/alpha"`) {
		t.Fatal(out)
	}
	wt := f.tree("alpha")
	write(t, filepath.Join(wt, "AGENTS.md"), "local")
	if out := run(t, "create", "-bmissing", "alpha", "--json"); !strings.Contains(out, `"reused":true`) {
		t.Fatal(out)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "AGENTS.md")); string(b) != "local" {
		t.Fatal("复用时覆盖了本地文件")
	}
	src, dst := filepath.Join(wt, "docs", "local", "note.txt"), filepath.Join(f.repo, "docs", "local", "note.txt")
	write(t, src, "draft")
	if out := run(t, "delete", "alpha", "--dry-run", "--json"); !json.Valid([]byte(out)) || !strings.Contains(out, "backup-files.ps1") {
		t.Fatal(out)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("预检不能写入归档")
	}
	if _, err := os.Lstat(filepath.Join(wt, ".agents")); err != nil {
		t.Fatal("预检不能解绑", err)
	}
	f.configure(t, `{"on-delete":["check.ps1","backup-files.ps1","cleanup.ps1"],"hookArgs":{"on-delete":{"check.ps1":{}}}}`)
	if _, _, err := command(t, "delete", "alpha"); err == nil || !strings.Contains(err.Error(), "check.ps1") {
		t.Fatal(err)
	}
	for _, path := range []string{src, filepath.Join(wt, ".agents", "a")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if git(t, f.repo, "branch", "--list", "feature/alpha") == "" {
		t.Fatal("失败时分支丢失")
	}
	f.configure(t, `{"on-create":["sync-config.ps1"],"on-delete":["archive-docs.ps1","cleanup.ps1"]}`)
	run(t, "hook", "alpha")
	if out := run(t, "delete", "alpha", "--json"); !json.Valid([]byte(out)) || !strings.Contains(out, `"branchDeleted":true`) {
		t.Fatal(out)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "draft" {
		t.Fatal("归档丢失", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatal("目录未删除")
	}
	if b, _ := os.ReadFile(filepath.Join(f.repo, ".agents", "a")); string(b) != "a" {
		t.Fatal("破坏主项目共享内容")
	}
	if git(t, f.repo, "branch", "--list", "feature/alpha") != "" {
		t.Fatal("未删除分支")
	}
}
