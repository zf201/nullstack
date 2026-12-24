# Milestone 1: Skeleton Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A runnable project in `template/` with one feature from Postgres to screen, types generated from Go, one command that checks everything, and `null new` to start a project from it.

**Architecture:** One Go binary (`cmd/app`) serves a Huma API and the embedded Preact app, and runs River jobs. Business code lives in `internal/modules/<domain>`, shared technical code in `internal/platform`. `cmd/dev` holds the project's own commands; the installed `null` command forwards to it.

**Tech Stack:** Go, Huma, pgx, sqlc, goose, River, go-mail, Preact, TypeScript, Vite, Tailwind, preact-iso, TanStack Query, Hey API, Vitest, ESLint.

**Spec:** `docs/superpowers/specs/2026-12-24-nullstack-design.md` (sections 3 to 7, 10, 13; milestone 1 in section 14)

## Global Constraints

- Everything below lives in `template/` unless the path starts with `cli/`, `docs/` or `.github/`. Go module path: `example.com/app`.
- Go `1.27.5` in `go.mod` (sqlc needs it). TypeScript `6.0.3`: typescript-eslint does not support 7 yet.
- Exact versions: huma v2.41.0, pgx v5.13.0, goose v3.30.2, river v0.51.3, sqlc v1.32.0, go-mail v0.8.2, golangci-lint v2.16.0; preact 11.3.0, vite 8.4.4, vitest 5.1.2, tailwindcss 4.3.5, @tanstack/preact-query 5.108.7, preact-iso 2.12.2, @hey-api/openapi-ts 0.99.0. No `^` or `~` in `package.json`.
- No npm package, direct or transitive, is younger than 7 days: attacks usually sit in fresh releases.
- `.npmrc`: `ignore-scripts=true`, `save-exact=true`. Lockfiles committed.
- All SQL runs on Postgres 13. The development database is Postgres 13, so newer syntax fails early.
- IDs are UUIDs made by `gen_random_uuid()`. Times are `timestamptz`, UTC.
- `platform` never imports `modules`. Modules import only each other's root package.
- Generated files are committed and never edited by hand.
- Values a project may want to change, and that are the same on every server, are constants in `internal/settings/settings.go`, grouped and each with a one-line comment. Values that differ per server, and secrets, come from the environment through `platform/config`. Values nobody would tune stay next to their code. `settings` imports nothing from the app; the wiring in `cmd/app` or the package itself reads it, and tests pass their own smaller values instead of changing it.
- Development ports: API 8080, web 5173, Postgres 55432. The app listens on `127.0.0.1` only.
- Runtime dependencies beyond the spec's list need a decision record. `github.com/google/uuid` is allowed.
- No client names, server names or personal data anywhere: the repository is public.
- Commit messages end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`. Do not push.

## Review Focus

1. A name of only spaces, or an email with surrounding spaces and capitals: refused with a field error, or cleaned before saving. (Task 4)
2. Searching for `%` or `_`: matches those characters, not everything. (Task 4)
3. Two processes migrating at the same moment, as in overlapping starts: both succeed, each migration runs once. (Task 2)
4. The database is unreachable at start: exit within 10 seconds with a message that names the problem and never prints the password. (Task 2)
5. Saving fails in the form: what the person typed is still there, and the message is next to the right field. (Task 6)

## File Map

```
template/
  cmd/app/main.go              subcommands: serve, migrate, openapi
  cmd/app/app.go               wires config, db, modules, jobs, http
  cmd/dev/                     main.go check.go gen.go db.go dev.go run.go
  internal/settings/           settings.go: limits, sizes and times, the same on every server
  internal/platform/config/    typed settings from environment and .env
  internal/platform/log/       slog JSON, email masking
  internal/platform/db/        pool, transactions, migrate
  internal/platform/httpx/     server, API registration, access, problems, web files
  internal/platform/jobs/      River client
  internal/platform/mail/      sender, console sender
  internal/platform/testkit/   fresh database, API client
  internal/modules/customers/  the example slice
  db/migrations/  db/embed.go
  api/openapi.json  sqlc.yaml  .golangci.yml  compose.yaml  .env.example
  tools/go.mod                 sqlc, golangci-lint, govulncheck: kept out of the app's dependencies
  web/                         package.json, vite, eslint, src/, embed.go
  AGENTS.md  CLAUDE.md
