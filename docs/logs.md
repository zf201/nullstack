# Logs

This page shows what the app writes to its log, and how to find something in it.

The log has one JSON object on each line. Under `null dev` it is in the terminal, on the lines that start with `api`. On a server that `null setup` has prepared, [`null logs`](commands.md#null-logs) shows it.

```json
{"time":"2026-12-24T17:00:07.064674+01:00","level":"INFO","msg":"request","requestId":"2e5b5fd2-67cd-402f-aaf9-6a7c8508bc19","method":"POST","route":"/api/customers","status":201,"durationMs":10}
```

## Find a request

Every answer of the API has the header `X-Request-Id`. The same ID is in `requestId`, on the line of the request and on the lines of its errors:

```sh
grep 2e5b5fd2-67cd-402f-aaf9-6a7c8508bc19 app.log
```

When the user sees "Something went wrong on the server", the reason is on such a line, with `"level":"ERROR"`.

Status 499 means that the browser left before the answer.

## What is not in the log

- **Email addresses** are shortened: `an***@example.com`.
- **Addresses of pages with their values.** The log has the pattern `/api/customers/{id}`, not the ID or the search text.
- **The input of a job.** A failed job shows its kind and its ID.
- **Files of the web app** and `/health`. Only requests to `/api/` are logged.

Other personal data, such as names, is not recognised. Do not log it.

## Write to the log

Use the logger that `addModules` in `cmd/app/app.go` has, `p.log`. Pass it to your service, and log a fixed text with values:

```go
s.log.Info("import finished", "rows", count)
```

Do not use `fmt.Print`: its output does not reach the log file. You rarely need to log an error. Return it, and the API or the job logs it.

## Write to a file

Set [`LOG_FILE`](settings.md#log_file) to a path. The folder must exist.

- Only the owner of the file can read it.
- At 5 MB, `app.log` becomes `app.log.1`, and that one `app.log.2`. Older lines are deleted. Size and number are [constants](settings.md#constants-in-settingsgo).
- `app.log.lock` belongs to it. Do not delete it while the app runs.

Some things still go to standard error: wrong settings, why the app stopped, crashes of Go itself, and lines that could not be written to the file. So keep that output too.
