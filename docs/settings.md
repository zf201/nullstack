# Settings

This page explains every setting of the app, and where to put a new one.

## What production needs

| Set | Where | What |
|---|---|---|
| [`ENV`](#env), [`BASE_URL`](#base_url), [`APP_KEY`](#app_key), [`DATABASE_URL`](#database_url) | environment | `production`, the address, a new secret, the database |
| [`SMTP_URL`](#smtp_url) | environment | the mail server; or [`MAIL_API_KEY`](#mail_api_key), if `UsesSMTP` is `false` |
| [`PROXY_SECRET`](#proxy_secret) | environment | a secret that the web server in front sends with each request |
| the five [`BACKUP_`](#backups) settings of the bucket | environment | where the backups go, unless `UsesBackups` is `false` |
| [`REDIS_URL`](#redis_url) | environment | only if `CacheStore` is `"redis"` |
| `MailFrom` | `settings.go` | the sender of the app's mail; an address at example.com, .org or .net is refused |
| `AlertEmail`, `BackupPublicKey` | `settings.go` | who hears when a backup fails, and the key from `null backup keygen`; unless `UsesBackups` is `false` |

If something is missing or wrong, the app does not start, and lists all of it at once. On your computer everything works as it comes.

## Two places

| The value | Goes to |
|---|---|
| is a secret, or is different on each server | the environment, see below |
| is anything else that you may want to change | [`internal/settings/settings.go`](#constants-in-settingsgo) |

So the environment of a server stays short, and what the app does is in git. A value that nobody would change stays next to the code that uses it.

## How the environment is read

On your computer the settings are in `.env`. `null new` makes it from `.env.example`. After a `git clone`, `null dev` does.

- A real environment variable wins over `.env`.
- One exception protects your data: if `DATABASE_URL` in the environment names another database than `.env`, `null dev` and the `null db` commands refuse to run. It is often left over from another project. Run `unset DATABASE_URL`, or change `.env`.
- Each line is `NAME=value`. The value may be in quotes. A `#` starts a comment only at the start of a line.
- On a server the settings are in the `.env` in the folder of the app. [`null env`](deploy.md#change-settings-on-the-server) changes them there.
- `.env` is never committed. `.env.example` is, so it holds no secrets.
- A message about a wrong setting never shows a password. If the database does not answer, what a command of the app prints says why, but not where it is. The log of the running app may name its host and user, but never the password.

`DATABASE_URL`, `SMTP_URL` and `REDIS_URL` can hold a password. Percent-encode special characters in it, such as `/` as `%2F` and `@` as `%40`.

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

### `SMTP_URL`

The mail server. Required in production only; without it, mail is printed.

- `smtp://user:password@host:587` switches to TLS with STARTTLS. Only a mail server on the same machine, such as `smtp://localhost:25`, is used without TLS.
- `smtps://user:password@host:465` uses TLS from the start.

### `MAIL_API_KEY`

The key for the API of a mail service. It takes the place of `SMTP_URL` if `UsesSMTP` in `internal/settings/settings.go` is `false`: see [Use a mail service](jobs-and-mail.md#use-a-mail-service).

### `PROXY_SECRET`

A secret of at least 32 random characters: letters, digits and `+ / = _ . ~ -`. Required in production only; everywhere else it is ignored. Make another one for each server:

```sh
openssl rand -hex 32
```

The web server in front sends it with every request, in the header `X-Proxy-Secret`. Without it, or with another one, the app answers 403. Only `/health` needs none. So another customer of a shared server, who can reach the port of the app, cannot call it with a made-up `X-Forwarded-For`. [What the web server has to send](sign-in.md#what-the-web-server-has-to-send) shows how to set it.

To change it, change it in the web server and in the environment, and restart the app. In between, people see an error. On a server that `null setup` has prepared, [`null` does it](deploy.md#change-settings-on-the-server).

## Backups

Production needs these, unless `UsesBackups` in `internal/settings/settings.go` is `false`. On your computer leave them empty, and there are none. As soon as one is set, all but `BACKUP_PG_DUMP` are required, and `AlertEmail` and `BackupPublicKey` in `settings.go` too. [Backups](backups.md) shows how to get the values.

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

### `BACKUP_PG_DUMP`

The path of `pg_dump`, such as `/usr/lib/postgresql/19/bin/pg_dump`. Default: the one in `PATH`. It must not be older than the database server. `app backup --keep` and a deploy use it also if `UsesBackups` is `false`.

## Optional

### `PORT`

The port of the API. `null new` chooses one for each project. Default: `8080`.

### `REDIS_URL`

The address of a Redis: `redis://:password@host:6379/0`, or `rediss://` for TLS. Required if `CacheStore` in `internal/settings/settings.go` is `"redis"`, and ignored if not. See [Cache](cache.md#choose-where-values-are-kept).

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

`internal/settings/settings.go` holds what the app uses, and limits, sizes and times, each with a comment. To change one, edit it, run `null check` and commit.

These decide what the app uses, and have to fit the environment. You can change them without changing a test; those of a part that you switch off are skipped.

| Constant | As it comes | Meaning |
|---|---|---|
| `UsesSMTP` | `true` | mail goes through a mail server; if `false`, through the [API of a mail service](jobs-and-mail.md#use-a-mail-service) |
| `MailFrom` | an example | the sender of the app's mail, such as `Shop <app@shop.example>`; the mail about each new customer goes to it too |
| `CacheStore` | `"postgres"` | [where cached values are kept](cache.md#choose-where-values-are-kept): `"postgres"`, `"memory"` or `"redis"` |
| `UsesBackups` | `true` | production makes [backups](backups.md); if `false`, its log warns at each start |
| `AlertEmail` | empty | who gets a mail when a backup fails for good, or when the last good one is older than 48 hours |
| `BackupPublicKey` | empty | what [`null backup keygen`](commands.md#null-backup-keygen) printed; it starts with `age1pq1`, has about 2000 characters, and is no secret. The app refuses to start if it finds the private key here |
| `AllowedOrigins` | none | [other sites](#allowed-origins) that may call the API |

### Allowed origins

`AllowedOrigins` lists other sites whose pages may call the API with the user's cookies:

```go
var AllowedOrigins = []string{"https://app.example.com", "http://localhost:3000"}
```

Only a site on your own computer may start with `http://`, and production ignores it.

Browsers send the cookie of the session only from sites under the same domain: `https://app.example.com` can call `https://api.example.com` for a user who is signed in, but `https://app.example.net` can call only public operations.

### The other groups

| Group | Holds |
|---|---|
| Time | the time zone of the app's users, for daily jobs and for what day it is |
| Web server | the size of a request, how long it may take to arrive, the time to finish requests when the app stops |
| Database | how many connections, how long to wait for them, how long a statement may take, how long a migration waits for a table in use |
| Jobs | how many run at a time and for how long, and how long finished ones are kept |
| Cache | where values are kept, limits in memory, time to wait, how often to clean up |
| Mail | how mail leaves the app, its sender, how long sending may take |
| Backups | whether there are any, who hears of failures, the public key, the name, when they are made and checked, how long one may take, how long they are kept, how many stay on the server |
| Tables without rows in a backup | what a backup leaves out |
| Storage | how much is in memory during an upload, how long a request may take |
| Log file | size, and number of files |
| Lists | entries on a page |
| Other addresses | from where the browser may load scripts, styles, fonts and images |
| Allowed origins | other sites that may call the API |
| Browser protections | how long browsers insist on HTTPS, what other sites may send |
| Development | the least age of an npm package |

## Add a setting

If it is no secret and the same on every server, add a constant with a comment to `internal/settings/settings.go`, and use it. If a value could be wrong, add it to `choices` in `internal/platform/config/config.go`, and check it in `load`.

Else it belongs to the environment:

1. Add a line with a comment to `.env.example`, and one to your own `.env`.
2. Add a field to `Config` in `internal/platform/config/config.go`, and read it in `load`. Report a wrong value with `problem`, without showing it.
3. Pass the value on in `cmd/app/app.go`. Other code does not read the environment.
