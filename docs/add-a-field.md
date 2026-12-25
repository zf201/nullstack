# Add a field

This page adds a field to a module that is there: a phone number for each customer. It goes through every layer, from the table to the screen. [Structure](structure.md) explains why they are apart. For a whole new module, use [`null make module`](commands.md#null-make-module).

Leave `null dev` running, and use a second terminal in the folder of your project.

## 1. The table

Start a migration:

```sh
null make migration customer_phone
```

It prints the name of the new file. Replace everything in that file with:

```sql
-- +goose Up
ALTER TABLE customers
    ADD COLUMN phone text NOT NULL DEFAULT '' CHECK (char_length(phone) <= 50);
```

`null dev` applies it when you save, and prints its name. The customers that you have get an empty phone number.

A migration runs only once. If yours was applied with a mistake in it, correct the file, stop `null dev`, run `null db reset` and start `null dev` again. This deletes your local data.

## 2. The SQL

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

## 3. The types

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

## 4. A test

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

## 5. The rules

All changes of this step are in `internal/modules/customers/service.go`.

The function `clean` checks what comes in, and returns it as it is stored. Replace its last line, which starts with `return`. The phone number has one line, and from 0 to 50 characters:

```go
	phone, phoneErr := text.Line("phone", in.Phone, 0, 50)
	return db.CreateCustomerParams{Name: name, Email: email, Notes: notes, Phone: phone}, cmp.Or(nameErr, emailErr, notesErr, phoneErr)
```

`Create` saves what `clean` returns, so there is nothing to do. In `Update`, replace the line with `clean`:

```go
	values, err := clean(NewCustomer{Name: edit.Name, Email: edit.Email, Notes: edit.Notes, Phone: edit.Phone})
```

Further down in `Update`, below `Notes:   values.Notes,`, add:

```go
		Phone:   values.Phone,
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

## 6. The web client

The API has changed, so generate its description and the TypeScript client:

```sh
null gen
```

It prints the files that it wrote. In `web/src/api/types.gen.ts`, `Customer` now has a `phone`.

## 7. The form

All changes of this step are in `web/src/features/customers/CustomerForm.tsx`.

The form starts with empty values, or with those of the customer to change. Replace the two lines that start with `const blank` and `const editOf`:

```tsx
const blank: CustomerEdit = { name: "", email: "", phone: "", status: "lead", notes: "", version: 0 };
const editOf = ({ name, email, phone, status, notes, version }: Customer): CustomerEdit => ({ name, email, phone, status, notes, version });
```

Below the `</Field>` of the email, add another field:

```tsx
      <Field label="Phone" optional error={form.errors.phone}>
        <Input {...form.field("phone")} type="tel" maxLength={50} />
      </Field>
```

That is all: the form sends the phone number, and shows what the server says about it.

## 8. The page of a customer

In `web/src/features/customers/CustomerDetails.tsx`, add a line below the one with `customer.email`:

```tsx
              { label: "Phone", value: customer.phone },
```

Look at the browser: add a customer with a phone number, and open it.

## 9. The tests of the web app

The customers in the tests need a phone number too. In `web/src/features/customers/CustomerForm.test.tsx`, replace `notes: ""` everywhere, which is four times, with:

```tsx
notes: "", phone: ""
```

Do the same in `CustomerList.test.tsx` next to it, where it is there once.

Then let a test fill in the new field. In `CustomerForm.test.tsx`, in the test "adds a customer", add a line below the one that types the email:

```tsx
  await userEvent.type(screen.getByLabelText(/^Phone/), "040 123 456");
```

And at the end of the same test, the form now sends `phone: "040 123 456"` instead of `phone: ""`. Change that.

## 10. Check and commit

```sh
null check
```

This can take a minute. If something is wrong, it says what, and often which command repairs it. When all checks pass:

```sh
git add .
git commit -m "Add a phone number to customers"
```

## A number that the app gives

Nobody types the number of an invoice: the app gives it, and no two invoices have the same. So it is in no form, and in none of the types for new or changed records. Say there is a module of invoices, made without the number:

```sh
null make module invoices --owner everyone --belongs-to customers --fields "subject:string issued_on:date total:money"
```

This is only for records of everyone. With `--owner user`, a user would see from the gaps how many invoices others make. Then count for each user: the key of `invoice_numbers` is `(user_id, year)`, `Create` in the service takes the next number in the transaction that saves the invoice, and the column is `UNIQUE (user_id, number)`.

The table gives the number, also to the invoices that are there already. Start a migration with `null make migration invoice_number`, and replace everything in the file:

```sql
-- +goose Up
-- The last number given in each year.
CREATE TABLE invoice_numbers (
    year integer PRIMARY KEY,
    last integer NOT NULL
);

-- The next number, such as 2026-001. Whoever asks at the same time waits until the
-- first invoice is saved. If saving fails, its number is free again.
CREATE FUNCTION next_invoice_number() RETURNS text LANGUAGE sql AS $$
    INSERT INTO invoice_numbers (year, last)
    VALUES (extract(year FROM now() AT TIME ZONE 'Europe/Ljubljana'), 1)
    ON CONFLICT (year) DO UPDATE SET last = invoice_numbers.last + 1
    RETURNING year || '-' || lpad(last::text, greatest(3, length(last::text)), '0')
$$;

ALTER TABLE invoices ADD COLUMN number text NOT NULL UNIQUE DEFAULT next_invoice_number();
```

Do not look for the highest number and add 1: two invoices saved at the same time would get the same one. Then:

1. In `invoices.go`, add ``Number string `json:"number"` `` to `Invoice`, but not to `NewInvoice` or `InvoiceEdit`.
2. In `service.go`, add `Number: row.Number,` where an `Invoice` is made of a row.
3. Run `null gen`, and show `invoice.number` in `InvoiceList.tsx` and `InvoiceDetails.tsx`. The first column of a list is the link to the record, so put it second, or change the tests of the list too.
4. `null check` names the tests that now need a number.

Know these before you use it for real invoices:

- The year is the one in which the invoice is saved, not that of `issued_on`.
- Invoices that were there before get numbers of the current year, in the order in which the table has them, which is not always by age.
- Deleting an invoice leaves a gap. If there may be none, take out deleting, from the page to `queries.sql`.
- As text, `2026-1000` sorts before `2026-999`. If you expect more than 999 a year, write a 4 or 5 instead of the 3.

Test the numbers themselves too: create two invoices, and compare. A module that belongs to invoices can be made as before.
