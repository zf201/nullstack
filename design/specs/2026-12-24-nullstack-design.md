# nullstack: design

Status: approved 2026-12-24. The CLI and skills sections were extended at approval, on request.

Items marked **(call)** were chosen by the author of this document, not explicitly agreed. Correct any of them.

## 1. Why

2null1 is a small agency that builds custom web apps, mostly business tools: lists, details, forms, roles, email. It came from Laravel, moved to Node, and wants a backend with a smaller attack surface. Nearly all code is written by coding agents and reviewed by people.

nullstack is the company starter. A new project begins with the boring parts finished and with a structure that keeps agents consistent across projects.

### Goals

1. `null new <name>` gives a running app with sign-in, users, email, jobs and an example feature.
2. Go types are the only source of API types. TypeScript is generated, never written by hand.
3. Clear separation of concerns, enforced by the compiler and lint rather than by good intentions.
4. Agents write as little frontend code as possible: they find and reuse what exists.
5. Fast, trustworthy tests, one command to run everything.
6. The program runs on cPanel first. Nothing in the app may depend on cPanel, so a VPS target (bigger or sensitive apps) can be added later.
7. Few dependencies, calm updates.

### Non-goals

- Porting Laravel. No ORM, no service container, no facades.
- Content sites, web shops, SEO-heavy public sites.
- A VPS target in the first version. It is deferred, see section 12.
- Server-side rendering, realtime collaboration, offline use, mobile apps.
- A published UI library. Components belong to each project.
- Moving existing projects to nullstack.

### Anti-goals: what would make this a failure

- Agents bypass the structure because following it is slower.
- Each project ends up with its own button, dialog and list page.
- An update to the starter's dependencies becomes a project of its own.

## 2. Approaches considered

| Decision | Options | Choice and reason |
|---|---|---|
| Backend | Node, Go | **Go**: large standard library, no install scripts, one binary |
| Frontend | React, Vue, Preact, Solid, Svelte, Mithril | **Preact**: small, calm, official router and TanStack Query support |
| UI components | Radix/shadcn, own components | **Own components** on Tailwind and native `<dialog>`, `popover`, `<select>`, `<input type="date">`. Radix is React-only and was the shakiest part of a Preact trial |
| Type sharing | OpenAPI from Go, protobuf/Connect, direct struct-to-TS tools | **OpenAPI from Go code**: standard, readable, generates client and query hooks |
| cPanel hosting | Node launcher, CGI, direct process | **Direct process** behind an `.htaccess` proxy rule. Tested, no Node needed |
| Deploy | Git on the server, GitHub Actions, CLI over SSH | **CLI over SSH**. GitHub Actions is an optional extra that runs the same server script |

## 3. Stack

**Backend:** Go, `net/http` router, Huma (typed handlers, validation, OpenAPI), pgx, sqlc, goose migrations, River jobs, go-mail **(call)**, minio-go for S3 **(call)**, age for backup encryption **(call)**, `log/slog`.

**Frontend:** Preact, TypeScript (strict), Vite, Tailwind, preact-iso router **(call)**, TanStack Query for Preact, Hey API generator, Lucide icons, `clsx`, `tailwind-merge`, Geist font. Signals only for shared UI state **(call)**.

**Tooling:** golangci-lint, govulncheck, ESLint, Prettier, Vitest, Playwright, npm **(call)**. Tasks run through the `null` command, there is no Makefile **(call)**.

**Database:** PostgreSQL everywhere, also in development and tests. cPanel hosts may offer only an old version (13 was seen), so the code must run on 13 and CI tests both 13 and the current version. River was tested on 13.23 on 2026-12-24: its migrations, transactional, unique and scheduled jobs all work.

Rules: exact versions, lockfiles committed, npm install scripts disabled, new releases adopted after 7 days except security fixes, one batch update a month. A new runtime dependency needs a decision record.

## 4. The nullstack repository

