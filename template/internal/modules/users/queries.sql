-- name: GetUser :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByEmail :one
-- The lock keeps the account until the transaction that signs it in has ended.
SELECT * FROM users WHERE lower(email) = lower(@email) FOR KEY SHARE;

-- name: CreateUser :one
-- No row means that the address has an account.
INSERT INTO users (name, email) VALUES (@name, @email)
ON CONFLICT (lower(email)) DO NOTHING
RETURNING *;

-- name: RenameUser :one
UPDATE users SET name = @name WHERE id = @id RETURNING *;

-- name: DeleteUser :one
DELETE FROM users WHERE id = @id RETURNING id;

-- name: CreateRequest :exec
INSERT INTO sign_in_requests (token_hash, email, name, expires_at)
VALUES (@token_hash, @email, @name, now() + @ttl::interval);

-- name: GetRequest :one
SELECT * FROM sign_in_requests WHERE id = @id AND expires_at > now();

-- name: PlanRequests :many
-- The oldest requests that no job has seen yet. Their time starts again, with or
-- without an account, so that the end of a request does not tell which it was.
UPDATE sign_in_requests SET is_planned = true, expires_at = now() + @ttl::interval
WHERE id IN (
    SELECT id FROM sign_in_requests WHERE NOT is_planned AND expires_at > now()
    ORDER BY expires_at LIMIT @max_rows FOR UPDATE SKIP LOCKED)
RETURNING id, EXISTS (SELECT FROM users WHERE lower(users.email) = lower(sign_in_requests.email)) AS has_account;

-- name: SetCode :execrows
UPDATE sign_in_requests SET code_hash = @code_hash WHERE id = @id;

-- name: CountAttempt :one
-- Many at once wait here for each other, so that none is left out of the count. No
-- row means that the code is used, too old, or was tried too often.
UPDATE sign_in_requests SET attempts = attempts + 1
WHERE token_hash = @token_hash AND expires_at > now() AND attempts < @max_attempts
RETURNING *;

-- name: DeleteRequest :exec
DELETE FROM sign_in_requests WHERE id = @id;

-- name: CountUse :one
-- The first use starts a period, and so does the first one after it.
INSERT INTO sign_in_limits AS l (key, used, resets_at) VALUES (@key, 1, now() + @period::interval)
ON CONFLICT (key) DO UPDATE SET
    used = CASE WHEN l.resets_at > now() THEN l.used + 1 ELSE 1 END,
    resets_at = CASE WHEN l.resets_at > now() THEN l.resets_at ELSE excluded.resets_at END
RETURNING used, (resets_at - now())::interval AS wait;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id) VALUES (@token_hash, @user_id);

-- name: GetSessionUser :one
-- All users: the token tells who it is.
SELECT users.id, users.name, users.email, (sessions.last_used_at < now() - @touch_after::interval)::boolean AS is_stale
FROM sessions JOIN users ON users.id = sessions.user_id
WHERE token_hash = @token_hash AND last_used_at > now() - @idle::interval AND sessions.created_at > now() - @longest::interval;

-- name: TouchSession :exec
-- All users: the token is that of one session.
UPDATE sessions SET last_used_at = now() WHERE token_hash = @token_hash;

-- name: DeleteSession :exec
-- All users: the token is that of one session.
DELETE FROM sessions WHERE token_hash = @token_hash;

-- name: DeleteSessionsOf :exec
DELETE FROM sessions WHERE user_id = @user_id;

-- name: DeleteExpiredSessions :exec
-- All users: a job cleans up.
DELETE FROM sessions WHERE last_used_at <= now() - @idle::interval OR created_at <= now() - @longest::interval;

-- name: DeleteExpiredRequests :exec
DELETE FROM sign_in_requests WHERE expires_at <= now();

-- name: DeleteExpiredLimits :exec
DELETE FROM sign_in_limits WHERE resets_at <= now();
