# Nullapp

This is a web app: Go and Postgres behind an API, Preact in front, in one binary.

## Start

You need [Go](https://go.dev/dl), [Node.js](https://nodejs.org/en/download), [Docker](https://docs.docker.com/get-docker/) and the `null` command:

```sh
go install github.com/zf201/nullstack/cli/cmd/null@latest
```

Then, in this folder, after a `git clone` also `npm ci --prefix web`:

```sh
null dev
```

It prints the address to open. A new database starts with the sample data of `db/seed.sql`. Sign in as `dev@example.com`, or sign up: mail is printed in the terminal, also the one with the code.

## Check

Before each commit:

```sh
null db up
null check
```

On GitHub, `.github/workflows/ci.yml` runs the same check for every pull request.

If something does not work, `null doctor` says what is wrong and how to repair it.

`null` alone lists all commands. Without it, `go run ./cmd/dev check` does the same as `null check`.

## Deploy

`null setup` prepares a hosting account, once, and `null deploy` puts the last commit online. `null status` and `null logs` show how it is. See [Deploy](https://github.com/zf201/nullstack/blob/main/docs/deploy.md).

## Read more

- [AGENTS.md](AGENTS.md): the map of the code and its rules, for people and coding agents
- [internal/settings/settings.go](internal/settings/settings.go): what the app uses, and its limits
- [.env.example](.env.example): secrets, and what differs per server
- [docs/decisions](docs/decisions): why things are as they are
- [Documentation](https://github.com/zf201/nullstack/blob/main/docs/README.md) of the starter that this project came from
