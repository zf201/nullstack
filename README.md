<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
  <img src="docs/assets/banner-light.svg" alt="nullstack: Preact on Go on Postgres" width="100%">
</picture>

[![CI](https://github.com/zf201/nullstack/actions/workflows/ci.yml/badge.svg)](https://github.com/zf201/nullstack/actions/workflows/ci.yml)

nullstack starts web apps with Go and Postgres behind an API and Preact in front, laid out so that coding agents can work on them.

With [Go](https://go.dev/dl), [Node.js](https://nodejs.org/en/download) and [Docker](https://docs.docker.com/get-docker/), on macOS or Linux:

```sh
go install github.com/zf201/nullstack/cli/cmd/null@latest
null new shop
cd shop
null dev
```

The last one prints, shortened:

```text
✓ Database         shop on 127.0.0.1:23592                          0.0 s
✓ Migrations       6 of the app, 8 of the job queue                 0.5 s
✓ Sample data      13 rows added to shop on 127.0.0.1:23592
✓ API              built                                            1.3 s
✓ Web              ready                                            1.3 s

➜ Open   http://127.0.0.1:23595
```

If your shell does not find `null`, see [Getting started](docs/getting-started.md#install-null).

## What is included

- **One binary.** The API, the background jobs and the built web app are one program.
- **Types from Go.** The TypeScript client is generated from the Go code.
- **An example to copy.** Customers: a table, its rules, an API, a page, and tests for all of them.
- **Jobs and mail.** A job is saved together with its data. In development, mail is printed.
- **One check.** `null check` runs the tests and linters, and says how to repair what it finds.
- **Rules for agents.** Each project has an `AGENTS.md`, and linters guard the layers it describes.

## Read more

- [Getting started](docs/getting-started.md): from nothing to your first change
- [All pages](docs/README.md): structure, commands, settings, types, sign-in, jobs, cache, logs, security
- [llms.txt](llms.txt): the same for coding agents

**Status:** early. `null setup` prepares a hosting account, and `null deploy` [puts the app online there](docs/deploy.md).
