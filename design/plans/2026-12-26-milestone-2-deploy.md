# Deploy (milestone 2) Implementation Plan


**Goal:** `null setup` prepares a hosting account, and `null deploy` puts a project online there without a failed request, with a way back.
**Architecture:** The installed `null` (stdlib only) talks over ssh to one script on the server that knows a fixed list of commands. The app's binary does what needs its settings or its database: check, migrate, backup, status. Server files are embedded in `null`.
**Spec:** design sections 12 and 13. **Prototype, proven on a real account:** `.prototypes/deploy/`.

## Global constraints
- Works on shared hosting with SSH, bash, cron, Apache-compatible .htaccess with mod_proxy, PHP; no root, no Docker, no systemd there. Go code for linux/amd64; arm64 by asking `uname -m` at setup.
- Input from the network is matched, never executed. The key of deploys gets no shell, files or tunnels.
- Values of settings are never printed, logged, put on a command line, or kept on the person's computer.
- An agent cannot deploy: deploy, rollback, restore and removing a setting ask a person at /dev/tty. Status and logs work with the read key without asking.
- No hosting provider's name anywhere. Nobody runs this against a real server before the owner says so.

## Task D1: the app's side (template/)
- [ ] `PROXY_SECRET` (env, required in production, at least 32 characters): requests without the right last value of `X-Proxy-Secret` get 403, compared in constant time; `/health` is free. Test: missing, wrong, two headers of which the last is right, two of which the last is wrong. The value is in no log.
- [ ] Listener with SO_REUSEPORT on linux and darwin, so that old and new overlap. Test: two listeners of one user on one port. "Port taken" by another program must still be an error in development (`null dev` twice).
- [ ] `app check`: loads settings and connects to the database, changes nothing; exit 1 and names on failure.
- [ ] `app status --json`: version, uptime, memory, pending migrations, failed jobs in 24 h, errors in the log in 24 h, age of the last good backup. Uptime and memory come from the running process through a file next to LOG_FILE, or are found by the server script: decide.
- [ ] A backup before migrations also stays on the server: `app backup --keep <folder>` (7 newest). With UsesBackups=false only the local copy is made.
- [ ] `null check` refuses unsafe migrations: DROP, RENAME, type changes, NOT NULL without default on an existing table, unless a comment `-- safe: <why>` stands above. New tables are free.

## Task D2: the server's side (cli/internal/server/)
- [ ] `remote.sh` with: put, check, pending, backup, migrate, activate, rollback, status, logs, restore; every argument matched by a pattern. Two modes given by authorized_keys: `read` allows status, logs, pending; `deploy` allows all.
- [ ] Order in a deploy: put → check → (pending? backup → migrate) → try on another port with `--no-jobs` → switch → answer. A failure at any step leaves the old version running and says which step failed.
- [ ] `run.sh` as proven; keeps stderr in a file of its own with a limit of 5 MB; waits 20 s for a stop.
- [ ] `start.php`, `.htaccess` with X-Forwarded-For removed, `X-Proxy-Secret` set, https forced, `/.well-known/` free. cron: `@reboot` and every 30 minutes.
- [ ] Test server: a container with sshd, Apache with AllowOverride, PHP, cron-less, bash, flock, pg_dump, and Postgres beside it. Tests start it, are skipped with a reason without Docker, and run in CI on Linux.

## Task D3: null setup and null env (cli/)
- [ ] `null setup`: asks host, user, port, domain folder and address; shows the host key and asks; writes `deploy.json` (ignored by git) and known_hosts; makes two keys (deploy key with a passphrase, read key), installs them restricted; uploads the server's files; makes the folder outside the web folder with mode 700; writes a first `.env` with ENV, PORT (a free one), APP_KEY and PROXY_SECRET made on the server; keeps an existing .htaccess: adds its part between markers after a copy; can run again safely; `--dry-run` shows everything it would do. Checks: tools, `pg_dump` version against the database, locale of the database, whether another app uses the folder.
- [ ] `null env`: names only; `null env set NAME` reads the value hidden from the terminal or from stdin; `null env remove NAME`. Says that a restart is needed, and offers it.

## Task D4: null deploy, rollback, status, logs (cli/)
- [ ] deploy: clean git, `null check`, build of web and binary with the version `<time>-<commit>`, migrations and unsafe ones shown, a person confirms, steps with times as in `null dev`, the public address checked at the end.
- [ ] rollback says which version comes back, and which migrations stay.
- [ ] status and logs: a table for people, `--json`; log lines as untrusted text, without control characters; `null logs --errors`, `--follow`.
- [ ] Traffic test on the test server: constant requests during a good deploy, one that crashes, one that reports itself unhealthy, one with a failing migration, one with a missing setting, and a rollback: no failed request.

## Task D5: restore on a server
- [ ] `null restore <backup>`: a person types the app's name; the backup is fetched and decrypted on the person's computer, sent through ssh, loaded into a NEW schema or database if the account allows, else after a safety backup; the version recorded in the backup comes back too; jobs of the backup are not run.

## Task D6: docs, security review, trial
- [ ] docs/deploy.md: from an empty account to a live app, what to do when something fails, removing a person's key, what shared hosting cannot protect. AGENTS.md: agents may read, never deploy.
- [ ] Security review by the most capable model: attacks with each key, the .htaccess, the secret, neighbours on the server, logs.
- [ ] A new reader follows docs/deploy.md against the test server only with the docs.
- [ ] After the owner's yes: the same on the real test account.

## Review focus
1. ssh drops in the middle of put, migrate or switch: running it again must work.
2. Two people deploy at the same time: the second is refused with a reason.
3. Disk full or quota reached during upload or backup: nothing changes.
4. An account whose web folder already has a site: it is never overwritten without a question.
5. Clocks and time zones differ between computer and server: the order of versions stays right.
