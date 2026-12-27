# Security

This page says what a new project protects, how, and what is still missing.

## What is missing

**There are no roles.** **Anyone can make an account**, and then sees and changes everything, such as all customers of the example, until your project says what belongs to whom: see [Records that belong to a user](sign-in.md#records-that-belong-to-a-user).

**Also missing:** limits on how often someone may call the API, except for [signing in](sign-in.md#how-it-is-protected), and a record of who changed what.

## What is protected

- **Every operation says who may call it.** Without `httpx.SignedIn()` or `httpx.Public()`, the app does not start. `null routes` shows the list.
- **Signing in** works without passwords, with a code by mail that works once. The database holds only hashes of codes and sessions. See [Accounts and sign-in](sign-in.md#how-it-is-protected).
- **Input is checked twice**: by the tags on the Go types, and by the service. The database has limits of its own. A request may have 1 MB, and 30 seconds to arrive (`MaxBodyBytes` and `RequestReadTimeout` in `settings.go`).
- **SQL is never put together from text.** The generated code sends the values separately from the SQL.
- **Other sites cannot change data for your user.** When a page of another site sends a request that can change data (POST, PUT, PATCH, DELETE), it is refused, unless [`AllowedOrigins`](settings.md#allowed-origins) lists that site. So you need no CSRF tokens, as long as you follow one rule: **never change data in a GET operation**. A GET from another site does run, although that site cannot read the answer.
- **The browser loads only from your own app.** A Content Security Policy blocks other addresses and all inline scripts and styles. Other sites cannot show your app in a frame. This holds for the built app: under `null dev` the pages come from Vite, without this policy, so try the built app before you rely on something from another address. To allow an address, see [Settings](settings.md#constants-in-settingsgo).
- **HTTPS.** In production, `BASE_URL` must be `https://`, and browsers are told to use only HTTPS for a year. The app itself listens on `127.0.0.1`, so a web server with a certificate goes in front of it.
- **Only that web server can use the app.** It sends a secret with each request, [`PROXY_SECRET`](settings.md#proxy_secret), and production refuses everything else with 403, before it looks at anything else in the request. So on a shared server other customers cannot call the app and pretend to be any visitor. [What they still could do](sign-in.md#what-the-web-server-has-to-send) is in the page about sign-in.
- **Only a person can change the server.** `null setup`, `null deploy`, `null rollback`, `null restart`, `null stop`, `null restore` and the commands that change a setting ask at the terminal, and no flag answers for you. The key for deploys has a passphrase. The one exception is `null deploy --unattended`, which works only after a person has allowed it with `null setup --unattended`: then every program that runs as you can deploy. On the server each key can only run one script. See [Deploy](deploy.md#two-keys).
- **Errors do not tell secrets.** The answer only says "Internal Server Error", and the reason is [in the log](logs.md). Messages about wrong settings never show a password.
- **Backups are encrypted** before they leave the server, with a key that cannot open them again. They leave out the rows that nobody needs after a restore. See [Backups](backups.md). Those that a deploy makes before it changes the tables also stay on the server, where only the user of the app can read them. They are not encrypted.
- **Search engines** are asked to leave the API alone, by `web/public/robots.txt`. That is a request, not a protection.

## Packages

Attacks through npm usually sit in a release of the last few days, and are found quickly. So:

- An npm package must be at least 7 days old, also one that another package brings along.
- npm itself picks only versions of that age when you install or update a package (`min-release-age` in `web/.npmrc`). npm 11.10 and later knows this setting; an older one ignores it, some with a warning.
- Install scripts of packages do not run (`web/.npmrc`).
- Versions are exact, and lock files are committed.

`null check` looks up the age in the npm registry when `web/package-lock.json` is not the one of the main branch, and always in CI. If a package is too young, it fails and names an older version. Without a network it only warns; in CI it fails.

Go has no such check. Go does compare every module with a public list of checksums, and runs no code of a module when it is downloaded.

## Checks on GitHub

A new project has a workflow, `.github/workflows/ci.yml`. On GitHub it runs for every pull request and every push to `main` or `master`:

- `null check` on a Postgres of its own. So generated files that are out of date and packages that are too young fail there too.
- `govulncheck`, which looks for known vulnerabilities in the Go code and its modules.

It needs no secrets, may only read the repository, and its actions are pinned to exact commits. GitHub reads it only in the main folder of a repository, so move it there if your project is in a folder of a larger one, and set the folder in which its commands run.

It stops nobody from merging. For that, make both jobs required in the settings of your repository.

Pinned actions do not update themselves. Dependabot can propose newer ones: add `.github/dependabot.yml` with the ecosystem `github-actions`, and read what changed before you merge.

## Secrets

Secrets, such as [`APP_KEY`](settings.md#app_key) and [`PROXY_SECRET`](settings.md#proxy_secret), are in the environment, and on your computer in `.env`, which git ignores. The password in `compose.yaml` is committed on purpose. It is only for the database on your computer, which nobody else can reach.

## Report a problem

Please [open an issue](https://github.com/zf201/nullstack/issues) that only says that you found a security problem in nullstack, without any details. We will then agree on a private way to send them.
