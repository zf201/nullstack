# nullstack documentation

This page lists the documentation, and says how to work on nullstack itself.

| Page | Read it to |
|---|---|
| [Getting started](getting-started.md) | install the tools, make a project, a first module and its first rule |
| [Add a field](add-a-field.md) | change a module by hand, from the table to the screen; also remove or rename a field while the app runs |
| [Structure](structure.md) | find out where code belongs, and why |
| [Commands](commands.md) | look up a command or a flag |
| [Settings](settings.md) | configure the app, or add a setting |
| [API and types](api-and-types.md) | add an operation and call it from the web app |
| [The web app](frontend.md) | make a page or a form, or change the look |
| [Accounts and sign-in](sign-in.md) | see how people sign in, and give records an owner |
| [Jobs and mail](jobs-and-mail.md) | do work in the background, or send mail |
| [Cache](cache.md) | keep a slow result for a while |
| [Deploy](deploy.md) | prepare a hosting account for a project, and change its settings there |
| [Backups](backups.md) | save the database every day, test a restore, and get data back |
| [Logs](logs.md) | find out what the app did |
| [Security](security.md) | see what is protected, and what is not yet |

Coming: the deploy itself. The account can be prepared already.

Inside a project, `AGENTS.md` holds the rules for changing code. Here it is [template/AGENTS.md](../template/AGENTS.md).

## Work on nullstack itself

This repository has two parts. `template/` is a complete project, and `null new` copies it. `cli/` is the `null` command. `design/` holds the first design and its plan: they say why things began as they did, and the code has moved on since.

Get a copy, and install `null` from it:

```sh
git clone https://github.com/zf201/nullstack.git
cd nullstack
go -C cli install ./cmd/null
```

Such a `null` is not a release, so `null new` needs to know where the template is. In the folder that holds `nullstack`:

```sh
null new trial --from nullstack/template
```

Check your changes. The template has the same commands as every project:

```sh
cd template
npm ci --prefix web
null db up
null check
```

The tests of `null`, and of the links, commands and settings in this documentation:

```sh
go -C cli test ./...
```

`null make module` writes modules that look like the example, `customers`. If you improve one, improve the other: the templates are in `template/cmd/dev/module`. CI compares them, and `.github/compare-example.sh` does it here, with a copy of the template.

The template uses made-up names, such as `nullapp` and `example.com/app`. `null new` replaces them, so do not change them.

## Release

A release is a tag on `main`, once CI has passed there. The Go module is in `cli/`, so the tag needs that folder in front of the version:

```sh
git switch main
git pull
git tag cli/v0.1.0
git push origin cli/v0.1.0
```

- A plain `v0.1.0` does nothing: Go does not connect it with the module in `cli/`.
- `null new` of a release downloads the template of the same tag, so a change of the template needs a release too.
- **Never move or reuse a published tag.** Go's proxy and its checksum database keep what they saw first, for good. If a release is broken, publish the next version.

Then try the commands of the [README](../README.md) as a new user would, in an empty `GOPATH`:

```sh
export GOPATH="$(mktemp -d)"
export PATH="$GOPATH/bin:$PATH"
cd "$(mktemp -d)"
go install github.com/zf201/nullstack/cli/cmd/null@latest
null version
```

`null version` must print the new version. Go's proxy can take some minutes to notice a tag. If it still finds the old one, install the exact version, such as `@v0.1.0`. Continue with `null new shop` and the rest of the README.
