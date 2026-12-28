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

## Who can sign up

Everybody with an email address. For a tool of one company, name its domains in `internal/settings/settings.go`:

```go
var AllowedEmailDomains = []string{"example.com"}
```

Then only addresses at exactly these domains can sign up and sign in, and others are told so. A subdomain counts as another domain. If you take a domain out later, whoever is signed in stays so until the session ends, after 30 days at most.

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

The tables are `users`, `sessions`, `sign_in_requests` and `sign_in_limits`. [Backups](backups.md) leave out the rows of the last three: with an old one, sessions that people have ended would work again.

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

`null make module notes --fields "title:string text:text?" --owner user` writes a module whose records only their owner sees. [Records that belong to a user](structure.md#records-that-belong-to-a-user) says how it works, and what to keep to when you change it.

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
- **Stopping all mail.** Somebody with many networks can ask for thousands of codes. So after 200 mails in an hour in the whole app (`SignInMailsPerHour`), only people with an account still get one, and theirs always go before the others. **Until the hour is over, nobody new can sign up**; the log says so once. All mails count, so that the number tells nobody who has an account. A small hint remains: because the mails to people with an account go first, somebody who has many mails sent to addresses of their own can measure a short delay. With a mail server that takes a second for each mail, and after several tries, it can suggest that an address has an account; each try also sends mails to that address. If nobody may ever learn that in your app, give all code mails the same priority in `internal/modules/users/jobs.go`, and accept that a flood then delays everybody. **If more than 200 people ask for a code in a busy hour of your app, raise it**, and look at what your mail server allows. Somebody who knows many addresses that do have an account can still have up to 12 mails sent to each of them in half an hour, and the mails of others wait in the same line.
- **Locking somebody out.** One network can use up only a part of the limit of an address. **Somebody with three or more networks can use up all of it, for half an hour at a time, again and again.** Then no code can be sent to this address, also not for signing up. It does not count in a browser in which the owner has signed in before: a cookie shows that, with a limit of its own. Whoever copies that cookie can use up its limit, but not sign in with it.
- **Other sites.** They cannot send any of the forms, and scripts cannot read the cookies.

## What the web server has to send

The app listens only on its own computer, behind a web server. That one has to send two headers:

- **`X-Proxy-Secret`** with the value of [`PROXY_SECRET`](settings.md#proxy_secret). It proves that the request comes through the web server. If there are several values, the last one counts.
- **`X-Forwarded-For`**, whose last entry is the address of the visitor. The limits need it.

On a hosting account [`null setup`](deploy.md) does all of this. Elsewhere, put the secret in place of `<PROXY_SECRET>`:

- **nginx:** `proxy_set_header X-Proxy-Secret "<PROXY_SECRET>";`, `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` and `proxy_set_header Host $host;`
- **Caddy:** `header_up X-Proxy-Secret "<PROXY_SECRET>"` in the block of `reverse_proxy`. It does the rest by itself.
- **Apache** adds the entry to `X-Forwarded-For` by itself with `mod_proxy`. In an `.htaccess` file it cannot keep `Host`, which the app does not need. It needs `mod_headers` too. `DirectoryIndex disabled` is for `/`: without it, Apache can ask the app for a file such as `index.php`, and the start page is a 404:

```apache
DirectoryIndex disabled
RequestHeader unset X-Forwarded-For
RequestHeader set X-Proxy-Secret "<PROXY_SECRET>"
RewriteEngine On
RewriteCond %{REQUEST_URI} !^/\.well-known/
RewriteRule ^(.*)$ http://127.0.0.1:8080/$1 [P,L]
```

Behind a CDN, let the web server put the address that the CDN reports there; otherwise all visitors share the limits of one network. If the header is missing in production, or does not end with an address, the app logs an error, once after each start.

Every program on the same computer can reach the port of the app, also those of other customers if you share the server. Without the secret, the app answers them with 403 and nothing else, and logs an error, once after each start. So:

- **Nobody else may read the secret:** neither `.env` nor the file of the web server in which it stands.
- **While the app does not run, another user of the server could take its port.** The web server would then send them what visitors send, with their cookies and the secret. The app cannot prevent that. If you see signs of it, change the secret and end all sessions with `DELETE FROM sessions`. Where this matters, use a server of your own.
