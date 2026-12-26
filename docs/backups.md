# Backups

This page shows how to back up the database of an app every day, how to find out whether that works, and how to get the data back.

Once a day the app runs `pg_dump`, encrypts what it writes, and uploads it to S3-compatible storage. All three happen at the same time, so nothing readable touches the disk of the server. Only the copies [before a migration](#before-a-migration) do.

| Folder in the bucket | Holds | Kept for |
|---|---|---|
| `daily/` | the backup of each day but Sunday | 7 days |
| `weekly/` | Sunday's, which is that day's daily one too | 10 weeks |
| `other/` | those that you make by hand with `app backup`, and those before a migration | 10 weeks |

A name says which app, the host of its [`BASE_URL`](settings.md#base_url), when in UTC, and which version of the app: `daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age`. The bucket deletes old backups itself, so the app needs no right to delete.

**A backup is encrypted for one private key, which only you have. If you lose it, you lose all backups.** Nobody can repair that, and the server cannot help: it only has the public key.

## What is not in a backup

- **Uploaded files, and everything else that is not in the database.** If your app keeps files, back them up separately.
- **The settings of the server**, such as passwords. Keep a copy where your team keeps its secrets.
- **The rows of the tables in `BackupWithoutRows`** in `internal/settings/settings.go`, such as the cache. The tables are there, but empty. A table with the same name in another schema, such as of another app, keeps its rows. Add a table to that list if its rows are of no use after a restore, or would let somebody sign in. A test fails if a table in the list does not exist, or if another table refers to its rows.

## Set it up

You need a bucket of its own for each app, and for each server of it, such as production and a test server. Any provider with an S3-compatible API will do. An app counts only the backups with its own name and host, so another one in the same bucket does not hide that its own are missing. When you change `BASE_URL`, run `./app backup` on the server afterwards, because older backups have the old host in their names. Until the next backup, a mail or `app backup --status` may say that there is none at the new address, and name the newest of the old one.

Choose another provider or at least another place than the server's, so that one accident cannot take both.

1. **Make the bucket.** It must be private. Turn on versioning if the provider has it: whoever breaks into the server can then replace backups, but the replaced ones stay for 7 more days. Note the endpoint, the region and the name.

2. **Make the key of the app.** It may add files and list them, and nothing else: whoever breaks into the server cannot read or delete backups with it. Where the provider takes a policy, this is it, with the name of your bucket in both places:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Action": ["s3:PutObject", "s3:AbortMultipartUpload"],
         "Resource": "arn:aws:s3:::my-bucket/*"
       },
       {
         "Effect": "Allow",
         "Action": "s3:ListBucket",
         "Resource": "arn:aws:s3:::my-bucket"
       }
     ]
   }
   ```

   Some providers only offer "read and write", which includes deleting. Then versioning matters more. If the provider has no versioning either, look for a lock that keeps files from being changed or deleted, and set it to at most 7 days, or the rules cannot delete the daily backups in time. Check that the key is limited to this one bucket.

3. **Make a key for yourself**, for your computer. It needs `s3:GetObject` in the first statement. For step 6 it also needs `s3:GetLifecycleConfiguration`, `s3:PutLifecycleConfiguration` and `s3:GetBucketVersioning` in the second. Where there are no policies, take the kind of key that may change the settings of buckets. Never put this key on the server.

4. **Make the key pair for the encryption**, in the folder of the project:

   ```sh
   null backup keygen
   ```

   It saves the private key in a file outside the project and prints the public one. Put the public one into `BackupPublicKey` in `internal/settings/settings.go`; it is no secret, and stays in that file too, as a comment. Copy the file to two safe places now, such as the password manager of your team and a disk that is not in this computer. Put a copy of the [age](https://github.com/FiloSottile/age/releases) program next to it, version 1.3 or newer: with both you can read a backup even without this project.

5. **Tell your computer where the bucket is.** Open the file that step 4 named, and fill in the endpoint, the region, the bucket and your own key.

6. **Set the rules that delete old backups:**

   ```sh
   null backup rules --set
   ```

   It refuses if the bucket has other rules, because it would replace them. Only a rule for unfinished uploads, which some providers give each new bucket, is replaced without a question: the new rules do the same after 2 days. `null backup rules` shows them, and fails if something is missing. If you turn on versioning later, run `--set` again, or the bucket keeps every replaced backup for good. If the provider does not know such rules in its API, set them in its web pages: delete `daily/` after 7 days, `weekly/` and `other/` after 70 days, and unfinished uploads after 2 days.

7. **Set up the server.** It needs `pg_dump`. Take the version of the database server, and [the same Postgres in `compose.yaml`](deploy.md#the-first-deploy-in-order): an older one refuses to work, and what a newer one writes may need a newer Postgres to restore. If the server has several, put the path of the right one into [`BACKUP_PG_DUMP`](settings.md#backup_pg_dump). Then set the endpoint, the region, the bucket and the key of the app on the server: `null setup` asks for them, and later `null env set BACKUP_ENDPOINT` and so on. [Settings](settings.md#backups) explains each. In `internal/settings/settings.go`, set `AlertEmail` to who should hear when a backup fails. It and the public key are built into the app, so deploy it again after changing them.

8. **Try it,** after the first deploy. On the server, in the folder of the app, because it reads its settings from there:

   ```sh
   cd ~/apps/shop
   ./app backup
   ./app backup --status
   ./app backup --test-alarm
   ```

   The second one needs the right to list the bucket, as the daily check does. The third one sends a test to `AlertEmail`: look whether it arrives, also in the folder for spam. Then on your computer:

   ```sh
   null backup verify
   ```

   Only now you have a backup.

An endpoint is such as `https://s3.eu-1.example.com`, and the name of the bucket goes into the path. If the provider wants it in the name of the host, write it there: `https://my-bucket.s3.eu-1.example.com`.

