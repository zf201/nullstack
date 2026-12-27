# Commands

This page lists every command: those of `null`, those for the server, those of a project, and those of the app itself.

In a terminal, `null` lists the commands of the project you are in, and `null check --help` says more about one of them.

Colours and moving lines appear only in a terminal. A pipe, a log, CI, `NO_COLOR` and `TERM=dumb` get plain text. `NO_COLOR` keeps the moving line.

## Everywhere

`null` handles these itself, also outside a project.

### `null new`

Makes a project: a copy of the template with its own names, its own database, its own ports for the database, the API and the web app, a `.env`, a git repository with a first commit on the branch `main`, and the packages of the web app.

```sh
null new shop --module github.com/you/shop
```

```text
✓ Template         nullstack 0.3.1
✓ Names            app Shop, Go module github.com/you/shop
✓ Database         its own, on port 23592, password in .env
✓ Git              first commit 35e28ee
✓ Web packages     336 installed                                    2.2 s

Shop is ready.

  cd shop
  null dev   start it; Docker has to be running
```

| Flag | Meaning |
|---|---|
| `--module <path>` | the path of the Go code; without it, the name of the project |
| `--from <folder>` | copy this template folder instead of downloading the one of your version of `null` |
| `--no-install` | do not install the packages of the web app |

A name has 3 to 40 lower-case letters, digits and single `-`, and starts with a letter. The version of nullstack that a project came from is in its `.nullstack-version`. Projects do not follow later versions.

Without npm or a network, the project is made all the same. The last lines then name the command that installs the packages later. If a tool is missing or too old, `null new` says so at the end.

Inside another git repository, `null new` makes no repository and no commit, and says so.

### `null version`

Prints the version of `null`. `null --version` does the same.

### `null update`

Installs the newest release of `null`. It never changes a project.

| Flag | Meaning |
|---|---|
| `--check` | only say whether there is a newer release |

## The server of a project