cli/                           installed `null` command: forwards, new, version, update
.github/workflows/ci.yml
```

---

### Task 1: An app that starts, answers and stops

**Files:** Create `go.mod`, `cmd/app/main.go`, `cmd/app/app.go`, `internal/platform/config/config.go`, `internal/platform/log/log.go`, `internal/platform/httpx/server.go`, `.env.example`, `.gitignore`. Tests next to each.

**Interfaces — Produces:**
```go
package config
type Config struct { Env, DatabaseURL, BaseURL, SMTPURL, MailFrom string; Port int } // Env: development | test | production
func Load(getenv func(string) string) (Config, error) // all problems in one error
func ReadDotEnv(path string) (map[string]string, error) // missing file: empty map. Real environment wins

package log
func New(w io.Writer) *slog.Logger // JSON; masks emails in every string value and message
func MaskEmails(s string) string

package httpx
func Serve(ctx context.Context, addr string, h http.Handler, l *slog.Logger) error // stops accepting on ctx end, finishes open requests, max 8 s
func Health(version string) http.Handler // {"ok":true,"version":"..."}; Cache-Control: no-store
```
`var version = "dev"` in `cmd/app`, set with `-ldflags -X main.version`.

- [ ] **Step 1: Write failing tests**
  - `TestLoadReportsEveryProblem`: empty environment gives an error containing `DATABASE_URL`, `BASE_URL` and `MAIL_FROM`.
  - `TestLoadProductionNeedsHTTPS`: `ENV=production`, `BASE_URL=http://x.test` gives an error containing `BASE_URL must start with https://`.
  - `TestLoadNeverPrintsValues`: `DATABASE_URL=postgres://u:secret@h/d` with `PORT=abc`: error contains `PORT`, not `secret`.
  - `TestMaskEmails`: `"to ana.novak@example.com ok"` becomes `"to an***@example.com ok"`.
  - `TestLogEscapesLineBreaks`: logging a path with `"\n{\"level\":\"ERROR\"}"` writes exactly one line.
  - `TestServeFinishesOpenRequests`: handler sleeps 300 ms; cancel ctx after 50 ms; the client still gets 200 and `Serve` returns nil.
- [ ] **Step 2:** `go test ./...` → FAIL, undefined names.
- [ ] **Step 3: Implement.** `PORT` defaults to 8080. `ENV` is required: a server that forgot it must not behave like development. `SMTP_URL` is required only in production. Listen on `127.0.0.1`.
- [ ] **Step 4:** `go test ./...` → PASS. `go run ./cmd/app serve` with `.env.example` values, `curl 127.0.0.1:8080/health` → `{"ok":true,"version":"dev"}`.
- [ ] **Step 5:** Commit `Add app that starts, answers health and stops cleanly`.

### Task 2: Database, migrations, a fresh database per test

**Files:** Create `compose.yaml` (`postgres:13-alpine`, `127.0.0.1:55432`, health check), `db/embed.go`, `db/migrations/00001_base.sql`, `internal/platform/db/{db,migrate}.go`, `internal/platform/testkit/database.go`. Modify `cmd/app/main.go`.

**Interfaces — Produces:**
```go
package db
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) // max 5 connections, gives up after 10 s
func InTx(ctx context.Context, p *pgxpool.Pool, fn func(pgx.Tx) error) error
func Migrate(ctx context.Context, url string, l *slog.Logger) (applied []string, err error) // goose, then River
func Pending(ctx context.Context, url string) ([]string, error)

package testkit
func Database(t testing.TB) *pgxpool.Pool // own migrated database, dropped after the test
```
`app migrate` applies and lists. `app migrate --status` prints pending names, one per line.

- [ ] **Step 1: Write failing tests**
  - `TestDatabasesAreSeparate`: two `testkit.Database` pools; a table made in one is missing in the other.
  - `TestMigrateTwiceAtOnce`: on an empty database, two goroutines call `Migrate`; both return nil; `goose_db_version` holds each version once; table `river_job` exists.
  - `TestFailedMigrationLeavesNothing`: with a test file set whose second migration creates a table and then fails, the first stays, that table is absent, the error names the file.
  - `TestOpenUnreachable`: port 1 on localhost; error within 11 s, contains `cannot reach the database`, does not contain the password.
