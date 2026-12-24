package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/log"
)

// newHandler builds every route, so tests can call the app without a port.
func newHandler(version string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /health", httpx.Health(version))
	return mux
}

func serve(ctx context.Context, logOutput io.Writer) error {
	dotEnv, err := config.ReadDotEnv(".env")
	if err != nil {
		return err
	}
	cfg, err := config.Load(withFallback(dotEnv))
	if err != nil {
		return err
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port))
	return httpx.Serve(ctx, addr, newHandler(version), log.New(logOutput))
}

// withFallback reads the environment first, and fallback only for unset names.
func withFallback(fallback map[string]string) func(string) string {
	return func(name string) string {
		if v, ok := os.LookupEnv(name); ok {
			return v
		}
		return fallback[name]
	}
}
