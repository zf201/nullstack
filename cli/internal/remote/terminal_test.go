package remote

import "syscall"

var withoutTerminal = &syscall.SysProcAttr{Setsid: true}
