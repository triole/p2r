//go:build !linux && !darwin && !freebsd

package logger

import "os"

// isTerminalFile reports whether f is a character device. Platforms without a
// termios ioctl use this approximation; it also matches console handles on
// Windows.
func isTerminalFile(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