```
nullstack/
  template/     # a complete, runnable project: what `null new` copies
  cli/          # the `null` command, its own Go module
  docs/
```

The template is a real app that runs and is tested in CI as it is. `null new <name>` downloads `template/` at a released tag, replaces the module name and app name, creates `.env`, and makes the first commit. **(call)**

Projects are independent after that. Improvements travel by copying a component or package back into `template/`. The CLI is installed once per computer at a pinned version, so its fixes reach every project. The server script is part of the CLI, not of the project: `null setup` installs and updates it, and the CLI refuses to deploy to a server with a different script version and says to run `null setup`.

## 5. Project layout

```
cmd/app/                  # main.go: serve, migrate, seed, openapi
cmd/dev/                  # the project's own commands: dev, check, gen, make (section 13)
internal/
  modules/
    users/                # one folder per business domain
      users.go            # the module's public surface: types and functions others may use
      http.go             # Huma operations: parse, call service, map result
      service.go          # use cases and transactions
      policy.go           # who may see which record, only when that differs between users
      jobs.go             # River workers, call the service
      queries.sql
      internal/db/        # generated by sqlc
      *_test.go
    auth/  audit/  files/  example module
  platform/               # knows nothing about domains
    config/ db/ httpx/ jobs/ mail/ storage/ log/ testkit/
db/migrations/            # one ordered list for the whole app
api/openapi.json          # generated, committed
web/
  src/ui/ layouts/ features/ pages/ lib/ api/
  embed.go                # the built web app goes into the Go binary
e2e/                      # Playwright
deploy/cpanel/
docs/decisions/
AGENTS.md  compose.yaml
```

### Backend rules

- **HTTP → service → queries.** Handlers hold no business logic. Services do not know about HTTP.
- **A module's database code cannot be imported by another module.** It lives in the module's own `internal/` folder, so the Go compiler enforces this. Modules talk through the public surface only.
- `platform` never imports `modules`. Import cycles do not compile. depguard covers the rest.
- One use case is one service method and one transaction. Email and other outside effects are River jobs inserted in the same transaction. Job arguments hold ids only, never codes, secrets or message text, because they end up in database backups.
- API types are separate from database rows and list their fields explicitly.
- The environment holds only secrets and what differs per server. Everything else, such as limits, times, the sender of mail and which services the app uses, lives in one file, `internal/settings/settings.go`. A value is in one place only.
- Plain constructors wired in `cmd/app`. No dependency injection framework.
- IDs are UUIDs. Money is integer minor units plus currency. Times are `timestamptz` in UTC.

## 6. Types from Go to TypeScript

```
Go structs + Huma operations → api/openapi.json → web/src/api (types, client, query options)
```

- `null gen` runs sqlc, exports OpenAPI and generates the TypeScript client.
- npm packages, direct and transitive, are at least 7 days old and run no install scripts. `null check` and CI verify the age.
- Generated files are committed, so agents can read them. CI regenerates and fails on any difference.
- Validation rules live on the Go structs. The server is the judge. Forms show the server's field errors, plus native browser checks for quick feedback. **(call)**
- Errors use one shape (RFC 9457) with a stable code and field errors.

## 7. Frontend

```
ui/          reusable anywhere, knows nothing about the business
layouts/     whole-page shapes: ListPage, DetailPage, FormPage, AppShell, AuthPage
features/    <domain>/: components and hooks for one domain
pages/       thin: route → layout + feature parts
lib/         helpers without UI
api/         generated
```

Imports go one way: `pages → features → layouts → ui`. Features do not import each other. `lib` and `api` may be used by any layer except that `ui` and `layouts` do not import `api`.

**Seed components:** Button, Input, Field, Select, Checkbox, Badge, Table, Dialog, Toast, Skeleton, EmptyState and **SearchPicker**, the worked example of a complex component: keyboard, screen reader, loading and empty states, phone, tests. Everything else is added by projects that need it.

