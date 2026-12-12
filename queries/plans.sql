-- name: UpsertPlan :exec
INSERT INTO plans (user_id, category_id, month, currency, amount, is_repeating)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (
    category_id, month, currency) DO UPDATE SET amount = excluded.amount,
is_repeating = excluded.is_repeating;

-- name: DeletePlan :exec
DELETE FROM plans WHERE user_id = ? AND category_id = ? AND month = ? AND currency = ?;

-- name: ListPlans :many
SELECT * FROM plans WHERE user_id = ? AND month = ? ORDER BY category_id, currency;

-- name: ListPlansBetween :many
SELECT * FROM plans
WHERE user_id = sqlc.arg(user_id) AND month >= sqlc.arg(from_month) AND month <= sqlc.arg(to_month)
ORDER BY month, category_id, currency;

-- name: ListRepeatingPlans :many
SELECT * FROM plans WHERE user_id = ? AND is_repeating = 1 AND month < ? ORDER BY month;

-- name: InsertPlanIfAbsent :execrows
INSERT INTO plans (user_id, category_id, month, currency, amount, is_repeating)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (category_id, month, currency) DO NOTHING;

-- name: InsertPlanCarry :execrows
INSERT INTO plan_carries (user_id, month, created_at)
VALUES (?, ?, ?)
ON CONFLICT (user_id, month) DO NOTHING;

-- name: DeleteUserPlans :exec
DELETE FROM plans WHERE user_id = ?;

-- name: DeleteUserPlanCarries :exec
DELETE FROM plan_carries WHERE user_id = ?;

-- name: PlanReport :many
-- the plans page in one round-trip: a row per category and currency it has a plan or
-- operations in between the dates, one with NULL currency for a category with neither,
-- and one with NULL category columns for a user without categories. first_date and
-- last_date, '' without operations, are the user's operation range on every row.
WITH
r AS (
    SELECT
        cast(coalesce(min(date), '') AS TEXT) AS first_date,
        cast(coalesce(max(date), '') AS TEXT) AS last_date
    FROM operations
    WHERE user_id = sqlc.arg(user_id)
),

p AS (
    SELECT category_id, currency, amount, is_repeating
    FROM plans
    WHERE user_id = sqlc.arg(user_id) AND month = sqlc.arg(month)
),

s AS (
    SELECT o.category_id, a.currency, sum(o.amount) AS total
    FROM operations AS o
    JOIN accounts AS a ON a.id = o.account_id
    WHERE
        o.user_id = sqlc.arg(user_id) AND o.date >= sqlc.arg(date_from) AND o.date <= sqlc.arg(date_to)
        AND o.category_id IS NOT NULL
    GROUP BY o.category_id, a.currency
),

-- the keys of p and s are unique each, so only those in both repeat
k AS (
    SELECT category_id, currency FROM p
    UNION ALL
    SELECT s.category_id, s.currency FROM s
    WHERE NOT EXISTS (SELECT 1 FROM p WHERE p.category_id = s.category_id AND p.currency = s.currency)
)

SELECT
    r.first_date, r.last_date,
    c.id, c.parent_id, c.kind, c.name, c.archived_at, c.icon_kind, c.icon, c.icon_color,
    k.currency,
    cast(p.category_id IS NOT NULL AS BOOLEAN) AS has_plan,
    cast(coalesce(p.amount, 0) AS INTEGER) AS planned,
    cast(coalesce(p.is_repeating, 0) AS BOOLEAN) AS is_repeating,
    cast(s.category_id IS NOT NULL AS BOOLEAN) AS has_spent,
    cast(coalesce(s.total, 0) AS INTEGER) AS spent
FROM r
LEFT JOIN categories AS c ON c.user_id = sqlc.arg(user_id)
LEFT JOIN k ON k.category_id = c.id
LEFT JOIN p ON p.category_id = k.category_id AND p.currency = k.currency
LEFT JOIN s ON s.category_id = k.category_id AND s.currency = k.currency
ORDER BY c.kind, c.name, c.id, k.currency;
