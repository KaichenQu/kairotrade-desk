//go:build !darwin && !linux

package terminal

import (
	"errors"

	"kairotrade/internal/core"
)

func terminalFD(uintptr) bool     { return false }
func terminalColumns(uintptr) int { return 0 }

func rawTerminal(uintptr) (func(), error) {
	return nil, errors.New("Interactive keyboard is unavailable on this platform")
}
func terminalByte(uintptr) (byte, bool, error) {
	return 0, false, errors.New("Interactive keyboard is unavailable on this platform")
}

func lockProfile(string) (func(), error) {
	return nil, core.Copy("本版本 CLI 支持 macOS 与 Linux", "This build supports macOS and Linux.")
}
