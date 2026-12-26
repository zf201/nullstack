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

`development`, `test` or `production`. There is no default, so that a server never runs by mistake without the checks of `production`: there the app needs `https://` and a mail server, and tells browsers to use only HTTPS.

### `BASE_URL`

The address at which people open the app: only `https://`, the host and maybe a port, without a path. In production it must start with `https://`. With any other `ENV` it must be on your computer, because there are fewer checks. There it is the address of the web app, so if you change `WEB_PORT`, change it too: `null dev` refuses to start while the two differ.

Links in mails start with it. If it is `https://`, the cookies are only sent over HTTPS. It is also in the names of cache entries, so that two apps can share one Redis.

### `APP_KEY`

A secret of at least 32 random bytes, in base64. The app refuses one that is obviously not random. With it the app makes the hashes of the codes with which people [sign in](sign-in.md). `null new` writes one into `.env`, and so does `null dev` after a `git clone`. Make another one for each server:

```sh
openssl rand -base64 32
```

If you change it, codes that were just sent stop working, and people ask for a new one. Limits on sending codes start again. Nobody is signed out: for that, run `DELETE FROM sessions` in the database.

### `DATABASE_URL`

The Postgres database, such as `postgres://user:password@127.0.0.1:5432/shop?sslmode=disable`. Only this form works. Postgres 13 is the oldest version that is supported.

### `MAIL_FROM`

The sender of the app's mail, such as `Shop <app@example.com>`. The app also sends a mail to this address when a customer is added.

### `SMTP_URL`

The mail server. Required in production only; without it, mail is printed.

- `smtp://user:password@host:587` switches to TLS with STARTTLS. Only a mail server on the same machine, such as `smtp://localhost:25`, is used without TLS.
- `smtps://user:password@host:465` uses TLS from the start.

### `MAIL_API_KEY`

The key for the API of a mail service. It takes the place of `SMTP_URL` if `UsesSMTP` in `internal/settings/settings.go` is `false`: see [Use a mail service](jobs-and-mail.md#use-a-mail-service).

## Backups

Production needs these, or `BACKUP=off`. On your computer leave them empty, and there are none. As soon as one is set, all but `BACKUP_PG_DUMP` are required. [Backups](backups.md) shows how to get the values.

### `BACKUP`

`off` switches the backups off. Otherwise leave it empty. In production the log then warns at each start.

### `BACKUP_ENDPOINT`

The address of the storage, such as `https://s3.eu-1.example.com`. The name of the bucket goes into the path of each request. If the provider wants it in the name of the host, write it there: `https://my-bucket.s3.eu-1.example.com`.

### `BACKUP_REGION`

The region that the provider names, such as `eu-1`. It is part of the signature, so it must be right.

### `BACKUP_BUCKET`

The name of the bucket. Each app has its own, and so has each server of it: never copy these settings from production to a test server.

### `BACKUP_ACCESS_KEY`

The name of the app's key for the bucket. It should be allowed to [add and list files, but not to read or delete them](backups.md#set-it-up).

### `BACKUP_SECRET_KEY`

The secret of that key.

### `BACKUP_PUBLIC_KEY`

The public key that [`null backup keygen`](commands.md#null-backup-keygen) printed. It starts with `age1pq1` and has about 2000 characters. The app refuses to start if it finds the private key here.

### `BACKUP_PG_DUMP`

The path of `pg_dump`, such as `/usr/lib/postgresql/19/bin/pg_dump`. Default: the one in `PATH`. It must not be older than the database server.

### `ALERT_EMAIL`

Who gets a mail when a backup fails for good, or when the last good one is older than 48 hours.

## Optional

### `PORT`

The port of the API. `null new` chooses one for each project. Default: `8080`.

### `ALLOWED_ORIGINS`

Other sites whose pages may call the API with the user's cookies, with commas between them: `https://app.example.com,https://b.example.com`. In production each must start with `https://`. Default: none.

Browsers send the cookie of the session only from sites under the same domain: `https://app.example.com` can call `https://api.example.com` for a user who is signed in, but `https://app.example.net` can call only public operations.

### `CACHE_URL`

Where cached values are kept: `postgres`, `memory`, or the address of a Redis. Default: `postgres`. See [Cache](cache.md#choose-where-values-are-kept).

### `LOG_FILE`

The file for the log, such as `/home/you/logs/app.log`. Default: the terminal. See [Logs](logs.md#write-to-a-file).

### `WEB_PORT`

The port of the web app under `null dev`. `null new` chooses one for each project. If you change it, change it in `BASE_URL` too. Default: `5173`. The built app does not use it.

## For tests

The tests read these from the environment, not from `.env`:

- `TEST_DATABASE_URL`: another Postgres server for the tests. Default: the one of `compose.yaml`. Each test makes its own database there, and removes it.
- `TEST_REDIS_URL`: a Redis. Without it, the tests that need one are skipped.
- `TEST_S3_URL`: an empty bucket on an S3-compatible server, such as `http://access:secret@127.0.0.1:9000/test`. Without it, the tests of the storage only use an imitation.

The tests of the backups need `pg_dump` and `pg_restore` in the version of the test server: in `PATH`, or in its Docker container.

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
| Backups | the name, when they are made and checked, how long one may take, how long they are kept |
| Tables without rows in a backup | what a backup leaves out |
| Storage | how much is in memory during an upload, how long a request may take |
| Log file | size, and number of files |
| Lists | entries on a page |
| Other addresses | from where the browser may load scripts, styles, fonts and images |
| Browser protections | how long browsers insist on HTTPS, what other sites may send |
| Development | the least age of an npm package |

## Add a setting

1. Add a line with a comment to `.env.example`, and one to your own `.env`.
2. Add a field to `Config` in `internal/platform/config/config.go`, and read it in `Load`. Report a wrong value with `problem`, without showing it.
3. Pass the value on in `cmd/app/app.go`. Other code does not read the environment.