**Look:** taken from nullbrain. Neutral greys, one accent, Geist, light and dark themes. All colours, radii and sizes are tokens in one CSS file. The default accent is 2null1's cyan and a project changes it in one place.

**Making agents reuse:**

1. `ui/README.md` and `layouts/README.md` are generated from a comment above each component: name, purpose, example.
2. Lint rejects raw `<button>`, `<input>`, `<select>`, `<dialog>` and `<table>` outside `ui/`. The message names the component to use.
3. Lint enforces import direction and rejects colours outside the tokens.
4. Order to follow: use what exists, extend it with a prop, only then create. Needed by a second feature: move it to `ui/`.
5. `/dev/ui` shows every component in every state. Development only.

**Behaviour built in:** instant updates with undo on failure, unsaved form text survives a failed save, short outages (502, 503) are retried for reads, clear messages otherwise.

**Languages:** Slovenian and English, typed dictionaries, no library. Missing translations fail type checking. Email uses the same two languages. **(call)**

## 8. Sign-in and access

Email code is the only sign-in method.

- 8 characters from 32 letters and digits, without `0 O 1 I`. Shown as `K7QM-4XRP`. Case, spaces and dashes are ignored when typing.
- Valid for 10 minutes, single use, 5 attempts, stored only as a keyed hash. The mail job creates the code, stores its hash and sends it, so the code itself is never in the database. A retry replaces the code.
- The code works only in the browser that asked for it. **(call)**
- Send limits per email and per IP, stored in Postgres. The answer is the same whether or not the account exists.
- Sessions: random token, stored hashed, `__Host-` cookie, HttpOnly, Secure, SameSite=Lax. End after 7 idle days or 30 days in total **(call)**. Can be revoked.
- Cross-site requests are rejected with Go's `http.CrossOriginProtection`. Other origins are allowed only by listing them exactly in `AllowedOrigins` in `settings.go`; by default there are none and CORS is off.
- Anyone can sign up with a name and an email address, then types the emailed code. Signing up with an address that already has an account sends a normal sign-in code.
- Every user is simply a user: no roles, admins or invitations, as in the Laravel starters. Projects add permissions when they need them. Until then, anyone who signs up sees what every signed-in user sees, so a project with private data limits this before it goes live.

**Closed by default.** Every operation declares whether it is public or needs sign-in. An operation without a declaration stops the app from starting. A test walks all operations and checks that anonymous requests are refused unless it is public. When a record belongs to someone, the service checks that in the module's `policy.go`. A record you may not see answers 404.

## 9. Included modules and services

| Part | Contents |
|---|---|
| Users | sign up, sign in and out, edit own profile, delete own account |
| Mail | SMTP, HTML and text templates, printed to the console in development |
| Jobs | Postgres only: a job is saved in the same transaction as the data it belongs to, which Redis cannot offer. River inside the app process, retries, scheduled jobs. Every job is safe to run twice, because two versions overlap during a deploy |
| Cache | one interface, three drivers chosen by `CacheStore` in `settings.go`: `memory`, `postgres` (default), `redis`. Only for data that can be recomputed. A broken cache slows the app but never breaks it |
| Files | one interface, local folder and S3-compatible storage, private by default, short-lived links |
| Audit log | append-only, the database refuses changes, ids and facts only |
| Example | one small feature through every layer, using ListPage, FormPage, DetailPage and SearchPicker. `null new --bare` leaves it out |

## 10. Testing

| Level | What | How |
|---|---|---|
| Service | business rules | real Postgres, a fresh database per test copied from a migrated template |
| HTTP | access, validation, response shape | in-process requests |
| UI | `ui/` and features with logic | Vitest in a browser environment |
| End to end | sign in, example feature | Playwright, few |
| Accessibility | `/dev/ui` | axe through Playwright |

