package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/cache"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
	"example.com/app/web"
)

// newApp connects the modules, and serves files as the web app. It returns every
// route, so tests can call the app without a port, and the jobs, which the caller
// may start.
func newApp(cfg config.Config, pool *pgxpool.Pool, sender mail.Sender, appCache *cache.Cache, files fs.FS, l *slog.Logger) (http.Handler, *jobs.Client, error) {
	// Services save jobs, and jobs call services. So the client is made first,
	// with a registry that is still empty, then the services, and last the
	// workers. They only have to be registered before the jobs start.
	registry := jobs.NewRegistry()
	jobClient, err := jobs.New(pool, registry, l)
	if err != nil {
		return nil, nil, err
	}
	customerService := customers.NewService(pool, customers.NewNotifier(jobClient))
	customers.RegisterJobs(registry, customerService, sender, cfg.MailFrom)
	// A module that caches gets appCache in its NewService.
	cache.RegisterJobs(registry, appCache)

	mux := http.NewServeMux()
	mux.Handle("GET /health", httpx.Health(version))
	api := httpx.NewAPI(mux, version, cfg.AllowedOrigins, authenticator(cfg.Env, l), l)
	registerHTTP(api, services{customers: customerService})
	mux.Handle("/", httpx.Web(files))
	return httpx.SecurityHeaders(cfg.Env == "production", mux), jobClient, nil
}

// services are what the operations of the modules call.
type services struct {
	customers *customers.Service
}

// registerHTTP adds the operations of every module. It must not call the
// services: for the OpenAPI document there are none.
func registerHTTP(api *httpx.API, s services) {
	customers.RegisterHTTP(api, s.customers)
}

// serve writes the log to LOG_FILE, or to stdout without it, and mail to stdout
// if there is no mail server.
func serve(ctx context.Context, stdout io.Writer, withJobs bool) (err error) {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	logs := stdout
	if cfg.LogFile != "" {
		var file io.WriteCloser
		if file, err = openLogFile(cfg.LogFile); err != nil {
			return err
		}
		defer file.Close() // last, after what logs while the app stops
		logs = file
		// Why the app ended belongs in the log too: standard error, where main
		// prints it, may not be kept.
		defer func() {
			if err != nil {
				log.New(file).Error("app stopped", "error", err)
			}
		}()
	}
	sender, err := newSender(cfg, stdout)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	l := log.New(logs)
	defer closePool(pool, l)
	store, closeStore, err := cache.New(cfg.CacheURL, pool)
	if err != nil {
		return fmt.Errorf("CACHE_URL %w", err)
	}
	defer closeStore.Close()
	appCache := cache.NewCache(store, cachePrefix(cfg.BaseURL, pool), l)
	handler, jobClient, err := newApp(cfg, pool, sender, appCache, web.Files(), l)
	if err != nil {
		return err
	}

	// Before the jobs start, so that a second instance, which finds the port
	// taken, never runs any.
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)))
	if err != nil {
		return err
	}
	appCache.Check(ctx)
	warnPending(ctx, pool, l)
	if withJobs {
		if err := jobClient.Start(ctx); err != nil {
			listener.Close()
			return err
		}
	}
	err = httpx.Serve(ctx, listener, handler, l)

	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.JobShutdownTimeout)
	defer cancel()
	if err := jobClient.Stop(stop); err != nil {
		l.Warn("jobs cut off at shutdown", "error", err) // not a failure, as in httpx.Serve
	}
	return err
}

// warnPending only warns, so that an old version can still be started after a new
// one, and the other way round: most of the app may work.
func warnPending(ctx context.Context, pool *pgxpool.Pool, l *slog.Logger) {
	pending, err := db.PendingApp(ctx, pool)
	switch {
	case ctx.Err() != nil: // the app is told to stop while it still starts
	case err != nil:
		l.Warn("cannot tell whether migrations are pending", "error", err)
	case len(pending) > 0:
		l.Warn("migrations are pending, run: app migrate", "migrations", pending)
	}
}

// openLogFile reports a failure as a problem with the setting, without its value.
func openLogFile(path string) (io.WriteCloser, error) {
	file, err := log.OpenFile(path, settings.LogFileSize, settings.LogFiles)
	var failed *fs.PathError
	if errors.As(err, &failed) {
		err = failed.Err
	}
	if err != nil {
		return nil, fmt.Errorf("LOG_FILE cannot be opened: %w", err)
	}
	return file, nil
}

// newSender prints mail when there is no mail server, which production requires.
func newSender(cfg config.Config, stdout io.Writer) (mail.Sender, error) {
	if cfg.SMTPURL == "" {
		return mail.NewConsole(stdout), nil
	}
	sender, err := mail.NewSMTP(cfg.SMTPURL, cfg.MailFrom)
	if err != nil {
		return nil, fmt.Errorf("SMTP_URL %w", err)
	}
	return sender, nil
}

// closePool waits only a moment for connections in use: a request or job that was
// cut off may never give its connection back.
func closePool(pool *pgxpool.Pool, l *slog.Logger) {
	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(settings.DatabaseCloseTimeout):
		l.Warn("database connections cut off at shutdown")
	}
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

// openAPIVersion is fixed, so that api/openapi.json changes only with the API.
const openAPIVersion = "1.0.0"

// openAPI prints the document from which the web client is generated.
func openAPI(stdout io.Writer) error {
	document, err := describedAPI().OpenAPI()
	if err != nil {
		return err
	}
	_, err = stdout.Write(document)
	return err
}

// routes lists the operations by path.
func routes(stdout io.Writer) error {
	operations := describedAPI().Operations()
	slices.SortStableFunc(operations, func(a, b httpx.OperationInfo) int { return strings.Compare(a.Path, b.Path) })
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	for _, o := range operations {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", o.Method, o.Path, o.ID, o.Access)
	}
	return table.Flush()
}

// describedAPI has every operation but no services behind them, so it needs no
// settings and no database.
func describedAPI() *httpx.API {
	api := httpx.NewAPI(http.NewServeMux(), openAPIVersion, nil, signedOut{}, slog.New(slog.DiscardHandler))
	registerHTTP(api, services{})
	return api
}

func printLines(w io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
}

// loadConfig reads the settings from the environment and the .env file.
func loadConfig() (config.Config, error) {
	getenv, err := config.Environment(".env")
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(getenv)
}
