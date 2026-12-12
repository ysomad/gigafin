package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/gen/sqlc"
)

// Categories stores the two-level category tree.
type Categories struct {
	q *sqlc.Queries
}

// List returns all categories of the user, flat, ordered by kind and name.
func (r *Categories) List(ctx context.Context, userID int64) ([]domain.Category, error) {
	rows, err := r.q.ListCategories(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	out := make([]domain.Category, len(rows))
	for i, c := range rows {
		out[i] = categoryFromRow(c)
	}
	return out, nil
}

func (r *Categories) Map(ctx context.Context, userID int64) (map[int64]domain.Category, error) {
	rows, err := r.q.ListCategories(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	out := make(map[int64]domain.Category, len(rows))
	for _, c := range rows {
		out[c.ID] = categoryFromRow(c)
	}
	return out, nil
}

// ByIDs returns the user's categories among ids, keyed by id. Missing ids are absent.
func (r *Categories) ByIDs(ctx context.Context, userID int64, ids []int64) (map[int64]domain.Category, error) {
	out := make(map[int64]domain.Category, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.ListCategoriesByID(ctx, sqlc.ListCategoriesByIDParams{UserID: userID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	for _, c := range rows {
		out[c.ID] = categoryFromRow(c)
	}
	return out, nil
}

func (r *Categories) Get(ctx context.Context, userID, id int64) (domain.Category, error) {
	c, err := r.q.GetCategory(ctx, sqlc.GetCategoryParams{ID: id, UserID: userID})
	if err != nil {
		return domain.Category{}, notFound(err, "category")
	}
	return categoryFromRow(c), nil
}

func (r *Categories) RootByName(
	ctx context.Context, userID int64, kind domain.Kind, name string,
) (domain.Category, error) {
	c, err := r.q.GetRootCategoryByName(ctx, sqlc.GetRootCategoryByNameParams{
		UserID: userID, Kind: string(kind), Name: name,
	})
	if err != nil {
		return domain.Category{}, notFound(err, "category")
	}
	return categoryFromRow(c), nil
}

func (r *Categories) ChildByName(ctx context.Context, parentID int64, name string) (domain.Category, error) {
	c, err := r.q.GetChildCategoryByName(ctx, sqlc.GetChildCategoryByNameParams{
		ParentID: sql.NullInt64{Int64: parentID, Valid: parentID != 0}, Name: name,
	})
	if err != nil {
		return domain.Category{}, notFound(err, "category")
	}
	return categoryFromRow(c), nil
}

func (r *Categories) Create(
	ctx context.Context, userID int64, c domain.Category, now time.Time,
) (domain.Category, error) {
	row, err := r.q.CreateCategory(ctx, sqlc.CreateCategoryParams{
		UserID:    userID,
		ParentID:  sql.NullInt64{Int64: c.ParentID, Valid: c.ParentID != 0},
		Kind:      string(c.Kind),
		Name:      c.Name,
		IconKind:  sql.NullString{String: string(c.Icon.Kind), Valid: c.Icon.Kind != ""},
		Icon:      sql.NullString{String: c.Icon.Value, Valid: c.Icon.Value != ""},
		IconColor: sql.NullString{String: c.Icon.Color, Valid: c.Icon.Color != ""},
		CreatedAt: now.Unix(),
	})
	if k, ok := constraint(err); ok {
		return domain.Category{}, fmt.Errorf("category %q: %w", c.Name, k)
	}
	if err != nil {
		return domain.Category{}, fmt.Errorf("create category: %w", err)
	}
	return categoryFromRow(row), nil
}

// Update stores the name and parent of c.
func (r *Categories) Update(ctx context.Context, userID int64, c domain.Category) error {
	n, err := r.q.UpdateCategory(ctx, sqlc.UpdateCategoryParams{
		Name: c.Name, ParentID: sql.NullInt64{Int64: c.ParentID, Valid: c.ParentID != 0}, ID: c.ID, UserID: userID,
	})
	if k, ok := constraint(err); ok {
		return fmt.Errorf("category %q: %w", c.Name, k)
	}
	return affected(n, err, "update category")
}

func (r *Categories) SetIcon(ctx context.Context, userID, id int64, icon domain.Icon) error {
	n, err := r.q.SetCategoryIcon(ctx, sqlc.SetCategoryIconParams{
		IconKind:  sql.NullString{String: string(icon.Kind), Valid: icon.Kind != ""},
		Icon:      sql.NullString{String: icon.Value, Valid: icon.Value != ""},
		IconColor: sql.NullString{String: icon.Color, Valid: icon.Color != ""},
		ID:        id,
		UserID:    userID,
	})
	return affected(n, err, "set category icon")
}

// SetGroupColor sets the icon color of the cat1 id and its cat2s, "" none.
func (r *Categories) SetGroupColor(ctx context.Context, userID, id int64, color string) error {
	err := r.q.SetCategoryGroupColor(ctx, sqlc.SetCategoryGroupColorParams{
		IconColor: sql.NullString{String: color, Valid: color != ""},
		ID:        id,
		UserID:    userID,
	})
	if err != nil {
		return fmt.Errorf("set category group color: %w", err)
	}
	return nil
}

// SetIconImage stores the image of the custom icon of category id, which the caller
// checked is the user's.
func (r *Categories) SetIconImage(ctx context.Context, id int64, img domain.IconImage) error {
	err := r.q.SetCategoryIconImage(ctx, sqlc.SetCategoryIconImageParams{
		CategoryID: id, ContentType: img.ContentType, Data: img.Data,
	})
	if err != nil {
		return fmt.Errorf("set category icon image: %w", err)
	}
	return nil
}

func (r *Categories) DeleteIconImage(ctx context.Context, id int64) error {
	if err := r.q.DeleteCategoryIconImage(ctx, id); err != nil {
		return fmt.Errorf("delete category icon image: %w", err)
	}
	return nil
}

func (r *Categories) IconImage(ctx context.Context, userID, id int64) (domain.IconImage, error) {
	row, err := r.q.GetCategoryIconImage(ctx, sqlc.GetCategoryIconImageParams{ID: id, UserID: userID})
	if err != nil {
		return domain.IconImage{}, notFound(err, "category icon")
	}
	return domain.IconImage{ContentType: row.ContentType, Data: row.Data}, nil
}

// SetArchived archives the category at the given time, or unarchives it for the zero
// time.
func (r *Categories) SetArchived(ctx context.Context, userID, id int64, at time.Time) error {
	n, err := r.q.SetCategoryArchived(ctx, sqlc.SetCategoryArchivedParams{
		ArchivedAt: nullUnix(at), ID: id, UserID: userID,
	})
	return affected(n, err, "archive category")
}

// ArchiveChildren archives the active children of parent at the given time; archived
// ones keep the time they were archived at.
func (r *Categories) ArchiveChildren(ctx context.Context, userID, parent int64, at time.Time) error {
	err := r.q.ArchiveCategoryChildren(ctx, sqlc.ArchiveCategoryChildrenParams{
		ArchivedAt: nullUnix(at), ParentID: sql.NullInt64{Int64: parent, Valid: true}, UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("archive category children: %w", err)
	}
	return nil
}

func (r *Categories) CountChildren(ctx context.Context, id int64) (int64, error) {
	n, err := r.q.CountCategoryChildren(ctx, sql.NullInt64{Int64: id, Valid: id != 0})
	if err != nil {
		return 0, fmt.Errorf("count children: %w", err)
	}
	return n, nil
}

func (r *Categories) CountOperations(ctx context.Context, id int64) (int64, error) {
	n, err := r.q.CountCategoryOperations(ctx, sql.NullInt64{Int64: id, Valid: id != 0})
	if err != nil {
		return 0, fmt.Errorf("count operations: %w", err)
	}
	return n, nil
}

func (r *Categories) Delete(ctx context.Context, userID, id int64) error {
	n, err := r.q.DeleteCategory(ctx, sqlc.DeleteCategoryParams{ID: id, UserID: userID})
	return affected(n, err, "delete category")
}

// DeleteAll deletes every category of the user, cat2 before cat1. Operations,
// plans and import mappings must be deleted first.
func (r *Categories) DeleteAll(ctx context.Context, userID int64) error {
	if err := r.q.DeleteUserSubcategories(ctx, userID); err != nil {
		return fmt.Errorf("delete subcategories: %w", err)
	}
	if err := r.q.DeleteUserCategories(ctx, userID); err != nil {
		return fmt.Errorf("delete categories: %w", err)
	}
	return nil
}

func categoryFromRow(c sqlc.Category) domain.Category {
	return domain.Category{
		ID:       c.ID,
		ParentID: c.ParentID.Int64,
		Kind:     domain.Kind(c.Kind),
		Name:     c.Name,
		Archived: c.ArchivedAt.Valid,
		Icon: domain.Icon{
			Kind:  domain.IconKind(c.IconKind.String),
			Value: c.Icon.String,
			Color: c.IconColor.String,
		},
	}
}