`null check` runs generation check, format, lint, types, Go and web tests. Target: under 60 seconds on a laptop. `null check --fast` covers changed packages only. End-to-end tests run with `null e2e` and in CI. Mocks only at outside services.

## 11. Built for agents

- `AGENTS.md` under 150 lines: commands, map, rules a machine cannot check. `CLAUDE.md` points to it. `web/AGENTS.md` and `internal/modules/AGENTS.md` hold local rules.
- A rule that can be a lint rule, type or test becomes one. Messages say how to fix the problem.
- `llms.txt` in the repository root lists every docs page and when to read it. The skills start there.
- Skills in `.claude/skills/`, one per job, short, with details in separate files that are read only when needed:

| Skill | Used when |
|---|---|
| `nullstack` | starting any work in the project: map, commands, where things go, which skill next |
| `build-feature` | a feature from request to checked result, across backend and frontend |
| `backend-module` | services, handlers, policies, queries |
| `change-schema` | any database change, including the two-deploy rule |
| `build-screen` | pages and forms: search `ui/` and `layouts/` first, then compose |
| `ui-component` | extending or adding a component: keyboard, phone, dark theme, `/dev/ui` |
| `background-work` | jobs, schedules, email |
| `write-tests` | which level to test at, test kit |
| `debug-app` | reproduce, read logs as untrusted text, fix the cause |
| `ship` | status, deploy, rollback, backups, and what needs a person |

- Skills start with the matching `null make` command, so agents fill in business rules instead of writing structure by hand.
- Skills are tested like code: a fresh agent gets a realistic task with and without the skill, and the skill stays only if it helps. CI checks that every command and path named in a skill exists.
- One obvious place and one way for everything. The example module is the pattern to copy.
- Quiet output on success, short and exact output on failure.
- Decision records in `docs/decisions/`, short.
- The app starts with one command and has seeded users. In development the sign-in code is printed to the console, so an agent can check its work in a browser.
- Logs and user content are untrusted text. Agents may read status and logs. A person confirms production deploys, rollbacks and restores.

## 12. Hosting

One static Go binary with the web app inside. Secrets and what differs per server come from environment variables or an `.env` file next to the binary, outside the web folder. The rest is built in. Missing or wrong settings stop the start with a clear message. It listens on `127.0.0.1` only.

### cPanel (tested on a real account)

- `.htaccess` forwards everything except `/.well-known/` and `/start.php`.
- It removes any `X-Forwarded-For` sent by the visitor, so the app sees the real address (tested).
- It adds an `X-Proxy-Secret` header. The app refuses requests without it, except `/health`. If the header appears more than once, only the last value counts, because the web server adds its own after the visitor's. The adding was tested, the check in the app was not.
- `run.sh` restarts the app after a crash, waiting longer each time. `flock` allows one copy.
- `start.php` is the error page for 500, 502 and 503 raised by the web server. It starts the app after a server reboot. It takes no input.
- An outside uptime check calls `/health` every minute. This also starts the app when nobody visits.
- **One hosting account per app.** A deployed program can reach everything in its account.
- Known limit: ports are shared with other customers of the server. Sensitive apps wait for the VPS target.
- The hosting provider's written approval is still to be obtained. Nothing for a client goes live on cPanel before that.

### VPS (deferred)

Decided when the first app needs it: plain Ubuntu or a managed panel, HTTPS, where Postgres runs. The intended direction is one Linux user per app, with systemd keeping the same `run.sh` running so that the deploy script stays shared. Until this exists, sensitive apps are not built on nullstack.

## 13. The `null` command

One command for everything, in the spirit of Laravel's artisan: pleasant for people, predictable for agents.

**Working on a project.** These live in the project itself (`cmd/dev`), so generators always match the project's own structure and a project can add its own. The installed `null` finds the project and passes the command on. CI runs them with `go run ./cmd/dev`.

