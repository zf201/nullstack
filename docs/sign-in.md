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

The [sample data](commands.md#null-db-seed) has the user `dev@example.com`, so you can sign in with it at once, or sign up with any address. You stay signed in when the app restarts, until `null db reset`.

If you tried so often that the app asks you to wait:

```sh
echo 'DELETE FROM sign_in_limits' | null db shell
```

## What happens

1. Somebody types an address at `/sign-in`, or a name and an address at `/sign-up`. The browser gets a cookie for this request.
2. A job makes the code, stores only a hash of it, and sends the mail.
3. The code signs in, in the same browser only. It works once, for 10 minutes, and can be typed 5 times. If somebody signs up, the account is made now, and not before.

The app never says whether an address has an account, because that is nobody's business. Only the mail does, and it goes to the owner of the address: signing up with an address that has an account signs in to it, and signing in with one that has none gets a mail that links to `/sign-up`.

A session ends after 7 days without use, or 30 days in all. On `/profile` people change their name, sign out here or everywhere, and delete their account.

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

By default everybody who is signed in sees all records, like the customers of the example. For records that only their owner sees, such as notes, do five things.

**1. A column and an index**, in a migration:

```sql
CREATE TABLE notes (
    id      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    text    text NOT NULL
);

CREATE INDEX notes_user ON notes (user_id);
```

**2. The owner in every query** of `queries.sql`, also when it changes or deletes, and in the list:

```sql
-- name: GetNote :one
SELECT * FROM notes WHERE id = @id AND user_id = @user_id;
```

**3. The owner as a parameter of the service.** Somebody else's note is then not found, which is a 404. Do not answer 403: that would say that the note exists.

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

**5. A test with two users**, of which one asks for the record of the other and gets a 404.

What happens to the records when the user deletes the account is decided by the table:

| After `REFERENCES users` | Deleting the account |
|---|---|
| `ON DELETE CASCADE` | also deletes the records |
| `ON DELETE SET NULL` | keeps them without an owner; the column must then allow `NULL` |
| nothing | is refused with `account_in_use`, for records that you have to keep, such as invoices |

Say so on the profile page: change `deleteText` and `deleteWarning` in `web/src/lib/texts.ts`.

`internal/modules/users/owned_test.go` runs this recipe.

## How it is protected

- **Guessing a code.** There are about a million million codes. One request allows 5 tries, and one address gets at most 12 requests in half an hour from people the app does not know, so a year of guessing finds one with a chance of about 1 in a million.
- **Reading the database.** It has only hashes of codes and sessions. Those of codes need `APP_KEY` too. A code is never in a job or a log.
- **Filling a mailbox.** There are limits for one person, one address and one network, see `settings.go`. No mail repeats the name that somebody typed, or it could be used to send texts to strangers.
- **Locking somebody out.** Somebody with many networks can use up the limit of an address, for half an hour at a time. It does not count in a browser in which the owner has signed in before: a cookie shows that.
- **Other sites.** They cannot send any of the forms, and scripts cannot read the cookies.

The limits need the address of the caller. The app takes the last entry of `X-Forwarded-For`, which the web server in front adds. That server must add the header (nginx: `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`; Caddy does it by itself). Behind a CDN, let it put the address that the CDN reports there; otherwise all visitors share the limits of one network.
