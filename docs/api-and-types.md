# API and types

This page shows how a Go type becomes a typed client in the web app, and how to add an operation.

You write a type once, in Go. `null gen` does the rest:

```text
Go types and operations  →  api/openapi.json  →  web/src/api (types, client, queries)
```

All generated files are committed. Never edit them.

## Follow one type

In `internal/modules/customers/customers.go`:

```go
// NewCustomer is what it takes to create a customer, who is then a lead.
type NewCustomer struct {
	Name  string `json:"name" minLength:"1" maxLength:"200"`
	Email string `json:"email" format:"email" maxLength:"254"`
	Notes string `json:"notes,omitempty" maxLength:"2000"`
}
```

The part in backquotes is a tag. `json` gives the name in JSON. The others are checks: a request that breaks them is refused before your code runs.

In `http.go` of the same module, an operation uses the type:

```go
httpx.Register(a, httpx.SignedIn(), huma.Operation{
	OperationID:   "create-customer",
	Method:        http.MethodPost,
	Path:          "/api/customers",
	Summary:       "Create a customer",
	DefaultStatus: http.StatusCreated,
}, func(ctx context.Context, in *createInput) (*customerOutput, error) {
	customer, err := s.Create(ctx, in.Body)
	return &customerOutput{customer}, err
})
```

After `null gen`, the web app has the same type:

```ts
export type NewCustomer = {
    email: string;
    name: string;
    notes?: string;
};
```

It also has functions named after the `OperationID`. For TanStack Query, `create-customer` gives `createCustomerMutation`, and `list-customers` gives `listCustomersOptions` and `listCustomersInfiniteOptions`:

```tsx
import { useMutation } from "@tanstack/preact-query";
import { createCustomerMutation } from "../../api/@tanstack/preact-query.gen";

const create = useMutation(createCustomerMutation());
create.mutate({ body: { name: "Ana", email: "ana@example.com" } });
```

If you rename a field in Go, the web app no longer compiles where it uses the old name. If you forget `null gen`, `null check` fails:

```text
api/openapi.json is out of date
web/src/api/types.gen.ts is out of date
generated files must be as null gen writes them
fix: null gen
```

## Add an operation

1. Add the input and output types to `http.go`. Fields tagged `path` or `query` come from the address, and `Body` is the JSON. For an ID in the path there is `httpx.ByID`, and for an answer without content `httpx.NoContent`.
2. Register the operation with `httpx.Register`. Say who may call it: `httpx.SignedIn()` or `httpx.Public()`. Without that, the app does not start.
3. Call the service. Return its error as it is.
4. Run `null gen`, then `null routes` to see the result.

How Go types look in TypeScript:

| Go | TypeScript |
|---|---|
| `string`, `uuid.UUID`, `time.Time` | `string` |
| `int`, `float64` | `number` |
| a field with `omitempty` | an optional field: `phone?: string` |
| your own string type with `enum:"lead,active"` | `"lead" \| "active"` |
| `[]Customer` with `nullable:"false"` | `Array<Customer>` |
| `[]Customer` without it | `Array<Customer> \| null` |

A calendar day is a `string` with the tag `format:"date"`, such as `2027-01-31`. In the service, `day.Parse` turns it into the `time.Time` that a column of the type `date` takes.

A day that may be missing is a `*string` with the same tag, and without `omitempty`. In TypeScript it is `string | null`, and a request must say one of the two. Its column allows `NULL`, and is a `*time.Time` in Go:

```go
paidOn, err := day.ParseOptional("paidOn", in.PaidOn) // from the request to the table
invoice.PaidOn = day.FormatOptional(row.PaidOn)       // from the table to the answer
```

## Add a value to a choice

A customer's status has three values. For a fourth, `lost`, change three places:

1. In `customers.go`, add the constant `StatusLost`, and `lost` to each `enum` tag.
2. In a new migration, replace the rule of the table. Postgres named it after the table and the column:

```sql
-- +goose Up
ALTER TABLE customers
    DROP CONSTRAINT customers_status_check,
    ADD CONSTRAINT customers_status_check CHECK (status IN ('lead', 'active', 'former', 'lost'));
```

3. Run `null gen`.

If you forget the migration, `TestEveryStatusCanBeSaved` fails.

All modules share one set of type names, so call a type `CustomerPage`, not `Page`.

## Change and delete

`PUT /api/customers/{id}` replaces everything that can be changed. Every field of `CustomerEdit` is required. If one could be left out, a browser tab from before your last deploy, which does not know a new field, would erase it.

Two people who edit the same customer could also undo each other's work. To prevent that, each customer has a `version`, which grows with each change. An edit sends back the version that the user saw. If the customer has changed since, the answer is 409 with the code `customer_changed`, and nothing is saved.

This takes a column, a field, and a condition in `UpdateCustomer`. Leave them out where it does no harm that the last change wins.

`DELETE /api/customers/{id}` answers 204, without content. It does not look at the version, so it also deletes a customer that somebody has just changed. If data of another module still belongs to the customer, the answer is 409 with the code `customer_in_use`, and the message names the table that is in the way.

## Change one field

A button such as "Mark as done" changes one field, without a form. Sending the whole record with `PUT /api/tasks/{id}` would work, but then every button has to know every field. Give it an operation of its own, whose address ends with the field. Say there is a module `tasks`, made by `null make module` with `--owner user`, a `title` and the field `done:bool`.

