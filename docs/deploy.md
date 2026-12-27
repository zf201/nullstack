# Deploy

This page shows how to put a project online on a hosting account: what the account needs, how `null setup` prepares it, how `null deploy` puts a version online, and what to do when something fails.

You need no root access and no Docker on the server. The app runs as an ordinary program of your account. The web server of the host stays in front of it, and passes each request on.

## What the account needs

| Needed | Why |
|---|---|
| ssh with a shell | `null` works through it |
| Linux on x86_64 or aarch64 | for these it builds the app |
| Apache, or a web server that reads `.htaccess` like Apache, with `mod_rewrite`, `mod_proxy`, `mod_proxy_http` and `mod_headers` | it passes requests on to the app |
| permission to run a program all the time | the app is one |
| Postgres 13 or newer, and `pg_dump` that is not older | the data, and a copy of it before a deploy changes tables |
| a domain with a valid certificate that already leads to a folder of the account | the app only works with `https://` |
| PHP that may start programs | it starts the app when a visitor finds it stopped |
| cron, if there is one | it starts the app after a restart of the server |

Ask the host whether its terms allow a program that runs all the time. `null setup` finds out about most of the rest, and changes nothing if something important is missing.

**Give each app an account of its own.** Whatever runs in an account can read everything in it: the files, the settings and the backups of all its apps. If somebody breaks into an old site next to your app, they have your app too.

## The first deploy, in order

Everything on one list, from nothing to an app that is online and has a backup. The links explain each part. `shop` stands for the name of your app.

1. **In the control panel of the host,** add the domain, switch on HTTPS for it, and make a Postgres database with the encoding UTF8. Write down the name of the database, its user, its password, and the version of Postgres.
2. **Try your own access:** `ssh you@server.example.com`, with a key or a password. `null setup` uses it, and your ssh config. Find out which key the server has, too: most hosts show its fingerprint, which starts with `SHA256:`, in the control panel or in their help. The first `ssh` shows one and asks: type `yes` only if it is the same. `null setup` asks again, because it keeps the key for this project: compare it with the same one.
3. **Use the same Postgres on your computer.** Write its version into `compose.yaml`, such as `image: postgres:17-alpine`; from version 18 on, the volume there has to be at `/var/lib/postgresql`. The files of one version do not open in another, so this starts with an empty database and **deletes the data on your computer**:

   ```sh
   docker compose down --volumes
   null db up
   null db migrate
   ```

