package platform

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// CheckRemovalLinks 遍历整个目录，包括被 Git 忽略的文件夹。Git for Windows 2.47.1
// 在强制移除工作区时可能走进 junction，并递归删除共享目录里的文件。
// 预检可排除即将由 cleanup 解绑的路径，实际移除前不得放行任何目录重解析点。
func CheckRemovalLinks(ctx context.Context, tree string, planned []string) error {
	return filepath.WalkDir(tree, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("无法检查目录链接 %s: %w", path, walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
		if !ok {
			return fmt.Errorf("无法确认目录属性 %s", path)
		}
		flags := attrs.FileAttributes
		if flags&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || flags&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
			return nil
		}
		for _, name := range planned {
			if strings.EqualFold(filepath.Join(tree, name), path) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		return fmt.Errorf("检测到未解绑的目录链接 %s，已阻止删除。请核对链接目标和 cleanup.ps1 配置", path)
	})
}
