# nullstack documentation

This page lists the documentation, and says how to work on nullstack itself.

| Page | Read it to |
|---|---|
| [Getting started](getting-started.md) | install the tools, make a project and add a first field |
| [Structure](structure.md) | find out where code belongs, and why |
| [Commands](commands.md) | look up a command or a flag |
| [Settings](settings.md) | configure the app, or add a setting |
| [API and types](api-and-types.md) | add an operation and call it from the web app |
| [Jobs and mail](jobs-and-mail.md) | do work in the background, or send mail |
| [Cache](cache.md) | keep a slow result for a while |
| [Logs](logs.md) | find out what the app did |
| [Security](security.md) | see what is protected, and what is not yet |

Coming: sign-in, and deployment to a server. Neither exists yet.

Inside a project, `AGENTS.md` holds the rules for changing code. Here it is [template/AGENTS.md](../template/AGENTS.md).

## Work on nullstack itself

This repository has two parts. `template/` is a complete project, and `null new` copies it. `cli/` is the `null` command.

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

The template uses made-up names, such as `nullapp` and `example.com/app`. `null new` replaces them, so do not change them.
