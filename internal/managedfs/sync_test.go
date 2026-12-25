package managedfs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/managedfs"
)

func put(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func expect(t *testing.T, path, value string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != value {
		t.Fatalf("%s 期望 %q 读取 %q %v", path, value, b, err)
	}
}

func TestLinkCopyAndCleanup(t *testing.T) {
	root := t.TempDir()
	main, work := filepath.Join(root, "主 [项目]"), filepath.Join(root, "work")
	put(t, filepath.Join(main, ".codex", "keep.txt"), "original")
	put(t, filepath.Join(main, "CLAUDE.md"), "notes")
	put(t, filepath.Join(main, "AGENTS.md"), "source")
	put(t, filepath.Join(work, "AGENTS.md"), "local")
	data := managedfs.Layout{Main: main, Tree: work, LocalDirs: []string{"docs"}, SyncDirs: []string{".codex"}, SyncFiles: []string{"CLAUDE.md", "AGENTS.md"}}
	for range 2 {
		if _, err := data.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, filepath.Join(work, "AGENTS.md"), "local")
	expect(t, filepath.Join(work, "CLAUDE.md"), "notes")
	put(t, filepath.Join(work, ".codex", "keep.txt"), "changed")
	expect(t, filepath.Join(main, ".codex", "keep.txt"), "changed")
	if err := data.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(work, ".codex")); !os.IsNotExist(err) {
		t.Fatal("未清理链接", err)
	}
	expect(t, filepath.Join(main, ".codex", "keep.txt"), "changed")
	if info, err := os.Stat(filepath.Join(work, "docs")); err != nil || !info.IsDir() {
		t.Fatal("本地文档目录消失", err)
	}
}