| Command | Does |
|---|---|
| `null dev` | starts database, API and web app with reload, one combined output |
| `null check`, `null check --fast`, `null e2e` | tests and checks, section 10 |
| `null gen` | sqlc, OpenAPI, TypeScript client, component index |
| `null make module <name>` | a working slice: migration, queries, service, handlers, tests, and list, form and detail pages |
| `null make migration`, `job`, `mail`, `page`, `component` | one piece, in the right place, with its test |
| `null db migrate`, `reset`, `seed`, `shell` | local database only |
| `null routes` | every operation, who may call it, which module |
| `null about` | versions, settings present or missing, migration state |
| `null doctor` | checks the computer and says how to fix what is missing |

How it behaves:

- Generated code passes `null check` as it is. CI generates one of everything and proves it.
- `null make module invoices --fields "number:string due:date total:money"` fills in fields. Without flags it asks, but only a person at a terminal.
- Never overwrites a file. `--dry-run` lists what would be created. Output ends with the created files and the next step.
- Colour, short progress and helpful errors for people. Plain text when not in a terminal, `--json` where a program needs to read it.
- `null` alone lists commands by group, with examples in each command's help.

**Projects and servers.** These are part of the installed tool.

| Command | Does |
|---|---|
| `null new <name>` | creates a project |
| `null update`, `null version` | updates the installed command itself, through `go install`, so Go verifies the download. Never changes a project |
| `null setup` | prepares or updates a server: folders, keys, server script, `.htaccess`. Uses the person's normal SSH access, can be run again safely |
| `null env` | list setting names, set or remove a value. Normal SSH access. Values are never printed |
| `null deploy` | test, build, upload, back up, migrate, try, switch, verify |
| `null rollback` | previous version |
| `null migrate status` | applied and pending migrations |
| `null backup`, `null backups`, `null backup verify` | make, list and test database backups |
| `null restore <backup>` | after typing the app's name: stop the app, make a safety backup, restore the data and the program version recorded in the backup, start |
| `null status`, `null logs` | version, uptime, memory, errors, failed jobs, disk; recent log lines |

### Deploy, step by step

1. Local: no uncommitted changes, `null check`, build, show pending migrations, a person confirms.
2. Upload next to the running version, verify the checksum, and let the new binary check its settings. A missing setting stops the deploy before anything changes.
3. If migrations are pending: `pg_dump` to a private folder. The newest 7 of these are kept on the server, manual backups separately. All are also uploaded, see Backups. A failed or empty backup stops the deploy.
4. The **new** binary runs `app migrate`, under a database lock. Each migration is one transaction: if it fails, nothing of it is applied, the deploy stops and the old version keeps running.
5. The new version is tried on a separate port, without job workers or schedules, so a version that never goes live cannot send email. If it is not healthy, it never goes live.
6. Old and new overlap on the same port, then the old one finishes its requests and stops.
7. The public address is checked for the new version.

A working prototype of steps 2 and 5 to 7 served 1,191 requests during deploys, broken releases and a rollback without a failed one. Steps 3 and 4 are new and are tested first.

### Migrations and rollback

The old version keeps running on the new schema, during the deploy and after a rollback. So **every migration must work with the previous version**:

- Adding is fine. Removing or renaming takes two deploys: stop using it, then remove it.
- A check rejects `DROP`, `RENAME`, type changes and new required columns without a default, unless the migration carries a comment saying why it is safe. `null deploy` shows such migrations before asking for confirmation.
- A removing migration names the commit that stopped using the column. `null deploy` refuses it unless the version live on the server already contains that commit, so both steps cannot slip into one deploy.
- `null rollback` changes the program, never the schema. There are no down migrations in production.
- `null restore` is the last resort. It loses data written since the backup.

### Backups

Every app backs up its database to S3-compatible storage.

