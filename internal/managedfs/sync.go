// Package managedfs 负责内置配置同步、链接清理和删除前的归档校验。
package managedfs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/platform"
)

type Layout struct {
	Main, Tree                     string
	LocalDirs, SyncDirs, SyncFiles []string
}

func checkParents(dir string) error {
	// 即使末级目录还不存在，也不能在某个父级 junction 下创建新文件。
	for {
		info, err := os.Lstat(dir)
		if err == nil {
			if platform.IsLink(info) || !info.IsDir() {
				return fmt.Errorf("路径包含链接或非目录 %s", dir)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func (l Layout) Sync() ([]string, error) {
	var notices []string
	for _, dir := range l.LocalDirs {
		dst := filepath.Join(l.Tree, dir)
		info, err := os.Lstat(dst)
		switch {
		case os.IsNotExist(err):
			if err := os.Mkdir(dst, 0755); err != nil {
				return notices, err
			}
		case err != nil:
			return notices, err
		case platform.IsLink(info):
			notices = append(notices, "已有独立目录链接，保留原状，请确认文件归属 "+dst)
		case !info.IsDir():
			return notices, fmt.Errorf("独立目录被文件占用 %s", dst)
		}
	}
	for _, item := range []struct {
		names []string
		dirs  bool
	}{{l.SyncDirs, true}, {l.SyncFiles, false}} {
		for _, name := range item.names {
			src, dst := filepath.Join(l.Main, name), filepath.Join(l.Tree, name)
			if err := checkParents(filepath.Dir(dst)); err != nil {
				return notices, err
			}
			if _, err := os.Lstat(dst); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return notices, err
			}
			info, err := os.Stat(src)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return notices, err
			}
			if info.IsDir() != item.dirs || (!item.dirs && !info.Mode().IsRegular()) {
				return notices, fmt.Errorf("配置源类型错误 %s", src)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
				return notices, err
			}
			if item.dirs {
				err = linkDirectory(src, dst)
			} else {
				err = copyExclusive(src, dst, info.Mode())
			}
			if err != nil {
				return notices, err
			}
		}
	}
	return notices, nil
}

func copyExclusive(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	err = errors.Join(copyErr, out.Sync(), out.Close())
	if err != nil {
		return fmt.Errorf("复制 %s 失败: %w", src, err)
	}
	return nil
}

func (l Layout) Cleanup() error {
	for _, dir := range slices.Concat(l.SyncDirs, l.LocalDirs) {
		p := filepath.Join(l.Tree, dir)
		if err := checkParents(filepath.Dir(p)); err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if platform.IsLink(info) {
			if err := removeDirLink(p); err != nil {
				return err
			}
		}
	}
	return nil
}
