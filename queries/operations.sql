-- name: CreateOperation :one
INSERT INTO operations (
    user_id, type, account_id, to_account_id, category_id, origin_id, amount, date, time, payee,
    source_payee, note, mcc, import_id, import_hash, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: UpdateOperation :one
UPDATE operations
SET
    type = ?, account_id = ?, to_account_id = ?, category_id = ?, origin_id = ?, amount = ?, date = ?,
    time = ?, payee = ?, note = ?, updated_at = ?
WHERE id = ? AND user_id = ?
RETURNING *;

-- name: SetOperationOrigin :exec
UPDATE operations SET origin_id = ? WHERE id = ? AND user_id = ?;

-- name: GetOperation :one
SELECT
    sqlc.embed(o), a.currency, a.name AS account_name,
    ta.name AS to_account_name, c.name AS category_name, c.icon_kind AS category_icon_kind,
    c.icon AS category_icon, c.icon_color AS category_icon_color,
    -- tag names have no commas; the cast types the subquery for sqlc, which leaves it
    -- any; group_concat keeps the order of the sorted subquery, as sqlc cannot parse
    -- ORDER BY within it
    cast(coalesce((
        SELECT group_concat(s.name, ',') FROM (
            SELECT t.name FROM operation_tags AS ot JOIN tags AS t ON t.id = ot.tag_id
            WHERE ot.operation_id = o.id ORDER BY t.name
        ) AS s
    ), '') AS TEXT) AS tags
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
LEFT JOIN accounts AS ta ON ta.id = o.to_account_id
LEFT JOIN categories AS c ON c.id = o.category_id
WHERE o.id = ? AND o.user_id = ?;

-- name: ListOperationsByIDs :many
SELECT sqlc.embed(o), a.currency
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
WHERE o.user_id = sqlc.arg(user_id) AND o.id IN (sqlc.slice(ids));

-- name: ListOperationsByOrigin :many
SELECT
    sqlc.embed(o), a.currency, a.name AS account_name,
    ta.name AS to_account_name, c.name AS category_name, c.icon_kind AS category_icon_kind,
    c.icon AS category_icon, c.icon_color AS category_icon_color,
    -- tag names have no commas; the cast types the subquery for sqlc, which leaves it
    -- any; group_concat keeps the order of the sorted subquery, as sqlc cannot parse
    -- ORDER BY within it
    cast(coalesce((
        SELECT group_concat(s.name, ',') FROM (
            SELECT t.name FROM operation_tags AS ot JOIN tags AS t ON t.id = ot.tag_id
            WHERE ot.operation_id = o.id ORDER BY t.name
        ) AS s
    ), '') AS TEXT) AS tags
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
LEFT JOIN accounts AS ta ON ta.id = o.to_account_id
LEFT JOIN categories AS c ON c.id = o.category_id
-- except_id leaves out one part, 0 none
WHERE o.user_id = sqlc.arg(user_id) AND o.origin_id = sqlc.arg(origin_id) AND o.id != sqlc.arg(except_id)
ORDER BY o.id;

-- name: ListOperationsByPayees :many
SELECT sqlc.embed(o), a.currency
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
WHERE o.user_id = sqlc.arg(user_id) AND o.payee IN (sqlc.slice(payees))
ORDER BY o.date DESC, coalesce(o.time, '') DESC, coalesce(o.origin_id, o.id) DESC, o.id DESC;

-- name: DeleteOperation :execrows
DELETE FROM operations WHERE id = ? AND user_id = ?;

-- name: ListOperations :many
-- the order is bound once here, as sqlc leaves arguments in ORDER BY unbound
WITH sort AS (
    SELECT
        cast(sqlc.arg(ascending) AS INTEGER) AS ascending,
        cast(sqlc.arg(by_amount) AS INTEGER) AS by_amount
)

SELECT
    sqlc.embed(o), a.currency, a.name AS account_name,
    ta.name AS to_account_name, c.name AS category_name, c.icon_kind AS category_icon_kind,
    c.icon AS category_icon, c.icon_color AS category_icon_color,
    -- tag names have no commas; the cast types the subquery for sqlc, which leaves it
    -- any; group_concat keeps the order of the sorted subquery, as sqlc cannot parse
    -- ORDER BY within it
    cast(coalesce((
        SELECT group_concat(s.name, ',') FROM (
            SELECT t.name FROM operation_tags AS ot JOIN tags AS t ON t.id = ot.tag_id
            WHERE ot.operation_id = o.id ORDER BY t.name
        ) AS s
    ), '') AS TEXT) AS tags
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
LEFT JOIN accounts AS ta ON ta.id = o.to_account_id
LEFT JOIN categories AS c ON c.id = o.category_id
CROSS JOIN sort
WHERE
    o.user_id = sqlc.arg(user_id)
    AND (
        o.account_id = sqlc.narg(account_id) OR o.to_account_id = sqlc.narg(account_id) OR sqlc.narg(account_id) IS NULL
    )
    AND (o.type = sqlc.narg(type) OR sqlc.narg(type) IS NULL)
    -- unset bounds are the least and greatest dates, so the index serves the range
    AND o.date >= coalesce(sqlc.narg(date_from), '')
    AND o.date <= coalesce(sqlc.narg(date_to), '9999-12-31')
    -- categories are ids wrapped in commas, ",1,2,"; an operation matches any of them,
    -- their nested categories, or no category when uncategorized is set
    AND (
        (sqlc.narg(categories) IS NULL AND NOT cast(sqlc.arg(uncategorized) AS INTEGER))
        OR instr(sqlc.narg(categories), ',' || o.category_id || ',') > 0
        OR o.category_id IN (
            SELECT c.id FROM categories AS c
            WHERE c.user_id = sqlc.arg(user_id) AND instr(sqlc.narg(categories), ',' || c.parent_id || ',') > 0
        )
        OR (
            sqlc.arg(uncategorized)
            AND o.type IN ('expense', 'income') AND o.category_id IS NULL
        )
    )
    AND (
        o.id IN (SELECT f.rowid FROM operations_fts AS f WHERE f.body MATCH sqlc.narg (query))
        OR sqlc.narg (query) IS NULL
    )
    -- the numbers of the query match the text as the query does, or the absolute amount
    -- within bounds as amount_min and amount_max below
    AND (
        o.id IN (SELECT f.rowid FROM operations_fts AS f WHERE f.body MATCH sqlc.narg(number_query))
        OR abs(o.amount) BETWEEN (sqlc.narg(number_min) ->> a.currency) AND (sqlc.narg(number_max) ->> a.currency)
        OR sqlc.narg(number_query) IS NULL
    )
    -- amount bounds are JSON objects of minor units by currency, see Operations.List
    AND (abs(o.amount) >= (sqlc.narg(amount_min) ->> a.currency) OR sqlc.narg(amount_min) IS NULL)
    AND (abs(o.amount) <= (sqlc.narg(amount_max) ->> a.currency) OR sqlc.narg(amount_max) IS NULL)
    -- tags are names wrapped in commas, ",a,b,", as names have none; an operation
    -- matches any of them
    AND (o.id IN (
        SELECT ot.operation_id FROM operation_tags AS ot JOIN tags AS t ON t.id = ot.tag_id
        WHERE t.user_id = sqlc.arg(user_id) AND instr(sqlc.narg(tags), ',' || t.name || ',') > 0
    )
    OR sqlc.narg(tags) IS NULL)
    -- seeks past the cursor in the order below, see domain.OpCursor
    AND (
        cast(sqlc.narg(after_id) AS INTEGER) IS NULL
        OR (
            NOT sort.ascending
            AND (
                iif(sort.by_amount, abs(o.amount), 0),
                o.date, coalesce(o.time, ''), coalesce(o.origin_id, o.id), o.id
            )
            < (
                cast(sqlc.narg(after_amount) AS INTEGER), cast(sqlc.narg(after_date) AS TEXT),
                cast(sqlc.narg(after_time) AS TEXT), cast(sqlc.narg(after_group) AS INTEGER),
                sqlc.narg(after_id)
            )
        )
        OR (
            sort.ascending
            AND (
                iif(sort.by_amount, abs(o.amount), 0),
                o.date, coalesce(o.time, ''), coalesce(o.origin_id, o.id), o.id
            )
            > (
                sqlc.narg(after_amount), sqlc.narg(after_date),
                sqlc.narg(after_time), sqlc.narg(after_group),
                sqlc.narg(after_id)
            )
        )
    )
ORDER BY
    -- the keys of the cursor, all ascending or all descending: the keys of the other
    -- direction are NULL for every row, so they do not reorder. The amount key is zero
    -- unless ordered by amount.
    iif(sort.ascending, iif(sort.by_amount, abs(o.amount), 0), NULL),
    iif(sort.ascending, o.date, NULL),
    iif(sort.ascending, coalesce(o.time, ''), NULL),
    iif(sort.ascending, coalesce(o.origin_id, o.id), NULL),
    iif(sort.ascending, o.id, NULL),
    iif(sort.by_amount, abs(o.amount), 0) DESC,
    o.date DESC, coalesce(o.time, '') DESC, coalesce(o.origin_id, o.id) DESC, o.id DESC
LIMIT sqlc.arg(lim);

-- name: SumFilteredOperations :many
-- income and expense of the operations ListOperations matches, by currency; keep the
-- conditions the same, but the last one, as transfers and adjustments are neither
SELECT
    a.currency,
    cast(sum(CASE WHEN o.type = 'income' THEN o.amount ELSE 0 END) AS INTEGER) AS income,
    cast(sum(CASE WHEN o.type = 'expense' THEN o.amount ELSE 0 END) AS INTEGER) AS expense
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
WHERE
    o.user_id = sqlc.arg(user_id)
    AND (
        o.account_id = sqlc.narg(account_id) OR o.to_account_id = sqlc.narg(account_id) OR sqlc.narg(account_id) IS NULL
    )
    AND (o.type = sqlc.narg(type) OR sqlc.narg(type) IS NULL)
    AND o.date >= coalesce(sqlc.narg(date_from), '')
    AND o.date <= coalesce(sqlc.narg(date_to), '9999-12-31')
    AND (
        (sqlc.narg(categories) IS NULL AND NOT cast(sqlc.arg(uncategorized) AS INTEGER))
        OR instr(sqlc.narg(categories), ',' || o.category_id || ',') > 0
        OR o.category_id IN (
            SELECT c.id FROM categories AS c
            WHERE c.user_id = sqlc.arg(user_id) AND instr(sqlc.narg(categories), ',' || c.parent_id || ',') > 0
        )
        OR (
            sqlc.arg(uncategorized)
            AND o.type IN ('expense', 'income') AND o.category_id IS NULL
        )
    )
    AND (
        o.id IN (SELECT f.rowid FROM operations_fts AS f WHERE f.body MATCH sqlc.narg (query))
        OR sqlc.narg (query) IS NULL
    )
    AND (
        o.id IN (SELECT f.rowid FROM operations_fts AS f WHERE f.body MATCH sqlc.narg(number_query))
        OR abs(o.amount) BETWEEN (sqlc.narg(number_min) ->> a.currency) AND (sqlc.narg(number_max) ->> a.currency)
        OR sqlc.narg(number_query) IS NULL
    )
    AND (abs(o.amount) >= (sqlc.narg(amount_min) ->> a.currency) OR sqlc.narg(amount_min) IS NULL)
    AND (abs(o.amount) <= (sqlc.narg(amount_max) ->> a.currency) OR sqlc.narg(amount_max) IS NULL)
    AND (o.id IN (
        SELECT ot.operation_id FROM operation_tags AS ot JOIN tags AS t ON t.id = ot.tag_id
        WHERE t.user_id = sqlc.arg(user_id) AND instr(sqlc.narg(tags), ',' || t.name || ',') > 0
    )
    OR sqlc.narg(tags) IS NULL)
    AND o.type IN ('income', 'expense')
GROUP BY a.currency
ORDER BY a.currency;

-- name: DeleteImportOperations :execrows
DELETE FROM operations WHERE import_id = ? AND user_id = ?;

-- name: DeleteUserOperations :exec
DELETE FROM operations WHERE user_id = ?;

-- name: SumOperationsByCategory :many
SELECT o.category_id, a.currency, cast(sum(o.amount) AS INTEGER) AS total
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
WHERE
    o.user_id = sqlc.arg(user_id) AND o.date >= sqlc.arg(date_from) AND o.date <= sqlc.arg(date_to)
    AND o.category_id IS NOT NULL
GROUP BY o.category_id, a.currency;

-- name: SumOperationsByMonth :many
SELECT
    substr(o.date, 1, 7) AS month, o.type, o.category_id, a.currency,
    cast(sum(o.amount) AS INTEGER) AS total
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
WHERE o.user_id = sqlc.arg(user_id) AND o.date >= sqlc.arg(date_from) AND o.date <= sqlc.arg(date_to)
GROUP BY month, o.type, o.category_id, a.currency
ORDER BY month;

-- name: SumOperationsByPayee :many
-- expenses by payee, largest first per currency
SELECT o.payee, a.currency, cast(sum(o.amount) AS INTEGER) AS total, count(*) AS ops
FROM operations AS o
JOIN accounts AS a ON a.id = o.account_id
WHERE
    o.user_id = sqlc.arg(user_id) AND o.date >= sqlc.arg(date_from) AND o.date <= sqlc.arg(date_to)
    AND o.type = 'expense' AND trim(o.payee) != ''
GROUP BY o.payee, a.currency
HAVING sum(o.amount) > 0
ORDER BY a.currency, total DESC, o.payee;

-- name: SumBalanceChangesByMonth :many
-- balance changes of each account per month, with the signs of the account_balances
-- view; its first and last months are those of the first and last operations
SELECT
    c.month, c.account_id, c.currency,
    cast(sum(c.delta) AS INTEGER) AS total
FROM (
    SELECT
        substr(o.date, 1, 7) AS month, a.id AS account_id, a.currency,
        CASE WHEN o.type IN ('expense', 'transfer') THEN -o.amount ELSE o.amount END AS delta
    FROM operations AS o
    JOIN accounts AS a ON a.id = o.account_id
    WHERE o.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT substr(o.date, 1, 7), a.id, a.currency, o.amount
    FROM operations AS o
    JOIN accounts AS a ON a.id = o.to_account_id
    WHERE o.user_id = sqlc.arg(user_id)
) AS c
GROUP BY c.month, c.account_id, c.currency
ORDER BY c.month;

-- name: OperationDateRange :one
SELECT cast(coalesce(min(date), '') AS TEXT) AS first_date, cast(coalesce(max(date), '') AS TEXT) AS last_date
FROM operations
WHERE user_id = sqlc.arg(user_id);
