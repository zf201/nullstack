-- name: CreateCustomer :one
INSERT INTO customers (name, email)
VALUES (@name, @email)
RETURNING *;

-- name: GetCustomer :one
SELECT * FROM customers WHERE id = @id;

-- name: ListCustomers :many
-- Without a position the list starts at the newest customer. An "IS NULL OR"
-- would say the same, but then Postgres reads every newer row to reach a page.
SELECT * FROM customers
WHERE (name ILIKE @pattern OR email ILIKE @pattern)
  AND (created_at, id) < (
    coalesce(sqlc.narg(after_created_at)::timestamptz, 'infinity'),
    coalesce(sqlc.narg(after_id)::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff'))
ORDER BY created_at DESC, id DESC
LIMIT @max_rows;
