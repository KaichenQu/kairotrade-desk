package terminal

import (
	"syscall"
	"unsafe"
)

const terminalGetAttributes = syscall.TCGETS
const terminalSetAttributes = syscall.TCSETS

func terminalFD(fd uintptr) bool {
	var attributes syscall.Termios
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&attributes)))
	return err == 0
}
