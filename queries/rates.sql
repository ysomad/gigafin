-- name: UpsertSyncedRate :exec
-- keeps manual rates and the updated_at of unchanged ones
INSERT INTO exchange_rates (user_id, source, currency, date, rate, is_manual, created_at)
VALUES (?, ?, ?, ?, ?, 0, ?)
ON CONFLICT (user_id, source, currency, date) DO UPDATE SET rate = excluded.rate, updated_at = excluded.created_at
WHERE exchange_rates.is_manual = 0 AND exchange_rates.rate <> excluded.rate;

-- name: UpsertRate :exec
INSERT INTO exchange_rates (user_id, source, currency, date, rate, is_manual, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id, source, currency, date) DO UPDATE SET
    rate = excluded.rate, is_manual = excluded.is_manual, updated_at = excluded.created_at;

-- name: GetRateBounds :one
SELECT CAST(COALESCE(MIN(date), '') AS TEXT) AS first_date, CAST(COALESCE(MAX(date), '') AS TEXT) AS last_date
FROM exchange_rates
WHERE user_id = ? AND source = ? AND currency = ?;

-- name: ListLatestRates :many
SELECT r.*
FROM exchange_rates AS r
JOIN (
    SELECT x.currency, MAX(x.date) AS date
    FROM exchange_rates AS x
    WHERE x.user_id = @user_id AND x.source = @source
    GROUP BY x.currency
) AS l ON l.currency = r.currency AND l.date = r.date
WHERE r.user_id = @user_id AND r.source = @source
ORDER BY r.currency;

-- name: ListRateUsers :many
-- settings of user_id, or of every user when NULL, with the first date of their
-- operations and the currencies of their accounts, for the rate sync to pick the ones
-- it needs
SELECT
    s.user_id,
    s.rate_source,
    s.primary_currency,
    CAST(COALESCE((SELECT MIN(o.date) FROM operations AS o WHERE o.user_id = s.user_id), '') AS TEXT) AS first_date,
    CAST(
        COALESCE((SELECT GROUP_CONCAT(DISTINCT a.currency) FROM accounts AS a WHERE a.user_id = s.user_id), '') AS TEXT
    ) AS currencies
FROM user_settings AS s
WHERE s.user_id = sqlc.narg(user_id) OR sqlc.narg(user_id) IS NULL;

-- name: ListRates :many
SELECT * FROM exchange_rates
WHERE user_id = ? AND source = ? AND currency = ? AND date >= sqlc.arg(from_date) AND date <= sqlc.arg(to_date)
ORDER BY date;