These are also part of `null` itself, but need a project. [Deploy](deploy.md) explains them step by step. `null setup`, `null env`, `null restart`, `null stop` and `null restore` use your own access with ssh, the others the [two keys](deploy.md#two-keys) that `null setup` has made.

Whatever changes the server needs a person at a terminal. Without one the exit code is 2, and no flag says yes for you. `null status`, `null logs` and the lists of `null env` and `null restore` work without, also for coding agents.

### `null setup`

Prepares a hosting account for the project: it asks where the server is, looks at it, and lists everything that it would change. After you have typed `yes`, it makes the folder of the app, its first settings, two keys with few rights, and the connection of the web server to the app. It can run again at any time: it tries what is there, and only does what is missing. If the web folder already shows a site, it suggests to connect the web server only after the first deploy, with a second `null setup`.

| Flag | Meaning |
|---|---|
| `--dry-run` | end after the list of changes |

It needs a person at a terminal, also with the flag, and ends with exit code 2 if there is none. No flag says yes for you.

`--unattended` makes the deploy key without a passphrase, so that `null deploy --unattended` works. Read [what that means](deploy.md#two-keys) first.

### `null env`

Lists the settings on the server by name, and says whether each is set. It never shows a value.

```sh
null env set SMTP_URL
null env remove REDIS_URL
```

`null env set` asks for the value without showing it, or reads it from a pipe, up to 64 KB. It is never on a command line, neither here nor on the server. It only takes names that are in the project's `.env.example`, and checks the form of an address with a password, in which [special characters must be encoded](deploy.md#change-settings-on-the-server). `null env remove` asks before it removes one. Both then offer to restart the app, which otherwise goes on with the old settings.

Changing something needs a person at a terminal; without one the exit code is 2. The list works without.

### `null deploy`

Puts the last commit online. It runs `null check`, builds the commit, shows what is new, and asks you to type the name of the app. Then it uploads the build, checks it there, makes a backup and applies the migrations if there are any, tries the new version, and switches to it. If a step fails, the version that runs stays.

`--unattended` asks nobody, such as for a coding agent, and stops at every warning. It works only after a person has [allowed it](deploy.md#two-keys).

```text
✓ Upload           31 MB                                           12.4 s
✓ Check            the settings are valid, and the database answers    0.4 s
✓ Backup           kept backups/20270131T140731Z-20270131-140509-3f2a91c4b5d6.dump, 48211 bytes   0.6 s
✓ Migrate          1 migration applied                              0.3 s
✓ Go live          tried on the server, and then switched          11.8 s
✓ Address          https://shop.example.com shows it                0.1 s
```

Files that are not committed are never part of it. The same commit gives the same version and, with the same Go and Node.js, the same bytes. After a failure or a lost connection, [run it again](deploy.md#if-a-deploy-fails).

### `null rollback`

Goes back to the version before, after showing which one that is and which migrations stay. It [does not change the database](deploy.md#go-back).

### `null restart`

Starts the live version again, so that it reads its settings. It asks for `yes`, and uses your own access with ssh. It is tried first, and if it does not start, the one that runs goes on. If it only fails after the trial, [visitors get no app](deploy.md#restart) until the setting is corrected; another version never takes its place. It also starts an app that a person has stopped.

### `null stop`

[Stops the app](deploy.md#stop-the-app), for an emergency. It asks for `yes`. Visitors see that the app is closed for now, jobs wait, and nothing starts it but a person: with `null restart`, or with `null deploy`, `null rollback` or `null restore`. It also works with the scripts of an older `null` on the server, if they know how to stop the app; otherwise `null setup` comes first.

### `null restore`

Gives the app the data of a backup, as on [the worst day](backups.md#the-worst-day). Without a name it only lists the backups: those in the storage, and those on the server, from deploys and from people.

```sh
null restore
null restore daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age
```

It first shows what is in a backup on the server, and what the database of the app still has. Then it asks for the address of a new, empty database, tries it, shows what it is going to do, and asks you to type the name of the app. Then it stops the app, loads the backup into the new database, applies the migrations of the live version, gives the app the new address, and starts it. The database of before does not change, and its address stays on the server, in a file that is named at the end. A backup from the storage is decrypted on your computer and goes through ssh to the server; it is never on a disk without encryption.

If a step fails, it says how the app is, and what to do. If you press Ctrl+C or the connection breaks, the server stops the loading, but finishes the later steps alone. A version has to be live, so on a new server `null deploy` comes first.

| Flag | Meaning |
|---|---|
| `--keep-jobs` | keep the jobs that were waiting in the backup, such as mails; without it they are deleted, because most of them were done after the backup |

### `null status`

Shows the live version, how long it runs, whether the address shows it, and what the app says about its database, jobs and backups. The exit code is 1 if something is wrong or no version is live. It is 0 if a person has stopped the app, with a warning that says since when. It looks at the app as a whole: that a single page answers with an error is only in [`null logs`](#null-logs).

| Flag | Meaning |
|---|---|
| `--json` | for programs |

| Name in the JSON | Meaning |
|---|---|
| `error` | why the state is not known, such as a server that does not answer; then it is the only name, and the exit code is not 0. Empty if the state is known |
| `address`, `addressProblem` | the address of the app, and why it does not show the live version; empty if it does |
| `live`, `previous`, `releases` | versions: the one that is live, the one of a rollback, and all on the server. Empty if there is none |
| `running`, `uptimeSeconds`, `memoryBytes` | of the app |
| `alsoRunning` | versions that run beside it. There are some only during a deploy, or after one that was broken off |
| `stopped` | since when a person has it stopped, such as `2027-01-31T14:07:31Z`; empty if it is not |
| `missingTables` | tables that the database had after the last migration, and that are gone; empty if there are none. Then [data is lost](backups.md#the-worst-day), or `DATABASE_URL` leads to another database |
| `diskBytes` | of the folder of the app, with its versions, logs and backups |
| `webServerDiffers` | `true` if the web server has another `PORT` or `PROXY_SECRET` than the settings; then [no version can start](deploy.md#if-setup-goes-wrong) until `null setup` has run |
| `scripts` | a short hash of the scripts on the server. Empty if they are older than this value |
| `app` | what [`app status`](#app-status) says; `null` if it does not answer |

### `null logs`

Shows the last 100 lines of the [log](logs.md) on the server, or as many as you say, up to 5000. In a terminal the lines are laid out as under `null dev`. In a pipe they are JSON. What the app wrote to standard error, such as a crash, comes after them, on standard error.

```sh
null logs 500 --errors
```

| Flag | Meaning |
|---|---|
| `--errors` | only errors, requests that were answered with 500 or more, and lines that are no JSON, from the last 5000 lines |
| `--follow` | go on with new lines, until Ctrl+C |

## In a project

These belong to the project, in its `cmd/dev`, so each project keeps the commands it was made with. They work in every folder of the project. Without `null`, use `go run ./cmd/dev check` in the project's main folder.

`null` runs code of the project you are in, so use it only in projects you trust.

It keeps the built commands of each project in your cache folder, about 100 MB. It removes them when the project is gone, or when you did not call `null` there for 30 days. The next call builds them again.

### `null dev`

Runs the database, the API and the web app. It applies new migrations and reloads when you save a file. When a build fails, the old API keeps running.

```text
Shop · development

✓ Database         shop on 127.0.0.1:23592                          0.0 s
✓ Migrations       6 of the app, 8 of the job queue                 0.5 s
✓ Sample data      13 rows added to shop on 127.0.0.1:23592
✓ API              built                                            1.3 s
✓ Web              ready                                            1.3 s

➜ Open   http://127.0.0.1:23595
  API    http://127.0.0.1:23594
  Mail   is printed here, also the codes to sign in
  Stop   Ctrl+C; the database keeps running

21:35:00  api  GET    /api/customers                         200     9 ms
          api  POST   /api/customers                         201    21 ms
```

What is downloaded only once, such as Go packages and the database, is announced. When a build or a migration fails, a line with ✗ says so, and a line with ✓ says when it is repaired.

What users write reaches the log too. So at a terminal, characters that would steer it are shown, for example as `\x1b`.

A new database gets the [sample data](#null-db-seed) once.

| Flag | Meaning |
|---|---|
| `--raw` | print the log lines of the app as they are, in JSON |

If the output is not a terminal, every line starts with its source, such as `api │`, and is not changed.

Ctrl+C stops everything but the database. `null dev` also stops when its shell ends; `nohup null dev &` keeps it running.

If it was killed, the app and the web server may go on and keep the ports. The next `null dev` then names them and the command that stops them. It does the same for other programs that run in the folder of the project.

### `null check`

Builds the Go code, compares the generated files with their sources, looks for [migrations that would break the running app](#unsafe-migrations), then runs the linters and all tests, and tries to build the web app. It changes no file, so the build that `web/dist` holds stays as it is. The database must run.

| Flag | Meaning |
|---|---|
| `--fast` | test only the Go packages that the changes of your branch can affect, and skip the web app if nothing in `web/` or `api/` changed |

`--fast` counts everything since your branch left the main branch: commits, and what is not committed yet. On the main branch itself it counts what is not pushed. If the upstream of your branch is another local branch, it compares with that one. If there is no other branch, as in a new project, or you are on a main branch without a server, it counts what is not committed yet. If git does not say which branch is the main one, it runs everything. If nothing changed, it runs everything. Before a commit, run `null check` without `--fast`. The first line says what it compared with:

```text
changes since 3f2a1b4, the last commit shared with origin/main
```

If the Go code does not build, the checks that need it do not run, because they would only repeat the reason:

```text
✗ go build          0.5 s
– go vet            needs a build
```

If a check fails, you see the first failures with their file and line and the end of the output, at most about 60 lines, and a command that repairs them if there is one. The last line of a shortened output names a temporary file with all of it. The next failure of the same check replaces that file.

If `web/package-lock.json` is not the one of the main branch, it also checks [the age of the packages](security.md#packages).

#### Unsafe migrations

During a deploy the old version of the app still runs on the new tables. So `null check` refuses a migration that

- has `DROP`, `RENAME` or `SET SCHEMA`, except for a constraint that goes
- changes the type of a column, or makes one `NOT NULL` without a default
- adds a `UNIQUE`, `CHECK`, `FOREIGN KEY` or `PRIMARY KEY` to a table that was there, because the old version may write what it refuses
- changes every row: `TRUNCATE`, or `DELETE` or `UPDATE` without a `WHERE`

It says where:

```text
migrations
db/migrations/00012_phone.sql:2: DROP COLUMN phone of customers: the old version may still use it
```

What the same file has made is free: a table, or a rule for a column that is new. So is a `CHECK` that replaces one with the same name, as when you [add a value to a choice](api-and-types.md#add-a-value-to-a-choice). For the rest, [make the change in two deploys](add-a-field.md#remove-or-change-a-field). When no version that still runs can fail, say why in a line of its own above the statement, or above its part:

```sql
-- safe: version 1.4.0, live since May, no longer reads it
ALTER TABLE customers DROP COLUMN phone;
```

It reads all migrations. You may add such a comment to one that was applied: comments are no edit. It does not see what a function does that a migration calls, nor whether the new `CHECK` allows less than the one it replaces.

### `null gen`

Writes the generated files: the Go code for your SQL, `api/openapi.json`, the web client and the index of the components, `web/src/ui/README.md`. Run it after you change a migration, a `queries.sql`, an operation of the API, or the comment above a component.

It finds the `queries.sql` of every module by itself. The settings in `sqlc.yaml` hold for all modules. SQL in another place of a module is an error, so that none is left out in silence.

The first run builds the tools, which can take minutes.

### `null make module`

Writes a module through every layer: migration, queries, service, API operations, a list with search and filters, a form, a page for one record, and the tests of all of them. It connects them, runs `null gen` and formats everything, so `null check` passes as it is.

```sh
null make module projects --fields "title:string status:open|active|done due:date? total:money notes:text?" --owner everyone --belongs-to customers
```

The name is a plural, such as `projects` or `order-lines`.

| Flag | Meaning |
|---|---|
| `--fields "<name>:<kind> …"` | the fields, in quotes, because of the `?` and `\|`; at least one must be a `string`, and the first one is what a record is called in lists and links |
| `--owner user` | only the user who made a record can see, change or delete it. For everybody else it does not exist. It is deleted with the account |
| `--owner everyone` | everybody who signs in sees, changes and deletes all records. [Anyone can sign up](security.md) |
| `--belongs-to <module>` | each record needs one of that module, such as a customer: the form searches for it, the list shows its name, and it cannot be deleted while something belongs to it. Its page gets a link to what belongs to it. If its records belong to a user, the new ones must too, and to the same one. The other way round, private records below shared ones, everybody who tries to delete the shared one sees that something still belongs to it, but not whose |
| `--icon <name>` | the icon in the navigation, one of those in `web/src/ui/icons.tsx`; its first lines say how to add one. Without this it is `package` |
| `--singular <name>` | if the command guesses the singular wrong; it prints its guess |
| `--dry-run` | only list the files, and print the guessed singular |

`--owner` has no default, because a guess could show somebody's data to the world. What `user` writes is in [Structure](structure.md#records-that-belong-to-a-user).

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

The list shows the name of the record and up to four more columns, or there would be no room: what it belongs to, each choice, then amounts, days and the others. A `text` is only on the page of the record. Change this in `columns` of the list. A phone has room for the name only, and for a line below it with up to three facts: the first choice, day, amount and yes or no, and what the record belongs to. That line is `secondary`.

For a number that the app gives, such as 2026-001, leave it out and [add it afterwards](add-a-field.md#a-number-that-the-app-gives).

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
…
POST     /api/sign-in          sign-in           public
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
✓ PORT             21034 is free
✓ WEB_PORT         21035 is free
! database         nothing answers on 127.0.0.1:21032; null dev starts it
                   fix: null db up
– migrations       not checked, because the database cannot be asked
✓ web packages     as in web/package-lock.json
✓ generated files  up to date

1 problem, 1 warning
```

| Mark | Meaning |
|---|---|
| ✓ | fine |
| ! | a warning: `null dev` repairs it by itself, or most commands work without; also a Node.js that is newer than the supported ones, and [local migrations that this branch does not have](#null-db-migrate) |
| ✗ | a problem that you have to repair |
| – | not checked, because something else has to be repaired first |

The exit code is 1 if there is a problem, and 0 if there are only warnings. If `null dev` of the same project already runs, its ports are a warning that says how to stop it. To see whose port it is, `lsof` has to be installed.

If the commands of the project cannot be built, `null doctor` cannot run either. Then `null` shows what Go says, or where to get Go.

### `null db up`

Starts the database in Docker, unless one already answers at `DATABASE_URL`. If `compose.yaml` names another version of Postgres than the one that runs, it says so, and how to get the new one, which deletes the data on your computer. It never does that itself. It also removes old test databases, left by tests that were stopped.

### `null db migrate`

Applies the migrations that the database does not have yet. `null dev` does this too.

A migration runs only once. If you edit one that your local database already has, nothing changes there, and the app may fail. `null db migrate`, `null dev`, `null check` and `null doctor` then warn you:

```text
! migrations       00004_projects.sql changed after it was applied to the local database, which stays as it was
                   fix: to keep your data, undo the edit and add another migration, or start over with null db reset, which deletes all local data
```

They also warn you when the database is ahead, which happens when you leave a branch after its migrations ran:

```text
! migrations       the local database has 00005_tags.sql, which this branch does not
                   fix: to keep your data, go back to the branch that has 00005_tags.sql, or merge it; or start over with null db reset, which deletes all local data
```

If both branches have a migration with the same number, the warning names both files. If a branch itself has two files with one number, give the one that no server has yet the next free number.

Migrations only run in the order of their numbers. If you merge a branch with a lower number than one that your local database already has, none can be applied:

```text
✗ migrations       00006_tags.sql cannot be applied: the local database already has 00007_notes.sql, and migrations only run in the order of their numbers
                   fix: if it is only in your branch, and on no server yet, rename 00006_tags.sql to 00008_tags.sql; if it came from another branch, start over with null db reset, which deletes all local data
```

A new number for `00007_notes.sql` does not help there, because the database remembers 7. A server that has neither file applies both in their order.

Comments, spaces and the letter case of SQL words do not count, except in the text of a function. To notice an edit, these commands keep the table `null_dev_migrations` in your local database. The app itself never makes it, so there is none on a server.

### `null db reset`

Deletes the database, creates it again, applies all migrations and adds the [sample data](#null-db-seed). **All local data is lost.** It works only on a database on your computer, and says which one it deleted.

Stop `null dev` first. While it runs in the same project, `null db reset` refuses. It also refuses if `.env` leads to a [restored backup](#null-backup-restore), whose user could not create the database again.

| Flag | Meaning |
|---|---|
| `--yes` | do not ask first; without a terminal it is required |
| `--empty` | without the sample data |

### `null db seed`

Adds the sample data of `db/seed.sql`: all of it, or nothing if a line fails. It works only with `ENV=development` and a database on your computer. Samples that are there already are not added twice.

`null dev` does this by itself after the first migrations of a new database, and never again. If you delete the samples, they stay deleted. If `null dev` was stopped between the migrations and the samples, or `null db migrate` made the tables, there are none: run `null db seed`. Rows from SQL start no jobs and send no mail.

If you do not want samples, delete `db/seed.sql`.

[`null make module`](#null-make-module) adds three rows for the new module. Give them names that people would use, or delete them. For a module that you write by hand, add a few. A test runs the file after all migrations, so a migration that breaks it does not pass `null check`.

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

### `null backup keygen`

Makes the key pair for the [backups](backups.md). It saves the private key in a file outside the project that only you can read, and prints the public one, for `BackupPublicKey` in `internal/settings/settings.go`. That one is in the file too, as a comment. The first time, it also puts empty lines for the access to the bucket into that file.

**If you lose the private key, you lose the backups.** Copy the file to two safe places.

| Flag | Meaning |
|---|---|
| `--replace` | make a new key, and keep the old one in the file for the backups there are; without it, the command refuses if there is a key |

### `null backup list`

Lists the backups in the bucket, the newest first, with size and age. It fails if the newest is older than 48 hours.

### `null backup verify`

Restores the newest backup, or the one that you name, into a database of its own on your computer, lists the tables with their rows, and deletes the database. It fails if the backup cannot be read, is not from this app, or has rows that should not be in it, and also if the newest is older than 48 hours. It warns if the backup is less than half as large as the one before it, or if the bucket has backups of several servers.

```sh
null backup verify
```

### `null backup restore`

Loads a backup into a new database, next to the one of `DATABASE_URL`, which has to be on your computer and stays as it is. It prints the name of the new database, how to use it, and how to delete it.

```sh
null backup restore daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age
```

If anything fails, no database is left. The new one belongs to a user that is no superuser, because [a backup can hold SQL that does harm](backups.md#test-a-restore).

| Flag | Meaning |
|---|---|
| `--keep-jobs` | keep the jobs that were waiting on the server, such as mails; without it they are deleted, so that an app on this database does not do them again |

### `null backup fetch`

Downloads one backup and decrypts it, for `pg_restore`. [`null restore`](#null-restore) uses it; you need it only to restore [by hand](backups.md#by-hand).

```sh
null backup fetch daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age --output shop.dump
```

| Flag | Meaning |
|---|---|
| `--output <file>` | write to this file, which only you can read, and which must not exist yet; without it, to standard output, which must not be a terminal |

**The file is not encrypted, and holds the data of real people.** Delete it afterwards.

### `null backup rules`

Shows after how many days the bucket deletes backups. It fails if that is not what `internal/settings/settings.go` says, or if the bucket keeps versions of its files and no rule removes the old ones.

| Flag | Meaning |
|---|---|
| `--set` | set the rules; it refuses if the bucket has rules that are not from here |

It needs a key that may [read and change the rules](backups.md#set-it-up). The key of the app must not.

## The app itself

The binary of a project has its own commands. While you develop, the commands above call them for you. To build and start it by hand, in the project's main folder:

```sh
npm run build --prefix web
go build ./cmd/app
./app migrate
./app serve
```

It listens on `127.0.0.1` only, at `PORT`. In front of it goes a web server that handles HTTPS and, in production, [proves who it is](sign-in.md#what-the-web-server-has-to-send).

### `app serve`

Runs the web server and the jobs.

| Flag | Meaning |
|---|---|
| `--no-jobs` | save jobs but do not run them |

In production two processes of the same user can have the same port. So a new version can start before the old one stops, and a deploy does not interrupt the app. It takes the port only once it can answer. In the moment in which the old one leaves the port, a single request can fail. In development and tests the second one says that the port is taken. At a `SIGTERM` the app finishes what it does, for at most 17 seconds. To try another version next to the one that runs, use another port: `PORT=8081 app serve --no-jobs`.

`GET /health` answers `{"ok":true,"version":"…"}` when the app is ready.

### `app check`

Says what would keep `app serve` from starting: wrong settings, a database that does not answer, a log file that cannot be written. It lists all wrong settings at once, without their values, and changes nothing. The exit code is 0 if all is well, and 1 if not. Pending migrations are no problem for it.

### `app status`

For programs that watch over the app:

```sh
app status --json
```

```json
{"version":"v1.4.0","database":"ok","pendingMigrations":[],"tables":["customers","users"],"failedJobs24h":0,"lastBackup":"2027-01-31T03:00:00Z","backupProblem":""}
```

| Flag | Meaning |
|---|---|
| `--json` | required; there is no other form yet |

| Name | Meaning |
|---|---|
| `version` | of this program, which need not be the one that runs |
| `database` | `ok`, or why it cannot be used. Then the next three say nothing |
| `pendingMigrations` | their names |
| `tables` | the names of the tables, without the views, as SQL needs them: `customers`, but `"order"` with its quotes; `null` if they are not known |
| `failedJobs24h` | how many jobs failed at their last attempt, in the last 24 hours. Some of them will be tried again |
| `lastBackup` | when the last good [backup](backups.md) in the storage was made; `null` if there is none, if it cannot be asked, or if the app makes none |
| `backupProblem` | what is wrong with the backups, such as that the last one is too old; empty if nothing is, or if the app makes none |

The exit code is 0 also if something is wrong. The answer has no values of settings, except the host of `BASE_URL` in the name of a backup.

### `app migrate`

Applies the migrations that the database does not have yet.

| Flag | Meaning |
|---|---|
| `--status` | only list them |

### `app backup`

Makes a [backup](backups.md) now, into the folder `other/`, and prints its name. It uses the settings of the app, and refuses if `UsesBackups` is `false`, except with `--keep`.

| Flag | Meaning |
|---|---|
| `--keep <folder>` | [before a migration](backups.md#before-a-migration): save the database in this folder of the server, not encrypted, leave the newest 7 there, and then upload it. It works also if `UsesBackups` is `false`, without the upload |
| `--status` | only show the last good backup of this app at this address, and its age; it fails if there is none, or if it is older than 48 hours |
| `--test-alarm` | only send a test mail to [`AlertEmail`](settings.md#what-production-needs), as a failed backup would |

### `app job`

`app job run customers.created` runs one job now, waits for it, and shows its error if it fails. It works only with `ENV=development` and a database on your computer. See [Run a job now](jobs-and-mail.md#run-a-job-now).

### `app openapi`

Prints the API as an OpenAPI document. `null gen` saves it as `api/openapi.json`.

### `app routes`

Prints the list that `null routes` shows.
