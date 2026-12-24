package httpx

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// Caller is for the input of an operation that also needs the cookies of the request
// or where it comes from. Embed it.
type Caller struct{ request *http.Request }

// Resolve is how Huma hands over the request.
func (c *Caller) Resolve(ctx huma.Context) []error {
	c.request, _ = humago.Unwrap(ctx)
	return nil
}

// Cookie returns the value of a cookie, or nothing if there is none.
func (c *Caller) Cookie(name string) string {
	cookie, err := c.request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// Network returns where the request comes from, for limits: an IPv4 address, or the
// first half of an IPv6 address, because one customer of a provider has all of the
// second half.
//
// The app listens only on this computer, behind one web server, which adds the address
// that it sees to the end of X-Forwarded-For. What stands before it can be made up by
// the caller. So this trusts that web server to add it, and every program on this
// computer. If there is another proxy in front, such as a CDN, the last entry is that
// proxy: then the web server has to put the address that the CDN reports there, or all
// callers share the limits. Without the header it is the address of the connection, as
// in development.
func (c *Caller) Network() string {
	address := c.request.RemoteAddr
	if lines := c.request.Header.Values("X-Forwarded-For"); len(lines) > 0 {
		last := lines[len(lines)-1]
		address = strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:])
	}
	ip, err := netip.ParseAddr(address)
	if err != nil {
		withPort, err := netip.ParseAddrPort(address)
		if err != nil {
			return "unknown"
		}
		ip = withPort.Addr()
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}
