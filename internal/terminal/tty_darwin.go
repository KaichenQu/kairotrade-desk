package terminal

import (
	"syscall"
	"unsafe"
)

const terminalGetAttributes = syscall.TIOCGETA
const terminalSetAttributes = syscall.TIOCSETA

func terminalFD(fd uintptr) bool {
	var attributes syscall.Termios
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGETA, uintptr(unsafe.Pointer(&attributes)))
	return err == 0
}
