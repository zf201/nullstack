package ptytest

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func open() (master *os.File, name string, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, "", err
	}
	var number, locked int32
	for what, value := range map[uintptr]*int32{syscall.TIOCGPTN: &number, syscall.TIOCSPTLCK: &locked} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), what, uintptr(unsafe.Pointer(value))); errno != 0 {
			return nil, "", errno
		}
	}
	return master, fmt.Sprintf("/dev/pts/%d", number), nil
}
