package jobs_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__codegraph-worker" {
		if err := jobs.Work(context.Background(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func waitFor(t *testing.T, job jobs.Job, want string) jobs.State {
	t.Helper()
	until := time.Now().Add(35 * time.Second)
	for {
		s, err := job.Status()
		if err != nil {
			t.Fatal(err)
		}
		if s.Status == want {
			if s.Active() {
				return s
			}
			if f, e := job.LockWorker(); e == nil {
				f.Close()
				return s
			}
		}
		if (s.Status == "failed" && want != "failed") || time.Now().After(until) {
			log, _ := os.ReadFile(s.Log)
			diag, _ := os.ReadFile(s.Stderr)
			t.Fatalf("期望 %s，实际 %+v\n日志 %s\n%s", want, s, log, diag)
		}
		time.Sleep(70 * time.Millisecond)
	}
}

func TestQueueExclusionAndRetry(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("使用 PowerShell 的 Windows 后台测试")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "工具 & it's gwt")
	bin := filepath.Join(dir, "bin")
	tree := filepath.Join(dir, "linked [1]")
	for _, p := range []string{home, bin, tree} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	src := `$ErrorActionPreference='Stop'
$root=Split-Path -Parent $PSScriptRoot
$target=$args[-1]
switch ($args[0]) {
 '--version' { '1.3.1' }
 'init' {
     [IO.File]::AppendAllText("$root/calls",'1')
     $deadline=[DateTime]::UtcNow.AddSeconds(20)
     while (-not [IO.File]::Exists("$root/release")) {
         if ([DateTime]::UtcNow -gt $deadline){exit 8}
         Start-Sleep -Milliseconds 100
     }
     if ([IO.File]::Exists("$root/fail")) {exit 7}
     [void][IO.Directory]::CreateDirectory("$target/.codegraph")
     [IO.File]::WriteAllText("$target/.codegraph/codegraph.db", "ok")
 }
 'status' {
     $value=if([IO.File]::Exists("$root/partial")){'partial'}else{'complete'}
     @{initialized=$true;projectPath=$target;index=@{state=$value}}|ConvertTo-Json
 }
 default {exit 10}
}`
	touch := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "codegraph.ps1"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	job := jobs.For(home, tree)
	start := func() {
		t.Helper()
		if _, err := job.Start(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	touch("fail")
	start()
	running := waitFor(t, job, "running")
	// 旧版 gwt-codegraph.ps1 在 StrictMode 下直接读取状态字段。
	// 后台正在初始化时消息尚为空，也必须存在该键。
	raw, err := os.ReadFile(filepath.Join(job.Dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"runId", "worktree", "status", "mode", "message", "workerPid", "workerStartedAt", "logPath", "errorLogPath"} {
		if _, ok := doc[key]; !ok {
			touch("release")
			waitFor(t, job, "failed")
			t.Fatalf("旧版 PowerShell 无法读取缺少 %s 的状态", key)
		}
	}
	start()
	if s, err := job.Status(); err != nil || s.RunID != running.RunID {
		t.Fatal("重复启动", s, err)
	}
	if done, err := job.Enter(true); err == nil {
		done()
		t.Fatal("任务运行中允许删除")
	}
	touch("release")
	failed := waitFor(t, job, "failed")
	if !strings.Contains(failed.Message, "7") {
		t.Fatal(failed)
	}
	if err := os.Remove(filepath.Join(dir, "fail")); err != nil {
		t.Fatal(err)
	}
	start()
	if s := waitFor(t, job, "completed"); s.Mode != "init" {
		t.Fatal(s)
	}
	start()
	if s := waitFor(t, job, "completed"); s.Mode != "existing" {
		t.Fatal(s)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "calls")); err != nil || string(data) != "11" {
		t.Fatal(string(data), err)
	}
	touch("partial")
	start()
	waitFor(t, job, "failed")
	if _, err := os.Stat(filepath.Join(tree, ".codegraph", "codegraph.db")); err != nil {
		t.Fatal("原索引必须保留", err)
	}
}