In `queries.sql`, change only this field. The version grows, so that somebody who has the task open in a form does not undo it:

```sql
-- name: SetTaskDone :one
-- No row means that there is no such task, or no longer with this version.
UPDATE tasks SET done = @done, version = version + 1
WHERE id = @id AND user_id = @user_id AND version = @version
RETURNING *;
```

In `tasks.go`, the input says what the field should be, not "change it": a request that is sent twice then does no harm.

```go
// TaskDone is the input of the button "Mark as done".
type TaskDone struct {
	Done    bool  `json:"done"`
	Version int32 `json:"version"`
}
```

In `service.go`. This is also the place for its rules, such as who may do it, or what else has to be done first:

```go
// SetDone marks a task as done, or as open again, unless it has changed since the user
// saw it.
func (s *Service) SetDone(ctx context.Context, userID, id uuid.UUID, change TaskDone) (Task, error) {
	row, err := db.New(s.pool).SetTaskDone(ctx, db.SetTaskDoneParams{ID: id, UserID: userID, Version: change.Version, Done: change.Done})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.Get(ctx, userID, id); err != nil {
			return Task{}, err
		}
		return Task{}, apperr.Conflict("task_changed", "somebody else has changed this task; load it again")
	}
	return fromRow(row), err
}
```

If your module belongs to another one, end it as `Update` does, with `s.fromRow(ctx, …)`.

In `http.go`:

```go
type setDoneInput struct {
	httpx.ByID
	Body TaskDone
}
```

```go
httpx.Register(a, httpx.SignedIn(), huma.Operation{
	OperationID: "set-task-done",
	Method:      http.MethodPut,
	Path:        "/api/tasks/{id}/done",
	Summary:     "Mark a task as done or open",
}, func(ctx context.Context, in *setDoneInput) (*taskOutput, error) {
	task, err := s.SetDone(ctx, httpx.CurrentUser(ctx).ID, in.ID, in.Body)
	return &taskOutput{task}, err
})
```

After `null gen`, the page and the list share a hook, `web/src/features/tasks/useSetTaskDone.ts`:

```ts
/** Marks a task as done, or as open again. For the page of the task and for the lists. */
export function useSetTaskDone() {
  const queryClient = useQueryClient();
  const { mutate, isPending } = useMutation({
    ...setTaskDoneMutation(),
    onSuccess: (saved) => {
      queryClient.setQueryData(getTaskQueryKey({ path: { id: saved.id } }), saved);
      saveRow(queryClient, listTasksInfiniteQueryKey(), saved);
      toast(saved.done ? `${saved.title} is done` : `${saved.title} is open again`);
    },
    onError: (error, { path }) => {
      toast(messageFor(error), { tone: "error" });
      // Shows what somebody else has changed, so that the next click has the right version.
      void queryClient.invalidateQueries({ queryKey: getTaskQueryKey({ path }) });
      void queryClient.invalidateQueries({ queryKey: listTasksInfiniteQueryKey() });
    },
  });
  return { setDone: ({ id, version }: Task, done: boolean) => mutate({ path: { id }, body: { done, version } }), isSaving: isPending };
}
```

In `TaskDetails.tsx`, among the `actions`, with `const { setDone, isSaving } = useSetTaskDone()` above:

```tsx
<Button icon="check" busy={isSaving} onClick={() => setDone(task, !task.done)}>
  {task.done ? "Open again" : "Mark as done"}
</Button>
```

And in `TaskList.tsx`, among the `rowActions`:

```tsx
{ label: task.done ? "Open again" : "Mark as done", icon: "check", onSelect: () => setDone(task, !task.done) },
```

Test the service: once with the right version, once with the old one, which is a `task_changed`, and once as another user, for whom the task is not found.

If the last click may win, whatever else has changed, leave the version out of the input and of the `WHERE`. The query must still raise it.

## Errors

Every failed call has the same form, `Problem`:

```json
{"status":409,"title":"A customer with this email already exists","code":"email_taken"}
```

`title` is for people. `code` is for programs, and stays the same when the text changes. With a wrong input, `errors` names the fields:

```json
{"status":422,"title":"Validation failed","code":"invalid","errors":[{"field":"name","message":"must not be blank"}]}
```

What a tag refuses gets a text such as `must have at least 3 characters`, `must be an email address, such as ana@example.com` or `is required`. All of these texts are in `internal/platform/httpx/messages.go`. For a `pattern`, say what fits with `patternDescription:"three capital letters"`, which gives `must be three capital letters`; without it the text is only `has the wrong format`.

In a service, return one of these from `internal/platform/apperr`:

| In Go | Answer |
|---|---|
| `apperr.NotFound("customer")` | 404, `not_found` |
| `apperr.Conflict("email_taken", "a customer with this email already exists")` | 409, with your code |
| `apperr.Invalid("name", "must not be blank")` | 422, `invalid`, with the field |
| any other error | 500, `internal`; the reason is only [in the log](logs.md) |

In the web app, `messageFor(error)` and `fieldErrors(error)` from `web/src/lib/problem.ts` turn a `Problem` into text for the user. [Forms](frontend.md#make-a-form) and lists do that by themselves.