- [ ] **Step 2:** `docker compose up -d --wait && go test ./internal/platform/...` → FAIL.
- [ ] **Step 3: Implement.** Take a session advisory lock around goose and River together. `Migrate` calls an unexported `migrate(ctx, url, fsys fs.FS, l)` so tests can pass their own files. Test databases: one template database named from a hash of all migration files, created under an advisory lock, then `CREATE DATABASE ... TEMPLATE`. Server from `TEST_DATABASE_URL`, default the compose database. When it is unreachable the test fails with `run: null db up`.
- [ ] **Step 4:** Tests → PASS. Run them again with `TEST_DATABASE_URL` pointing at a temporary container of the newest stable Postgres → PASS.
- [ ] **Step 5:** Commit `Add database, migrations and per-test databases`.

### Task 3: API registration that is closed by default

**Files:** Create `internal/platform/apperr/apperr.go`, `internal/platform/httpx/{api,access,problem,request}.go`, `internal/platform/testkit/client.go`. Modify `cmd/app/app.go`.

**Interfaces — Produces:**
```go
package httpx
type User struct { ID uuid.UUID; Email string }
type Authenticator interface { User(r *http.Request) (*User, error) } // nil, nil: not signed in
func CurrentUser(ctx context.Context) *User
type Access struct{ /* unexported */ }
func Public() Access; func SignedIn() Access
type API struct{ /* wraps huma.API */ }
func NewAPI(mux *http.ServeMux, version string, auth Authenticator, l *slog.Logger) *API
func Register[I, O any](a *API, access Access, op huma.Operation, h func(context.Context, *I) (*O, error))
func (a *API) OpenAPI() ([]byte, error)       // indented JSON, same bytes every time
func (a *API) Operations() []OperationInfo    // Method, Path, ID, Access: used by tests and `null routes`

package apperr // no HTTP: services return these, httpx turns them into problems
func NotFound(what string) error
func Conflict(code, message string) error
func Invalid(field, message string) error     // 422 with a field error

package testkit
func Client(t testing.TB, h http.Handler) *APIClient // JSON helpers; .As(user) sets the signed-in user
```
Problem body: `{"status","title","code","errors":[{"field","message"}]}`, content type `application/problem+json`. Field names match the JSON names, without `body.`.

- [ ] **Step 1: Write failing tests**
  - `TestRegisterWithoutAccessPanics`: `Register(a, Access{}, op, h)` panics with the operation ID in the message.
  - `TestAccess`, table: Public / SignedIn against anonymous / signed in → 200,200 / 401,200.
  - `TestValidationProblem`: a missing required `name` gives 422, code `invalid`, `errors[0].field == "name"`.
  - `TestUnexpectedErrorIsHidden`: a handler returning `errors.New("password=x")` gives 500, body without `password`, and the log has the error.
  - `TestBodyLimit`: a 2 MB body gives 413.
  - `TestCrossSiteRefused`: POST with `Sec-Fetch-Site: cross-site` gives 403.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement** with `humago` and `http.CrossOriginProtection`. Body limit 1 MB. Real sign-in is milestone 4: until then `cmd/app` uses `devAuth`, which returns a fixed user `dev@example.com` when `Env == "development"`, and in production an authenticator that always answers "not signed in". Test both.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `Add API registration with required access rules`.

### Task 4: The customers module, end to end in Go

**First, in its own commit `Collect tunable values in settings.go`:** create `internal/settings/settings.go` and move there what tasks 1 to 3 hard-coded and a project may want to change: request body limit, shutdown time, database connections and connect timeout. The page size of this task joins them. No behaviour changes; existing tests stay green.

**Files:** Create `db/migrations/00002_customers.sql`, `sqlc.yaml`, `tools/go.mod`, `internal/modules/customers/{customers,service,http}.go`, `queries.sql`, `internal/db/` (generated), `service_test.go`, `http_test.go`.

