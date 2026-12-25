package jobs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

func TestExclusionAndInterruptedState(t *testing.T) {
	base := t.TempDir()
	job := jobs.For(base, filepath.Join(base, "a"))
	done, err := job.Enter(true)
	if err != nil {
		t.Fatal(err)
	}
	if unlocked, err := job.Enter(false); err == nil {
		unlocked()
		t.Fatal("删除期间不允许补跑 hook")
	}
	if _, err := job.LockWorker(); err == nil {
		t.Fatal("删除期间不允许启动索引")
	}
	done()
	worker, err := job.LockWorker()
	if err != nil {
		t.Fatal(err)
	}
	if unlock, err := job.Enter(true); err == nil {
		unlock()
		t.Fatal("任务占用时不能删除")
	}
	worker.Close()
	if err := os.WriteFile(filepath.Join(job.Dir, "state.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	state, err := job.Status()
	if err != nil || state.Status != "interrupted" {
		t.Fatal(state, err)
	}
	if err := os.WriteFile(filepath.Join(job.Dir, "state.json"), []byte(`{"status":"running","workerPid":42,"workerStartedAt":"1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := job.Status(); err != nil || s.Status != "interrupted" {
		t.Fatal(s, err)
	}
	retry, err := job.Enter(true)
	if err != nil {
		t.Fatal(err)
	}
	retry()
}