## What is checked

**When the app starts**, it checks that all settings are there and have the right form. Without them production does not start, unless `UsesBackups = false` in `internal/settings/settings.go` says that this is on purpose. Then its log warns at each start. If `pg_dump` is missing or older than the database, the app starts, but its [log](logs.md) has the error `backups will fail`: people can work a day without backups, but not without the app.

**At its first start** the app also makes a backup, so you see at once whether the bucket, the key and the network work.

**During a backup**, an upload counts only if `pg_dump` ended without an error. Otherwise it is given up, and nothing appears in the bucket. After it, the app asks the storage whether the file is there with the right size.

**When a backup fails**, it is tried again, 10 times in all. After the last time `AlertEmail` gets a mail. That is about four hours after the first try if each fails quickly, but up to 14 hours if each runs into its time limit of an hour.

**Each morning at 9:00** the app looks into the bucket. If the newest backup is older than 48 hours, or there is none, `AlertEmail` gets a mail, every day until it is repaired. This also notices what the backup itself cannot, such as an emptied bucket.

The app cannot send a mail when it does not run at all, or when its mail does not work. Something outside has to watch for that. `app backup --status` ends with an error if the last backup is too old, so a check of your own can use it.

**`null doctor`** checks on your computer that nobody else can read the file with the private key. If the bucket is set in `.env`, it also checks `pg_dump`.

## Before a migration

