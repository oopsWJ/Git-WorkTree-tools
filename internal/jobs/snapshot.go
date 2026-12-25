package jobs

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed codegraph-snapshot.py
var backupScript string

//go:embed codegraph-sync.cjs
var syncScript string

func bundle(cli string) (node, library string) {
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	base := filepath.Join(filepath.Dir(cli), "node_modules")
	for _, root := range []string{filepath.Join(base, "@colbymchenry", "codegraph", "node_modules"), base} {
		dir := filepath.Join(root, "@colbymchenry", "codegraph-win32-"+arch)
		node = filepath.Join(dir, "node.exe")
		library = filepath.Join(dir, "lib", "dist", "index.js")
		if regular(node) && regular(library) {
			return node, library
		}
	}
	return "", ""
}

func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// 只有能确定自己发布了文件时才隔离快照。已存在或被其他进程换掉的库不得改动。
func (j Job) quarantine(db string, created os.FileInfo, id string) error {
	if err := unused(filepath.Dir(db)); err != nil {
		return err
	}
	current, err := os.Lstat(db)
	if err != nil {
		return err
	}
	if !os.SameFile(current, created) {
		return fmt.Errorf("数据库已被替换，保留原状 %s", db)
	}
	dir := filepath.Join(j.Dir, "failed-"+id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal", ""} {
		path := db + suffix
		stat, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !stat.Mode().IsRegular() {
			return fmt.Errorf("拒绝移动索引链接 %s", path)
		}
		if err := os.Rename(path, filepath.Join(dir, filepath.Base(path))); err != nil {
			return fmt.Errorf("无法隔离失败快照，已保留文件: %w", err)
		}
	}
	return nil
}

// snapshot 返回 false 且无错误时才允许回退初始化。绝不让回退覆盖外部进程刚创建的索引。
func (j Job) snapshot(ctx context.Context, main, cli, db string, s *State) (bool, error) {
	source := filepath.Join(main, ".codegraph", "codegraph.db")
	if runtime.GOOS != "windows" || !regular(source) {
		return false, nil
	}
	node, lib := bundle(cli)
	python, err := exec.LookPath("python")
	if node == "" || err != nil {
		return false, nil
	}
	var version bytes.Buffer
	if err := execute(ctx, cli, &version, "--version"); err != nil || strings.TrimSpace(version.String()) != "1.3.1" {
		return false, nil
	}
	s.Mode = "snapshot"
	if err := j.save(s); err != nil {
		return false, err
	}
	dir := filepath.Dir(db)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false, err
	}
	// 临时快照与目标同卷，发布用独占硬链接，避免跨卷移动或覆盖已有库。
	tmp := filepath.Join(dir, "gwt-"+s.RunID+".snapshot.db")
	cmd := exec.CommandContext(ctx, python, "-B", "-X", "utf8", "-", source, tmp, "1.3.1")
	cmd.Stdin = strings.NewReader(backupScript)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Println("无法使用主项目快照，回退独立初始化", err)
		return false, nil
	}
	defer os.Remove(tmp)
	created, err := os.Lstat(tmp)
	if err != nil {
		return false, err
	}
	if err := unused(dir); err != nil {
		return false, err
	}
	if err := os.Link(tmp, db); err != nil {
		fmt.Println("快照未发布", err)
		return false, nil
	}
	if err := j.check(ctx, cli); err != nil {
		fmt.Println("快照校验失败", err)
		if err := j.quarantine(db, created, s.RunID); err != nil {
			return false, err
		}
		return false, nil
	}
	s.Mode = "snapshot-sync"
	s.Message = "快照已就绪，正在增量同步"
	s.SyncLog = filepath.Join(j.Dir, s.RunID+".sync.log")
	if err := j.save(s); err != nil {
		return false, err
	}
	out, err := os.OpenFile(s.SyncLog, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	defer out.Close()
	// 前台已返回，后台持有 worker 锁直到 SDK 结束，避免同步期间先解绑工作区。
	sync := exec.CommandContext(ctx, node, "--liftoff-only", "-", lib, j.Root)
	sync.Stdin = strings.NewReader(syncScript)
	sync.Stdout, sync.Stderr = out, os.Stderr
	if err := sync.Run(); err != nil {
		return false, fmt.Errorf("已保留主项目快照，增量同步失败: %w", err)
	}
	s.Message = "已复用主项目快照并完成增量同步"
	return true, nil
}
