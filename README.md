# nullstack

The project starter used by [2null1](https://2null1.com/): Go on the backend, TypeScript on the frontend, built to be worked on by coding agents.

**Status:** in development. The template project is in [`template/`](template/); `null new` starts a new project from it.

## A new project

With [Go](https://go.dev/dl), [Node.js](https://nodejs.org/en/download) and [Docker](https://docs.docker.com/get-docker/), and the `null` command from below:

```sh
null new shop --module github.com/you/shop
cd shop && npm ci --prefix web
null dev
```

Every project has its own database, with its own port and password, also when two have the same name. The version of nullstack that it came from is in `.nullstack-version`. Until there is a release, add `--from` and the path of `template/` in your clone of this repository.

## The `null` command

Every project has its own commands in `cmd/dev`, listed in [`template/AGENTS.md`](template/AGENTS.md). `null` runs them from any folder inside the project, so `null check` is `go run ./cmd/dev check` from the project's root. Install it with [Go](https://go.dev/dl) on macOS or Linux:

```sh
go install github.com/zf201/nullstack/cli/cmd/null@latest
```

It goes into `$(go env GOPATH)/bin`, which has to be in your `PATH`. From a clone of this repository, `go -C cli install ./cmd/null` does the same with your copy.

`null` runs code from the project it is called in, so use it only in projects you trust.

`null version` says which release you have, and `null update` installs the newest one (`--check` only looks). It updates the command only, never a project.
