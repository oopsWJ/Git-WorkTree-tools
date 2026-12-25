//go:build !windows

package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Unix 的 Git 只删除符号链接本身。
func CheckRemovalLinks(context.Context, string, []string) error { return nil }

func IsLink(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }

func openExclusive(path string, create bool) (*os.File, error) {
	mode := os.O_RDWR
	if create {
		mode |= os.O_CREATE
	}
	f, err := os.OpenFile(path, mode, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return f, nil
}

func ProcessStamp(pid int) string {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return ""
	}
	// 只在队列交接窗口和状态查询中检查 PID，执行中始终依赖文件锁。
	out, err := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func Background(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
