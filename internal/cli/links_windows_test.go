package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/managedfs"
)

// 清理完成后，项目脚本仍可能在被忽略的目录里创建新链接。
// 即使预检通过，也必须在实际调用 Git 前重新扫描磁盘。
func TestLateJunctionFromDeleteHook(t *testing.T) {
	ps, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Fatal(err)
	}
	f := project(t)
	t.Setenv("PATH", filepath.Dir(ps)+string(os.PathListSeparator)+os.Getenv("PATH"))
	f.configure(t, `{"on-create":[]}`)
	write(t, filepath.Join(f.root, "shared", "keep.txt"), "private")
	run(t, "create", "sample")
	write(t, filepath.Join(f.tree("sample"), ".gitignore"), "build/\n")
	script := filepath.Join(f.repo, ".gwt", "hooks", "on-delete", "after-cleanup.ps1")
	// 在临时目录预建 Junction，脚本用 .NET 按字面路径移动它，避免 5.1 将 [1] 当作通配符。
	staged := filepath.Join(f.root, "staged")
	if err := os.Mkdir(staged, 0755); err != nil {
		t.Fatal(err)
	}
	layout := managedfs.Layout{Main: f.root, Tree: staged, SyncDirs: []string{"shared"}}
	if _, err := layout.Sync(); err != nil {
		t.Fatal(err)
	}
	write(t, script, `$folder = Join-Path $worktreePath 'build'
[void][IO.Directory]::CreateDirectory($folder)
$source = Join-Path ([IO.Path]::GetDirectoryName($mainRepoPath)) 'staged\shared'
[IO.Directory]::Move($source,(Join-Path $folder 'late-link'))`)
	if out := run(t, "delete", "sample", "--dry-run", "--json"); strings.Contains(out, `"blocked"`) || !strings.Contains(out, "after-cleanup.ps1") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(f.tree("sample"), "build")); !os.IsNotExist(err) {
		t.Fatal("预检执行了脚本", err)
	}
	_, _, err = command(t, "delete", "sample", "--keep-branch")
	if err == nil || !strings.Contains(err.Error(), "未解绑的目录链接") || !strings.Contains(err.Error(), "late-link") {
		t.Fatal("未阻止残留链接", err)
	}
	if data, err := os.ReadFile(filepath.Join(f.root, "shared", "keep.txt")); err != nil || string(data) != "private" {
		t.Fatal("丢失共享文件", err)
	}
	if git(t, f.repo, "branch", "--list", "feature/sample") == "" {
		t.Fatal("应保留分支")
	}
	write(t, script, `[IO.Directory]::Delete((Join-Path $worktreePath 'build\late-link'),$false)`)
	run(t, "delete", "sample", "--keep-branch")
	if _, err := os.Stat(f.tree("sample")); !os.IsNotExist(err) {
		t.Fatal("解绑后无法重试", err)
	}
	if data, err := os.ReadFile(filepath.Join(f.root, "shared", "keep.txt")); err != nil || string(data) != "private" {
		t.Fatal("重试后丢失共享文件", err)
	}
}
