package managedfs

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func openLink(path string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, access, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

// Junction 使用本地卷上的绝对路径，不需要符号链接权限。直接传 UTF-16 能保留 &、% 和方括号。
func linkDirectory(src, dst string) error {
	if strings.HasPrefix(src, `\\`) {
		return fmt.Errorf("junction 不支持网络目标 %s", src)
	}
	target, err := windows.UTF16FromString(`\??\` + src)
	if err != nil {
		return err
	}
	display, err := windows.UTF16FromString(src)
	if err != nil {
		return err
	}
	// REPARSE_DATA_BUFFER 的长度和偏移都以字节计，字符串长度不含尾部 NUL。
	size := 16 + 2*(len(target)+len(display))
	if size > 16384 {
		return fmt.Errorf("junction 目标路径过长 %s", src)
	}
	buf := make([]byte, size)
	binary.LittleEndian.PutUint32(buf, windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(buf[4:], uint16(size-8))
	binary.LittleEndian.PutUint16(buf[10:], uint16(2*len(target)-2))
	binary.LittleEndian.PutUint16(buf[12:], uint16(2*len(target)))
	binary.LittleEndian.PutUint16(buf[14:], uint16(2*len(display)-2))
	for i, v := range append(target, display...) {
		binary.LittleEndian.PutUint16(buf[16+i*2:], v)
	}
	if err := os.Mkdir(dst, 0755); err != nil {
		return err
	}
	handle, err := openLink(dst, windows.GENERIC_WRITE)
	if err == nil {
		var n uint32
		err = windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(size), nil, 0, &n, nil)
		windows.CloseHandle(handle)
	}
	if err != nil {
		// 只清理刚创建的空目录，绝不递归。
		_ = os.Remove(dst)
		return fmt.Errorf("创建 junction %s 失败: %w", dst, err)
	}
	return nil
}

func removeDirLink(path string) error {
	handle, err := openLink(path, 0)
	if err != nil {
		return err
	}
	var n uint32
	var buf [16384]byte
	err = windows.DeviceIoControl(handle, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &buf[0], uint32(len(buf)), &n, nil)
	windows.CloseHandle(handle)
	if err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(buf[:]) != windows.IO_REPARSE_TAG_MOUNT_POINT {
		return nil
	}
	return os.Remove(path)
}
