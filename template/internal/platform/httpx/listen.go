package httpx

import (
	"context"
	"net"
	"strconv"
	"syscall"
)

// Listen takes the port on this computer only: a web server with a certificate stands in
// front. With shared, several processes may have the port at once, if all ask for it and
// belong to the same user: during a deploy the new version answers before the old one
// stops. Without it a second process gets an error, which in development says that the
// app runs already.
func Listen(ctx context.Context, port int, shared bool) (net.Listener, error) {
	var config net.ListenConfig
	if shared {
		config.Control = func(_, _ string, conn syscall.RawConn) error {
			var failed error
			err := conn.Control(func(fd uintptr) {
				failed = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, reusePort, 1)
			})
			if err != nil {
				return err
			}
			return failed
		}
	}
	return config.Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}
