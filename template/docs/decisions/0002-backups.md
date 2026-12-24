# 0002: Encrypted backups by the app itself

**Decision.** The app backs up its database once a day: `pg_dump`, encryption with
[age](https://github.com/FiloSottile/age) for a public key, and the upload to
S3-compatible storage are one stream. The client for the storage is our own, in
`internal/platform/s3`.

**Reasons.**
- A job of the app needs no cron and no second program on the server, and it can
  send a mail when it fails.
- The server has no key that opens a backup, and none that deletes one. Rules of the
  bucket remove old ones.
- A backup needs seven kinds of requests. minio-go brings about 15 more modules and
  3 MB for them; ours is under 500 lines, tested against the examples in the
  documentation of Amazon S3 and against a real server (`TEST_S3_URL`).

**Consequences.**
- Whoever loses the private key loses the backups.
- `pg_dump` has to be on the server, not older than the database.
- The storage has to know Signature Version 4. Requests other than those of a backup
  are for you to add, or a reason to change to a full client.
