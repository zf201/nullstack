package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"example.com/app/internal/settings"
)

// prefix starts the path of every operation. What does not have it is for the web app.
const prefix = "/api/"

// API is the app's JSON API. Operations are added with Register.
type API struct {
	huma       huma.API
	routes     *http.ServeMux
	auth       Authenticator
	crossSite  *http.CrossOriginProtection
	cors       cors
	log        *slog.Logger
	operations []OperationInfo
}

// OperationInfo describes a registered operation.
type OperationInfo struct {
	Method string
	Path   string
	ID     string
	Access Access
}

// NewAPI answers everything under /api/ on mux. Browsers may also call it from
// sites on allowedOrigins, which must look as config.Load returns them.
func NewAPI(mux *http.ServeMux, version string, allowedOrigins []string, auth Authenticator, l *slog.Logger) *API {
	config := huma.DefaultConfig("API", version)
	config.OpenAPIPath, config.DocsPath, config.SchemasPath = "", "", ""
	config.CreateHooks = nil // the default one adds $schema and Link to answers
	config.Transformers = []huma.Transformer{encode}

	// Routes have a mux of their own, so that unknown ones also pass through serve.
	routes := http.NewServeMux()
	a := &API{
		huma:      humago.New(routes, config),
		routes:    routes,
		auth:      auth,
		crossSite: http.NewCrossOriginProtection(),
		cors:      cors{allowedOrigins},
		log:       l,
	}
	mux.HandleFunc(prefix, a.serve)
	return a
}

// TrustOrigin lets the app's own pages call the API also when the web server in front
// passes on another Host, and the browser is too old to say itself that they are its own.
func (a *API) TrustOrigin(origin string) error { return a.crossSite.AddTrustedOrigin(origin) }

// encode makes the JSON before Huma sends the status, so that a body that cannot
// be encoded is a 500 and not a broken 200.
func encode(_ huma.Context, _ string, body any) (any, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		panic(err) // for a returned error Huma would send the status first
	}
	return json.RawMessage(encoded), nil
}

// Register adds an operation. It panics if access is not declared, which stops
// the app from starting.
func Register[I, O any](a *API, access Access, op huma.Operation, h func(context.Context, *I) (*O, error)) {
	a.prepare(access, &op)
	huma.Register(a.huma, op, func(ctx context.Context, in *I) (*O, error) {
		out, err := h(ctx, in)
		if err == nil {
			return out, nil
		}
		answer := expected(err)
		switch {
		case answer == nil && abandoned(ctx, err):
			panic(http.ErrAbortHandler) // ends the request without an answer
		case answer == nil || hidesCause(answer):
			requestLog(ctx).Error("unexpected error", "error", err)
		}
		if answer == nil {
			answer = newProblem(http.StatusInternalServerError, "")
		}
		return nil, answer
	})
}

// prepare is the part of Register that does not depend on its types.
func (a *API) prepare(access Access, op *huma.Operation) {
	name := fmt.Sprintf("operation %q (%s %s)", op.OperationID, op.Method, op.Path)
	if access == (Access{}) {
		panic(name + " does not say who may call it: pass httpx.Public() or httpx.SignedIn()")
	}
	if !strings.HasPrefix(op.Path, prefix) {
		panic(name + " must have a path under " + prefix)
	}

	op.Middlewares = slices.Insert(slices.Clone(op.Middlewares), 0, a.require(access))
	op.Extensions = maps.Clone(op.Extensions)
	if op.Extensions == nil {
		op.Extensions = map[string]any{}
	}
	op.Extensions["x-access"] = access.String()
	if op.MaxBodyBytes == 0 {
		op.MaxBodyBytes = settings.MaxBodyBytes // Huma has no limit of its own for uploads
	}
	if op.BodyReadTimeout == 0 {
		op.BodyReadTimeout = requestReadTimeout // Huma's own is 5 seconds
	}
	a.operations = append(a.operations, OperationInfo{Method: op.Method, Path: op.Path, ID: op.OperationID, Access: access})
}

// Operations returns every operation in the order of registration.
func (a *API) Operations() []OperationInfo {
	return slices.Clone(a.operations)
}

// OpenAPI returns the API's document as indented JSON, the same bytes every time.
func (a *API) OpenAPI() ([]byte, error) {
	document, err := json.MarshalIndent(a.huma.OpenAPI(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(document, '\n'), nil
}
