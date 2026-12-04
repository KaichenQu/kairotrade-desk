//go:build darwin || linux

package terminal

import (
	"os"
	"path/filepath"
	"syscall"

	"kairotrade/internal/core"
)

func lockProfile(root string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(root, ".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, core.Copy("无法锁定本机 profile", "Could not lock the local profile.")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		f.Close()
		return nil, core.Copy("profile 锁文件权限不正确", "Check permissions on the profile lock file.")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, core.Copy("其他 kairo 正在使用此 profile，请先退出，或用 --profile 指定新名称", "Another Kairo process is using this profile. Close it or choose another --profile.")
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
