# Structure

This page shows how a project is laid out, and where to put new code.

A project is one Go program. It answers the API, runs the jobs and serves the web app, which is built into it.

```mermaid
flowchart TB
  subgraph web["web/src (Preact)"]
    pages --> features --> api["api (generated client)"]
  end
  api -- "JSON" --> http
  subgraph module["internal/modules/customers (Go)"]
    http["http.go: requests and answers"] --> service["service.go: rules"]
    jobs["jobs.go: background work"] --> service
    service --> db["internal/db (generated from queries.sql)"]
  end
  db --> postgres[("Postgres")]
```

## The layers

**A module is one business area**, such as customers or orders. All its Go code is in one folder, so you can read an area without searching for it. If you know Laravel: it is the controller, the service, the jobs and the queries of one thing in one place.

**`service.go` holds the rules.** It knows nothing of HTTP, so an API operation, a job and a test all call the same code and get the same checks.

**`http.go` only translates.** It turns a request into a call of the service, and the result into an answer.

**`queries.sql` holds the SQL.** There is no ORM. You write SQL, and `null gen` writes a Go function with the right types for each query.

**`internal/platform` is shared technical code**: configuration, database, HTTP, jobs, mail, cache, logs. It knows no business area.

**`cmd/app/app.go` connects everything.** It makes each service and passes it what it needs, in plain Go. There is no container and no magic: to find out where something comes from, follow the function call.

In the web app, a page puts features together, a feature shows and changes data, and only pages and features call the API.

## Where to put what

