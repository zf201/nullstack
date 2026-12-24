package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/log"
)

// newHandler builds every route, so tests can call the app without a port.
func newHandler(version string, auth httpx.Authenticator, pool *pgxpool.Pool, l *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /health", httpx.Health(version))
	api := httpx.NewAPI(mux, version, auth, l)
	customers.RegisterHTTP(api, customers.NewService(pool, noNotifier{}))
	return mux
}

// noNotifier tells nobody about new customers. It stands in until the app has jobs.
type noNotifier struct{}

func (noNotifier) CustomerCreated(context.Context, pgx.Tx, uuid.UUID) error { return nil }

func serve(ctx context.Context, logOutput io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port))
	l := log.New(logOutput)
	return httpx.Serve(ctx, addr, newHandler(version, authenticator(cfg.Env), pool, l), l)
}

// migrate prints what it applied to stdout, and logs to stderr.
func migrate(ctx context.Context, stdout, stderr io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applied, err := db.Migrate(ctx, cfg.DatabaseURL, log.New(stderr))
	printLines(stdout, applied)
	if err == nil && len(applied) == 0 {
		fmt.Fprintln(stdout, "nothing to apply")
	}
	return err
}

func migrationStatus(ctx context.Context, stdout io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	pending, err := db.Pending(ctx, cfg.DatabaseURL)
	printLines(stdout, pending)
	return err
}

func printLines(w io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
}

// loadConfig reads the settings from the environment and the .env file.
func loadConfig() (config.Config, error) {
	dotEnv, err := config.ReadDotEnv(".env")
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(withFallback(dotEnv))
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
