//go:build darwin || freebsd

package logger

import (
	"os"
	"syscall"
	"unsafe"
)

// isTerminalFile reports whether f refers to a terminal. A character device is
// not enough: /dev/null, /dev/zero and friends are character devices too.
func isTerminalFile(f *os.File) bool {
	var termios syscall.Termios
	_, _, errno := syscall.Syscall6(
		syscall.SYS_IOCTL,
		f.Fd(),
		uintptr(syscall.TIOCGETA),
		uintptr(unsafe.Pointer(&termios)),
		0, 0, 0,
	)
	return errno == 0
}
