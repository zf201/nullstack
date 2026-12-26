package ptytest

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func open() (master *os.File, name string, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, "", err
	}
	var buffer [128]byte // the size is part of TIOCPTYGNAME
	for _, what := range []uintptr{syscall.TIOCPTYGRANT, syscall.TIOCPTYUNLK, syscall.TIOCPTYGNAME} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), what, uintptr(unsafe.Pointer(&buffer[0]))); errno != 0 {
			return nil, "", errno
		}
	}
	name, _, _ = strings.Cut(string(buffer[:]), "\x00")
	return master, name, nil
}