**Interfaces — Produces:**
```go
package customers
type Customer struct { ID uuid.UUID `json:"id"`; Name string `json:"name"`; Email string `json:"email"`; CreatedAt time.Time `json:"createdAt"` }
type NewCustomer struct { Name string `json:"name" minLength:"1" maxLength:"200"`; Email string `json:"email" format:"email" maxLength:"254"` }
type Page struct { Items []Customer `json:"items"`; Next string `json:"next,omitempty"` }
type Notifier interface { CustomerCreated(ctx context.Context, tx pgx.Tx, id uuid.UUID) error }
func NewService(pool *pgxpool.Pool, n Notifier) *Service
func (s *Service) Create(ctx context.Context, in NewCustomer) (Customer, error)
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Customer, error)
func (s *Service) List(ctx context.Context, search, after string) (Page, error) // 50 per page, newest first
func RegisterHTTP(a *httpx.API, s *Service)
```
| Operation ID | Route | Access |
|---|---|---|
| `list-customers` | `GET /api/customers?search=&after=` | SignedIn |
| `create-customer` | `POST /api/customers` → 201 | SignedIn |
| `get-customer` | `GET /api/customers/{id}` | SignedIn |

Table `customers`: `id`, `name`, `email`, `created_at`; unique index on `lower(email)`.

- [ ] **Step 1: Write failing tests**
  - `TestCreateCleansInput`: `"  Ana "`, `" Ana@Example.COM "` is stored as `Ana`, `ana@example.com`.
  - `TestCreateRefusesBlankName`: `"   "` → `Invalid("name", …)`.
  - `TestCreateDuplicateEmail`: second create, different capitals → Conflict, code `email_taken`.
  - `TestSearchIsLiteral`: names `100% Cotton` and `Other`; searching `%` finds only the first; same for `_`.
  - `TestListPages`: 120 rows with the same `created_at`; following `next` returns 50, 50, 20, no duplicates.
  - HTTP: unknown ID → 404; `not-a-uuid` → 422; bad `after` → 422; anonymous → 401 on every route.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** sqlc output goes to `internal/modules/customers/internal/db`, one block per module in `sqlc.yaml`, `uuid` mapped to `uuid.UUID`. Page position is `created_at, id`, base64url. Escape `\ % _` before `ILIKE`. Run sqlc with `go tool -modfile=tools/go.mod sqlc generate`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `Add customers module`.

### Task 5: Jobs and mail

**Files:** Create `internal/platform/jobs/jobs.go`, `internal/platform/mail/mail.go`, `internal/modules/customers/jobs.go`, tests. Modify `cmd/app/app.go`.

**Interfaces — Produces:**
```go
package jobs
type Registry struct{ /* workers and schedules */ }
func NewRegistry() *Registry
func Add[A river.JobArgs](r *Registry, w river.Worker[A])
type Client struct{ /* wraps river.Client */ }
func New(p *pgxpool.Pool, r *Registry, l *slog.Logger) (*Client, error)
func (c *Client) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs) error
func (c *Client) Start(ctx context.Context) error; func (c *Client) Stop(ctx context.Context) error

package mail
type Message struct { To, Subject, Text, HTML string }
type Sender interface { Send(ctx context.Context, m Message) error }
func NewSMTP(url, from string) (Sender, error); func NewConsole(w io.Writer) Sender
```
Job `customers.created` with only `{"customerId"}`: loads the customer and sends an email with subject `New customer: <name>` to `MAIL_FROM`.

- [ ] **Step 1: Write failing tests**
  - `TestCustomerCreatedSendsMail`: create, run the job client with a recording sender; one message, subject `New customer: Ana`.
  - `TestRolledBackCreateSendsNothing`: a transaction that inserts the job and then fails leaves no row in `river_job`.
  - `TestJobHoldsIDsOnly`: the stored `args` equal `{"customerId":"<id>"}`.
  - `TestMissingCustomerIsSkipped`: the job for a deleted customer finishes without error or mail.
  - `TestSubjectLineBreaks`: a name with `"\r\nBcc: x@example.com"` cannot add a header.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** `app serve` starts jobs, and stops them after the HTTP server. `app serve --no-jobs` runs without workers (the deploy trial in milestone 2 uses it). Console sender when `SMTP_URL` is empty.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `Add jobs and mail`.

### Task 6: Generated client and the first screen

