package httpx_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/log"
)

func TestOnlyFromProxy(t *testing.T) {
	const secret, wrong = "s3cret-s3cret-s3cret-s3cret-s3cret", "wr0ng-wr0ng-wr0ng-wr0ng-wr0ng-wr0ng"
	var logged bytes.Buffer
	var passed *http.Request
	h := httpx.OnlyFromProxy(secret, log.New(&logged), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { passed = r }))
	for name, c := range map[string]struct {
		path   string
		sent   []string
		passes bool
	}{
		"missing":                        {"/api/things", nil, false},
		"empty":                          {"/api/things", []string{""}, false},
		"wrong":                          {"/api/things", []string{wrong}, false},
		"only the start":                 {"/api/things", []string{secret[:20]}, false},
		"more than it":                   {"/api/things", []string{secret + "x"}, false},
		"other letters":                  {"/api/things", []string{strings.ToUpper(secret)}, false},
		"right":                          {"/api/things", []string{secret}, true},
		"right for a page":               {"/", []string{secret}, true},
		"missing for a page":             {"/", nil, false},
		"two, the last is right":         {"/api/things", []string{wrong, secret}, true},
		"two, the last is wrong":         {"/api/things", []string{secret, wrong}, false},
		"two in a line, the last right":  {"/api/things", []string{wrong + ", " + secret}, true},
		"two in a line, the last wrong":  {"/api/things", []string{secret + ", " + wrong}, false},
		"two, the last is empty":         {"/api/things", []string{secret, ""}, false},
		"health without it":              {"/health", nil, true},
		"health with a wrong one":        {"/health", []string{wrong}, true},
		"what only starts like health":   {"/health/", nil, false},
		"what leads to health elsewhere": {"//health", nil, false},
	} {
		r := httptest.NewRequest("GET", "http://app.example.com"+c.path, nil)
		r.Header[httpx.ProxySecretHeader] = c.sent
		rec := httptest.NewRecorder()
		passed = nil
		h.ServeHTTP(rec, r)
		if (passed != nil) != c.passes || (rec.Code == http.StatusForbidden) == c.passes {
			t.Errorf("%s: passed = %t, status = %d; want it to pass: %t", name, passed != nil, rec.Code, c.passes)
		}
		if passed != nil && c.path != "/health" && passed.Header.Get(httpx.ProxySecretHeader) != "" {
			t.Errorf("%s: the handler still sees the secret", name)
		}
		if body := rec.Body.String(); strings.Contains(body, "s3cret") || strings.Contains(body, "wr0ng") {
			t.Errorf("%s: the answer shows a value: %s", name, body)
		}
	}
	if got := logged.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "PROXY_SECRET") || strings.Contains(got, "s3cret") || strings.Contains(got, "wr0ng") {
		t.Errorf("log = %s, want one line for all, without a value", got)
	}
}

// A caller that forgets to pass the secret on must not open the app.
func TestOnlyFromProxyWithoutASecretRefusesAll(t *testing.T) {
	h := httpx.OnlyFromProxy("", log.New(&bytes.Buffer{}), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("it passed") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// Who does not know the secret must not hold a connection with a body that never comes:
// many of them would use up what the app can open, and each would slow down a deploy.
func TestAWaitingBodyHoldsNoConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	h := httpx.OnlyFromProxy("s3cret", log.New(&bytes.Buffer{}), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "fine") }))
	served := make(chan error, 1)
	go func() { served <- httpx.Serve(ctx, listener, h, log.New(&bytes.Buffer{})) }()
	defer func() {
		cancel()
		<-served
	}()
	for name, c := range map[string]struct {
		request string
		status  int
	}{
		"refused, with a length": {"POST /x HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n", 403},
		"refused, in chunks":     {"POST /x HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n", 403},
		"health, with a length":  {"GET /health HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n", 200},
		"health, in chunks":      {"GET /health HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n", 200},
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := net.Dial("tcp", listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			fmt.Fprint(conn, c.request)
			answer := bufio.NewReader(conn)
			res, err := http.ReadResponse(answer, nil)
			if err != nil {
				t.Fatalf("no answer: %v", err)
			}
			defer res.Body.Close()
			if res.StatusCode != c.status || !res.Close {
				t.Errorf("status = %d, closes = %t; want %d and true", res.StatusCode, res.Close, c.status)
			}
			if _, err := io.Copy(io.Discard, res.Body); err != nil {
				t.Error(err)
			}
			if _, err := answer.ReadByte(); err != io.EOF {
				t.Errorf("the connection stays open: %v", err)
			}
		})
	}
}
