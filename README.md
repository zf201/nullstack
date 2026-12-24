# nullstack

The project starter used by [2null1](https://2null1.com/): Go on the backend, TypeScript on the frontend, built to be worked on by coding agents.

**Status:** in development. The template project is in [`template/`](template/); there is no command yet to start a new project from it.

## The `null` command

Every project has its own commands in `cmd/dev`, listed in [`template/AGENTS.md`](template/AGENTS.md). `null` runs them from any folder inside the project, so `null check` is `go run ./cmd/dev check` from the project's root. Install it with [Go](https://go.dev/dl) on macOS or Linux:

```sh
go install github.com/zf201/nullstack/cli/cmd/null@latest
```

It goes into `$(go env GOPATH)/bin`, which has to be in your `PATH`. From a clone of this repository, `go -C cli install ./cmd/null` does the same with your copy.

`null` runs code from the project it is called in, so use it only in projects you trust.

`null version` says which release you have, and `null update` installs the newest one (`--check` only looks). It updates the command only, never a project.