**Files:** Create `web/` (`package.json`, `.npmrc`, `vite.config.ts`, `tsconfig.json`, `openapi-ts.config.ts`, `index.html`, `public/.gitkeep`, `embed.go`, `src/main.tsx`, `src/styles.css`, `src/lib/problem.ts`, `src/api/` generated, `src/features/customers/{CustomerList,CustomerForm}.tsx`, `src/pages/CustomersPage.tsx`, tests), `api/openapi.json`, `internal/platform/httpx/{web,cors}.go`. Modify `cmd/app/main.go`, `cmd/app/app.go`.

**Interfaces — Produces:**
- `app openapi` prints the OpenAPI document without a database or settings.
- `npm run gen` writes `web/src/api/` from `api/openapi.json`: types, fetch client, `@tanstack/preact-query` options.
- `fieldErrors(error: unknown): Record<string, string>` and `messageFor(error: unknown): string` in `lib/problem.ts`.
- `func Web(files fs.FS) http.Handler`: files under `/assets/` cached for a year; other paths get `index.html` with `no-store`; `/api/*` never falls back to HTML. Sets a Content-Security-Policy allowing only own sources plus `settings.ExtraScriptSources`, `ExtraStyleSources`, `ExtraFontSources`, `ExtraImageSources`, `ExtraConnectSources` (all empty), `X-Content-Type-Options: nosniff`, no framing by other sites, `Referrer-Policy: strict-origin-when-cross-origin`, and HSTS in production.
- `ALLOWED_ORIGINS` in the environment, comma-separated exact origins, empty by default. Empty: no CORS headers at all. An allowed origin gets CORS headers with credentials, `Vary: Origin`, preflight answers before the access check, and is trusted by the cross-site check. `*`, a path, and `http://` in production are settings errors. In `httpx/cors.go`, wired through `NewAPI`.

- [ ] **Step 1: Write failing tests**
  - Go: `/customers` → 200 HTML; `/api/nope` → 404 problem JSON; `/assets/missing.js` → 404; `app openapi` twice gives identical bytes.
  - Go, `TestCORS`: an allowed origin, one that is not allowed, the look-alike `https://app.example.com.evil.example`, and `null`; preflight for a sign-in route answers 204 without sign-in; POST from an allowed origin on another site passes the cross-site check, from any other gets 403; with an empty list no answer has a CORS header.
  - Go, `TestSecurityHeaders`: on HTML, API and error answers.
  - Web, `CustomerForm`: on a 422 for `email`, the message is tied to the email input with `aria-describedby`, and both typed values are still there. On a network failure a general message shows and the values stay.
  - Web, `CustomerList`: loading, empty, error with a retry button, and rows.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** JSX from `preact`, no `preact/compat`. Vite proxies `/api` and `/health` to 8080. `embed.go` embeds `all:dist`; `public/.gitkeep` keeps the folder valid before the first build. Plain Tailwind styling: components and tokens are milestone 3.
- [ ] **Step 4:** `npm test && npm run build`, `go test ./...` → PASS. Start the built app, open `/customers` in a browser, add a customer, reload, it is listed, and the console prints the email.
- [ ] **Step 5:** Commit `Add generated client and customers screen`.

### Task 7: The project's own commands

**Files:** Create `cmd/dev/*.go`, tests, `AGENTS.md` (under 150 lines: commands, map, rules a machine cannot check), `CLAUDE.md` (`@AGENTS.md`).

**Interfaces — Produces:** `go run ./cmd/dev <command>`:

| Command | Does |
|---|---|
| `dev` | database up, migrate, API with rebuild on Go changes, Vite; prefixed output; Ctrl+C stops all |
| `gen` | sqlc, then OpenAPI, then web client |
| `check` | the steps below; `--fast` limits Go tests to changed packages and the packages that import them, and skips web when nothing in `web/` or `api/` changed |
| `db up`, `migrate`, `reset`, `shell` | local database only: refuses any host except localhost |
| `routes` | method, path, operation, access |

`check` runs first `gen` into a temporary folder and compares, then in parallel: gofmt, golangci-lint, `go test ./...`, `tsc --noEmit`, ESLint, Prettier, Vitest. When `web/package-lock.json` differs from the main branch, and always in CI, it also checks the publish date of every package in it: younger than 7 days fails, naming the package, its age and the newest version old enough. Without a network this is a warning locally and a failure in CI.
```go
type Step struct { Name, Dir string; Cmd []string; Fix string } // Fix: the command that repairs it
func RunSteps(ctx context.Context, w io.Writer, steps []Step) (failed int) // success: one line each; failure: full output and Fix
```

