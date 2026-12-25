// Package jobs 复用 PowerShell 版的 CodeGraph 任务目录、状态和互斥协议。
package jobs

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

type Job struct {
	Root, Dir string
	home      string
}

type State struct {
	RunID    string `json:"runId,omitempty"`
	Worktree string `json:"worktree"`
	Status   string `json:"status"`
	// 旧版 PowerShell 在 StrictMode 下读取这两个字段，即使尚无内容也要保留键。
	Mode    string `json:"mode"`
	Message string `json:"message"`
	PID     int    `json:"workerPid,omitempty"`
	Started string `json:"workerStartedAt,omitempty"`
	Updated string `json:"updatedAt,omitempty"`
	Log     string `json:"logPath,omitempty"`
	Stderr  string `json:"errorLogPath,omitempty"`
	SyncLog string `json:"syncLogPath,omitempty"`
}

func For(home, tree string) Job {
	root := filepath.Clean(tree)
	key := sha256.Sum256([]byte(strings.ToLower(root)))
	return Job{Root: root, Dir: filepath.Join(home, "jobs", "codegraph", fmt.Sprintf("%x", key[:16])), home: home}
}

func (s State) Active() bool { return s.Status == "queued" || s.Status == "running" }

func (j Job) read() (State, error) {
	path := filepath.Join(j.Dir, "state.json")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return State{Worktree: j.Root, Status: "none"}, nil
	} else if err != nil {
		return State{}, err
	}
	// 正常发布状态时已创建锁文件。旧目录缺锁时仍允许只读查询，不修改目录。
	stateLock := filepath.Join(j.Dir, "state.lock")
	if _, err := os.Lstat(stateLock); err == nil {
		lock, err := platform.Lock(stateLock, 5*time.Second)
		if err != nil {
			return State{}, err
		}
		defer lock.Close()
	} else if !os.IsNotExist(err) {
		return State{}, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var state State
	if json.Unmarshal(content, &state) != nil || state.Status == "" {
		return State{Worktree: j.Root, Status: "interrupted", Message: "任务状态损坏，日志保留在 " + j.Dir}, nil
	}
	return state, nil
}

func (j Job) Status() (State, error) {
	s, err := j.read()
	if err != nil {
		return State{}, err
	}
	if s.Active() && (s.Started == "" || s.Started != platform.ProcessStamp(s.PID)) {
		s.Status = "interrupted"
		s.Message = "后台进程已退出或身份改变，可补跑创建 hook"
	}
	return s, nil
}

func (j Job) LockWorker() (*os.File, error) {
	return platform.Lock(filepath.Join(j.Dir, "worker.lock"), 0)
}

func (j Job) Probe() error {
	if err := platform.Probe(filepath.Join(j.Dir, "lifecycle.lock")); err != nil {
		return fmt.Errorf("工作区操作进行中或状态不可读: %w", err)
	}
	if err := platform.Probe(filepath.Join(j.Dir, "worker.lock")); err != nil {
		return fmt.Errorf("CodeGraph 正在执行或状态不可读: %w", err)
	}
	return nil
}

// 删除、更新和合并需要同时占住生命周期锁和 worker 锁，避免索引读取变更中的目录。
func (j Job) Enter(exclusive bool) (func(), error) {
	life, err := platform.Lock(filepath.Join(j.Dir, "lifecycle.lock"), 0)
	if err != nil {
		return nil, fmt.Errorf("无法独占工作区操作 %s: %w", j.Root, err)
	}
	if !exclusive {
		return func() { life.Close() }, nil
	}
	worker, err := j.LockWorker()
	if err == nil {
		var s State
		s, err = j.Status()
		if s.Active() {
			err = platform.ErrBusy
		}
	}
	if err != nil {
		if worker != nil {
			worker.Close()
		}
		life.Close()
		if errors.Is(err, platform.ErrBusy) {
			return nil, fmt.Errorf("CodeGraph 后台任务仍在执行，已取消操作。检查 gwt codegraph status 或 %s", j.Dir)
		}
		return nil, err
	}
	return func() { worker.Close(); life.Close() }, nil
}
