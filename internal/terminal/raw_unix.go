//go:build darwin || linux

package terminal

import (
	"syscall"
	"unsafe"
)

func rawTerminal(fd uintptr) (func(), error) {
	var original syscall.Termios
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, terminalGetAttributes, uintptr(unsafe.Pointer(&original))); err != 0 {
		return nil, err
	}
	current := original
	current.Iflag &^= syscall.BRKINT | syscall.ICRNL | syscall.INPCK | syscall.ISTRIP | syscall.IXON
	current.Cflag &^= syscall.CSIZE | syscall.PARENB
	current.Cflag |= syscall.CS8
	current.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.IEXTEN | syscall.ISIG
	current.Cc[syscall.VMIN], current.Cc[syscall.VTIME] = 0, 1
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, terminalSetAttributes, uintptr(unsafe.Pointer(&current))); err != 0 {
		return nil, err
	}
	return func() {
		_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, terminalSetAttributes, uintptr(unsafe.Pointer(&original)))
	}, nil
}

func terminalByte(fd uintptr) (byte, bool, error) {
	var data [1]byte
	n, err := syscall.Read(int(fd), data[:])
	if err == syscall.EINTR || err == syscall.EAGAIN {
		return 0, false, nil
	}
	return data[0], n == 1, err
}