- [ ] **Step 1: Write failing tests**
  - `TestRunSteps`: one passing and one failing step → 1; output has the failing command's text and its `Fix`, and not the passing one's output.
  - `TestResetRefusesRemote`: `DATABASE_URL` on host `db.example.com` → error `only works on a local database`.
  - `TestStaleGeneratedFiles`: a changed byte in a copy of `api/openapi.json` is reported by name with `null gen`.
  - `TestPackageAge`: with a fake registry, a transitive package 6 days old fails and is named, one of 8 days passes; an unreachable registry warns locally and fails with `CI=true`.
  - `TestUnknownCommand`: `chek` → suggests `check`, exit code 2.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement** with the standard library. No colour when not in a terminal.
- [ ] **Step 4:** Tests → PASS. `go run ./cmd/dev check` passes in under 60 s on the second run; write the measured time in the commit body.
- [ ] **Step 5:** Commit `Add project commands and agent guide`.

### Task 8: Boundaries that lint enforces

**Files:** Create `.golangci.yml`, `web/eslint.config.js`, `web/prettier.config.js`, `internal/platform/boundaries_test.go`, `web/eslint.test.ts`.

Rules: `platform` may not import `modules`; `net/http` and huma only in `http.go` files, `platform/httpx`, `cmd` and tests; pgx queries outside `internal/db` only in `platform`; web imports only `pages → features → layouts → ui`, no feature to feature, and `ui` and `layouts` never import `api`; no `any`.

- [ ] **Step 1: Write failing tests** that run the linters on small bad samples (in `testdata/`, excluded from normal runs) and expect each rule to report, with a message that says what to do instead. One good sample per tool reports nothing.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement** the configuration. Fix anything it finds in the code.
- [ ] **Step 4:** Tests and `go run ./cmd/dev check` → PASS.
- [ ] **Step 5:** Commit `Enforce module and layer boundaries`.

### Task 9: The installed `null` command and CI

**Files:** Create `cli/go.mod` (`github.com/zf201/nullstack/cli`), `cli/cmd/null/main.go`, `cli/internal/project/project.go`, tests, `.github/workflows/ci.yml`. Modify `README.md`.

**Interfaces — Produces:** `func Find(dir string) (root string, err error)`: nearest parent with `cmd/dev/main.go` and `go.mod`. `null <args>` runs `go run ./cmd/dev <args>` there, passes on input, output, signals and exit code. Outside a project: `not inside a nullstack project`, exit code 2.

- [ ] **Step 1: Write failing tests:** `TestFindFromSubfolder`, `TestFindOutside`, `TestExitCodePassedOn` (a fake project whose `cmd/dev` exits with 3).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** CI on push and pull request: `cmd/dev check` against service containers `postgres:13` and the newest stable major version, CLI tests, and `govulncheck` for both modules. Actions pinned to full commit hashes, `permissions: contents: read`, `npm ci`.
- [ ] **Step 4:** Tests → PASS. `go install ./cli/cmd/null`, then `null check` from `template/web/src` passes. CI itself is confirmed at the first push, which needs the owner's go-ahead.
- [ ] **Step 5:** Commit `Add null command and CI`.

### Task 10: `null new`

**Files:** Create `cli/internal/scaffold/{scaffold,source}.go`, tests. Modify `cli/cmd/null/main.go`, `.github/workflows/ci.yml`, `README.md`.

**Interfaces:**
- Consumes: `project.Find`, the finished `template/`.
- Produces:
```go
package scaffold
type Options struct { Name, Module, Dir string } // Module defaults to Name, Dir to ./Name
func Create(ctx context.Context, src fs.FS, o Options) error
func FromGitHub(ctx context.Context, version string) (fs.FS, error) // template/ from the tag cli/<version>
```
`null new <name> [--module path] [--from <template folder>]`. Names: `^[a-z][a-z0-9-]{1,38}[a-z0-9]$`.

