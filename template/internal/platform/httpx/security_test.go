package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/settings"
)

func securityHeaders(production bool) http.Header {
	rec := httptest.NewRecorder()
	httpx.SecurityHeaders(production, http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	return rec.Result().Header
}

func TestContentSecurityPolicy(t *testing.T) {
	const own = "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; " +
		"object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"
	if got := securityHeaders(false).Get("Content-Security-Policy"); got != own {
		t.Errorf("policy = %q, want %q", got, own)
	}

	lists := []*[]string{
		&settings.ExtraScriptSources, &settings.ExtraStyleSources, &settings.ExtraFontSources,
		&settings.ExtraImageSources, &settings.ExtraConnectSources,
	}
	for i, value := range [][]string{{"https://a.example.com", "https://b.example.com"}, {"https://c.example.com"}, {"https://d.example.com"}, {"https://e.example.com"}, {"wss://f.example.com"}} {
		*lists[i] = value
	}
	t.Cleanup(func() {
		for _, list := range lists {
			*list = nil
		}
	})
	const extended = "default-src 'self'; script-src 'self' https://a.example.com https://b.example.com; style-src 'self' https://c.example.com; " +
		"font-src 'self' https://d.example.com; img-src 'self' https://e.example.com; connect-src 'self' wss://f.example.com; " +
		"object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"
	if got := securityHeaders(false).Get("Content-Security-Policy"); got != extended {
		t.Errorf("policy = %q, want %q", got, extended)
	}
}

func TestHSTSOnlyInProduction(t *testing.T) {
	if got := securityHeaders(true).Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("in production = %q", got)
	}
	if got := securityHeaders(false).Values("Strict-Transport-Security"); got != nil {
		t.Errorf("elsewhere = %q, want none", got)
	}
}
