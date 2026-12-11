package categories

import (
	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

// listData is the categories page: the categories of Groups, filtered by Kind, all
// when empty, Query and Status.
type listData struct {
	Kind   domain.Kind
	Query  string
	Status string // "" all, active or archived
	Groups []kindGroup
}

// kindGroup are the categories of a kind on the categories page.
type kindGroup struct {
	Kind       domain.Kind
	Categories []domain.Category
}

// categoriesData is the new category page of Kind with the values of its form.
type categoriesData struct {
	Categories []domain.Category
	Kind       domain.Kind `form:"kind"`
	Parent     int64       `form:"parent"` // 0 is a cat1
	Name       string      `form:"name"`
	Icon       iconForm
}

// categoryData is the category page with the values of its edit form.
type categoryData struct {
	Category   domain.Category
	ParentName string
	Parents    []domain.Category
	Name       string `form:"name"`
	Parent     int64  `form:"parent"` // 0 keeps the parent
	Icon       iconForm
	// Days are the first page of the category's operations, MoreURL the next one.
	Days    []kit.DayGroup
	Cats    map[int64]domain.Category
	AccByID map[int64]domain.Account
	MoreURL string
}

// iconForm is the icon of a category form.
type iconForm struct {
	Category int64           // 0 in the new category form
	Current  string          // the image hash of the custom icon it has
	Kind     domain.IconKind `form:"icon_kind"`
	Value    string          `form:"icon_value"` // the built-in icon name or the emoji
	Color    string          `form:"icon_color"`
}

// iconFormOf is the icon form of c.
func iconFormOf(c domain.Category) iconForm {
	f := iconForm{Category: c.ID, Kind: c.Icon.Kind, Color: c.Icon.Color}
	if c.Icon.Kind == domain.IconCustom {
		f.Current = c.Icon.Value
	} else {
		f.Value = c.Icon.Value
	}
	return f
}

// input is the icon of f as the service takes it, with image, the file chosen for a
// custom icon, nil when none is.
func (f iconForm) input(image []byte) domain.IconInput {
	return domain.IconInput{Kind: f.Kind, Value: f.Value, Color: f.Color, Image: image}
}

// preview is the icon of f shown as it is picked: no color, as the picker draws it in
// its own, and none for a kind without its value.
func (f iconForm) preview() domain.Category {
	icon := domain.Icon{Kind: f.Kind, Value: f.Value}
	if f.Kind == domain.IconCustom {
		icon.Value = f.Current
	}
	if icon.Value == "" {
		icon = domain.Icon{}
	}
	return domain.Category{ID: f.Category, Icon: icon}
}