- [ ] **Step 1: Write failing tests**
  - `TestCreateRenames`: no file contains `example.com/app` afterwards; `go.mod` has the new module; the database name in `.env`, `.env.example` and `compose.yaml` is the project name with `-` as `_`.
  - `TestCreateRefusesExistingFolder`: a non-empty target is refused and unchanged.
  - `TestCreateCleansUpOnFailure`: a source that fails halfway leaves no target folder.
  - `TestBadNames`: `My App`, `../x`, `-x`, empty: refused, nothing written.
  - `TestArchiveStaysInside`: an archive entry `../../evil` or a symbolic link is refused.
  - `TestLocalFilesNotCopied`: `.env`, `node_modules`, `web/dist` content and `.git` in the source are left out.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** Create in a temporary folder next to the target, rename at the end. Then `git init` and a first commit; without a git identity, skip the commit and say so. A `dev` build of the CLI has no matching tag, so it requires `--from`. Finish by printing the next steps: `cd <name>`, `npm ci --prefix web`, `null dev`.
- [ ] **Step 4:** Tests → PASS. Real run: `null new demo-app --from template` in a temporary folder, then `null check` inside it passes. CI does the same.
- [ ] **Step 5:** Commit `Add null new`.

### Task 11: `null version` and `null update`

**Files:** Create `cli/internal/selfupdate/selfupdate.go`, tests. Modify `cli/cmd/null/main.go`, `README.md`.

**Interfaces — Produces:**
```go
package selfupdate
func Current() string // from debug.ReadBuildInfo; "dev" for local builds
type Go interface { Latest(ctx context.Context) (string, error); Install(ctx context.Context, version string) error; BinDir(ctx context.Context) (string, error) }
func Update(ctx context.Context, g Go, w io.Writer, current, running string, checkOnly bool) error
```
`null update` finds the newest release with `go list -m -versions`, shows `v0.1.0 → v0.2.0` and runs `go install github.com/zf201/nullstack/cli/cmd/null@<version>`. `null update --check` only reports.

- [ ] **Step 1: Write failing tests** with a fake `Go`
  - `TestUpToDate`: nothing installed, says so.
  - `TestUpdates`: installs exactly the newest version, never `latest`.
  - `TestIgnoresPreReleases`: `v0.3.0-rc.1` is not offered.
  - `TestOtherLocation`: the running file is not in Go's bin folder: says which copy was updated and which one is running.
  - `TestInstallFails`: the error is shown and the old version stays.
  - `TestDevBuild`: a local build is not replaced; the message says why.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** Never set `GONOSUMDB`, `GONOSUMCHECK`, `GOFLAGS=-insecure` or `GOPRIVATE`: Go's checksum verification must stay on. Only the CLI updates itself; projects are never changed.
- [ ] **Step 4:** Tests → PASS. A real update is confirmed after the first two releases, which need the owner's go-ahead.
- [ ] **Step 5:** Commit `Add null version and null update`.

### Task 12: Cache with three drivers

**Files:** Create `internal/platform/cache/{cache,memory,postgres,redis}.go`, `cache_test.go`, a migration `cache_entries`, `docs/decisions/0001-cache.md`. Modify `config.go`, `cmd/app/app.go`, `compose.yaml`, `.env.example`, `.github/workflows/ci.yml`, `AGENTS.md`.

**Interfaces — Produces:**
```go
package cache
type Store interface {
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error // ttl <= 0 is an error
	Delete(ctx context.Context, key string) error
}
func New(url string, p *pgxpool.Pool) (Store, io.Closer, error) // memory | postgres | redis:// | rediss://
type Cache struct{ /* Store, logger, key prefix */ }
func Remember[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, load func(context.Context) (T, error)) (T, error)
func (c *Cache) Forget(ctx context.Context, key string)
```
Setting `CACHE_URL`, default `postgres`. Library: `github.com/redis/go-redis/v9`, recorded in the decision.

- [ ] **Step 1: Write failing tests.** One suite runs against all three drivers: set then get; missing key; expired entry is not found; overwrite; delete; binary values; a 300-character key; two goroutines on one key under `-race`. Plus:
  - `TestMemoryIsBounded`: at most 10,000 entries and 64 MB; the least recently used go first.
  - `TestRememberSurvivesBrokenStore`: a store that always fails still returns the loaded value, logs one warning, and calls `load` once.
  - `TestRememberDoesNotCacheErrors`: a failed `load` is returned and tried again next time.
  - `TestRememberBadData`: stored bytes that are not valid JSON for `T` count as a miss.
  - `TestCacheURLErrors`: `mysql://x` names the allowed values; a password in the URL is never shown.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement.** The memory limits and the 500 ms go in `settings.go`. Postgres: an `UNLOGGED` table, expired rows removed by an hourly job. Store calls get at most 500 ms. Redis runs in `compose.yaml` under the profile `redis` and in CI; without `TEST_REDIS_URL` its tests are skipped with a message, and CI always sets it.
