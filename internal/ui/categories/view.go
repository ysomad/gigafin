package categories

import (
	"cmp"
	"context"
	"net/url"
	"strconv"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/icons"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

// iconPageSize is the icons of a page of the icon picker, about a screen of a phone:
// drawing thousands at once stalls one.
const iconPageSize = 48

// iconPage is a page of the icon picker: the icons of Tab, icons or emojis, that Query
// finds, or without one those of Group, all without a group, Page of them from 0. Picked is
// the icon or emoji picked, checked when listed.
type iconPage struct {
	Tab    string
	Query  string
	Group  string
	Page   int
	Picked string
	Icons  []string
	Emojis []icons.Emoji
	More   bool
}

// url is the URL of page n of the icons of p.
// load lists the icons of p. A box not full shows the loader of the next page, which
// then loads at once.
func (p *iconPage) load() {
	offset, limit := p.Page*iconPageSize, iconPageSize
	if p.Tab == "emojis" {
		p.Emojis, p.More = icons.Emojis(p.Query, p.Group, offset, limit)
	} else {
		p.Icons, p.More = icons.Icons(p.Query, p.Group, offset, limit)
	}
}

// firstPage is the first page of tab, icons or emojis, f opens on.
func (f iconForm) firstPage(tab string) iconPage {
	p := iconPage{Tab: tab}
	if f.Kind == domain.IconEmoji && tab == "emojis" || f.Kind == domain.IconBuiltin && tab == "icons" {
		p.Picked = f.Value
	}
	p.load()
	return p
}

func (p iconPage) url(n int) string {
	return "/categories/icons?" + url.Values{
		"tab": {p.Tab}, "q": {p.Query}, "group": {p.Group}, "page": {strconv.Itoa(n)},
	}.Encode()
}

// listData is the categories page: the categories of Groups, filtered by Kind, all
// when empty, Query and Status.
type listData struct {
	Kind   domain.Kind
	Query  string
	Status string // active, the default, archived or all
	Groups []kindGroup
}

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
	// ParentColor is the icon color of Parent, which the icon follows while it has it.
	ParentColor string
	// Back is the list the form is opened from in the dialog, "" on its own page.
	Back string `form:"back"`
}

type categoryData struct {
	Category   domain.Category
	ParentName string
	Parents    []domain.Category
	Name       string `form:"name"`
	Parent     int64  `form:"parent"` // 0 keeps the parent
	Icon       iconForm
	// ParentColor is the icon color of Parent, see categoriesData.
	ParentColor string
	Back        string `form:"back"`        // see categoriesData
	ColorGroup  bool   `form:"color_group"` // see service.Categories.Update
	// Days are the first page of the category's operations, MoreURL the next one.
	Days    []kit.DayGroup
	MoreURL string
	// ActiveChildren are the unarchived cat2 of a cat1, which archiving it offers to
	// archive too.
	ActiveChildren int
}

type iconForm struct {
	Category int64           // 0 in the new category form
	Current  string          // the image hash of the custom icon it has
	Kind     domain.IconKind `form:"icon_kind"`
	Value    string          `form:"icon_value"` // the built-in icon name or the emoji
	Color    string          `form:"icon_color"`
}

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

func groupOptions(ctx context.Context, groups []icons.Group) []kit.SelectOption {
	options := make([]kit.SelectOption, 0, 1+len(groups))
	options = append(options, kit.SelectOption{Value: "", Label: kit.T(ctx, "All"), Empty: true})
	for _, g := range groups {
		options = append(options, kit.SelectOption{Value: g.Key, Label: cmp.Or(g.Labels[kit.Lang(ctx)], g.Labels["en"])})
	}
	return options
}
