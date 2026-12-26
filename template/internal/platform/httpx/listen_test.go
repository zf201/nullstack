package httpx

import (
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"
)

func TestTwoVersionsShareAPort(t *testing.T) {
	first, err := Listen(t.Context(), 0, true)
	if err != nil {
		t.Fatal(err)
	}
	port := first.Addr().(*net.TCPAddr).Port
	second, err := Listen(t.Context(), port, true)
	if err != nil {
		t.Fatalf("the second listener: %v", err)
	}
	defer second.Close()
	if ip := second.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Errorf("it listens on %s, want only this computer", ip)
	}

	// Once the old one has closed, the new one gets every request.
	first.Close()
	go http.Serve(second, http.NotFoundHandler()) //nolint:gosec // a test
	for range 20 {
		res, err := http.Get("http://" + second.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
}

func TestATakenPortIsAnError(t *testing.T) {
	for name, c := range map[string]struct{ first, second bool }{
		"neither shares":        {false, false},
		"only the first shares": {true, false},
		"only the second does":  {false, true},
	} {
		first, err := Listen(t.Context(), 0, c.first)
		if err != nil {
			t.Fatal(err)
		}
		second, err := Listen(t.Context(), first.Addr().(*net.TCPAddr).Port, c.second)
		if !errors.Is(err, syscall.EADDRINUSE) {
			t.Errorf("%s: %v, want that the port is taken", name, err)
		}
		if err == nil {
			second.Close()
		}
		first.Close()
	}
}
