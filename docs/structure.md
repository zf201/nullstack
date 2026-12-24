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
| an address in the browser | `web/src/pages/`, and a line in `web/src/App.tsx` |
| a form or a list | `web/src/features/<area>/` |
| a button or another part without business meaning | `web/src/ui/` |
| a value | see [Settings](settings.md) |

The full map of folders is in the project's [AGENTS.md](../template/AGENTS.md#map).

## What a module need not write itself

These are in `internal/platform`, and customers uses all of them:

| For | Use |
|---|---|
| text that people type | `text.Readable`, `text.SingleLine`, `text.EmailAddress` |
| a value that is already taken | `db.IsDuplicate(err, "customers_email_key")`, with the name of the unique index |
| a search with `LIKE` | `db.EscapeLike(search)` |
| a long list, page by page | `db.Cursor` and `db.ParseCursor` |
| several changes that belong together | `db.InTx` |
| errors for the caller | `apperr.NotFound`, `apperr.Conflict`, `apperr.Invalid` |
| tests | `testkit.Database`, `testkit.Exec`, `testkit.WantError`, `testkit.Client` |

The database code generated for a module is also called `db`, so its service imports the shared one as `platformdb`.

## What keeps the layers apart

- **The Go compiler.** Code in `customers/internal/` can only be imported by customers. So no other module can call its queries.
- **Linters.** `null check` fails if a service imports HTTP, if SQL is outside `queries.sql`, if one web feature imports another, if a feature calls `fetch` itself, or if code in `internal/` prints to the terminal. The message says where the code belongs.
- **Generated files.** `null check` fails if they do not match their source.

One rule has no check yet: **a module does not write SQL for the tables of another module.** Its `queries.sql` could, because it sees the whole database. Use the other module's service instead, such as `customers.Service`, so that its rules always apply.

## Add a module

1. Copy the layout of `internal/modules/customers`.
2. In `cmd/app/app.go`, make its service and add its jobs in `newApp`, add the service to the `services` struct, and add its operations in `registerHTTP`.
3. Run `null gen`. It finds the `queries.sql` of every module by itself.
