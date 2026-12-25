# Accounts and sign-in

This page says how people sign up and sign in, how you try it on your computer, and how records belong to a user.

Anyone can make an account with a name and an email address. There are no passwords: the app mails a code of 8 letters and digits, such as `K7QM-4XRP`, and whoever types it is in. There are no roles either: every user is only a user.

## Try it

Under `null dev` you sign in for real, and the mail is printed in the terminal:

```text
--- mail ---
To: dev@example.com
Subject: Your code for Shop

Your code for Shop is

K7QM-4XRP
```

The [sample data](commands.md#null-db-seed) has the user `dev@example.com`, so you can sign in with it at once, or sign up with any address. You stay signed in when the app restarts, until `null db reset`. Browsers share cookies between all ports of a computer, so the cookies have the name of the project in theirs; only two projects of the same name sign each other out.

If you tried so often that the app asks you to wait:

```sh
echo 'DELETE FROM sign_in_limits' | null db shell
```

## What happens

1. Somebody types an address at `/sign-in`, or a name and an address at `/sign-up`. The browser gets a cookie for this request.
2. A job looks whether the address has an account, and plans the mail. Mails to people with an account go first.
3. Another job makes the code, stores only a hash of it, and sends the mail.
4. The code signs in, in the same browser only. It works once, for 10 minutes, and can be typed 5 times. If somebody signs up, the account is made now, and not before.

The app never says whether an address has an account, because that is nobody's business. Only the mail does, and it goes to the owner of the address: signing up with an address that has an account signs in to it, and signing in with one that has none gets a mail that links to `/sign-up`.

A session ends after 7 days without use, or 30 days in all. The sign-in then says so, and leads back to the page. A form in which something is not saved stays open: people can sign in in another tab, and then save. If somebody else signs in there, the app refuses to save: with each change, the web app says in the header `X-User-Id` whom it shows, and the answer is a 409 with the code `other_user` if that is not who is signed in. A program that calls the API can leave the header out. On `/profile` people change their name, sign out here or everywhere, and delete their account. Deleting asks for confirmation, but not for a new code: whoever sits at an open session can do it.

## Where it is

| What | Where |
|---|---|
| all of it in Go: accounts, codes, sessions, limits, mails | `internal/modules/users` |
| the times and limits, and the name of the app in mails | the block "Signing in" in `internal/settings/settings.go` |
| the pages | `web/src/features/account`, with their texts in `web/src/lib/texts.ts` |
| who may see which page | `web/src/App.tsx` |
| the key for the hashes | [`APP_KEY`](settings.md#app_key) |

The tables are `users`, `sessions`, `sign_in_requests` and `sign_in_limits`. Leave the last three out of a backup: with an old one, sessions that people have ended would work again.

## Who is asking

In `http.go`, an operation that is `httpx.SignedIn()` knows its user:

```go
user := httpx.CurrentUser(ctx) // ID, Name and Email
```

The service does not know the user by itself, so pass on what it needs. In the web app, `useSession` in `web/src/lib/session.ts` has the user.

In a Go test of any module, one line signs somebody in:

```go
ana := r.api(t).As(testkit.User(t, r.pool, "Ana"))
```

## Records that belong to a user

By default everybody who is signed in sees all records, like the customers of the example. For records that only their owner sees, do these steps. The examples are for a module made with `null make module notes --fields "title:string text:text?"`.

**1. A column and an index**, in the migration. The list is sorted within one owner, so the owner comes first in the index:

```sql
CREATE TABLE notes (
    id      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    -- and the other columns
);

CREATE INDEX notes_newest ON notes (user_id, created_at DESC, id DESC);
```

If `null dev` runs, it has already applied the migration without them. Stop it, and run `null db reset` once you are done with all steps. That deletes your local data.

**2. The owner in every query** of `queries.sql`: when it adds, reads, lists, changes and deletes. Then run `null gen`.

```sql
-- name: GetNote :one
SELECT * FROM notes WHERE id = @id AND user_id = @user_id;
```

**3. The owner as a parameter of every method of the service.** Somebody else's note is then not found, which is a 404. Do not answer 403: that would say that the note exists.

```go
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (Note, error) {
	row, err := db.New(s.pool).GetNote(ctx, db.GetNoteParams{ID: id, UserID: userID})
	return fromRow(row), platformdb.OrNotFound(err, "note")
}
```

**4. The owner from the session**, in `http.go`. Never take it from the input, where anybody can write any ID:

```go
note, err := s.Get(ctx, httpx.CurrentUser(ctx).ID, in.ID)
```

**5. The owner of the samples**, at the end of `db/seed.sql`. Otherwise `null db seed` and `null db reset` fail:

```sql
INSERT INTO notes (id, user_id, title) VALUES
    ('0de1dd24-bb4e-44dd-b73b-1f0bbc86c4ac', (SELECT id FROM users WHERE email = 'dev@example.com'), 'First note')
ON CONFLICT DO NOTHING;
```

**6. An owner in the tests.** Give the rig one, let `api` sign in as them, and pass `r.owner.ID` to the methods, and to an `INSERT` that a test does itself:

```go
type rig struct {
	*notes.Service
	pool  *pgxpool.Pool
	owner *httpx.User
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool := testkit.Database(t)
	return &rig{Service: notes.NewService(pool), pool: pool, owner: testkit.User(t, pool, "Ana")}
}

func (r *rig) api(t *testing.T) *testkit.APIClient {
	return testkit.API(t, func(a *httpx.API) { notes.RegisterHTTP(a, r.Service) }).As(r.owner)
}
```

**7. A test with a second user**, who reads, changes, deletes and lists the notes of the first, and finds none. Each module needs its own: `internal/modules/users/owned_test.go` only shows that the recipe works.

Three more places can let somebody at the records of others:

- **A record that points to an owned record of another module.** The foreign key, `db.IsMissing` and a `Names` method only know whether that record exists, not whose it is. Ask the other module's service for it with the ID of the user first.
- **A cache key.** Put the ID of the user into it, or the next user gets what was cached for the last one.
- **A unique constraint.** Make it `UNIQUE (user_id, title)`. With `UNIQUE (title)`, the error tells people what others have.

What happens to the records when the user deletes the account is decided by the table:

| After `REFERENCES users` | Deleting the account |
|---|---|
| `ON DELETE CASCADE` | also deletes the records |
| `ON DELETE SET NULL` | keeps them without an owner; the column must then allow `NULL` |
| nothing | is refused with `account_in_use`, for records that you have to keep, such as invoices |

Say so on the profile page: change `deleteText` and `deleteWarning` in `web/src/lib/texts.ts`.

## How it is protected

- **Guessing a code.** There are about a million million codes. One request allows 5 tries, and one address gets at most 12 requests in half an hour from people the app does not know, so a year of guessing finds one with a chance of about 1 in a million.
- **Reading the database.** It has only hashes of codes and sessions. Those of codes need `APP_KEY` too. A code is never in a job or a log.
- **Filling a mailbox.** There are limits for one person, one address, one network, and one site of IPv6 networks, see `settings.go`. They take `ana+1@…` for `ana@…`, and leave out the dots of Gmail. No mail repeats the name that somebody typed, or it could be used to send texts to strangers.
- **Stopping all mail.** Somebody with many networks can ask for thousands of codes. So after 200 mails in an hour in the whole app (`SignInMailsPerHour`), only people with an account still get one, and theirs always go before the others. **Until the hour is over, nobody new can sign up**; the log says so once. All mails count, so that the number tells nobody who has an account. **If more than 200 people ask for a code in a busy hour of your app, raise it**, and look at what your mail server allows. Somebody who knows many addresses that do have an account can still have up to 12 mails sent to each of them in half an hour, and the mails of others wait in the same line.
- **Locking somebody out.** One network can use up only a part of the limit of an address. **Somebody with three or more networks can use up all of it, for half an hour at a time, again and again.** Then no code can be sent to this address, also not for signing up. It does not count in a browser in which the owner has signed in before: a cookie shows that, with a limit of its own. Whoever copies that cookie can use up its limit, but not sign in with it.
- **Other sites.** They cannot send any of the forms, and scripts cannot read the cookies.

## What the web server has to send

The app listens only on its own computer, behind a web server. The limits need to know where a request comes from, and for that the app takes **the last entry of `X-Forwarded-For`**, which the web server in front must add:

- **nginx:** `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` and `proxy_set_header Host $host;`
- **Caddy** does both by itself.
- **Apache** adds the entry by itself with `mod_proxy`. In an `.htaccess` file it cannot keep `Host`, which the app does not need. This example has **not been tried yet**:

```apache
RewriteEngine On
RewriteCond %{REQUEST_URI} !^/\.well-known/
RewriteRule ^(.*)$ http://127.0.0.1:8080/$1 [P,L]
```

Behind a CDN, let the web server put the address that the CDN reports there; otherwise all visitors share the limits of one network. If the header is missing in production, or does not end with an address, the app logs an error, once after each start.

Every program on the same computer can call the app directly, and write any address into the header. On a server that you share with strangers, that is not safe yet.
