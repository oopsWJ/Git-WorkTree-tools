//go:build !windows

package managedfs

import "os"

func linkDirectory(src, dst string) error { return os.Symlink(src, dst) }
func removeDirLink(path string) error     { return os.Remove(path) }
