package jobs_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

// 仅显式启用时使用真实 CLI，项目文件、源库和目标库全部在临时目录。
func TestRealSnapshotAndBusyFallback(t *testing.T) {
	if os.Getenv("GWT_REAL_CODEGRAPH") != "1" {
		t.Skip("设置 GWT_REAL_CODEGRAPH=1 验证本机 CodeGraph 1.3.1")
	}
	dir := t.TempDir()
	home, main, work, fallback := filepath.Join(dir, "工具 & jobs"), filepath.Join(dir, "source"), filepath.Join(dir, "工作区 demo"), filepath.Join(dir, "fallback")
	t.Chdir(dir)
	put := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(main, "base.js"), "export function originalOnly() { return 1; }")
	put(filepath.Join(main, "removed.js"), "export function removedFunction() { return 1; }")
	put(filepath.Join(work, "base.js"), "export function targetOnly() { return 2; }")
	put(filepath.Join(work, "added.js"), "export function addedFunction() { return 3; }")
	put(filepath.Join(fallback, "test.js"), "export function testValue() {return 1;}")
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	if version := run("codegraph", "--version"); version != "1.3.1" {
		t.Fatal("需要 CodeGraph 1.3.1", version)
	}
	run("codegraph", "init", main)
	job := jobs.For(home, work)
	if _, err := job.Start(t.Context(), main); err != nil {
		t.Fatal(err)
	}
	s := waitFor(t, job, "completed")
	if s.Mode != "snapshot-sync" {
		log, _ := os.ReadFile(s.Log)
		diag, _ := os.ReadFile(s.Stderr)
		t.Fatalf("应当复用快照 %+v\n%s\n%s", s, log, diag)
	}
	run("python", "-B", "-c", `import sqlite3,sys
from pathlib import Path
def names(p):
    db=Path(p)/'.codegraph'/'codegraph.db'
    with sqlite3.connect(db.as_uri()+'?mode=ro',uri=True) as con:
        return {row[0] for row in con.execute('SELECT name FROM nodes')}
a,b=map(names,sys.argv[1:])
assert 'originalOnly' in a and 'targetOnly' not in a, a
assert {'targetOnly','addedFunction'} <= b and 'originalOnly' not in b and 'removedFunction' not in b, b`, main, work)
	lockPath := filepath.Join(main, ".codegraph", "codegraph.lock")
	put(lockPath, "1")
	other := jobs.For(home, fallback)
	if _, err := other.Start(t.Context(), main); err != nil {
		t.Fatal(err)
	}
	if s := waitFor(t, other, "completed"); s.Mode != "init" {
		t.Fatal(s)
	}
	if data, err := os.ReadFile(lockPath); err != nil || string(data) != "1" {
		t.Fatal("变更了其他进程的锁", err)
	}
}
