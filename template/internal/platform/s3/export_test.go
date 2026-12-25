package s3

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Hurry makes the parts small and the waits short.
func Hurry(c *Client, partSize int, timeout time.Duration) {
	c.partSize, c.timeout = partSize, timeout
	c.pauses = []time.Duration{time.Millisecond, time.Millisecond}
}

// LimitParts lowers how many parts a file may have.
func LimitParts(c *Client, parts int) { c.maxParts = parts }

// DialAlways connects to address, whatever the host is.
func DialAlways(c *Client, address string) {
	c.http.Transport = &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, address)
	}}
}
