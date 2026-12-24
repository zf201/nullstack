# Commands

This page lists every command: those of `null`, those of a project, and those of the app itself.

In a terminal, `null` lists the commands of the project you are in, and `null check --help` says more about one of them.

## Everywhere

`null` handles these itself, also outside a project.

### `null new`

Makes a project: a copy of the template with its own names, its own database and ports, a `.env`, a git repository and a first commit.

```sh
null new shop --module github.com/you/shop
```

| Flag | Meaning |
|---|---|
| `--module <path>` | the path of the Go code; without it, the name of the project |
| `--from <folder>` | copy this template folder instead of downloading the one of your version of `null` |

A name has 3 to 40 lower-case letters, digits and single `-`, and starts with a letter. The version of nullstack that a project came from is in its `.nullstack-version`. Projects do not follow later versions.

Inside another git repository, `null new` makes no repository and no commit, and says so.

### `null version`

Prints the version of `null`. `null --version` does the same.

### `null update`

Installs the newest release of `null`. It never changes a project.

| Flag | Meaning |
|---|---|
| `--check` | only say whether there is a newer release |

## In a project

These belong to the project, in its `cmd/dev`, so each project keeps the commands it was made with. They work in every folder of the project. Without `null`, use `go run ./cmd/dev check` in the project's main folder.

`null` runs code of the project you are in, so use it only in projects you trust.

It keeps the built commands of each project in your cache folder, about 100 MB. It removes them when the project is gone, or when you did not call `null` there for 30 days. The next call builds them again.

### `null dev`

Runs the database, the API and the web app. It applies new migrations and reloads when you save a file. When a build fails, the old API keeps running.

```sh
null dev
```

Ctrl+C stops everything but the database. `null dev` also stops when its shell ends; `nohup null dev &` keeps it running.

### `null check`

Compares the generated files with their sources, then runs the linters and all tests, and tries to build the web app. It changes no file, so the build that `web/dist` holds stays as it is. The database must run.

| Flag | Meaning |
|---|---|
| `--fast` | test only the Go packages that the changes of your branch can affect, and skip the web app if nothing in `web/` or `api/` changed |

`--fast` counts everything since your branch left the main branch: commits, and what is not committed yet. On the main branch itself it counts what is not pushed. If the upstream of your branch is another local branch, it compares with that one. If nothing changed, or there is no other branch to compare with, as in a new project, it runs everything. Its first line says what it compared with:

```text
changes since 3f2a1b4, the last commit shared with origin/main
```

If a check fails, you see the first failures with their file and line and the end of the output, at most about 60 lines, and a command that repairs them if there is one. The last line of a shortened output names a temporary file with all of it. The next failure of the same check replaces that file.

