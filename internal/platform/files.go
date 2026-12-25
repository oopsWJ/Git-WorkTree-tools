// Package platform 集中处理 GWT 的本机文件锁与进程约定。
package platform

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

var ErrBusy = errors.New("锁被占用")

// Probe 仅探测已存在的互斥文件。预检不能创建目录或永久锁文件，真正的操作仍需重新加锁。
func Probe(path string) error {
	f, err := openExclusive(path, false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func Lock(path string, wait time.Duration) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	until := time.Now().Add(wait)
	for {
		f, err := openExclusive(path, true)
		if !errors.Is(err, ErrBusy) || !time.Now().Before(until) {
			return f, err
		}
		time.Sleep(40 * time.Millisecond)
	}
}

// 同目录发布，防止配置或任务状态被读到一半。
func Write(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".gwt-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	n, err := f.Write(data)
	if n < len(data) && err == nil {
		err = io.ErrShortWrite
	}
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
