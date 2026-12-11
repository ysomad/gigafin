package icons_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/icons"
)

func TestPopularExist(t *testing.T) {
	t.Parallel()

	assert.True(t, icons.Has(icons.Default))
	for _, name := range icons.Search("", 1000) {
		assert.True(t, icons.Has(name), name)
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()

	assert.Equal(t, icons.Search("", 1000)[:3], icons.Search(" ", 3))

	got := icons.Search("car", 10)
	require.NotEmpty(t, got)
	assert.Equal(t, "car", got[0], "an exact name first")

	// a tag finds an icon not named after it
	assert.Contains(t, icons.Search("restaurant", 60), "tools-kitchen-2")

	// every word must match
	for _, name := range icons.Search("brand music", 60) {
		assert.Contains(t, name, "brand", name)
	}

	// in russian: a group by its name, a word by its stem, ё as е
	assert.Contains(t, icons.Search("транспорт", 1000), "car")
	assert.Contains(t, icons.Search("подарки", 10), "gift")
	assert.Equal(t, icons.Search("елка", 10), icons.Search("ёлка", 10))

	assert.Empty(t, icons.Search("zzzqqq", 10))
	assert.Len(t, icons.Search("a", 7), 7)
}

func TestHasEmoji(t *testing.T) {
	t.Parallel()

	assert.True(t, icons.HasEmoji("☕"))
	assert.True(t, icons.HasEmoji("❤️"))
	assert.True(t, icons.HasEmoji("❤"), "without its variation selector")
	assert.False(t, icons.HasEmoji("abc"))
	assert.False(t, icons.HasEmoji("☕☕"))
}
