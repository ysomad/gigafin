-- name: CreateRule :one
INSERT INTO rules (user_id, stage, "match", conditions, actions, origin, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: UpdateRule :one
UPDATE rules
SET stage = ?, "match" = ?, conditions = ?, actions = ?, origin = ?, updated_at = ?
WHERE id = ? AND user_id = ?
RETURNING *;

-- name: GetRule :one
SELECT * FROM rules WHERE id = ? AND user_id = ?;

-- name: ListRules :many
SELECT * FROM rules WHERE user_id = ? ORDER BY id;

-- name: ListRuleRefs :many
-- the categories and the accounts of ids, which rules refer to, an account without
-- the category columns (plain ? params: sqlc numbers sqlc.arg ones ?N, which an
-- expanded slice shifts)
SELECT
    'category' AS ref, cat.id, cat.name, cat.parent_id, cat.kind, cat.archived_at, cat.icon_kind, cat.icon,
    cat.icon_color
FROM categories AS cat
WHERE cat.user_id = ? AND cat.id IN (sqlc.slice(category_ids))
UNION ALL
SELECT 'account' AS ref, acc.id, acc.name, NULL, '', NULL, NULL, NULL, NULL
FROM accounts AS acc
WHERE acc.user_id = ? AND acc.id IN (sqlc.slice(account_ids));

-- name: ListRulesAfter :many
SELECT * FROM rules WHERE user_id = ? AND id > ? ORDER BY id LIMIT ?;

-- name: DeleteRule :execrows
DELETE FROM rules WHERE id = ? AND user_id = ?;

-- name: DeleteUserRules :exec
DELETE FROM rules WHERE user_id = ?;
