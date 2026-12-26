//go:build !linux

package httpx

import "syscall"

const reusePort = syscall.SO_REUSEPORT
