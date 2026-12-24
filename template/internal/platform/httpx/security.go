package httpx

import (
	"fmt"
	"net/http"
	"strings"

	"example.com/app/internal/settings"
)

// SecurityHeaders adds the headers that switch on the browser's protections to
// every answer of next, so it has to be the outermost handler. In production it
// also tells browsers to use only https for this host. Other hosts of the domain
// may belong to other sites, so they are left out.
func SecurityHeaders(production bool, next http.Handler) http.Handler {
	policy := contentSecurityPolicy()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if production {
			h.Set("Strict-Transport-Security", fmt.Sprintf("max-age=%.0f", settings.HSTSMaxAge.Seconds()))
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy says what the web app may load. Inline scripts and
// styles stay forbidden, because they are how injected code would run.
func contentSecurityPolicy() string {
	own := func(directive string, extra []string) string {
		return strings.Join(append([]string{directive, "'self'"}, extra...), " ")
	}
	return strings.Join([]string{
		"default-src 'self'",
		own("script-src", settings.ExtraScriptSources),
		own("style-src", settings.ExtraStyleSources),
		own("font-src", settings.ExtraFontSources),
		own("img-src", settings.ExtraImageSources),
		own("connect-src", settings.ExtraConnectSources),
		"object-src 'none'",
		"base-uri 'self'",
		"frame-ancestors 'none'",
		"form-action 'self'",
	}, "; ")
}