- [ ] **Step 4:** Run → PASS with all three drivers.
- [ ] **Step 5:** Commit `Add cache with memory, Postgres and Redis drivers`.

Cached data must be recomputable. Sessions, sign-in codes and rate limits stay in database tables; `AGENTS.md` says so.

### Task 13: Log files that rotate

**Files:** Create `internal/platform/log/file.go`, `file_test.go`. Modify `config.go`, `cmd/app/app.go`, `.env.example`, `.gitignore`, `AGENTS.md`.

**Interfaces — Produces:**
```go
package log
func OpenFile(path string, maxSize int64, maxFiles int) (io.WriteCloser, error)

package settings
const LogFileSize = 5 << 20 // 5 MB
const LogFiles = 3          // app.log, app.log.1, app.log.2
```
Setting `LOG_FILE`, optional. Set: `serve` logs to that file. Empty: standard output, as in development.

- [ ] **Step 1: Write failing tests** (with small sizes)
  - `TestRotates`: after writing five files' worth, exactly three files exist, none over the limit, and the newest lines are in `app.log`.
  - `TestLinesStayWhole`: every line in every file is complete JSON; a line never spans two files.
  - `TestTwoProcesses`: two writers on one path, writing at once across several rotations, as in a deploy overlap: no broken line, at most three files, and each writer's last line is present.
  - `TestContinuesAfterRestart`: opening an existing file appends to it and counts its size.
  - `TestLongLine`: a single entry over the limit is written whole to a fresh file.
  - `TestWriteFailureKeepsAppRunning`: when the file cannot be written, the line goes to standard error and the caller gets no panic.
  - `TestPrivate`: files are created with mode 0600.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Implement** with the standard library. Rotation takes a lock on a separate lock file and checks that the open file is still the one at the path, because the other process may have rotated already.
- [ ] **Step 4:** Run with `-race` → PASS.
- [ ] **Step 5:** Commit `Add rotating log files`.

### Task 14: README, docs and `llms.txt`

**Files:** Rewrite `README.md`. Create `docs/assets/banner-{light,dark}.svg`, `docs/README.md` and one page each: `getting-started`, `structure`, `commands`, `settings`, `api-and-types`, `jobs-and-mail`, `cache`, `logs`, `security`; `llms.txt`; `template/README.md`; `template/web/public/robots.txt`; a link check in `cli/`, run by CI.

- `README.md`, one screen: banner through `<picture>`, one sentence on what nullstack is, install, `null new`, `null dev`, six short points on what is included, links to the docs. The banner is plain SVG in the 2null1 cyan `#69eff1`, without external fonts, images or scripts, and with alt text.
- Docs describe only what exists. Deployment and sign-in are named as coming, on one line each. Settings and commands match the code.
- `llms.txt` in the root, in the llmstxt.org format: what nullstack is, then every docs page and `template/AGENTS.md` with an absolute raw link and one line on when to read it.
- `robots.txt` in the template allows everything except `/api/`.

- [ ] **Step 1: Write failing tests:** `TestDocsLinks` (every relative link and anchor in `README.md`, `docs/*.md`, `llms.txt` and `template/README.md` exists), `TestLlmsListsEveryPage` (each docs page is listed exactly once), `TestSettingsAreDocumented` (every name in `.env.example` appears in `docs/settings.md`).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3: Write** the pages. Run every command shown once, in a fresh project.
- [ ] **Step 4:** Tests → PASS. Look at the README rendered in light and dark.
- [ ] **Step 5:** Commit `Add README, docs and llms.txt`.

## Finished when

- `null new demo-app` creates a project that passes `null check` untouched.
- In that project: `null dev`, open `/customers`, add a customer, see the email in the console.
- `null check` passes on Postgres 13 and the newest version, in under 60 seconds.
- Changing a JSON field name in Go without `null gen` fails the check and says how to fix it.
