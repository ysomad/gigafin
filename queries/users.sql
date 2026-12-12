-- name: CreateUser :one
INSERT INTO users (login, password_hash, timezone, role, created_at)
VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = ?;

-- name: ListUsers :many
SELECT * FROM users ORDER BY id;

-- name: GetUserByLogin :one
SELECT * FROM users WHERE login = ?;

-- name: UpdateUserPassword :execrows
UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?;

-- name: UpdateUserRoleByLogin :execrows
UPDATE users SET role = ?, updated_at = ? WHERE login = ?;

-- name: UpdateUserTimezone :execrows
UPDATE users SET timezone = ?, updated_at = ? WHERE id = ?;

-- name: SetUserPendingTOTP :execrows
UPDATE users SET totp_pending_secret = ?, updated_at = ? WHERE id = ? AND totp_secret IS NULL;

-- name: ClearUserPendingTOTP :exec
UPDATE users SET totp_pending_secret = NULL, updated_at = ? WHERE id = ?;

-- name: EnableUserTOTP :execrows
UPDATE users
SET
    totp_secret = totp_pending_secret, totp_pending_secret = NULL, totp_last_step = sqlc.arg(step),
    totp_enabled_at = sqlc.arg(now), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND totp_secret IS NULL AND totp_pending_secret = sqlc.arg(pending);

-- name: DisableUserTOTP :execrows
UPDATE users
SET totp_secret = NULL, totp_pending_secret = NULL, totp_last_step = NULL, totp_enabled_at = NULL, updated_at = ?
WHERE id = ?;

-- name: UseUserTOTPStep :execrows
UPDATE users SET totp_last_step = sqlc.arg(step)
WHERE id = sqlc.arg(id) AND totp_secret IS NOT NULL AND (totp_last_step IS NULL OR totp_last_step < sqlc.arg(step));

-- name: CreateRecoveryCode :exec
INSERT INTO recovery_codes (user_id, prefix, code_hash, created_at) VALUES (?, ?, ?, ?);

-- name: CountRecoveryCodes :one
SELECT count(*) FROM recovery_codes WHERE user_id = ?;

-- name: ListRecoveryCodesByPrefix :many
SELECT id, code_hash FROM recovery_codes WHERE user_id = ? AND prefix = ?;

-- name: DeleteRecoveryCode :execrows
DELETE FROM recovery_codes WHERE id = ?;

-- name: DeleteUserRecoveryCodes :exec
DELETE FROM recovery_codes WHERE user_id = ?;

-- name: CreateLoginChallenge :exec
INSERT INTO login_challenges (user_id, token_hash, user_agent, attempts, expires_at, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: TakeLoginChallengeAttempt :one
UPDATE login_challenges SET attempts = attempts + 1
WHERE token_hash = sqlc.arg(token_hash) AND attempts < sqlc.arg(max_attempts) AND expires_at > sqlc.arg(now)
RETURNING *;

-- name: DeleteLoginChallenge :execrows
DELETE FROM login_challenges WHERE id = ?;

-- name: DeleteUserLoginChallenges :exec
DELETE FROM login_challenges WHERE user_id = ?;

-- name: DeleteExpiredLoginChallenges :execrows
DELETE FROM login_challenges WHERE expires_at <= ?;

-- name: CreateSession :exec
INSERT INTO sessions (user_id, token_hash, user_agent, expires_at, last_used_at, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetSession :one
-- the settings are NULL for a user who never changed them
SELECT
    sqlc.embed(users), sessions.id, sessions.user_agent, sessions.expires_at, sessions.last_used_at,
    sessions.created_at, us.rate_source, us.primary_currency, us.language, us.theme,
    -- coalesced, as the bool override of the columns cannot hold NULL
    coalesce(us.show_minor_units, 0) AS show_minor_units,
    coalesce(us.auto_category_rules, 0) AS auto_category_rules
FROM sessions
JOIN users ON users.id = sessions.user_id
LEFT JOIN user_settings AS us ON us.user_id = users.id
WHERE sessions.token_hash = ?;

-- name: ListSessions :many
SELECT
    id, user_agent, expires_at, last_used_at, created_at,
    token_hash = sqlc.arg(token_hash) AS is_current
FROM sessions
WHERE user_id = sqlc.arg(user_id)
ORDER BY id DESC;

-- name: TouchSession :exec
UPDATE sessions SET expires_at = ?, last_used_at = ? WHERE id = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = ?;

-- name: DeleteUserSession :execrows
DELETE FROM sessions WHERE id = ? AND user_id = ?;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= ?;

-- name: CreateAPIKey :one
INSERT INTO api_keys (user_id, name, prefix, key_hash, scope, expires_at, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: ListAPIKeys :many
SELECT * FROM api_keys WHERE user_id = ? AND revoked_at IS NULL ORDER BY id DESC;

-- name: GetAPIKeyByPrefix :one
SELECT * FROM api_keys WHERE prefix = ?;

-- name: RevokeAPIKey :execrows
UPDATE api_keys SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at IS NULL;

-- name: RevokeUserAPIKeys :exec
UPDATE api_keys SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = ? WHERE id = ?;
