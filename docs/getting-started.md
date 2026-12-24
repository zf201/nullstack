# Getting started

This page takes you from nothing to a running app, and then to your first change: a phone number for each customer.

You do not need to know Go.

## Install the tools

You need macOS or Linux, and:

| Tool | Version | What for |
|---|---|---|
| [Go](https://go.dev/dl) | 1.21 or newer; it downloads the version that a project needs | the backend and the commands |
| [Node.js](https://nodejs.org/en/download) | 22.22.2 or newer 22, 24.15 or newer 24, or 26 and newer | the web app |
| [Docker](https://docs.docker.com/get-docker/) | with Compose 2.1.1 or newer | the database |
| [git](https://git-scm.com/downloads) | any | the project's history |

## Install null

`null` makes projects and runs their commands:

```sh
go install github.com/zf201/nullstack/cli/cmd/null@latest
null version
```

If your shell says that it does not find `null`, the folder in which Go puts programs is not in your `PATH`. Add this line to `~/.zshrc` or `~/.bashrc`, and open a new terminal:

```sh
export PATH="$PATH:$(go env GOPATH)/bin"
```

## Make a project

```sh
null new shop
cd shop
```

`null new` also says which tools are missing or too old. If your code will be on GitHub, add its address: `null new shop --module github.com/you/shop`.

It also installs the packages of the web app. If that fails, for example without a network, it prints the command to repeat later.

If you run `npm ci` yourself, it may report vulnerabilities. They are in packages for development, which never reach a server or a browser: `npm audit --omit=dev --prefix web` looks at the others.

## Run it

Start Docker, then:

```sh
null dev
```

The first time, this downloads the database and the Go packages. Then it prints an address. Open it: a new project has a few sample customers. Add one of your own.

Now look at the terminal. The app has "sent" a mail about the new customer. In development, mail is only printed.

`null dev` keeps running and reloads when you save a file. Ctrl+C stops it. If it says that a port is taken, change `PORT` or `WEB_PORT` in `.env`.

If anything else does not work, run [`null doctor`](commands.md#null-doctor). It checks your computer and the project, and says how to repair what it finds.

## Your first change

Customers get a phone number. You will go through every layer, from the table to the screen. [Structure](structure.md) explains why they are apart.

Leave `null dev` running, and use a second terminal in the folder `shop`.

### 1. The table

Create the file `db/migrations/00005_customer_phone.sql`:

```sql
-- +goose Up
ALTER TABLE customers
    ADD COLUMN phone text NOT NULL DEFAULT '' CHECK (char_length(phone) <= 50);
```

`null dev` applies it when you save, and prints its name. The customers that you have get an empty phone number.

A migration runs only once. If yours was applied with a mistake in it, correct the file, stop `null dev`, run `null db reset` and start `null dev` again. This deletes your local data.

### 2. The SQL

In `internal/modules/customers/queries.sql`, replace the first query:

```sql
-- name: CreateCustomer :one
INSERT INTO customers (name, email, notes, phone)
VALUES (@name, @email, @notes, @phone)
RETURNING *;
```

And in the query `UpdateCustomer`, replace the line that starts with `SET`:

```sql
SET name = @name, email = @email, notes = @notes, phone = @phone, status = @status, version = version + 1
```

Then generate the Go code for them:

```sh
null gen
```

### 3. The types

In `internal/modules/customers/customers.go`, add a line to three types. In `Customer`, below `Notes`:

```go
	Phone     string    `json:"phone"`
```

In `NewCustomer`, also below `Notes`:

```go
	Phone string `json:"phone,omitempty" maxLength:"50"`
```

`omitempty` means that a request may leave the phone number out. In `CustomerEdit`, which is for changes, every field is required, so that nobody erases a phone number by mistake. There, below `Notes`:

```go
	Phone   string `json:"phone" maxLength:"50"`
```

### 4. A test

Write down what should happen, before you make it work. Add this at the end of `internal/modules/customers/service_test.go`:

```go
func TestPhone(t *testing.T) {
	r := newRig(t)
	in := customers.NewCustomer{Name: "Ana", Email: "ana@example.com", Phone: " 040 123 456 "}
	created, err := r.Create(t.Context(), in)
	if err != nil || created.Phone != "040 123 456" {
		t.Errorf("created %+v, %v; want the phone without the spaces around it", created, err)
	}

	in.Phone = "041 000 000"
	edit := customers.CustomerEdit{Name: in.Name, Email: in.Email, Status: customers.StatusLead, Phone: in.Phone, Version: created.Version}
	if changed, err := r.Update(t.Context(), created.ID, edit); err != nil || changed.Phone != in.Phone {
		t.Errorf("changed %+v, %v; want the new phone", changed, err)
	}

	in.Phone = "040\n123"
	_, err = r.Create(t.Context(), in)
	testkit.WantError(t, err, apperr.KindInvalid, "invalid", "phone")
}
```

Run it:

```sh
go test ./internal/modules/customers -run TestPhone
```

It fails, because nothing saves the phone number yet.

### 5. The rules

All changes of this step are in `internal/modules/customers/service.go`.

In `Create`, pass the phone number to the query. Replace the line with `CreateCustomerParams`:

```go
		row, err = db.New(tx).CreateCustomer(ctx, db.CreateCustomerParams{Name: in.Name, Email: in.Email, Notes: in.Notes, Phone: in.Phone})
```

In `Update`, pass it to `clean`. Replace the line with `clean`:

```go
	in, err := clean(NewCustomer{Name: edit.Name, Email: edit.Email, Notes: edit.Notes, Phone: edit.Phone})
```

Further down in `Update`, below `Notes:   in.Notes,`, add:

```go
		Phone:   in.Phone,
```

In `clean`, replace the last line, which starts with `return`. The phone number has one line, and from 0 to 50 characters:

```go
	phone, phoneErr := text.Line("phone", in.Phone, 0, 50)
	return NewCustomer{Name: name, Email: email, Notes: notes, Phone: phone}, cmp.Or(nameErr, emailErr, notesErr, phoneErr)
```

At the end of the file, in `fromRow`, add the field below `Notes`:

```go
		Phone:     row.Phone,
```

Now run all tests of the module:

```sh
go test ./internal/modules/customers
```

Yours passes. Those in `http_test.go` fail: they know every field of a customer. That is on purpose, so that nobody publishes a field without noticing. In `internal/modules/customers/http_test.go`, replace `"notes": "",` with `"notes": "", "phone": "",` everywhere, and run the tests again.

### 6. The web client

The API has changed, so generate its description and the TypeScript client:

```sh
null gen
```

It prints the files that it wrote. In `web/src/api/types.gen.ts`, `Customer` now has a `phone`.

### 7. The form

All changes of this step are in `web/src/features/customers/CustomerForm.tsx`.

Replace the line with `const empty`:

```tsx
const empty: NewCustomer = { name: "", email: "", phone: "" };
```

In `onSuccess`, replace the line with `setValues`:

```tsx
      setValues((current) => (current.name === sent.name && current.email === sent.email && current.phone === sent.phone ? empty : current));
```

In `submit`, replace the line with `create.mutate`:

```tsx
    create.mutate({ body: { name: text("name"), email: text("email"), phone: text("phone") } });
```

Below the `<Field … />` for the email, add another one:

```tsx
        <Field
          label="Phone"
          name="phone"
          type="tel"
          required={false}
          error={errors.phone}
          value={values.phone}
          onValue={(phone) => setValues((current) => ({ ...current, phone }))}
          maxLength={50}
        />
```

Until now every field was required. At the end of the file, in `Field`, move the line `required` above `{...input}`, so that a field can say otherwise:

```tsx
      <input
        required
        {...input}
        onInput={(event) => onValue(event.currentTarget.value)}
        id={id}
        autocomplete="off"
```

### 8. The list

In `web/src/features/customers/CustomerList.tsx`, in `CustomerRow`, add a line below the one with `customer.email`:

```tsx
      <span class="min-w-0 flex-1 wrap-anywhere">{customer.phone}</span>
```

Look at the browser: the form has the new field. Add a customer with a phone number, and it is in the list.

### 9. The tests of the form

The form now also sends `phone`, so three of its tests must expect that. In `web/src/features/customers/CustomerForm.test.tsx`, replace this text everywhere, which is three times:

```tsx
toEqual({ name: "Ana", email: "ana@example.com" })
```

with:

```tsx
toEqual({ name: "Ana", email: "ana@example.com", phone: "" })
```

And add a test at the end of the file:

```tsx
test("sends the phone number", async () => {
  const requests = serve(() => json(ana, 201));
  renderWithQueries(<CustomerForm />);
  await userEvent.type(nameInput(), "Ana");
  await userEvent.type(emailInput(), "ana@example.com");
  await userEvent.type(screen.getByLabelText("Phone"), "040 123 456");
  await userEvent.click(button());
  await waitFor(() => expect(requests).toHaveLength(1));
  expect(await requests[0]?.json()).toEqual({ name: "Ana", email: "ana@example.com", phone: "040 123 456" });
});
```

### 10. Check and commit

```sh
null check
```

This can take a minute. If something is wrong, it says what, and often which command repairs it. When all checks pass:

```sh
git add .
git commit -m "Add a phone number to customers"
```

## Next

- [Structure](structure.md): where to put the next thing
- [API and types](api-and-types.md): add an operation of your own
- [Commands](commands.md): everything that `null` can do

If you work with a coding agent, it finds the rules of the project in `AGENTS.md`.
