package httpx_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
)

func TestCaller(t *testing.T) {
	var network, cookie string
	api, h, _ := newAPI(testkit.Authenticator{})
	type input struct {
		httpx.Caller
		Body thing
	}
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"), func(_ context.Context, in *input) (*struct{}, error) {
		network, cookie = in.Network(), in.Cookie("taste")
		return nil, nil
	})
	for _, c := range []struct {
		remote    string
		forwarded []string
		want      string
	}{
		{"127.0.0.1:5000", nil, "127.0.0.1"},
		{"127.0.0.1:5000", []string{"203.0.113.7"}, "203.0.113.7"},
		// What the caller wrote stands before what the web server added.
		{"127.0.0.1:5000", []string{"198.51.100.1, 203.0.113.7"}, "203.0.113.7"},
		{"127.0.0.1:5000", []string{"198.51.100.1", "10.0.0.1,203.0.113.7"}, "203.0.113.7"},
		{"127.0.0.1:5000", []string{"203.0.113.7:4711"}, "203.0.113.7"},
		{"127.0.0.1:5000", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		{"127.0.0.1:5000", []string{"2001:db8:1:2:3:4:5:6"}, "2001:db8:1:2::/64"},
		{"127.0.0.1:5000", []string{"[2001:db8:1:2::9]:4711"}, "2001:db8:1:2::/64"},
		{"[fe80::1%en0]:5000", nil, "fe80::/64"},
		{"127.0.0.1:5000", []string{"203.0.113.7, nonsense"}, "unknown"},
		{"127.0.0.1:5000", []string{""}, "unknown"},
	} {
		r := httptest.NewRequest("POST", "/api/things", strings.NewReader(`{"name":"Ana"}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = c.remote
		for _, line := range c.forwarded {
			r.Header.Add("X-Forwarded-For", line)
		}
		r.AddCookie(&http.Cookie{Name: "taste", Value: "sweet"})
		network, cookie = "", ""
		h.ServeHTTP(httptest.NewRecorder(), r)
		if network != c.want || cookie != "sweet" {
			t.Errorf("from %s with %q: network = %q, cookie = %q; want %q and sweet", c.remote, c.forwarded, network, cookie, c.want)
		}
	}
}
