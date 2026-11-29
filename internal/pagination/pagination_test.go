package pagination_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ysomad/gigafin/internal/pagination"
)

func TestNewParams(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 50, pagination.NewParams(int64(0), 0).PageSize)
	assert.Equal(t, 10, pagination.NewParams(int64(0), 10).PageSize)
	assert.Equal(t, 500, pagination.NewParams(int64(0), 1000).PageSize)
}

func TestCut(t *testing.T) {
	t.Parallel()
	cursor := func(id int64) int64 { return id }

	items, next := pagination.Cut([]int64{3, 2, 1}, 2, cursor)
	assert.Equal(t, []int64{3, 2}, items)
	assert.Equal(t, int64(2), next)

	items, next = pagination.Cut([]int64{3, 2}, 2, cursor)
	assert.Equal(t, []int64{3, 2}, items)
	assert.Zero(t, next, "last page")
}
