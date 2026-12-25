package jobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/gitrepo"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

func (j Job) save(s *State) error {
	s.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	lock, err := platform.Lock(filepath.Join(j.Dir, "state.lock"), 5*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	return platform.Write(filepath.Join(j.Dir, "state.json"), data)
}

func findCommand() string {
	if runtime.GOOS == "windows" {
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if !filepath.IsAbs(dir) {
				continue
			}
			for _, ext := range []string{".exe", ".ps1", ".cmd", ".bat"} {
				path := filepath.Join(dir, "codegraph"+ext)
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					return path
				}
			}
		}
		return ""
	}
	p, _ := exec.LookPath("codegraph")
	if !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// Start 在前台仅负责登记。父进程持 worker 锁直到 PID 和启动时间均已落盘。
func (j Job) Start(ctx context.Context, main string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if findCommand() == "" {
		return "未找到 codegraph，已跳过索引", nil
	}
	lock, err := j.LockWorker()
	if errors.Is(err, platform.ErrBusy) {
		return "CodeGraph 已在运行，跳过重复启动", nil
	}
	if err != nil {
		return "", err
	}
	defer lock.Close()
	prior, err := j.Status()
	if err != nil {
		return "", err
	}
	if prior.Active() {
		return "CodeGraph 已排队，跳过重复启动", nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	runID := fmt.Sprintf("%x", random)
	prefix := filepath.Join(j.Dir, runID)
	state := State{RunID: runID, Worktree: j.Root, Status: "queued", Log: prefix + ".log", Stderr: prefix + ".stderr.log"}
	log, err := os.OpenFile(state.Log, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer log.Close()
	stderr, err := os.OpenFile(state.Stderr, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer stderr.Close()
	cmd := exec.Command(exe, "__codegraph-worker", j.home, main, j.Root, runID)
	cmd.Dir = j.Dir
	cmd.Stdout, cmd.Stderr = log, stderr
	platform.Background(cmd)
	if err := cmd.Start(); err != nil {
		state.Status, state.Message = "failed", err.Error()
		return "", errors.Join(err, j.save(&state))
	}
	state.PID = cmd.Process.Pid
	state.Started = platform.ProcessStamp(state.PID)
	defer cmd.Process.Release()
	if state.Started == "" {
		state.Status, state.Message = "failed", "无法读取后台进程启动时间"
		return "", errors.Join(errors.New(state.Message), j.save(&state))
	}
	if err := j.save(&state); err != nil {
		return "", err
	}
	return "CodeGraph 已排队，日志 " + state.Log, nil
}

// Work 仅接管与当前进程匹配的排队任务，拒绝过期请求和手工重放。
func Work(ctx context.Context, args []string) error {
	if len(args) != 4 {
		return errors.New("无效的 CodeGraph 任务参数")
	}
	home, main, tree, id := args[0], args[1], args[2], args[3]
	j := For(home, tree)
	lock, err := platform.Lock(filepath.Join(j.Dir, "worker.lock"), 30*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := j.read()
	if err != nil {
		return err
	}
	if state.RunID != id || state.Status != "queued" || state.PID != os.Getpid() || state.Started == "" || state.Started != platform.ProcessStamp(os.Getpid()) || state.Worktree != j.Root {
		return errors.New("后台请求已失效")
	}
	state.Status = "running"
	if err := j.save(&state); err != nil {
		return err
	}
	err = j.index(ctx, main, &state)
	if err != nil {
		state.Status, state.Message = "failed", err.Error()
	} else {
		state.Status = "completed"
	}
	fmt.Println(state.Message)
	return errors.Join(err, j.save(&state))
}

func command(ctx context.Context, cli string, args ...string) *exec.Cmd {
	ext := strings.ToLower(filepath.Ext(cli))
	if ext != ".ps1" && ext != ".cmd" && ext != ".bat" {
		return exec.CommandContext(ctx, cli, args...)
	}
	// Windows npm shim 是脚本。用 JSON 提供参数，中文和带空格路径不经 shell 字符串拼接。
	const script = `$ErrorActionPreference='Stop'
[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false
$r=New-Object IO.StreamReader([Console]::OpenStandardInput(),[Text.Encoding]::UTF8)
$msg=$r.ReadToEnd()|ConvertFrom-Json
$argv=@($msg.args)
$global:LASTEXITCODE=0
& $msg.cli @argv
exit $LASTEXITCODE`
	data, _ := json.Marshal(map[string]any{"cli": cli, "args": args})
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Stdin = bytes.NewReader(data)
	return cmd
}

func execute(ctx context.Context, cli string, out io.Writer, args ...string) error {
	cmd := command(ctx, cli, args...)
	cmd.Stdout, cmd.Stderr = out, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("codegraph %s 失败: %w", args[0], err)
	}
	return nil
}

func (j Job) check(ctx context.Context, cli string) error {
	db := filepath.Join(j.Root, ".codegraph", "codegraph.db")
	if info, err := os.Lstat(db); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("索引文件缺失或类型不正确 %s", db)
	}
	var output bytes.Buffer
	if err := execute(ctx, cli, &output, "status", "--json", j.Root); err != nil {
		return err
	}
	var status struct {
		Initialized bool
		ProjectPath string
		Index       struct{ State string }
	}
	if err := json.Unmarshal(output.Bytes(), &status); err != nil {
		return fmt.Errorf("解析索引状态: %w", err)
	}
	if !status.Initialized || status.Index.State != "complete" || !gitrepo.SamePath(status.ProjectPath, j.Root) {
		return errors.New("索引未完成或目录不匹配，已保留数据库，请检查日志")
	}
	return nil
}

func unused(dir string) error {
	for _, name := range []string{"codegraph.lock", "daemon.pid"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return fmt.Errorf("目标索引存在 %s，已停止", name)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (j Job) index(ctx context.Context, main string, state *State) error {
	cli := findCommand()
	if cli == "" {
		return errors.New("未找到 codegraph")
	}
	dir := filepath.Join(j.Root, ".codegraph")
	for _, path := range []string{j.Root, dir} {
		info, err := os.Lstat(path)
		if path == dir && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || platform.IsLink(info) {
			return fmt.Errorf("索引目录不能是链接 %s", path)
		}
	}
	db := filepath.Join(dir, "codegraph.db")
	if _, err := os.Lstat(db); err == nil {
		state.Mode = "existing"
		if err := j.check(ctx, cli); err != nil {
			return err
		}
		state.Message = "已有完整索引，保留原库"
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := unused(dir); err != nil {
		return err
	}
	if reused, err := j.snapshot(ctx, main, cli, db, state); err != nil || reused {
		return err
	}
	if err := unused(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(db); err == nil {
		return errors.New("目标数据库已被其他进程创建，已保留")
	} else if !os.IsNotExist(err) {
		return err
	}
	state.Mode = "init"
	if err := j.save(state); err != nil {
		return err
	}
	if err := execute(ctx, cli, os.Stdout, "init", j.Root); err != nil {
		return err
	}
	if err := j.check(ctx, cli); err != nil {
		return err
	}
	state.Message = "独立索引初始化完成"
	return nil
}
