# Getting started

This page takes you from nothing to a running app, and then to your first module and its first rule.

You do not need to know Go.

## Install the tools

You need macOS or Linux, and:

| Tool | Version | What for |
|---|---|---|
| [Go](https://go.dev/dl) | 1.21 or newer; it downloads the version that a project needs | the backend and the commands |
| [Node.js](https://nodejs.org/en/download) | 22.22.2 or newer 22, 24.15 or newer 24, or 26 and newer | the web app |
| [Docker](https://docs.docker.com/get-docker/) | with Compose 2.1.1 or newer | the database |
| [git](https://git-scm.com/downloads) | any | the project's history |

## Install null

`null` makes projects and runs their commands:

```sh
go install github.com/zf201/nullstack/cli/cmd/null@latest
null version
```

If your shell says that it does not find `null`, the folder in which Go puts programs is not in your `PATH`. Add this line to `~/.zshrc` or `~/.bashrc`, and open a new terminal:

```sh
export PATH="$PATH:$(go env GOPATH)/bin"
```

## Make a project

```sh
null new shop
cd shop
```

`null new` also says which tools are missing or too old. If your code will be on GitHub, add its address: `null new shop --module github.com/you/shop`.

It also installs the packages of the web app. If that fails, for example without a network, it prints the command to repeat later.

If you run `npm ci` yourself, it may report vulnerabilities. They are in packages for development, which never reach a server or a browser: `npm audit --omit=dev --prefix web` looks at the others.

## Run it

Start Docker, then:

```sh
null dev
```

The first time, this downloads the database and the Go packages. Then it prints an address. Open it, and sign in as `dev@example.com`: the app mails you a code. In development, mail is only printed, so look for the code in the terminal. You can also sign up with an address of your own; [no password is needed](sign-in.md).

The first page says what you can do next. Go to Customers, where a new project has a few samples, and add one of your own.

Now look at the terminal. The app has also "sent" a mail about the new customer.

`null dev` keeps running and reloads when you save a file. Ctrl+C stops it. If it says that a port is taken, change `PORT` or `WEB_PORT` in `.env`.

If anything else does not work, run [`null doctor`](commands.md#null-doctor). It checks your computer and the project, and says how to repair what it finds.

## Your first module

Say your customers have projects. This command makes everything for them, from the table to the pages. Leave `null dev` running, and use a second terminal in the folder `shop`:

```sh
null make module projects --fields "title:string status:open|active|done dueOn:date? total:money? notes:text?" --owner everyone --belongs-to customers
```

A `?` means that a field may be empty. `--owner everyone` means that all who sign in share the projects, as they do the customers; with `--owner user`, each has their own. [Commands](commands.md#null-make-module) lists all kinds of fields.

Look at the browser: there is a page Projects. Add a project for one of your customers. Search, filter by status, open it, change it, delete it. Then try to delete a customer who has a project.

It is code as you would write it, with its tests, and from now on it is yours. Have a look at `internal/modules/projects`:

| File | What is in it |
|---|---|
| `projects.go` | what a project is |
| `queries.sql` | its SQL |
| `service.go` | its rules |
| `http.go` | its API |

The pages are in `web/src/features/projects`. Save this first step:

```sh
git add .
git commit -m "Add projects"
```

## Your first rule

The command writes no rules, because only you know them. Here is one: who marks a project as done has to write in the notes how it went.

Write down what should happen, before you make it work. Add this at the end of `internal/modules/projects/service_test.go`:

```go
func TestDoneProjectHasNotes(t *testing.T) {
	r := newRig(t)
	in := r.input("Website")
	in.Status, in.Notes = projects.StatusDone, " "
	_, err := r.Create(t.Context(), in)
	testkit.WantError(t, err, apperr.KindInvalid, "invalid", "notes")
}
```

Run it:

```sh
go test ./internal/modules/projects -run TestDoneProjectHasNotes
```

It fails, because nothing checks this yet. New and changed projects both go through the function `clean` in `internal/modules/projects/service.go`. In it, below the line that starts with `notes, notesErr`, add:

```go
	if in.Status == StatusDone && notes == "" {
		notesErr = apperr.Invalid("notes", "must say how the project went")
	}
```

Run the test again: it passes. Now mark a project without notes as done in the browser. The form shows your message at the field, without any change in the web app.

## Check and commit

```sh
null check
```

This runs the linters and all tests, and can take a minute. If something is wrong, it says what, and often which command repairs it. When all checks pass:

```sh
git add .
git commit -m "Ask for notes when a project is done"
```

## Next

- [Add a field](add-a-field.md): change what is there, layer by layer
- [Structure](structure.md): where to put the next thing
- [API and types](api-and-types.md): add an operation of your own
- [The web app](frontend.md): make a page and a form, and give the app its own colour
- [Commands](commands.md): everything that `null` can do

If you work with a coding agent, it finds the rules of the project in `AGENTS.md`.
