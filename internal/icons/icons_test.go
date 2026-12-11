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

func TestSVG(t *testing.T) {
	t.Parallel()

	assert.Contains(t, icons.SVG("x"), "<path")
	assert.NotContains(t, icons.SVG("x"), "symbol")
	assert.Empty(t, icons.SVG("no-such-icon"))
	for _, name := range icons.Search("", 1000) {
		assert.NotEmpty(t, icons.SVG(name), name)
	}
}

func TestIcons(t *testing.T) {
	t.Parallel()

	first, more := icons.Icons("", "", 0, 48)
	assert.Len(t, first, 48)
	assert.True(t, more)
	second, _ := icons.Icons("", "", 48, 48)
	assert.NotContains(t, second, first[0], "pages do not overlap")

	all, more := icons.Icons("", "", 0, 100000)
	assert.False(t, more)
	group, _ := icons.Icons("", icons.Groups()[0].Key, 0, 100000)
	assert.NotEmpty(t, group)
	assert.Less(t, len(group), len(all))
	assert.Equal(t, all[:len(group)], group, "the first group leads all of them")

	found, _ := icons.Icons("car", "", 0, 5)
	assert.Equal(t, "car", found[0], "a query without a group searches all of them")
	inFood, _ := icons.Icons("car", icons.Groups()[1].Key, 0, 100000)
	require.NotEmpty(t, inFood)
	foodGroup, _ := icons.Icons("", icons.Groups()[1].Key, 0, 100000)
	assert.Subset(t, foodGroup, inFood, "a query searches its group only")
	assert.NotContains(t, inFood, "car")

	none, more := icons.Icons("", "no such group", 0, 48)
	assert.Empty(t, none)
	assert.False(t, more)
	past, more := icons.Icons("", "", len(all)+10, 48)
	assert.Empty(t, past)
	assert.False(t, more)
}

func TestEmojis(t *testing.T) {
	t.Parallel()

	found, _ := icons.Emojis("pizza", "", 0, 5)
	require.NotEmpty(t, found)
	assert.Equal(t, "🍕", found[0].Value)
	assert.NotEmpty(t, found[0].Labels["en"])
	assert.NotEmpty(t, found[0].Labels["ru"])

	found, _ = icons.Emojis("пицца", "", 0, 5)
	require.NotEmpty(t, found)
	assert.Equal(t, "🍕", found[0].Value, "in russian")

	found, _ = icons.Emojis("🍕", "", 0, 5)
	require.NotEmpty(t, found)
	assert.Equal(t, "🍕", found[0].Value, "the emoji itself")

	page, more := icons.Emojis("", "", 0, 48)
	assert.Len(t, page, 48)
	assert.True(t, more)
}