A migration can destroy data. So [`null deploy`](deploy.md#deploy) makes a backup right before it. By hand, on the server:

```sh
cd ~/apps/shop
./app backup --deploy backups
./app migrate
```

The first command saves the database as a file in the folder `~/apps/shop/backups`, such as `20270131T030000Z-v1.4.0.dump`, and leaves the newest 7 of deploys there (`BackupsKept` in `settings.go`). It names what it deletes. If you try the same version again, only its first backup, from before the first try, and its last one stay, so that many tries do not push out the older ones. Then the command encrypts that file and uploads it into `other/`. If `UsesBackups` is `false`, there is only the file. If the upload fails, the command fails and says so, but the file stays.

**A copy for yourself** you make with `./app backup --keep backups`. It has `by-hand` in its name, and nothing deletes it but you. It does the same otherwise.

**These files are not encrypted**, so that you can go back quickly, without the private key. Only the user of the app can read them. If you made the folder yourself, others may still see their names: `chmod 700 backups`. If the disk is full, a deploy deletes one or more of its old files and tries again. If that is not enough, or for a copy of your own, it says so: then delete some yourself. If it fails for another reason, no old backup is deleted. Keep the folder outside of what the web server shows. They have the data of people who may have deleted their account since: delete the folder when you no longer need it.

To give the app the data of one: `null restore backups/<file>`, as on [the worst day](#the-worst-day).

## Test a restore

Do this once a month, and after each large change of the database:

```sh
null backup verify
```

It restores the newest backup into a database of its own on your computer, shows each table with its number of rows, and deletes it again. It fails if the backup is too old, damaged, or not from this app, and warns if it is less than half as large as the one before it. Whether 12 invoices are the right number, only you can tell. The first backups of a new app are empty: they have all tables, but no rows yet.

To look inside, restore it into a new database:

```sh
null backup list
null backup restore daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age
```

It never touches the database that you work with. It prints the name of the new one and its user. To run the app on it, change both in `DATABASE_URL` in `.env`; the password stays. Then `null dev` and `null db shell` use it. `null db reset`, `null backup verify` and `null backup restore` refuse until you change `.env` back, because that user may not create databases. Change `.env` back afterwards, and delete the new database with the command that was printed: it holds the data of real people, so do not keep it longer than you need.

The jobs that were waiting on the server are deleted from the new database. With `--keep-jobs` they stay, and then an app that uses it does them. **Do not set `SMTP_URL` then**, or it sends mails to real people. Without it, `null dev` only prints them.

**Restoring runs SQL that is in the backup.** Whoever breaks into the server can make a backup too, with SQL of their own in it. So `null` restores as a database user that is no superuser: it cannot run programs or read files of the database server. After a break-in, restore only backups from before it.

**If an extension stops the restore** with `permission denied to create extension`, only a superuser may create it, such as `pg_stat_statements`. Create it once in `template1`, from which Postgres copies each new database, with the user of `compose.yaml`:

```sh
docker compose exec postgres psql --username shop --dbname template1 --command 'CREATE EXTENSION pg_stat_statements'
```

Do this only for extensions that your app really uses, not for any that a backup asks for.

The Postgres on your computer must be able to read the backup. If it cannot, `null` says so: set the version of the server, or of its `pg_dump` if that is newer, for the image in `compose.yaml`. That needs a new local database, because the files of one Postgres do not open in another. This **deletes the data on your computer**: `docker compose down --volumes`, then `null db up` and `null db migrate`.

## The worst day

The database is gone, or its data is wrong. **Take your time: nothing before step 9 deletes data that the app uses**, and `null` says after each step how things are. `shop` stands for the name of your app.

1. **Stop the app,** so that it changes nothing more. Visitors see that it is closed for now.

   ```sh
   null stop
   ```

   If it says that the scripts on the server are not those of this `null`, run `null setup` first. That is safe while the app runs: it shows what it would change, asks, and changes neither the data nor whether the app is stopped. `null restore` needs it too.

   If only the code is wrong and the data is fine, you do not need the rest: `null rollback`.

2. **If somebody has broken in,** first close the door: change the password of the hosting account and the one of the database, give the app the new one with `null env set DATABASE_URL` (answer no if it offers to start the app), and ask the host for help. In step 4, take a backup from **before** that day.

3. **If the database still answers, keep a copy of it,** even of a broken one. On the server:

   ```sh
   cd ~/apps/shop && ./app backup --keep backups
   ```

   Not if `null status` says that the database is empty: the copy would be empty too, and then be the newest backup, which `null backup verify` takes.

4. **Choose a backup.** This lists those in the storage, and those on the server, from deploys and from people:

   ```sh
   null restore
   ```

   If data was deleted yesterday, take the one before. What people have entered after a backup is not in it. If you are not sure, look into it: `null restore backups/<file>` shows the tables and rows of one on the server before it asks for anything, and `null backup verify <name>` those of one in the storage.

   **If only one table is gone,** or a few, do not go on here: [bring back only that one](#only-one-table-is-gone), and all that is newer in the others stays.

5. **Make a new, empty database** in the control panel of the host, and a user with all rights for it. Only one database? [See below](#if-the-host-gives-you-only-one-database).

6. **Restore.** It asks for the address of the new database, such as `postgres://user:password@127.0.0.1:5432/shop_new`, with the host that stands in the mail or the control panel of the hosting company, and for the name of the app.

   ```sh
   null restore daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age
   ```

   It loads the backup, brings its tables up to date, gives the app the new database, and starts it. At the end it shows the largest tables with their rows. If a step fails, it says what to do. The old database does not change, so `null restart` always brings back what you had until the app has the new one.

7. **Look at the app** as one of your users would. Then make a backup of how it is now: `cd ~/apps/shop && ./app backup` on the server.

8. **Find out what is missing, and tell people.** The name of the backup has its time, in UTC: `20270131T030000Z` is 31 January, 3:00 UTC. No list shows everything that came after it, but these help:

   - **The log.** `null logs 5000` shows each `POST`, `PATCH` and `DELETE` with its time and its route, so you see how many customers were added or changed, but not which. In a terminal it shows your own time; the lines themselves, as in a pipe, have the time of the server, which is mostly UTC. Old errors stay in the log, also after the repair, so compare their time before you worry.
   - **The mails of the app,** such as "New customer", have names and addresses.
   - **The old database,** if it still answers. On the server, with the time of the backup:

     ```sh
     psql -h 127.0.0.1 -p 5432 -U shop -d shop -c "SELECT * FROM customers WHERE created_at > '2027-01-31 03:00+00'"
     ```

9. **Later,** when you are sure, delete the old database, and the file with its address that `null restore` has named.

Jobs that were waiting in the backup are deleted, because most of them were done long ago; to keep them, add `--keep-jobs`. The app does not know what it did after the backup, so a daily job can run a second time, and send its mails again.

**If the whole server is gone,** take a new account, and do [the first deploy](deploy.md#the-first-deploy-in-order) there. Then `null restore`, with a second database that is empty.

### Only one table is gone

`null status` names the tables that are missing. If the others are fine, bring back only what is missing: what people have entered in the others since the backup stays. Do steps 1, 3 and 4 above first. Here, `customers` is the table, and `shop` the database and its user. Nothing changes before step 5, so you can begin again at any time. For a table that begins with `river_`, [see below](#a-table-that-begins-with-river_).

1. **On the server, take the table out of the backup.** One from before the loss, of course. If it is in the storage, first get it [onto your computer](#by-hand), and then to the server: `scp -P 22 shop.dump you@server.example.com:apps/shop/backups/`. That copy is not encrypted, so delete it afterwards.

   ```sh
   cd ~/apps/shop && umask 077
   copy=backups/20270131T140731Z-20270131-140509-3f2a91c4b5d6.dump
   pg_restore -l $copy | grep -E ' customers( |\.)|(INDEX|SEQUENCE|BY|SET) (public )?customers_' > customers.list
   pg_restore -L customers.list --no-owner -f customers.sql $copy
   pg_restore --data-only -t goose_db_version -f - $copy | grep '^[0-9]' | cut -f 2 | sort -n | tail -1
   ```

   The last command prints the number of the last migration that the backup has.

2. **On your computer, collect what the backup does not have.** Go to the version that is live: its commit is the last part of the version in `null status`. If `null db migrate` warns about your database, `null db reset` makes it new, and deletes the data on your computer.

   ```sh
   git switch --detach 3f2a91c4b5d6
   null db migrate
   : > later.sql
   ```

   Migrations that are newer than the backup count as applied, so the server does not run them again. For each file with a higher number than the one above, the lowest first:

   ```sh
   sed -n '/+goose Up/,/+goose Down/p' db/migrations/00007_customer_phone.sql >> later.sql
   ```

   In `later.sql`, keep only what changes `customers` itself. Other tables have their part already. Delete the word `CONCURRENTLY`, too. Views that read `customers` went with it, also those from older migrations: add the statements of each from `db/migrations`. This names all that went with `customers`. It asks the database on your computer, and changes nothing there:

   ```sh
   echo 'BEGIN; DROP TABLE customers CASCADE; ROLLBACK;' | null db shell
   ```

   A `constraint` in that list is a foreign key, and comes below. **If it names anything but views and constraints,** such as a function, a policy, or a column or default value of another table, or if `customers` has partitions, this way does not bring everything back. Then restore the whole backup, with steps 5 and 6 above.

   **If the `id` is a number and not a `uuid`,** add this as the last line of `later.sql`. Else the next new customer gets the number of one who is gone, and with it the orders of that one:

   ```sql
   SELECT setval(pg_get_serial_sequence('customers', 'id'), coalesce(max(id), 0) + 1000000) FROM customers;
   ```

   Another column that counts up by itself, such as the number of an invoice, goes back as well. Set it in the same way, to a number that nobody has been given yet.

   The foreign keys of other tables that lead to `customers` went with it. This gets all of them, and the indexes:

   ```sh
   null db shell > links.sql <<'END'
   COPY (
     SELECT replace(pg_get_indexdef(indexrelid), ' INDEX ', ' INDEX IF NOT EXISTS ') || ';'
     FROM pg_index WHERE indrelid = 'customers'::regclass
     UNION ALL
     SELECT format('ALTER TABLE %s ADD CONSTRAINT %I %s;', conrelid::regclass, conname, pg_get_constraintdef(oid))
     FROM pg_constraint WHERE confrelid = 'customers'::regclass AND conrelid <> confrelid AND conparentid = 0
   ) TO STDOUT;
   END
   ```

   Read `links.sql`: delete each line that is not from a migration, such as one about a table that only your computer has. Then `scp -P 22 later.sql links.sql you@server.example.com:apps/shop/`.

   What somebody made on the server by hand is not in it. This shows, on the server, the indexes and foreign keys that the backup has. Add to `links.sql` there what is in neither `links.sql` nor `customers.sql`, unless a newer migration has removed it:

   ```sh
   pg_restore --section=post-data -f - $copy | grep -B 1 -E '^CREATE .*INDEX .* ON public\."?customers"? |REFERENCES public\."?customers"?\('
   ```

3. **On the server, rehearse it.** This does everything and takes it back at the end:

   ```sh
   { echo 'BEGIN;'; sed '1,60{/^SET transaction_timeout/d}' customers.sql; echo 'SET search_path = public;'
     cat later.sql; echo; cat links.sql; echo '\o table.txt'; echo 'SELECT max(version_id) FROM goose_db_version;'
     echo '\d customers'
     echo "SELECT relname FROM pg_class WHERE relkind IN ('v', 'm') AND relnamespace = 'public'::regnamespace ORDER BY 1;"
     echo '\o'; echo 'SELECT count(*) FROM customers;'; } > repair.sql
   { cat repair.sql; echo 'ROLLBACK;'; } | psql -h 127.0.0.1 -p 5432 -U shop -d shop -X -q -v ON_ERROR_STOP=1
   ```

   It has to end with the number of rows, and without `ERROR`.

   **If it says `already exists`** about `customers` itself, the table is still there, and this way is not for it. About anything else, such as the sequence of a table `customers_archive`: delete that from `later.sql`, or its line from `customers.list` and run the second `pg_restore` again. Then rehearse again.

   **If it says `violates foreign key constraint`,** rows lead to others that are not there: those of another table to customers who are newer than the backup, or restored ones to what was deleted since. Let Postgres check that constraint only for what comes from now on, and rehearse again:

   ```sh
   sed -i '/CONSTRAINT orders_customer_fk /s/;$/ NOT VALID;/' customers.sql links.sql
   ```

   The rows stay, and show you whom to enter again. Whoever is entered again has a new `id`, so those rows need it too. After that, `ALTER TABLE orders VALIDATE CONSTRAINT orders_customer_fk` checks them all.

4. **On your computer, compare.** Only this shows whether something was forgotten:

   ```sh
   scp -P 22 you@server.example.com:apps/shop/table.txt .
   { echo 'SELECT max(version_id) FROM goose_db_version;'; echo '\d customers'
     echo "SELECT relname FROM pg_class WHERE relkind IN ('v', 'm') AND relnamespace = 'public'::regnamespace ORDER BY 1;"
   } | null db shell | diff table.txt - && echo same
   ```

   `same`, or only a difference in `NOT VALID`, is right. If the number at the top is another one, your computer is not at the live version: step 2 again. A line with `>` is missing on the server: add its statement from `db/migrations` to `later.sql` there, and rehearse again. A line with `<` is only on the server. Triggers, policies and rules of `customers` come with the backup, and are compared too. Of views only the names are compared, and rights and comments not at all.

5. **On the server, do it.** The same as the rehearsal, with another last word:

   ```sh
   { cat repair.sql; echo 'COMMIT;'; } | psql -h 127.0.0.1 -p 5432 -U shop -d shop -X -q -v ON_ERROR_STOP=1 &&
     ./app migrate --status
   ```

   At the end, `./app migrate --status` must not name a missing migration.

6. **Start the app** with `null restart`, look at `null status` and at the app, and go on with step 7 above. Then delete the files on the server, which hold the data of real people:

   ```sh
   rm customers.list customers.sql later.sql links.sql repair.sql table.txt
   ```

**A name that SQL has to quote,** such as `order`, gets its quotes everywhere but in step 1 and in the last command of step 2: `'"order"'::regclass`, `\d "order"`. **If several tables are gone,** begin with the one that the others lead to, and delete the lines of tables that are still missing from `links.sql`: they come back with those. **If the tables are not in the schema `public`,** write yours in its place; the comparison then differs in the names of the schemas.

#### A table that begins with river_

These hold only the jobs, so do not take them from a backup: old jobs would run again, and send their mails again. Make all of them new and empty. **This deletes the jobs that wait,** and their mails are not sent. On the server, while the app is stopped:

```sh
cd ~/apps/shop
psql -h 127.0.0.1 -p 5432 -U shop -d shop -X -q -v ON_ERROR_STOP=1 -c 'DROP TABLE IF EXISTS river_job, river_leader, river_queue, river_client, river_client_queue, river_notification, river_migration CASCADE;
  DROP FUNCTION IF EXISTS river_job_notify, river_job_state_in_bitmask; DROP TYPE IF EXISTS river_job_state'
./app migrate
```

Then `null restart`.

### If the host gives you only one database

If only a table or a few are gone, [bring back only those](#only-one-table-is-gone): that deletes nothing. For the whole backup, the database has to be empty first. **This deletes everything in it, for good,** also accounts and entries that are newer than the backup. So do steps 1 to 4 first, and look whether the copy of step 3 is there: `ls -l ~/apps/shop/backups`. When you give `null restore` the address of a database that is not empty, it shows this command for yours. Run all of it on the server. It asks for the password, and deletes what this user has in the database: schemas, tables, views, sequences, functions and types, with all that depends on them. Extensions stay, and so do rare things such as collations and large objects of your own:

```sh
psql -h 127.0.0.1 -p 5432 -U shop -d shop -c 'DO $$ DECLARE command text; BEGIN
FOR command IN SELECT unnest(array_agg(format($f$DROP %s IF EXISTS %s CASCADE$f$, kind, name) ORDER BY n)) FROM (
  SELECT 1 AS n, $f$SCHEMA$f$ AS kind, oid::regnamespace::text AS name, nspowner AS owner FROM pg_namespace WHERE nspname <> $f$public$f$
  UNION ALL SELECT 2, $f$TABLE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind IN ($f$r$f$, $f$p$f$)
  UNION ALL SELECT 3, $f$VIEW$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$v$f$
  UNION ALL SELECT 4, $f$MATERIALIZED VIEW$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$m$f$
  UNION ALL SELECT 5, $f$SEQUENCE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$S$f$
  UNION ALL SELECT 6, $f$ROUTINE$f$, oid::regprocedure::text, proowner FROM pg_proc
  UNION ALL SELECT 7, $f$FOREIGN TABLE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$f$f$
  UNION ALL SELECT 8, $f$TYPE$f$, oid::regtype::text, typowner FROM pg_type WHERE typtype IN ($f$d$f$, $f$e$f$, $f$r$f$)
  UNION ALL SELECT 8, $f$TYPE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$c$f$
) AS mine WHERE owner = (SELECT oid FROM pg_roles WHERE rolname = current_user)
LOOP EXECUTE command; END LOOP; END $$'
```

If Postgres refuses it, delete the database in the control panel and make it again. Then go on with step 6. From now on only a backup brings the app back: `null restart` cannot start it with an empty database.

### By hand

You need this only if `null restore` cannot work, such as on a server without `pg_restore`. It takes the place of step 6. In all commands, `shop_new` is the new database, and `shop_user` its user: take the ordinary one of the app, **never a superuser** such as `postgres`, because a superuser would let SQL in the backup run programs on the server. Each command asks for the password of that user.

1. **Get the backup onto your computer.** From the storage, decrypted:

   ```sh
   null backup fetch daily/shop-app.example.com-20270131T030000Z-v1.4.0.dump.age --output shop.dump
   ```

   Or one from the server, with the port and the user of your ssh:

   ```sh
   scp -P 22 you@server.example.com:apps/shop/backups/20270131T140731Z-20270131-140509-3f2a91c4b5d6.dump shop.dump
   ```

2. **Open a way to the database of the server,** in a second terminal, and leave it open. Nothing appears there:

   ```sh
   ssh -N -p 22 -L 6543:127.0.0.1:5432 you@server.example.com
   ```

3. **Load it.** The number behind `postgres:` is the version of the server's Postgres. If that cannot read the backup, take the version of the `pg_dump` there:

   ```sh
   docker run --rm -it -v "$PWD:/here" postgres:17-alpine \
     pg_restore --single-transaction --no-owner --no-privileges --no-comments \
     -h host.docker.internal -p 6543 -U shop_user -d shop_new /here/shop.dump
   ```

   On Linux, write `--network host` behind `--rm`, and `-h 127.0.0.1`. If it fails, nothing was loaded.

   **If it says `unsupported version` or `unrecognized configuration parameter "transaction_timeout"`,** the backup was made by a `pg_dump` from version 17 on, and the server has an older Postgres. Then take this instead, with the version of that `pg_dump` and not of the server. It takes out the one line that the older server does not know:

   ```sh
   docker run --rm -it -v "$PWD:/here" postgres:17-alpine sh -c '
     pg_restore --no-owner --no-privileges --no-comments --file=/tmp/shop.sql /here/shop.dump &&
     sed -i "1,60{/^SET transaction_timeout/d}" /tmp/shop.sql &&
     psql -q --single-transaction -v ON_ERROR_STOP=1 \
       -h host.docker.internal -p 6543 -U shop_user -d shop_new -f /tmp/shop.sql'
   ```

   The same holds for Linux, and if it fails, nothing was loaded.

4. **Delete the jobs that were waiting,** so that no mail goes out twice:

   ```sh
   docker run --rm -it postgres:17-alpine psql -h host.docker.internal -p 6543 -U shop_user -d shop_new -c 'TRUNCATE river_job'
   ```

5. **Give the app the new database.** First keep the address of the old one, because the next command writes over it. This is for the server. It saves the address in a file that only you can read, and shows nothing:

   ```sh
   cd ~/apps/shop && (umask 077; set -C; grep '^ *DATABASE_URL' .env > database-before-restore)
   ```

   Then on your computer. If it offers to restart the app, answer no:

   ```sh
   null env set DATABASE_URL
   ```

6. **Bring the tables up to date,** on the server:

   ```sh
   cd ~/apps/shop && ./app migrate
   ```

7. **Start the app:** `null restart`. End the second terminal with Ctrl+C, and delete `shop.dump`: it holds the data of real people. When you are sure that you do not need the old database any more, delete it, and `database-before-restore` too.

**Without this project,** download the file from the web pages of the storage, and decrypt it with [age](https://github.com/FiloSottile/age), 1.3 or newer. `go install filippo.io/age/cmd/age@latest` installs it. `key.txt` has the private key, the line that starts with `AGE-SECRET-KEY-`; delete it afterwards:

```sh
age --decrypt --identity key.txt --output shop.dump shop-app.example.com-20270131T030000Z-v1.4.0.dump.age
```

**If a restore stops with `permission denied to create extension`,** ask the host to create that extension in the new database, and restore again. A database with only extensions in it counts as empty.

**If the tables of the app are not in the schema `public`,** as when `DATABASE_URL` ends with `?search_path=app`, or when the old database had a schema with the name of its user, the new address has to name the schema too: `?search_path=app`. The restore makes the schema itself. If it stops with `schema "app" already exists`, delete the empty one in the new database, `DROP SCHEMA app`, and restore again.

## Change the key

If somebody leaves who had the private key, or it may have leaked:

```sh
null backup keygen --replace
```

Put the new public key on the server, and copy the file to your safe places again. The old private key stays in the file behind the new one, because the backups there are still need it. After 10 weeks you can remove it. A leaked key opens the old backups for as long as they exist, so also replace the keys of the bucket.

## Where your access is kept

`null backup` reads `~/.config/nullstack-<project>-<number>/backup.env`, or the same under `XDG_CONFIG_HOME`; `null backup keygen` prints the exact path. It is outside the project, so it cannot be committed, and only you can read it: if others can, the commands refuse. An environment variable of the same name wins, for a computer without that file. The `.env` of the project is not used, so the private key never gets near the app.

A colleague who clones the project gets the file from you, through the password manager, and runs `chmod 600` on it.

To change when a backup runs, how long it may take or how long it is kept, see the [constants](settings.md#constants-in-settingsgo). After you change how long, run `null backup rules --set`.
