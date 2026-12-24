package httpx

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"example.com/app/internal/settings"
)

// corsMethods are the methods that an operation can have.
const corsMethods = "GET, HEAD, POST, PUT, PATCH, DELETE"

// cors lets browsers call the API from pages on other, listed sites.
type cors struct{ origins []string }

// allow adds the headers with which a page on a listed site may read the answer,
// and reports whether the request comes from one.
func (c cors) allow(header http.Header, r *http.Request) bool {
	if len(c.origins) == 0 {
		return false
	}
	header.Add("Vary", "Origin") // also when refused: a cache must not mix the two
	origin := r.Header.Get("Origin")
	if !slices.Contains(c.origins, strings.ToLower(origin)) {
		return false
	}
	header.Set("Access-Control-Allow-Origin", origin)
	header.Set("Access-Control-Allow-Credentials", "true")
	if !isPreflight(r) {
		header.Set("Access-Control-Expose-Headers", "X-Request-Id")
	}
	return true
}

// isPreflight reports whether a browser asks if it may send the real request.
func isPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
}

// answerPreflight says yes to an allowed site. It gives the same answer for every
// route: the request that follows is checked like any other.
func answerPreflight(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Methods", corsMethods)
	w.Header().Set("Access-Control-Allow-Headers", settings.CORSAllowedHeaders)
	w.Header().Set("Access-Control-Max-Age", fmt.Sprintf("%.0f", settings.CORSMaxAge.Seconds()))
	w.WriteHeader(http.StatusNoContent)
}