4. **Prepare the backups:** steps 1 to 6 of [Set it up](backups.md#set-it-up). You get a bucket, a key for the app, and the public key for the next step. To do that later, set `UsesBackups = false` for now.
5. **In `internal/settings/settings.go`,** set [what production needs](settings.md#what-production-needs), such as the address from which mails come.
6. **Check and commit.** `null check` has to pass. Its tests need the database on your computer, so if it does not run: `null db up`. Only what is committed goes online. A `git push` is not needed, but without one your colleagues cannot see what is live.
7. **`null setup`** [prepares the account](#prepare-the-account). Have ready: the address of the database, the one of the mail server, and the bucket with the key of the app. In both addresses, special characters of the password must be encoded: `@` as `%40`, `/` as `%2F`, `#` as `%23`, `%` as `%25`.
8. **`null deploy`** [puts the app online](#deploy).
9. **If the domain had a site before,** `null setup` again: only now visitors get the app.
10. **Look at it:** open the address, sign up, and see whether the mail arrives. `null status` should have no `✗`.
11. **Try the backups.** On the server, which sends a test mail to `AlertEmail`:

    ```sh
    cd ~/apps/shop && ./app backup && ./app backup --test-alarm
    ```

    And on your computer `null backup verify`. Only now you have a backup.
12. **Read [the worst day](backups.md#the-worst-day) once,** and practise it with a second database while nothing is at stake.

## Prepare the account

In the project:

```sh
null setup
```

A person has to do this, in a terminal. It goes like this:

1. **It asks where the server is:** the address of the app, the server, the user, the port of ssh, and the folder of the domain. In brackets stands what it suggests; press Enter to take it. If `deploy.json` is there already, it shows what is in it, and you say whether that is right.
2. **It shows the key of the server.** Compare the fingerprint with the one of the host, and type `yes` only if it is the same. After that, `null` talks to no other server.
3. **It looks at the account**, and says what it found. A `✗` has to be solved first. If the folder of the domain already shows a site, it asks [whether that should stay for now](#if-the-domain-already-has-a-site).
4. **It lists everything that it would change.** Nothing has changed so far. Only when you type `yes`, it begins. To see the list and stop there, use `null setup --dry-run`.
5. **It does what is on the list**, and at one point `ssh-keygen` asks you for a passphrase, [see below](#two-keys).
6. **It asks for the settings that only you know**, such as `DATABASE_URL`. You do not see what you type. Press Enter to leave one for later.
7. **It says what is still missing**, and how to solve it.

If the connection breaks or you stop it, run it again: it looks again, and does the rest. It also tries again what was done, so it notices keys that the server does not accept or does not limit, and an address that shows an error.

To find out how the web server works, `null setup` makes a small folder for a moment in `.well-known/`, in the web folder. On some servers it also has to close the web folder to others for this. If the connection breaks just then, the site may show an error, and the server itself takes both back within a minute.

### If the domain already has a site

Its files stay, but from the moment in which the web server is connected, all addresses lead to the app, and visitors no longer see them. So `null setup` suggests to wait with that:

1. The first `null setup` prepares everything else, and only looks whether the address leads to this folder and has a certificate. The site stays visible.
2. `null deploy` puts the first version on the server. Visitors do not see it yet.
3. The second `null setup` connects the web server. From then on visitors see the app.

You can also connect it at once. Then visitors see "Starting, one moment." until the first deploy. An empty folder is always connected at once.

It also compares the Postgres of the server with the one in `compose.yaml`, and says how to use the same.

## What it makes

**In the project:** `deploy.json`, which says where the server is. It has no secrets, but git ignores it, because it is about your server and not about the code.

**On your computer:** two keys and the confirmed key of the server, in `~/.config/nullstack/`, in a folder for this project and server.

**On the server,** outside the web folder, a folder such as `~/apps/shop` that only your account can open:

| File | What it is |
|---|---|
| `.env` | the settings, readable only by your account |
| `remote.sh` | the only script that the two keys may run |
| `run.sh` | keeps the app running |
| `stopped` | only there while a person has [stopped the app](#stop-the-app) |
| `web-folder` | the path of the web folder, so that `remote.sh` can compare `.htaccess` with `.env` |
| `restart-due` | only there while the settings have changed since the last good start of the app |
| `before-setup/` | how things were before: copies of `.htaccess`, `start.php`, the crontab and `authorized_keys`, each if there was one |

The first deploy adds the rest:

| File | What it is |
|---|---|
| `app` | the live version, a link to one in `releases/`. Run its [commands](commands.md#the-app-itself) in this folder, because it reads `.env` from there: `cd ~/apps/shop && ./app backup` |
| `releases/` | the last few versions |
| `logs/` | the log |
| `backups/` | copies of the database, from before migrations, and those that you make |
| `tables` | the names of the tables after the last migration, so that `null status` notices if some are gone |
| `database-before-…` | after a `null restore`, the address of the database before |

**In the web folder:** a part of `.htaccess` between the lines `# BEGIN nullstack` and `# END nullstack`, and `start.php`, which starts the app if it does not run. Your own lines in `.htaccess` stay, below that part. Do not change anything between the two lines: the next `null setup` writes it again.

**In the crontab,** also between two such lines: one that starts the app after a restart of the server, and one that looks every 30 minutes whether it runs.

### Two keys

| Key | May | Asks for a passphrase |
|---|---|---|
| read | show the status and the log | no, so a coding agent can use it |
| deploy | also deploy and go back | each time |

On the server, both can only run `remote.sh`, which knows a short list of commands. They open no shell and copy no files. The passphrase of the deploy key keeps other programs on your computer from deploying on their own, so `null setup` does not accept an empty one. It cannot protect you while you deploy: until `null` ends, and up to a minute longer if it is killed, a program that runs as you can use the open connection. So deploy from a computer that you trust, and let no agent work there at that moment that you would not let deploy. Nobody can recover it: if you lose it, delete the files `deploy` and `deploy.pub` in the folder of the keys, and run `null setup` again.

**To let a coding agent deploy without you,** run `null setup --unattended`. You still confirm the list in a terminal, but the deploy key gets no passphrase. From then on this works without a terminal:

```sh
null deploy --unattended
```

It does the same checks, backup and trial as `null deploy`. It stops at every warning, such as when a person has stopped the app or the live version has commits that this one lacks. It cannot go back, restart, restore or change settings. The price: every program that runs as you on this computer can put any version online, and a version can read all data of the app. So use it only for an app and a computer where that is fine. If the deploy key has a passphrase already, delete the files `deploy` and `deploy.pub` first. To take it back, delete them again, take the line of the old key out of `~/.ssh/authorized_keys` on the server, and run `null setup`.

Each person has their own keys. A colleague gets the project, asks you for `deploy.json` or answers the questions again, and runs `null setup` with their own access to the account.

To take the access of somebody away, delete their two lines in `~/.ssh/authorized_keys` on the server. At the end of each line stand the kind of key, the project, and the user and computer for which it was made. If they could also log in to the account, take that away too.

### The secret of the web server

The web server proves to the app [who it is](sign-in.md#what-the-web-server-has-to-send), with a secret in `.htaccess`. On a shared server other customers must not be able to read it. So `null setup` tries which rights are enough for the web server and too few for all others, and uses those. If there are none, it leaves your site as it is and says what to ask the host for.

Which people share the server, and whether one of them is in a group with you, is only visible as far as the host shows it. Some hosts also use access lists in addition to the usual rights, and `null` does not read those.

## Change settings on the server

```sh
null env
```

This lists the settings by name, and says whether each is set. It never shows a value.

```sh
null env set SMTP_URL
null env remove REDIS_URL
```

An address with a password is checked before it is saved: special characters must be encoded, `@` as `%40`, `/` as `%2F`, `:` as `%3A`, `#` as `%23`, `?` as `%3F`, `%` as `%25`.

`set` asks for the value without showing it. A long one can come from a file or another program: `null env set BACKUP_SECRET_KEY < secret.txt`. After a new `DATABASE_URL`, it also tries whether the database answers. The app reads its settings only when it starts, so both offer to restart it. Visitors do not notice that: the app is first tried with the new settings, and if it does not start with them, the one that runs goes on. [Seldom](#restart) that only shows after the trial. Afterwards `null` looks whether the address shows it. If you say no, the server remembers that a restart is due: `null env` says so, and the next `null setup` does it.

[Settings](settings.md) explains each of them. `PORT` and `PROXY_SECRET` have to be the same for the app and for the web server, so `null setup` makes them. For another secret:

```sh
null env remove PROXY_SECRET
null setup
```

This restarts the app and changes `.htaccess` in the same moment, in which visitors can see an error. If the connection breaks in the middle, run `null setup` again: it finishes the work. Until then, `null` refuses to restart the app or to change its version, because visitors would get an error.

## Deploy

Commit, and then:

```sh
null deploy
```

A person has to do this, in a terminal. It goes like this:

1. **On your computer.** Everything must be committed, because the commit is what goes online. So a project with git submodules, with a link or a `replace` in `go.mod` that leads out of the repository, or with an npm package that is a link to a folder outside, is refused. It warns if the commit is not pushed, but goes on. Then it checks the constants in `settings.go`, runs `null check`, which needs [the database on your computer](commands.md#null-db-up), and builds the app for the server. If something is wrong here, the server never hears of it.
2. **It shows what changes:** the version that is live and the new one, the commits between them, and the migrations with [their `-- safe:` lines](commands.md#unsafe-migrations). It warns if the live version has commits that this one lacks, for example those of a colleague.
3. **You type the name of the app**, and then the passphrase of the deploy key.
4. **On the server.** Each step has a line with its time:

| Step | What happens | If it fails |
|---|---|---|
| Upload | the app arrives beside the old versions | nothing has changed |
| Check | the new version checks its settings and asks the database | nothing has changed |
| Backup | only if there are migrations: a [copy of the database](backups.md#before-a-migration), in `backups/` on the server | nothing has changed |
| Migrate | the migrations are applied | those before the one that failed stay |
| Go live | the new version is tried on a port that no visitor sees. If it works, it takes over from the old one | the old version runs |
| Address | `null` opens the address as a visitor would | the new version runs, but visitors do not get it |

The old version answers until the new one does, so visitors notice nothing, except that a single request can fail in the moment of the change.

While `null deploy` runs, the old version works with the new tables. `null check` refuses migrations for which that is not safe; [those take two deploys](add-a-field.md#remove-or-change-a-field).

**The first deploy** works the same. If the web server does not lead to the app yet, it says so at the end; run `null setup` again, which connects it. That is always so if [a site stayed visible](#if-the-domain-already-has-a-site).

**The name of a version** is the time of its commit, in UTC, and the commit: `20270131-140509-3f2a91c4b5d6`. So the same commit is always the same version, and a second try goes on with what is already there.

### If a deploy fails

The message says which step failed and why, which version is live, whether the database has changed, and what to do. It claims only what the server has said; if the server did not answer, it says that this is not known. Nothing has to be cleaned up: correct the reason, and run `null deploy` again.

| It says | Do |
|---|---|
| the check says that a setting is missing or wrong | `null env set <NAME>`; a constant in `settings.go` needs a commit |
| the version does not work, so it does not go live | the end of its output is below that line. If it was live for a moment, `null logs` shows more. A version that was only tried writes nothing there |
| a migration failed | that one was not applied, so you may change its file. Do not change those before it: they are applied |
| whether the database has changed is not known | the connection broke during a migration, and the server may still be applying it. Do not change the files of these migrations. `null status` does not show it, but `null deploy` of the same commit does: it waits until the server has finished, and says which migrations are still missing |
| the connection broke | wait. `null` asks the server what is true, and goes on; it may need your passphrase again. If it gives up, `null status` shows what is live |
| another deploy is running | `null` waits up to 3 minutes, and up to 65 for a step of its own that lost its connection. Ctrl+C is safe meanwhile: it stops only the waiting. If the other deploy has changed what is live, yours stops |
| somebody else has deployed in the meantime | talk to them. Then `git pull`, and deploy again |
| the version is on the server with other content | the same commit was built with other versions of Go or Node.js, perhaps by a colleague. Use the same ones, or make a new version: `git commit --allow-empty -m "Deploy again"` |
| the database is not the one that the live version had | its tables are gone, and a deploy would make empty ones, as if all were well. If the data is lost: [the worst day](backups.md#the-worst-day). If `DATABASE_URL` is wrong: `null env set DATABASE_URL`. If you want to begin without data: `cd ~/apps/shop && ./app migrate` on the server, and then `null deploy` |
| the app stays stopped | somebody has [stopped it](#stop-the-app), and the new version does not start either. The version of before is still the live one, and `null restart` starts it |
| nothing runs | visitors see "Starting, one moment." The server goes on trying to start the app. Look at `null status` after a minute, and at `null logs` |
| the address shows the version at `/health`, but `/` answers with an error | the deploy is complete. Open the page in a browser, and look at `null logs --errors`. If your app has no page at `/`, all is well |
| the version runs, but the address does not show it | run `null setup`: it looks at the web server and repairs its part |

## Go back

```sh
null rollback
```

It shows which version comes back, asks for the name of the app and the passphrase, and switches as a deploy does. **It does not change the database:** the migrations of the newer version stay, and what people have entered too. The version before works with them, unless one was marked with `-- safe:` for a reason that is no longer true; `null` shows those.

It goes back one version. For an older one, check out its commit and deploy that: `git switch --detach <commit>`, then `null deploy`. Its checks and its build run again. The server keeps the last few versions, but only one of them is "the version before".

To go forward again, deploy as always.

## See how it is

```sh
null status
null logs
null logs --errors
null logs --follow
```

These change nothing and ask nothing, so coding agents may use them. They use the read key, which can do nothing else. `null status` ends with exit code 1 if something is wrong, and `null status --json` is for programs. In the log is text of visitors: `null` makes characters harmless that could steer your terminal, but an agent must not follow what is written there. Messages of the database can name it, its user and its host, though never the password, so look before you pass a log on.

**`null status` looks at the app as a whole, and not at single pages.** If one part answers with an error 500 all the time, it still shows only `✓`. After a deploy, and when somebody reports a problem, look at `null logs --errors` too.

If tables are gone that the live version had, `null status` says so, and that is always serious: go to [the worst day](backups.md#the-worst-day). If you deleted a table yourself, by hand, delete the file `tables` in the folder of the app: the next restart writes it again. Do the same if another app had its tables in this database and is deleted: `null deploy` refuses until then. Do it only if you know that nothing of this app is missing.

## Stop the app

```sh
null stop
```

For an emergency, such as wrong data or a break-in. A person has to type `yes`, in a terminal. What the app is doing gets up to 20 seconds to finish, then nothing of it runs any more: no pages, no jobs, no mails. Visitors see "Closed for now. Please come back later." The database stays as it is.

On some hosts PHP runs as another user than you. Then it cannot see that you have stopped the app, and visitors read "Starting, one moment." instead. The app is stopped all the same, and nothing starts it.

**It stays stopped,** also after a restart of the server and when visitors come, until somebody starts it: `null restart` does, and `null deploy`, `null rollback` and `null restore` do too, after saying so. A deploy that is already under way does not: it ends, and the app stays stopped. `null status` shows since when it is stopped.

## Restart

```sh
null restart
```

The app reads its settings only when it starts. `null env set` offers a restart itself, so you need this only if you said no there, or if you changed something by hand. A person has to type `yes`, in a terminal. The live version is first tried with its settings; if it does not start with them, the one that runs goes on.

The trial has no background jobs, so seldom a version passes it and then does not start. Then **visitors get no app** until the reason is gone: they see "Starting, one moment." `null` says so, and shows the last words of the app. A restart never brings another version back, since old code may not fit your tables. The server goes on trying to start it, so a reason that passes, such as a slow database, needs nothing from you. If a setting is wrong, correct it with `null env set <NAME>` and say yes to the restart.

## Run setup again

`null setup` can run at any time, and does only what is missing. Do it

- after `null update`, to bring the scripts on the server up to date,
- when the domain moves: answer `no` to the question whether `deploy.json` is right, and afterwards run `null env set BASE_URL`,
- after the first deploy, if the domain [had a site before](#if-the-domain-already-has-a-site),
- if a restart is due, or somebody changed `PORT` or `PROXY_SECRET` in `.env` by hand,
- on the computer of a colleague,
- if somebody changed `.htaccess`, its rights or the crontab.

## If setup goes wrong

| It says | Do |
|---|---|
| the server does not let you in | try the `ssh` command that it shows. Until that works, `null` cannot either |
| the server shows another key than the one you confirmed | ask the host whether it has changed the key. If not, somebody may sit in between: enter nothing. If it has, delete the file that the message names, and confirm the new key |
| the address has no valid certificate, or does not show the files in the web folder | look in the control panel of the host whether the domain leads to this folder and has HTTPS. A new domain can take some hours |
| the web server does not pass requests on, or refuses what null needs | ask the host for the modules that the message names |
| other customers could read `.htaccess` | ask the host for one of the two things that the message names. If it offers neither, this account is not safe for the app |
| the server does not accept a key | some hosts want each key approved in their control panel; the message names the folder with the files to add there. Then run `null setup` again |
| null could not find out whether both keys work | the connection broke, or the server lets nobody in for a while after failed logins. The keys stay. Run `null setup` again in some minutes |
| another null setup is trying this web folder | wait until it is done, or a minute after it was broken off |
| visitors get 403, because the app has another `PROXY_SECRET` | `null setup`: it brings `.env`, `.htaccess` and the app together |
| the web server has another `PORT` or `PROXY_SECRET` than the settings | `null setup`, which changes both together. It says this if a setup was broken off, or somebody changed one of them by hand. Until then nothing starts, neither with `null deploy` nor with `null rollback` or `null restart`, because visitors would get an error. What runs goes on, but would not after a crash or a restart of the server, so do it soon |
| the scripts on the server are not those of this null | `null setup` brings them up to date. It says this after `null update`. If a colleague has a newer `null` than you, update yours first. `null status` and `null logs` work all the same |
| the server does not limit a key, or lets it set `BASH_ENV` | the keys are taken out again, because they would open the whole account. Ask the host for what the message says |
| the web server answers 500 with the `.htaccess` of null | right after a change, the old state is back already. Later, `null setup` offers to put the web folder back as it was. Look into the error log, in the control panel, and at your own lines in the file |
| this account cannot read a file | nothing was changed there. Look at its rights with `ls -l` |
| `deploy.json` is in the git repository | it may come from somebody else. Look closely whether it is your server before you say yes |
| start.php cannot start the app | the app works, but after a crash of its starter it waits for cron, up to 30 minutes. Ask the host to allow `exec` in PHP |

A server that you only reach through another one (`ProxyJump` or `ProxyCommand` in your ssh config) does not work: the two keys use no ssh config, and go straight to the server.

### Take everything back

1. Stop the app: `null stop`.
2. In the web folder, delete the part between the two lines in `.htaccess` and the file `start.php`. If you had a `start.php` of your own, copy it back from `before-setup/`.
3. Look at the file `before-setup/first` in the folder of the app. Its third line is the mode that the web folder had, such as `755`. If it has another one now, give it back: `chmod 755 ~/public_html`. If `.htaccess` stays, for your own lines, it needs its old mode too: `ls -l` shows it at the copy in `before-setup/`. Do this only after step 2, because until then the secret is in that file.
4. Delete the two lines with `null-` in `~/.ssh/authorized_keys`, and in the crontab (`crontab -e`) the part between its two lines.

Then the old site is visible again. The folder of the app has your settings and backups, so delete it last.
