package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/modules/users"
	"example.com/app/internal/platform/backup"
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

// parts are what the modules are made of.
type parts struct {
	cfg    config.Config
	pool   *pgxpool.Pool
	jobs   *jobs.Client
	sender mail.Sender
	cache  *cache.Cache
	log    *slog.Logger
}

// addModules is the one place that knows every module. It makes a module's service,
// which may also need the service of another module, and adds its jobs and its
// operations. For the OpenAPI document all parts are empty: pass them on, but do not
// use them here.
func addModules(api *httpx.API, p parts) {
	userService := users.NewService(p.pool, p.jobs, p.cfg.AppKey)
	userService.AllowedDomains = settings.AllowedEmailDomains
	users.RegisterJobs(p.jobs, userService, p.sender, p.cfg.BaseURL, p.log)
	users.RegisterHTTP(api, userService, p.cfg.HTTPS())

	customerService := customers.NewService(p.pool, p.jobs)
	customers.RegisterJobs(p.jobs, customerService, p.sender, p.cfg.MailFrom)
	customers.RegisterHTTP(api, customerService)
}

// newApp connects the modules, and serves files as the web app. It returns every
// route, so tests can call the app without a port, and the jobs, which the caller
// may start.
func newApp(cfg config.Config, pool *pgxpool.Pool, sender mail.Sender, appCache *cache.Cache, files fs.FS, l *slog.Logger) (http.Handler, *jobs.Client, error) {
	jobClient, err := jobs.New(pool, l)
	if err != nil {
		return nil, nil, err
	}
	jobs.RegisterJobs(jobClient)
	cache.RegisterJobs(jobClient, appCache)
	if cfg.Backup != nil {
		backup.RegisterJobs(jobClient, backup.New(*cfg.Backup, cfg.DatabaseURL, version), sender, l)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /health", httpx.Health(version))
	api := httpx.NewAPI(mux, version, cfg.AllowedOrigins, users.NewAuthenticator(pool, cfg.HTTPS()), l)
	if err := api.TrustOrigin(cfg.BaseURL); err != nil {
		return nil, nil, fmt.Errorf("BASE_URL: %w", err)
	}
	addModules(api, parts{cfg, pool, jobClient, sender, appCache, l})
	mux.Handle("/", httpx.Web(files))
	inProduction := cfg.Env == "production"
	var handler http.Handler = mux
	if inProduction {
		// The first is the outer one: only what the web server in front sends has an
		// X-Forwarded-For that can be believed.
		handler = httpx.OnlyFromProxy(cfg.ProxySecret, l, httpx.WarnUnforwarded(l, mux))
	}
	return httpx.SecurityHeaders(inProduction, handler), jobClient, nil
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
	l := log.New(logs)
	app, err := open(ctx, cfg, stdout, l)
	if err != nil {
		return err
	}
	defer app.close()

	app.cache.Check(ctx)
	warnPending(ctx, app.pool, l)
	if withJobs {
		warnBackup(ctx, cfg, l)
	}
	// In production the old and the new version share the port during a deploy, and from
	// here on the new one gets half of the connections. So what can take long comes before
	// this. The jobs come after it: an app that finds the port taken never runs any.
	listener, err := httpx.Listen(ctx, cfg.Port, cfg.Env == "production")
	if err != nil {
		return err
	}
	if withJobs {
		if err := app.jobs.Start(ctx); err != nil {
			listener.Close()
			return err
		}
	}
	err = httpx.Serve(ctx, listener, app.handler, l)

	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.JobShutdownTimeout)
	defer cancel()
	if err := app.jobs.Stop(stop); err != nil {
		l.Warn("jobs cut off at shutdown", "error", err) // not a failure, as in httpx.Serve
	}
	return err
}

// runJob works one job now, for development. The app may run at the same time.
func runJob(ctx context.Context, kind string, stdout, stderr io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if cfg.Env != "development" {
		return errors.New("app job run works only with ENV=development")
	}
	if _, err := db.ParseLocal(cfg.DatabaseURL); err != nil {
		return err
	}
	app, err := open(ctx, cfg, stdout, log.New(stderr))
	if err != nil {
		return err
	}
	defer app.close()
	if kind == "" {
		fmt.Fprintln(stdout, strings.Join(app.jobs.Kinds(), "\n"))
		return nil
	}
	if err := app.jobs.Run(ctx, kind); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "done:", kind)
	return nil
}

// opened is the app with everything it needs.
type opened struct {
	handler http.Handler
	jobs    *jobs.Client
	cache   *cache.Cache
	pool    *pgxpool.Pool
	close   func()
}

// open connects to the database, the cache and the mail server. Without a mail
// server, mail goes to stdout.
func open(ctx context.Context, cfg config.Config, stdout io.Writer, l *slog.Logger) (_ *opened, err error) {
	sender, err := newSender(cfg, stdout)
	if err != nil {
		return nil, err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, withoutSettings(err)
	}
	store, closeStore, err := cache.New(cfg.CacheStore, cfg.RedisURL, pool)
	if err != nil {
		closePool(pool, l, settings.DatabaseCloseTimeout)
		return nil, fmt.Errorf("REDIS_URL %w", err)
	}
	closeAll := func() {
		closeStore.Close()
		closePool(pool, l, settings.DatabaseCloseTimeout)
	}
	appCache := cache.NewCache(store, cachePrefix(cfg.BaseURL, pool), l)
	handler, jobClient, err := newApp(cfg, pool, sender, appCache, web.Files(), l)
	if err != nil {
		closeAll()
		return nil, err
	}
	return &opened{handler, jobClient, appCache, pool, closeAll}, nil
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
	if err != nil {
		return nil, logFileProblem(err)
	}
	return file, nil
}

func logFileProblem(err error) error {
	if failed, ok := errors.AsType[*fs.PathError](err); ok {
		err = failed.Err
	}
	return fmt.Errorf("LOG_FILE cannot be opened: %w", err)
}

// closePool waits only a moment for connections in use: a request or job that was
// cut off may never give its connection back.
func closePool(pool *pgxpool.Pool, l *slog.Logger, limit time.Duration) {
	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(limit):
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
	return withoutSettings(err)
}

// migrationStatus prints the names of the pending migrations, one on each line, and
// nothing if there are none, for scripts that deploy.
func migrationStatus(ctx context.Context, stdout io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	pending, err := db.Pending(ctx, cfg.DatabaseURL)
	printLines(stdout, pending)
	return withoutSettings(err)
}

// withoutSettings gives an error of a database that does not answer without the user, the
// host and the name of the database: what a command says can leave the server.
func withoutSettings(err error) error {
	if db.Unreachable(err) {
		return errors.New(db.Reason(err))
	}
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

// describedAPI has every operation but nothing behind them, so it needs no settings
// and no database.
func describedAPI() *httpx.API {
	api := httpx.NewAPI(http.NewServeMux(), openAPIVersion, nil, users.NewAuthenticator(nil, false), slog.New(slog.DiscardHandler))
	addModules(api, parts{})
	return api
}

func printLines(w io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
}

// loadConfig reads the settings from the environment and the .env file. It is a variable
// so that a test can try what settings.go has not chosen.
var loadConfig = func() (config.Config, error) {
	getenv, err := config.Environment(".env")
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(getenv)
}
