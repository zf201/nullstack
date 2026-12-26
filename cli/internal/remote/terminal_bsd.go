//go:build !linux

package remote

import "syscall"

const (
	getState = syscall.TIOCGETA
	setState = syscall.TIOCSETAF // after the output is written, and without waiting input
)
