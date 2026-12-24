# Settings

This page explains every setting of the app, and where to put a new one.

There are two places:

| The value | Goes to |
|---|---|
| is different on each server, or is secret | the environment, see below |
| is the same everywhere, and worth tuning | [`internal/settings/settings.go`](#constants-in-settingsgo) |

Anything else stays next to the code that uses it.

## How the environment is read

On your computer the settings are in `.env`. `null new` makes it from `.env.example`. After a `git clone`, `null dev` does.

- A real environment variable wins over `.env`.
- One exception protects your data: if `DATABASE_URL` in the environment names another database than `.env`, `null dev` and the `null db` commands refuse to run. It is often left over from another project. Run `unset DATABASE_URL`, or change `.env`.
- Each line is `NAME=value`. The value may be in quotes. A `#` starts a comment only at the start of a line.
- `.env` is never committed. `.env.example` is, so it holds no secrets.
- If a setting is missing or wrong, the app does not start. It says what is wrong, and never shows a password. If the database does not answer, the message has its user, name, host and port.

`DATABASE_URL`, `SMTP_URL` and `CACHE_URL` can hold a password. Percent-encode special characters in it, such as `/` as `%2F` and `@` as `%40`.

## Required

### `ENV`

`development`, `test` or `production`. There is no default, because in `development` everyone is signed in. For the same reason, `development` only works with a [`BASE_URL`](#base_url) on your own computer.

### `BASE_URL`

The public address of the app. In production it must start with `https://`. In development its host must be `localhost`, a name under `.localhost`, or a loopback address such as `127.0.0.1`. Today the app only uses it in the names of its cache entries, so that two apps can share one Redis.

### `DATABASE_URL`

The Postgres database, such as `postgres://user:password@127.0.0.1:5432/shop?sslmode=disable`. Only this form works. Postgres 13 is the oldest version that is supported.

### `MAIL_FROM`

The sender of the app's mail, such as `Shop <app@example.com>`. The app also sends a mail to this address when a customer is added.

### `SMTP_URL`

The mail server. Required in production only; without it, mail is printed.

- `smtp://user:password@host:587` switches to TLS with STARTTLS. Only a mail server on the same machine, such as `smtp://localhost:25`, is used without TLS.
- `smtps://user:password@host:465` uses TLS from the start.

## Optional

### `PORT`

The port of the API. Default: `8080`.

### `ALLOWED_ORIGINS`

Other sites whose pages may call the API with the user's cookies, with commas between them: `https://app.example.com,https://b.example.com`. In production each must start with `https://`. Default: none.

### `CACHE_URL`

Where cached values are kept: `postgres`, `memory`, or the address of a Redis. Default: `postgres`. See [Cache](cache.md#choose-where-values-are-kept).

### `LOG_FILE`

The file for the log, such as `/home/you/logs/app.log`. Default: the terminal. See [Logs](logs.md#write-to-a-file).

### `WEB_PORT`

The port of the web app under `null dev`. Default: `5173`. The built app does not use it.

## For tests

The tests read these from the environment, not from `.env`:

- `TEST_DATABASE_URL`: another Postgres server for the tests. Default: the one of `compose.yaml`. Each test makes its own database there, and removes it.
- `TEST_REDIS_URL`: a Redis. Without it, the tests that need one are skipped.

## Constants in settings.go

`internal/settings/settings.go` holds limits, sizes and times, each with a comment. To change one, edit it, run `null check` and commit.

| Group | Holds |
|---|---|
| Time | the time zone of the app's users, for daily jobs and for what day it is |
| Web server | the size of a request, the time to finish requests when the app stops |
| Database | how many connections, how long to wait for them, how long a statement may take, how long a migration waits for a table in use |
| Jobs | how many run at a time and for how long, and how long finished ones are kept |
| Cache | limits in memory, time to wait, how often to clean up |
| Mail | how long sending may take |
| Log file | size, and number of files |
| Lists | entries on a page |
| Other addresses | from where the browser may load scripts, styles, fonts and images |
| Browser protections | how long browsers insist on HTTPS, what other sites may send |
| Development | the least age of an npm package |

## Add a setting

1. Add a line with a comment to `.env.example`, and one to your own `.env`.
2. Add a field to `Config` in `internal/platform/config/config.go`, and read it in `Load`. Report a wrong value with `problem`, without showing it.
3. Pass the value on in `cmd/app/app.go`. Other code does not read the environment.