If `web/package-lock.json` is not the one of the main branch, it also checks [the age of the packages](security.md#packages).

### `null gen`

Writes the generated files: the Go code for your SQL, `api/openapi.json`, the web client and the index of the components, `web/src/ui/README.md`. Run it after you change a migration, a `queries.sql`, an operation of the API, or the comment above a component.

It finds the `queries.sql` of every module by itself. The settings in `sqlc.yaml` hold for all modules. SQL in another place of a module is an error, so that none is left out in silence.

The first run builds the tools, which can take minutes.

### `null make module`

Writes a module through every layer: migration, queries, service, API operations, a list with search and filters, a form, a page for one record, and the tests of all of them. It connects them, runs `null gen` and formats everything, so `null check` passes as it is.

```sh
null make module projects --fields "title:string status:open|active|done due:date? total:money notes:text?" --belongs-to customers
```

The name is a plural, such as `projects` or `order-lines`.

| Flag | Meaning |
|---|---|
| `--fields "<name>:<kind> …"` | the fields, in quotes, because of the `?` and `\|`; at least one must be a `string`, and the first one is what a record is called in lists and links |
| `--belongs-to <module>` | each record needs one of that module, such as a customer: the form searches for it, the list shows its name, and it cannot be deleted while something belongs to it |
| `--singular <name>` | if the command guesses the singular wrong; it prints its guess |
| `--dry-run` | only list the files, and print the guessed singular |

| Kind | Is |
|---|---|
| `string` | one line, up to 200 characters |
| `text` | several lines, up to 2000 characters |
| `email` | an email address |
| `int` | a whole number, up to a billion. "1.000" is refused, because it could mean 1 |
| `bool` | yes or no |
| `date` | a day, without a time |
| `money` | an amount from 0 up, saved in cents. People may type "12,50" or "12.50"; "1.234" is refused, because it could mean 1234. The one currency of the app is in `web/src/lib/money.ts` |
| `open\|active\|done` | one of these values; a new record starts with the first |

A `?` at the end means that the field may be empty. `bool` and choices always have a value.

The form is a dialog, which gets too long with more than about five to eight fields. Then move it to a page with its own route: put the same fields into `<form {...form.props}>`, show `form.notice` in a `Notice`, add a submit button, and call `useAskToLeave` as `web/src/layouts/FormDialog.tsx` does.

It never overwrites a file. It first makes and compiles the module in a copy of the project, so if something is wrong, nothing changes. If you do not like the result, its last lines are the commands that take it back, with the exact files. Commit before you make a module, because `git restore` also drops other changes in those files. If `null dev` was running, run `null db reset` too, which deletes your local data.

It writes no rules, no jobs and no queries of a special kind: that is your part. It runs once, and never touches the module again. If a table later gets a required column, the tests of the modules that belong to it fail, because their `newRig` inserts a row of it with SQL: give the column a default, or fill it in there. Its templates are in `cmd/dev/module`, so a project can change them, or delete them together with `cmd/dev/module*.go` and the entry in `cmd/dev/main.go`.

### `null make migration`

Starts the next file in `db/migrations`, with the next number and the conventions of the project. It never changes a file that is there.

```sh
null make migration customer_phone
```

The new file is not valid SQL until you replace `<table>`, or everything in it. That is on purpose: `null dev` applies a migration as soon as it can, and only once.

### `null routes`

Lists the operations of the API, and who may call them.

```text
GET      /api/customers        list-customers    signed in
POST     /api/customers        create-customer   signed in
GET      /api/customers/{id}   get-customer      signed in
PUT      /api/customers/{id}   update-customer   signed in
DELETE   /api/customers/{id}   delete-customer   signed in
```

### `null about`

Shows what this project is: its module, the version of nullstack it was made from, the versions of Go, Node.js, Postgres and the libraries, the environment, pending migrations, and how many operations and modules it has. Of the settings it only says which are set, never the values. It changes nothing.

| Flag | Meaning |
|---|---|
| `--json` | for programs: the names stay the same, and what is not known is `null` |

If the database does not answer, `database.problem` in the JSON says why. The version of nullstack is `unknown` if the project was made from a folder that is no clone of it.

### `null doctor`

Checks your computer and the project, and says for each problem how to repair it. Run it when something does not work, or after a `git clone`. It changes nothing and uses no network.

```text
✓ Go               1.27.5
✓ Node.js          24.16.0
✓ npm              11.12.0
✓ git              2.52.0
✗ Docker           installed, but does not work: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?
                   fix: open -a Docker
✓ .env             valid
✓ PORT             8080 is free
✓ WEB_PORT         5173 is free
! database         nothing answers on 127.0.0.1:21034; null dev starts it
                   fix: null db up
- migrations       not checked, because the database cannot be asked
✓ web packages     as in web/package-lock.json
✓ generated files  up to date

1 problem, 1 warning
```

| Mark | Meaning |
|---|---|
| ✓ | fine |
| ! | a warning: `null dev` repairs it by itself, or most commands work without |
| ✗ | a problem that you have to repair |
| - | not checked, because something else has to be repaired first |

The exit code is 1 if there is a problem, and 0 if there are only warnings. If `null dev` of the same project already runs, its ports are a warning that says how to stop it. To see whose port it is, `lsof` has to be installed.

If the commands of the project cannot be built, `null doctor` cannot run either. Then `null` shows what Go says, or where to get Go.

### `null db up`

Starts the database in Docker, unless one already answers at `DATABASE_URL`. It also removes old test databases, left by tests that were stopped.

### `null db migrate`

Applies the migrations that the database does not have yet. `null dev` does this too.

A migration runs only once. If you edit one that your local database already has, you need [`null db reset`](#null-db-reset).

### `null db reset`

Deletes the database, creates it again and applies all migrations. **All local data is lost.** It works only on a database on your computer, and says which one it deleted.

Stop `null dev` first. While it runs in the same project, `null db reset` refuses.

| Flag | Meaning |
|---|---|
| `--yes` | do not ask first; without a terminal it is required |

If you edit a migration that your local database already has, nothing changes there, and the app may fail. `null db migrate`, `null dev` and `null check` then warn you:

```text
! migrations       00004_projects.sql changed after it was applied to the local database, which stays as it was
                   fix: to keep your data, undo the edit and add another migration, or start over with null db reset, which deletes all local data
```

If the file with that number has another name, you are probably on another branch than the one that was applied. The warning then names both files, and going back to that branch keeps your data.

Comments, spaces and the letter case of SQL words do not count, except in the text of a function. To notice an edit, these commands keep the table `null_dev_migrations` in your local database. The app itself never makes it, so there is none on a server.

### `null db shell`

Opens `psql`, or runs the SQL that it gets:

```sh
echo 'SELECT count(*) FROM customers' | null db shell
```

### `null job run`

Runs a job now, instead of waiting for what usually starts it. Without a kind it lists the kinds. It works only with a database on your computer. What the job reports as an error goes to standard error.

```sh
null job run
null job run customers.created
```

## The app itself

The binary of a project has its own commands. While you develop, the commands above call them for you. To build and start it by hand, in the project's main folder:

```sh
npm run build --prefix web
go build ./cmd/app
./app migrate
./app serve
```

It listens on `127.0.0.1` only, at `PORT`. In front of it goes a web server that handles HTTPS.

### `app serve`

Runs the web server and the jobs.

| Flag | Meaning |
|---|---|
| `--no-jobs` | save jobs but do not run them |

### `app migrate`

Applies the migrations that the database does not have yet.

| Flag | Meaning |
|---|---|
| `--status` | only list them |

### `app job`

`app job run customers.created` runs one job now, waits for it, and shows its error if it fails. It works only with `ENV=development` and a database on your computer. See [Run a job now](jobs-and-mail.md#run-a-job-now).

### `app openapi`

Prints the API as an OpenAPI document. `null gen` saves it as `api/openapi.json`.

### `app routes`

Prints the list that `null routes` shows.