- A scheduled job runs `pg_dump` once a day, encrypts the result and uploads it. Backups made before migrations and by hand are uploaded too.
- **Encrypted on the server with a public key** (age). The private key stays with the team, never on the server, so neither a hacked server nor leaked storage reveals old backups. Losing the private key means losing the backups, so it is kept in two places.
- Each app has its own bucket and access key, limited to that bucket and, where the provider allows it, to adding files only.
- Kept by default: **daily backups for 7 days, weekly backups for 10 weeks**. Sunday's backup is also stored as the weekly one. Backups made before migrations and by hand are kept 10 weeks **(call)**. Daily, weekly and other backups go in separate folders, and the bucket's own expiry rules remove old ones, so the app needs no right to delete. `null setup` sets these rules, and a project can change the numbers.
- Production does not start without backup settings, unless `UsesBackups` in `settings.go` is false.
- `null status` shows the age of the last good backup. The address in `AlertEmail` in `settings.go` gets an email when it is older than 48 hours.
- `null backup verify` restores the newest backup into a throwaway local database and reports table and row counts. A backup nobody has restored does not count as one.
- `null restore` can use a server copy or one from storage. Decryption happens on the person's computer.
- `null setup` checks that `pg_dump` exists and is not older than the database server.
- Uploaded files are not in the database backup. Apps where uploads matter use S3 storage for them, with versioning switched on.

### Security of deploys

- Two SSH keys per person and project: a **read key** for status and logs, which agents may use, and a **deploy key** whose passphrase is asked for every time, so an agent cannot deploy by calling SSH directly. On the server each is limited to one script with a fixed list of commands. Input is matched, never executed. No shell, file transfer or tunnels.
- Limit to accept: a stolen key can still deploy code to that one app.
- Server details live in a local file that git ignores. Secrets stay on the server.
- Logs never contain codes, sessions, query strings or form contents. Emails are masked. Lines are JSON, so a visitor cannot forge a line. The app writes its own log files and rotates them: 3 files of at most 5 MB, so they never fill the disk.
- Public `/health` returns only ok and version. Other numbers are readable over SSH only.

### Later: GitHub Actions

Not part of the first version. A workflow for push-to-deploy, off by default. It uses its own key per project, needs a person's approval in a protected environment, and pins actions to exact commits.

## 14. Milestones

Each ends with something that runs and is reviewed.

1. **Skeleton.** Template with one module end to end, generated types, test kit, basic mail and jobs, the `null` command with `new`, `update`, `dev`, `check`, `gen` and `db`, CI on Postgres 13 and current.
2. **Deploy.** The server commands of `null`, on cPanel. Daily encrypted backup to S3, migrations, rollback, restore. Tested with a failing migration and under traffic. To do here: the app checks `X-Proxy-Secret` (section 12), because without it a neighbour on a shared server can call the app directly with any `X-Forwarded-For`, and so get around the limits of signing in; and the `.htaccess` example of docs/sign-in.md is tried on a real server.
3. **Frontend base.** Tokens, seed components, SearchPicker, layouts, generated index, lint rules, `/dev/ui`.
4. **Sign-in and users.** Sign-up, codes, sessions, profile, access tests, screens.
5. **Services and example.** Files, audit log, mail templates in both languages, example feature. The example then becomes the pattern for `null make`.
6. **Generators, skills and trial.** `null make`, AGENTS.md, the skills. Then a trial: a fresh agent session builds a small feature in a new project.
7. **First real project.** nulldown is built from the starter. What it teaches goes back into the template.

Until milestone 4 is done, deployed test versions show no data. If the hosting provider refuses, the VPS target takes cPanel's place in milestone 2.

## 15. Done means

- From `null new` to a running local app in under 5 minutes, on a computer with Go, Node and Docker.
- In the trial, the agent adds a module with list, form and detail pages, passes `null check`, and creates no duplicate of an existing component.
- A deploy with a migration, a broken release and a rollback all pass on a cPanel account without failed requests.

## 16. Left to the builder

Names inside packages, exact lint rule implementation, test helper design, screen details of the example feature, wording of messages, internal structure of the CLI.
