-- name: GetBankConnection :one
SELECT * FROM bank_connections WHERE user_id = ? AND bank = ?;

-- name: ListBankConnections :many
SELECT * FROM bank_connections WHERE user_id = ? ORDER BY bank;

-- name: UpsertBankConnection :exec
INSERT INTO bank_connections (user_id, bank, login, status, secret, last_sync_at, last_error, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id, bank) DO UPDATE SET
    login = excluded.login,
    status = excluded.status,
    secret = excluded.secret,
    last_sync_at = excluded.last_sync_at,
    last_error = excluded.last_error,
    updated_at = excluded.created_at;

-- name: DeleteBankConnection :exec
DELETE FROM bank_connections WHERE user_id = ? AND bank = ?;

-- name: ListBankAccounts :many
SELECT * FROM bank_accounts WHERE user_id = ? ORDER BY bank, name, id;

-- name: ListBankAccountsAt :many
-- the accounts at banks, each not linked with the account its transfers map to by the
-- import source of its bank, looked up in sources, a JSON object; the slice is the last
-- param, as expanding it shifts the numbered ones after it
SELECT sqlc.embed(ba), m.account_id AS transfers_to
FROM bank_accounts AS ba
LEFT JOIN import_account_map AS m
    ON
        m.user_id = ba.user_id AND m.source = (sqlc.arg(sources) ->> ba.bank)
        AND m.source_name = ba.name AND m.currency = ba.currency AND ba.account_id IS NULL
WHERE ba.user_id = sqlc.arg(user_id) AND ba.bank IN (sqlc.slice(banks))
ORDER BY ba.bank, ba.name, ba.id;

-- name: ListBankState :many
-- a row per bank account of each connection, one of NULL account columns for a
-- connection without accounts, of banks only; the accounts of a bank no longer
-- connected are left out
SELECT
    c.bank, c.status, c.last_sync_at, ba.id, ba.name, ba.currency, ba.balance, ba.account_id, ba.synced_until,
    a.name AS account_name, a.currency AS account_currency, b.balance AS account_balance
FROM bank_connections AS c
LEFT JOIN bank_accounts AS ba ON ba.user_id = c.user_id AND ba.bank = c.bank
LEFT JOIN accounts AS a ON a.id = ba.account_id
LEFT JOIN account_balances AS b ON b.account_id = a.id
WHERE c.user_id = ? AND c.bank IN (sqlc.slice(banks))
ORDER BY c.bank, ba.name, ba.id;

-- name: GetLinkedBankAccount :one
SELECT * FROM bank_accounts
WHERE account_id = ? AND user_id = ? AND bank IN (sqlc.slice(banks));

-- name: UpsertBankAccount :exec
INSERT INTO bank_accounts (user_id, bank, external_id, name, currency, kind, balance, credit_limit, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id, bank, external_id) DO UPDATE SET
    name = excluded.name,
    currency = excluded.currency,
    kind = excluded.kind,
    balance = excluded.balance,
    credit_limit = excluded.credit_limit,
    updated_at = excluded.created_at;

-- name: LinkBankAccount :execrows
UPDATE bank_accounts SET account_id = ?, synced_from = ?, updated_at = ?
WHERE user_id = ? AND id = ? AND account_id IS NULL;

-- name: SetBankAccountSyncedUntil :exec
UPDATE bank_accounts SET synced_until = ?, updated_at = ? WHERE user_id = ? AND id = ?;

-- name: DeleteBankAccounts :exec
DELETE FROM bank_accounts WHERE user_id = ?;

-- name: DeleteBankConnections :exec
DELETE FROM bank_connections WHERE user_id = ?;
