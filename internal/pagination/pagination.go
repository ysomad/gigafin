// Package pagination pages lists by keyset: a page ends at a cursor, and the next page
// starts after it. Each paged model has its own cursor type; this package only sizes
// pages and cuts them.
package pagination

// Params selects a page: the items after After, zero for the first page, and at most
// PageSize of them. Make it with NewParams.
type Params[C any] struct {
	After    C
	PageSize int
}

// NewParams returns the page of at most pageSize items after after, with pageSize
// clamped to a sane range: zero or less is the default size.
func NewParams[C any](after C, pageSize int) Params[C] {
	const (
		defaultSize = 50
		maxSize     = 500
	)
	if pageSize <= 0 {
		pageSize = defaultSize
	}
	return Params[C]{After: after, PageSize: min(pageSize, maxSize)}
}

// Cut cuts items, fetched with one extra item beyond pageSize, to pageSize and returns
// the cursor of the next page, zero on the last page. cursor returns the position of an
// item.
func Cut[T, C any](items []T, pageSize int, cursor func(T) C) ([]T, C) {
	if len(items) <= pageSize {
		var zero C
		return items, zero
	}
	items = items[:pageSize]
	return items, cursor(items[len(items)-1])
}
