-- name: CreateCategory :one
INSERT INTO categories (user_id, parent_id, kind, name, icon_kind, icon, icon_color, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetCategory :one
SELECT * FROM categories WHERE id = ? AND user_id = ?;

-- name: GetRootCategoryByName :one
SELECT * FROM categories WHERE user_id = ? AND kind = ? AND name = ? AND parent_id IS NULL;

-- name: GetChildCategoryByName :one
SELECT * FROM categories WHERE parent_id = ? AND name = ?;

-- name: ListCategoriesByID :many
SELECT * FROM categories WHERE user_id = sqlc.arg(user_id) AND id IN (sqlc.slice(ids));

-- name: ListCategories :many
SELECT * FROM categories WHERE user_id = ? ORDER BY kind, name;

-- name: UpdateCategory :execrows
UPDATE categories SET name = ?, parent_id = ? WHERE id = ? AND user_id = ?;

-- name: SetCategoryIcon :execrows
UPDATE categories SET icon_kind = ?, icon = ?, icon_color = ? WHERE id = ? AND user_id = ?;

-- name: SetCategoryGroupColor :exec
UPDATE categories SET icon_color = sqlc.arg(icon_color)
WHERE (id = sqlc.arg(id) OR parent_id = sqlc.arg(id)) AND user_id = sqlc.arg(user_id);

-- name: SetCategoryIconImage :exec
INSERT INTO category_icons (category_id, content_type, data) VALUES (?, ?, ?)
ON CONFLICT (category_id) DO UPDATE SET content_type = excluded.content_type, data = excluded.data;

-- name: DeleteCategoryIconImage :exec
DELETE FROM category_icons WHERE category_id = ?;

-- name: GetCategoryIconImage :one
SELECT ci.content_type, ci.data FROM category_icons ci
JOIN categories c ON c.id = ci.category_id
WHERE c.id = ? AND c.user_id = ?;

-- name: SetCategoryArchived :execrows
UPDATE categories SET archived_at = ? WHERE id = ? AND user_id = ?;

-- name: ArchiveCategoryChildren :exec
UPDATE categories SET archived_at = ?
WHERE parent_id = ? AND user_id = ? AND archived_at IS NULL;

-- name: CountCategoryChildren :one
SELECT COUNT(*) FROM categories WHERE parent_id = ?;

-- name: CountCategoryOperations :one
SELECT COUNT(*) FROM operations WHERE category_id = ?;

-- name: DeleteCategory :execrows
DELETE FROM categories WHERE id = ? AND user_id = ?;

-- name: DeleteUserSubcategories :exec
DELETE FROM categories WHERE user_id = ? AND parent_id IS NOT NULL;

-- name: DeleteUserCategories :exec
DELETE FROM categories WHERE user_id = ?;
