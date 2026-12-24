-- name: CreateCustomer :one
INSERT INTO customers (name, email, notes)
VALUES (@name, @email, @notes)
RETURNING *;

-- name: GetCustomer :one
SELECT * FROM customers WHERE id = @id;

-- name: ListCustomers :many
-- Without a position the list starts at the newest customer. An "IS NULL OR"
-- would say the same, but then Postgres reads every newer row to reach a page.
SELECT * FROM customers
WHERE (name ILIKE @pattern OR email ILIKE @pattern)
  AND (@status::text = '' OR status = @status)
  AND (created_at, id) < (
    coalesce(sqlc.narg(after_created_at)::timestamptz, 'infinity'),
    coalesce(sqlc.narg(after_id)::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff'))
ORDER BY created_at DESC, id DESC
LIMIT @max_rows;

-- name: UpdateCustomer :one
-- No row means that there is no such customer, or no longer with this version.
UPDATE customers
SET name = @name, email = @email, notes = @notes, status = @status, version = version + 1
WHERE id = @id AND version = @version
RETURNING *;

-- name: DeleteCustomer :one
DELETE FROM customers WHERE id = @id RETURNING id;