| You want to add | Put it in |
|---|---|
| a table or a column | a new file in `db/migrations/` |
| a query | `queries.sql` of the module |
| a business rule | `service.go` of the module |
| an API operation | `http.go` of the module |
| work after the answer | `jobs.go` of the module |
| a new business area | a new folder in `internal/modules/`, see [below](#add-a-module) |
| code that any app could use | `internal/platform/` |
| an address in the browser | `web/src/pages/`, and a line in `web/src/App.tsx` and `web/src/nav.ts` |
| a form or a list | `web/src/features/<area>/` |
| a button or another part without business meaning | `web/src/ui/`, where most [exist already](frontend.md) |
| a value | see [Settings](settings.md) |

The full map of folders is in the project's [AGENTS.md](../template/AGENTS.md#map).

## What a module need not write itself

These are in `internal/platform`:

| For | Use |
|---|---|
| text that people type | `text.Line`, `text.Lines` for several lines, `text.Email` |
| a calendar day | `day.Parse`, `day.Today` |
| a row that is not there | `db.OrNotFound(err, "customer")` |
| a value that is already taken | `db.IsDuplicate(err, "customers_email_key")`, with the name of the unique index |
| rows that refer to each other | `db.IsMissing` and `db.UsedBy`, see [below](#use-the-data-of-another-module) |
| a search with `LIKE` | `db.EscapeLike(search)` |
| a long list, page by page | `db.After` before the query, `db.Page` after it |
| several changes that belong together | `db.InTx` |
| errors for the caller | `apperr.NotFound`, `apperr.Conflict`, `apperr.Invalid`, `apperr.TooMany` |
| who is signed in | `httpx.CurrentUser(ctx)`, see [Accounts and sign-in](sign-in.md) |
| the cookies and the network of a request | `httpx.Caller`, embedded in the input |
| the ID in a path, and an answer without content | `httpx.ByID`, `httpx.NoContent` |
| tests | the package `testkit`; `newRig` in the tests of customers uses most of it |

The database code generated for a module is also called `db`, so its service imports the shared one as `platformdb`.

## What keeps the layers apart

- **The Go compiler.** Code in `customers/internal/` can only be imported by customers. So no other module can call its queries.
- **Linters.** `null check` fails if a service imports HTTP, if SQL is outside `queries.sql`, if one web feature imports another, if a feature calls `fetch` itself, or if code in `internal/` prints to the terminal. The message says where the code belongs.
- **Generated files.** `null check` fails if they do not match their source.

One rule has no check yet: **a module does not write SQL for the tables of another module.** Its `queries.sql` could, because it sees the whole database. Use the other module's service instead, as [below](#use-the-data-of-another-module), so that its rules always apply.

## Add a module

[`null make module`](commands.md#null-make-module) writes one through every layer, connects it and runs `null gen`. It asks who may see the records: with `--owner user` [only the user who made one](#records-that-belong-to-a-user), with `--owner everyone` all who sign in. Then it is your code, and you add its rules.

By hand, copy the layout of `internal/modules/customers`, make its service in `addModules` in `cmd/app/app.go`, and add its jobs and its operations there. A test fails if you forget it. `null gen` finds the `queries.sql` of every module by itself. Add a few rows to `db/seed.sql`, so that a new database has [something to look at](commands.md#null-db-seed).

## Remove the example

The module `users` stays: it is how people sign in.

Make your first module, such as `null make module projects --fields "title:string" --owner everyone`, without `--belongs-to customers`, and commit. Then remove the customers, in this order:

1. If other modules belong to customers, remove those or their connection first.
2. Delete the files of the example:

```sh
rm -r internal/modules/customers web/src/features/customers web/src/pages/Customer*.tsx
rm web/src/App.customers.test.tsx cmd/app/customers_test.go db/migrations/*customer*.sql
```

3. Delete the samples of the customers in `db/seed.sql`, and the lines about customers in `cmd/app/app.go`, `web/src/App.tsx` and `web/src/nav.ts`. The address `/` then leads to the first page in `nav.ts`.
4. `web/src/pages/dev/OrderForm.tsx`, the form shown on the page Components, searches customers. Let it search your module: replace `listCustomers`, and return `id` and `name` of each record. Without an email in your module, take out `itemHint` too. The customer `eva` in its test needs the fields of your records, such as `title` instead of `name`.
5. Run `null gen`, `null db reset` and `null check`. The reset deletes your local data.
6. Look at what is left: `git grep -il customer`. The generated files are up to date, and the comments in `web/src/ui`, `web/src/layouts` and `web/src/lib` only use customers to explain a component, so they can stay. In `README.md` and other texts of your own, name your modules. `AGENTS.md` needs no change. An example of a job is still in `internal/modules/users/jobs.go`.

Delete the migrations only as long as no server has run them. After that, write a new one with `DROP TABLE customers`, and deploy it [after a version without the customers](add-a-field.md#remove-or-change-a-field).

## Records that belong to a user

There are no roles, and anyone can sign up, unless [`AllowedEmailDomains`](sign-in.md#who-can-sign-up) says who. So records that are not for everybody need an owner, in every query. `null make module notes --fields "title:string" --owner user` writes a module like this:

- **The table** has `user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE`: whoever deletes their account deletes their notes. For records that you have to keep, such as invoices, leave out `ON DELETE CASCADE`; then the account cannot be deleted while it has some. The index of the list starts with `user_id`.
- **Every query** has `user_id = @user_id`: the list with its search, and also the one that changes or deletes. `null check` finds a query that forgets it. One that is meant for all users, such as in a daily job, says why in a line below its name: `-- All users: the job sends every reminder.`
- **The service** takes the `userID`, and `http.go` passes it `httpx.CurrentUser(ctx).ID`. It is never in the input, where anybody could write another one.
- **For somebody else** a note is not found, which is a 404. A 403 would say that it exists. A test tries each operation with a second user.

If you change such a module, keep to this:

- **Unique for each user:** `UNIQUE (user_id, title)`, not `UNIQUE (title)`. Otherwise a user learns what others have.
- **A cache key** holds the user's ID, or one user gets the answer of another.
- **What belongs to a note** belongs to the same user. `--belongs-to notes` needs `--owner user`, and its foreign key holds both columns, so that Postgres refuses the note of somebody else as if it did not exist:

```sql
CONSTRAINT reminders_note_id_fkey FOREIGN KEY (user_id, note_id) REFERENCES notes (user_id, id)
```

It needs a unique index on `notes (user_id, id)`. `Names` of the notes takes the `userID` too.

A record of a user may belong to one of everybody, such as a private note about a customer. Then whoever deletes the customer is told that notes still belong to it, but not whose they are.

## Use the data of another module

Modules may import each other in one direction only, or Go refuses to build them. If projects must ask tasks something, but tasks import projects already, let the side that knows more do it: the service of tasks answers for both, or `cmd/app/app.go` passes the service of projects a function that asks tasks.

A project belongs to a customer, and a list of projects shows the customer's name. The module `projects` stores the ID, and asks the service of customers for the name. `null make module projects … --owner everyone --belongs-to customers` writes all of this; here is how it works, for when you connect two modules that are there.

**The table** refers to the other one. The index makes it quick to find the projects of a customer, also when Postgres looks for them before a delete:

```sql
CREATE TABLE projects (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id uuid NOT NULL REFERENCES customers,
    title       text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX projects_customer ON projects (customer_id);
```

**Customers** gives out names, for many IDs at once, so that a page of projects takes one query and not fifty. In its `queries.sql`:

```sql
-- name: ListCustomerNames :many
SELECT id, name FROM customers WHERE id = ANY(@ids::uuid[]);
```

And in its `service.go`:

```go
// Names returns the names of the customers with these IDs. An unknown one has none.
func (s *Service) Names(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := db.New(s.pool).ListCustomerNames(ctx, ids)
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}
```

**Projects** gets that service. In `addModules`:

```go
projectService := projects.NewService(p.pool, customerService)
```

In `service.go` of projects, turn all rows of a page into projects together. `Get` and `Update` do the same with one row:

```go
func (s *Service) withNames(ctx context.Context, rows []db.Project) ([]Project, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.CustomerID)
	}
	names, err := s.customers.Names(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]Project, 0, len(rows))
	for _, row := range rows {
		items = append(items, fromRow(row, names[row.CustomerID]))
	}
	return items, nil
}
```

Do not look first whether the customer of a new project exists: Postgres does, also when somebody deletes the customer at that moment. Say it in words when saving fails:

```go
if platformdb.IsMissing(err, "projects_customer_id_fkey") {
	return Project{}, apperr.Invalid("customerId", "is not a customer")
}
```

**The page of a customer** gets a link to the list, which has the filter already: `/projects?customerId=…`. To show more of the projects there, [put both features on the page](frontend.md#show-two-features-on-one-page).

**When a customer is deleted**, the table decides what happens to the projects:

| After `REFERENCES customers` | Deleting the customer |
|---|---|
| nothing | is refused; `customers.Service` already answers with `customer_in_use`, and "Projects still belong to this customer" |
| `ON DELETE CASCADE` | also deletes the projects |
| `ON DELETE SET NULL` | leaves them without a customer; the column must then allow `NULL` |
