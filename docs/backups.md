# Backups

This page shows how to back up the database of an app every day, how to find out whether that works, and how to get the data back.

Once a day the app runs `pg_dump`, encrypts what it writes, and uploads it to S3-compatible storage. All three happen at the same time, so nothing readable touches the disk of the server.

| Folder in the bucket | Holds | Kept for |
|---|---|---|
| `daily/` | the backup of each day but Sunday | 7 days |
| `weekly/` | Sunday's, which is that day's daily one too | 10 weeks |
| `other/` | those that you make by hand with `app backup` | 10 weeks |

A name says which app, when in UTC, and which version of the app: `daily/shop-20270131T030000Z-v1.4.0.dump.age`. The bucket deletes old backups itself, so the app needs no right to delete.

**A backup is encrypted for one private key, which only you have. If you lose it, you lose all backups.** Nobody can repair that, and the server cannot help: it only has the public key.

## What is not in a backup

- **Uploaded files, and everything else that is not in the database.** If your app keeps files, back them up separately.
- **The settings of the server**, such as passwords. Keep a copy where your team keeps its secrets.
- **The rows of the tables in `BackupWithoutRows`** in `internal/settings/settings.go`, such as the cache. The tables are there, but empty. Add a table to that list if its rows are of no use after a restore, or would let somebody sign in. A test fails if a table in the list does not exist, or if another table refers to its rows.

## Set it up

You need a bucket of its own for each app, at any provider with an S3-compatible API. Choose another provider or at least another place than the server's, so that one accident cannot take both.

1. **Make the bucket.** It must be private. Turn on versioning if the provider has it: whoever breaks into the server can then replace backups, but the replaced ones stay for 7 more days. Note the endpoint, the region and the name.

2. **Make the key of the app.** It may add and read files, and nothing else. Where the provider takes a policy, this is it, with the name of your bucket in both places:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Action": ["s3:PutObject", "s3:GetObject", "s3:AbortMultipartUpload"],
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

   Some providers only offer "read and write", which includes deleting. Then versioning matters more. Check that the key is limited to this one bucket.

3. **Make a key for yourself**, for your computer. For step 6 it needs all of the above, and in the second statement also `s3:GetLifecycleConfiguration`, `s3:PutLifecycleConfiguration` and `s3:GetBucketVersioning`. Never put this key on the server.

4. **Make the key pair for the encryption**, in the folder of the project:

   ```sh
   null backup keygen
   ```

   It saves the private key in a file outside the project and prints the public one. Copy the file to two safe places now, such as the password manager of your team and a disk that is not in this computer.

5. **Tell your computer where the bucket is.** Open the file that step 4 named, and fill in the endpoint, the region, the bucket and your own key.

6. **Set the rules that delete old backups:**

   ```sh
   null backup rules --set
   ```

   It refuses if the bucket has other rules, because it would replace them. `null backup rules` shows them. If the provider does not know such rules in its API, set them in its web pages: delete `daily/` after 7 days, `weekly/` and `other/` after 70 days, and unfinished uploads after 2 days.

7. **Set up the server.** It needs `pg_dump`. Take the version of the database server, and the same Postgres in `compose.yaml`: an older one refuses to work, and what a newer one writes may need a newer Postgres to restore. If the server has several, put the path of the right one into [`BACKUP_PG_DUMP`](settings.md#backup_pg_dump). Then set the endpoint, the region, the bucket, the key of the app, the public key and [`ALERT_EMAIL`](settings.md#alert_email). [Settings](settings.md#backups) explains each.

8. **Try it.** On the server:

   ```sh
   app backup
   ```

   And on your computer:

   ```sh
   null backup verify
   ```

   Only now you have a backup.

An endpoint is such as `https://s3.eu-1.example.com`, and the name of the bucket goes into the path. If the provider wants it in the name of the host, write it there: `https://my-bucket.s3.eu-1.example.com`.

## What is checked

**When the app starts**, it checks that all settings are there and have the right form. Without them production does not start, unless [`BACKUP=off`](settings.md#backup) says that this is on purpose. If `pg_dump` is missing or older than the database, the app starts, but its [log](logs.md) has the error `backups will fail`: people can work a day without backups, but not without the app.

**At its first start** the app also makes a backup, so you see at once whether the bucket, the key and the network work.

**During a backup**, an upload counts only if `pg_dump` ended without an error. Otherwise it is given up, and nothing appears in the bucket. After it, the app asks the storage whether the file is there with the right size.

**When a backup fails**, it is tried again, 10 times in about four hours. After the last time `ALERT_EMAIL` gets a mail.

**Each morning at 9:00** the app looks into the bucket. If the newest backup is older than 48 hours, or there is none, `ALERT_EMAIL` gets a mail, every day until it is repaired. This also notices what the backup itself cannot, such as an emptied bucket.

The app cannot send a mail when it does not run at all, or when its mail does not work. Something outside has to watch for that. `app backup --status` ends with an error if the last backup is too old, so a check of your own can use it.

**`null doctor`** checks on your computer that nobody else can read the file with the private key. If the backups are set up in `.env`, it also checks `pg_dump`.

## Test a restore

Do this once a month, and after each large change of the database:

```sh
null backup verify
```

It restores the newest backup into a database of its own on your computer, shows each table with its number of rows, and deletes it again. It fails if the backup is too old, damaged, or not from this app. Whether 12 invoices are the right number, only you can tell.

To look inside, restore it into another database, open the app or `psql` on it, and delete it afterwards:

```sh
null backup list
null backup restore daily/shop-20270131T030000Z-v1.4.0.dump.age --into look_inside
```

It holds the data of real people, now on your computer. Do not keep it longer than you need.

The Postgres on your computer must be able to read the backup. If it cannot, `null` says so: set the version of the server, or of its `pg_dump` if that is newer, for the image in `compose.yaml`. That needs a new local database: the files of one Postgres do not open in another.

## The worst day

The database is gone, or its data is wrong.

1. **Stop the app**, so that it changes nothing more. If the database still answers, make a copy of it first, even of a broken one.
2. **Choose a backup.** `null backup list` shows them. If somebody deleted data yesterday, take the one before. If the bucket was changed by an attacker, look for older versions of the files in the web pages of the provider.
3. **Try it on your computer:** `null backup verify <name>`.
4. **Restore it into a new, empty database** on the server. There is no command for this yet. You need [age](https://github.com/FiloSottile/age) 1.3 or newer and the `pg_restore` of the server's version, or of the `pg_dump` that made the backup if that is newer, both on your computer, and a connection to the server's database, for example through an SSH tunnel. The private key stays on your computer.

   Download the file from the bucket. Copy the private key, the line that starts with `AGE-SECRET-KEY-`, into a file `key.txt` that only you can read. Then:

   ```sh
   set -o pipefail
   age --decrypt --identity key.txt shop-20270131T030000Z-v1.4.0.dump.age |
     pg_restore --single-transaction --no-owner --no-privileges --dbname "host=127.0.0.1 port=6543 user=shop dbname=shop_new"
   ```

   Delete `key.txt` afterwards.
5. **Point `DATABASE_URL` to the new database**, run `app migrate`, and start the app. Keep the old database until you are sure.
6. **Think of what came after the backup.** Data from after it is lost, and jobs that were waiting then run again, such as mails.
7. Run `app backup`.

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
