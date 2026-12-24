-- name: CreateCustomer :one
INSERT INTO customers (name, email)
VALUES (@name, @email)
RETURNING *;

-- name: GetCustomer :one
SELECT * FROM customers WHERE id = @id;

-- name: ListCustomers :many
-- Without a position the list starts at the newest customer.
SELECT * FROM customers
WHERE (name ILIKE @pattern OR email ILIKE @pattern)
  AND (sqlc.narg(after_created_at)::timestamptz IS NULL
    OR (created_at, id) < (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @max_rows;
