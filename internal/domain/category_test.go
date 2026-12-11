package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
)

func TestCategoryCheckDelete(t *testing.T) {
	t.Parallel()

	require.NoError(t, domain.Category{}.CheckDelete(0, 0, 0))
	require.ErrorIs(t, domain.Category{}.CheckDelete(1, 0, 0), errors.ErrConflict)
	require.ErrorIs(t, domain.Category{}.CheckDelete(0, 1, 0), errors.ErrConflict)
	require.ErrorIs(t, domain.Category{}.CheckDelete(0, 0, 1), errors.ErrConflict)
}

func TestParentChoices(t *testing.T) {
	t.Parallel()

	tree := domain.NewTree([]domain.Category{
		{ID: 1, Kind: domain.KindExpense, Name: "Food"},
		{ID: 2, Kind: domain.KindExpense, Name: "Home"},
		{ID: 3, Kind: domain.KindIncome, Name: "Salary"},
		{ID: 4, ParentID: 1, Kind: domain.KindExpense, Name: "Cafe"},
	})

	parents, name := domain.ParentChoices(tree, domain.Category{ID: 4, ParentID: 1, Kind: domain.KindExpense})
	assert.Equal(t, "Food", name)
	require.Len(t, parents, 2)
	assert.Equal(t, int64(1), parents[0].ID)
	assert.Nil(t, parents[0].Children)
	assert.Equal(t, int64(2), parents[1].ID)

	parents, name = domain.ParentChoices(tree, domain.Category{ID: 1, Kind: domain.KindExpense})
	assert.Nil(t, parents)
	assert.Empty(t, name)
}

func TestNewIcon(t *testing.T) {
	t.Parallel()

	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	custom := domain.Icon{Kind: domain.IconCustom, Value: "abc"}

	icon, img, err := domain.NewIcon(domain.IconInput{}, custom)
	require.NoError(t, err)
	assert.Zero(t, icon, "no kind removes the icon")
	assert.Nil(t, img)

	icon, _, err = domain.NewIcon(
		domain.IconInput{Kind: domain.IconBuiltin, Value: "pizza", Color: " #EF4444 "}, domain.Icon{},
	)
	require.NoError(t, err)
	assert.Equal(t, domain.Icon{Kind: domain.IconBuiltin, Value: "pizza", Color: "#ef4444"}, icon)

	icon, _, err = domain.NewIcon(domain.IconInput{Kind: domain.IconBuiltin, Value: "pizza"}, domain.Icon{})
	require.NoError(t, err)
	assert.Empty(t, icon.Color, "no color is muted gray")

	icon, _, err = domain.NewIcon(domain.IconInput{Kind: domain.IconBuiltin, Value: domain.DefaultIcon().Value}, custom)
	require.NoError(t, err)
	assert.Zero(t, icon, "the default icon without a color is no icon")

	icon, _, err = domain.NewIcon(
		domain.IconInput{Kind: domain.IconBuiltin, Value: domain.DefaultIcon().Value, Color: "#ef4444"}, domain.Icon{},
	)
	require.NoError(t, err)
	assert.Equal(t, domain.Icon{Kind: domain.IconBuiltin, Value: domain.DefaultIcon().Value, Color: "#ef4444"}, icon)

	icon, _, err = domain.NewIcon(domain.IconInput{Kind: domain.IconEmoji, Value: " 👨‍👩‍👧‍👦 "}, domain.Icon{})
	require.NoError(t, err)
	assert.Equal(t, domain.Icon{Kind: domain.IconEmoji, Value: "👨‍👩‍👧‍👦"}, icon)

	icon, _, err = domain.NewIcon(domain.IconInput{Kind: domain.IconEmoji, Value: "❤"}, domain.Icon{})
	require.NoError(t, err, "an emoji without its variation selector")
	assert.Equal(t, domain.Icon{Kind: domain.IconEmoji, Value: "❤"}, icon)

	// an icon is optional: a kind without its value is no icon
	for _, in := range []domain.IconInput{
		{Kind: domain.IconBuiltin},
		{Kind: domain.IconEmoji, Value: " "},
		{Kind: domain.IconCustom},
	} {
		icon, img, err = domain.NewIcon(in, domain.Icon{})
		require.NoError(t, err, in.Kind)
		assert.Zero(t, icon, in.Kind)
		assert.Nil(t, img)
	}

	icon, img, err = domain.NewIcon(domain.IconInput{Kind: domain.IconCustom}, custom)
	require.NoError(t, err)
	assert.Equal(t, custom, icon, "a custom icon without an image keeps the one it has")
	assert.Nil(t, img)

	icon, img, err = domain.NewIcon(domain.IconInput{Kind: domain.IconCustom, Image: png}, domain.Icon{})
	require.NoError(t, err)
	assert.Equal(t, domain.IconCustom, icon.Kind)
	assert.Len(t, icon.Value, 12)
	require.NotNil(t, img)
	assert.Equal(t, "image/png", img.ContentType)

	for name, in := range map[string]domain.IconInput{
		"unknown kind":    {Kind: "svg"},
		"unknown icon":    {Kind: domain.IconBuiltin, Value: "no-such-icon"},
		"bad color":       {Kind: domain.IconBuiltin, Value: "pizza", Color: "red"},
		"text":            {Kind: domain.IconEmoji, Value: "two words"},
		"word":            {Kind: domain.IconEmoji, Value: "abc"},
		"not an image":    {Kind: domain.IconCustom, Image: []byte("<svg onload=alert(1)>")},
		"image too large": {Kind: domain.IconCustom, Image: append(png, make([]byte, domain.MaxIconImage)...)},
	} {
		_, _, err := domain.NewIcon(in, domain.Icon{})
		require.ErrorIs(t, err, errors.ErrInvalid, name)
	}
}
