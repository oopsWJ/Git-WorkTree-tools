package managedfs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/managedfs"
)

func TestVerifiedBackup(t *testing.T) {
	root := t.TempDir()
	tree := filepath.Join(root, "work")
	docs, dest := filepath.Join(tree, "docs"), filepath.Join(root, "main", "docs", "local")
	req := managedfs.Backup{Source: docs, Target: dest, Tree: tree, Flatten: []string{"local"}}
	put(t, filepath.Join(docs, "需求 [1]", "draft"), "abc")
	put(t, filepath.Join(dest, "需求 [1]", "draft"), "def")
	put(t, filepath.Join(docs, "local", "old", "x"), "x")
	put(t, filepath.Join(docs, "note.md"), "a")
	put(t, filepath.Join(dest, "note.md"), "b")
	if err := os.MkdirAll(filepath.Join(docs, "需求 [1]", "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	deep := strings.Repeat("long-directory/", 25) + "文件.bin"
	put(t, filepath.Join(docs, "需求 [1]", deep), "\x00\x02\xff")
	for range 2 {
		report, err := req.Copy(t.Context())
		if err != nil || len(report.Paths) != 3 {
			t.Fatal(report.Paths, err)
		}
		expect(t, filepath.Join(dest, "需求 [1]", "draft"), "def")
		expect(t, filepath.Join(dest, "需求 [1]-2", "draft"), "abc")
		expect(t, filepath.Join(dest, "需求 [1]-2", deep), "\x00\x02\xff")
		expect(t, filepath.Join(dest, "old", "x"), "x")
		expect(t, filepath.Join(dest, "note-2.md"), "a")
		if _, err := os.Stat(filepath.Join(dest, "需求 [1]-2", "empty")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dest, "需求 [1]", "empty")); !os.IsNotExist(err) {
			t.Fatal("污染了历史备份")
		}
		if _, err := os.Stat(filepath.Join(dest, "需求 [1]-3")); !os.IsNotExist(err) {
			t.Fatal("未能幂等复用")
		}
		put(t, filepath.Join(docs, "需求 [1]", "added"), "more")
	}
	expect(t, filepath.Join(dest, "需求 [1]-2", "added"), "more")
	report, err := req.Copy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(docs, "late"), "late")
	if err := report.Verify(t.Context()); err == nil {
		t.Fatal("遗漏在删除前新写的文件")
	}
}

func TestDisallowOverlapsAndNestedLinks(t *testing.T) {
	root := t.TempDir()
	tree, main := filepath.Join(root, "work"), filepath.Join(root, "main")
	docs := filepath.Join(tree, "docs")
	put(t, filepath.Join(main, "shared", "a"), "a")
	put(t, filepath.Join(docs, "x"), "x")
	layout := managedfs.Layout{Main: main, Tree: tree, SyncDirs: []string{"shared"}}
	if _, err := layout.Sync(); err != nil {
		t.Fatal(err)
	}
	defer layout.Cleanup()
	for _, target := range []string{tree, root, filepath.Join(tree, "archive"), filepath.Join(docs, "self"), filepath.Join(tree, "shared", "out")} {
		req := managedfs.Backup{Source: docs, Target: target, Tree: tree}
		if _, err := req.Copy(t.Context()); err == nil {
			t.Fatalf("意外允许 %s", target)
		}
	}
	other := managedfs.Layout{Main: main, Tree: docs, SyncDirs: []string{"shared"}}
	if _, err := other.Sync(); err != nil {
		t.Fatal(err)
	}
	defer other.Cleanup()
	req := managedfs.Backup{Source: docs, Target: filepath.Join(main, "out"), Tree: tree}
	if _, err := req.Copy(t.Context()); err == nil {
		t.Fatal("不能跟随源链接")
	}
	if _, err := os.Stat(req.Target); !os.IsNotExist(err) {
		t.Fatal("失败时不应写出任何文件")
	}
}
