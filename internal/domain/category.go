package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/icons"
)

type Kind string

const (
	KindExpense Kind = "expense"
	KindIncome  Kind = "income"
)

// CategorySep joins cat1 and cat2 in display names, so names must not contain it.
const CategorySep = " / "

func Kinds() []Kind {
	return []Kind{KindExpense, KindIncome}
}

func ParseKind(s string) (Kind, error) {
	k := Kind(s)
	if !slices.Contains(Kinds(), k) {
		return "", NewError(errors.ErrInvalid, "kind: must be expense or income")
	}
	return k, nil
}

// Category is a cat1 (ParentID == 0) or a cat2 under a cat1. Operations may
// use either level.
type Category struct {
	ID       int64
	ParentID int64
	Kind     Kind
	Name     string
	Archived bool
	Icon     Icon
	// Children is filled for cat1 by NewTree.
	Children []Category
}

func (c Category) IsPickable(selected ...int64) bool {
	return !c.Archived || slices.Contains(selected, c.ID)
}

// IsParent reports whether the category is a cat1, one other categories may be
// nested in.
func (c Category) IsParent() bool {
	return c.ParentID == 0
}

// FullName returns "cat1 / cat2" for a cat2 and the name for a cat1.
func FullName(parent, child string) string {
	if child == "" {
		return parent
	}
	return parent + CategorySep + child
}

// NewCategory validates a new cat1 of kind, or a cat2 under parent, which takes the
// parent kind.
func NewCategory(parent *Category, kind Kind, name string) (Category, error) {
	name, err := categoryName(name)
	if err != nil {
		return Category{}, err
	}
	c := Category{Name: name, Kind: kind}
	if parent != nil {
		if !parent.IsParent() {
			return Category{}, NewError(errors.ErrInvalid, "parent: categories can be nested only one level deep")
		}
		c.ParentID, c.Kind = parent.ID, parent.Kind
	}
	if _, err := ParseKind(string(c.Kind)); err != nil {
		return Category{}, err
	}
	return c, nil
}

// Edit renames the category and, for a cat2, moves it under parent when it is not nil.
func (c Category) Edit(name string, parent *Category) (Category, error) {
	name, err := categoryName(name)
	if err != nil {
		return Category{}, err
	}
	c.Name = name
	if parent == nil {
		return c, nil
	}
	if c.IsParent() {
		return Category{}, NewError(
			errors.ErrInvalid,
			"only a category inside another category can be moved",
		)
	}
	if !parent.IsParent() || parent.Kind != c.Kind {
		return Category{}, NewError(
			errors.ErrInvalid,
			"parent must be an %s category that is not inside another category",
			Msg(c.Kind),
		)
	}
	c.ParentID = parent.ID
	return c, nil
}

// CheckDelete fails with errors.ErrConflict when the category has children or is used
// by operations or rules.
func (c Category) CheckDelete(children, ops, rules int64) error {
	if children > 0 {
		return NewError(errors.ErrConflict, "category contains %d other categories", children)
	}
	if ops > 0 {
		return NewError(errors.ErrConflict, "category is used by %d operations, archive it instead", ops)
	}
	if rules > 0 {
		return NewError(errors.ErrConflict, "category is used by %d rules", rules)
	}
	return nil
}

// NewTree turns a flat list into cat1 with their cat2 children, keeping the order.
func NewTree(cats []Category) []Category {
	children := make(map[int64][]Category)
	for _, c := range cats {
		if !c.IsParent() {
			children[c.ParentID] = append(children[c.ParentID], c)
		}
	}
	var roots []Category
	for _, c := range cats {
		if c.IsParent() {
			c.Children = children[c.ID]
			roots = append(roots, c)
		}
	}
	return roots
}

// ByKind returns the cat1 of kind.
func ByKind(tree []Category, kind Kind) []Category {
	out := make([]Category, 0, len(tree))
	for _, c := range tree {
		if c.Kind == kind {
			out = append(out, c)
		}
	}
	return out
}

// CategoryNames maps every category id to its display name ("cat1 / cat2" for cat2).
func CategoryNames(tree []Category) map[int64]string {
	names := make(map[int64]string, len(tree))
	for _, c1 := range tree {
		names[c1.ID] = c1.Name
		for _, c2 := range c1.Children {
			names[c2.ID] = FullName(c1.Name, c2.Name)
		}
	}
	return names
}

// CategoriesByID maps every category id of tree to the category, a cat1 without its
// children.
func CategoriesByID(tree []Category) map[int64]Category {
	cats := make(map[int64]Category, len(tree))
	for _, c1 := range tree {
		for _, c2 := range c1.Children {
			cats[c2.ID] = c2
		}
		c1.Children = nil
		cats[c1.ID] = c1
	}
	return cats
}

// ParentChoices returns the cat1 a cat2 c can move under, without their children, and
// the name of its current parent. Both are empty for a cat1.
func ParentChoices(tree []Category, c Category) ([]Category, string) {
	if c.IsParent() {
		return nil, ""
	}
	cats := ByKind(tree, c.Kind)
	parents := make([]Category, len(cats))
	var name string
	for i, p := range cats {
		if p.ID == c.ParentID {
			name = p.Name
		}
		p.Children = nil
		parents[i] = p
	}
	return parents, name
}

func categoryName(s string) (string, error) {
	name := strings.TrimSpace(s)
	if name == "" {
		return "", NewError(errors.ErrInvalid, "name: required")
	}
	if utf8.RuneCountInString(name) > MaxTextLen {
		return "", NewError(errors.ErrInvalid, "name: too long")
	}
	if strings.Contains(name, CategorySep) {
		return "", NewError(errors.ErrInvalid, "name: must not contain %q", CategorySep)
	}
	return name, nil
}

type IconKind string

const (
	// IconBuiltin is a built-in icon, named in package icons, drawn in its color.
	IconBuiltin IconKind = "builtin"
	IconEmoji   IconKind = "emoji"
	// IconCustom is an image the user uploaded.
	IconCustom IconKind = "custom"
)

// IconColors returns the colors offered for a built-in icon; any other one may be picked.
func IconColors() []string {
	return []string{
		"#6b7280", "#ef4444", "#f97316", "#f59e0b", "#84cc16", "#22c55e",
		"#14b8a6", "#0ea5e9", "#3b82f6", "#8b5cf6", "#d946ef", "#ec4899",
	}
}

// MaxIconImage limits the size of an uploaded icon image, in bytes: enough for an icon,
// which the icon picker shrinks to 128 pixels before upload.
const MaxIconImage = 32 << 10

// Icon is the icon of a category, none when Kind is empty. Value is the icon name of a
// built-in one, the emoji, or a hash of the image of a custom one, which changes with
// it. Color is the "#rrggbb" of a built-in one, empty for muted gray.
type Icon struct {
	Kind  IconKind
	Value string
	Color string
}

// DefaultIcon is the icon shown for a category without one, a built-in icon like any
// other, so it takes a color.
func DefaultIcon() Icon {
	return Icon{Kind: IconBuiltin, Value: icons.Default}
}

// IsDefault reports whether i is the default icon without a color, which no icon shows.
func (i Icon) IsDefault() bool {
	return i == DefaultIcon()
}

type IconImage struct {
	ContentType string
	Data        []byte
}

// IconInput is an icon as a form or the API sets it: an empty Kind removes the icon,
// Image is the image of a custom one, nil to keep the one it has.
type IconInput struct {
	Kind  IconKind
	Value string
	Color string
	Image []byte
}

// NewIcon validates in, replacing the icon current. An icon is optional: in of a kind
// without its value, a built-in icon or an emoji, or a custom one without an image when
// current has none, is no icon. The image is returned when in brings a new one to store.
func NewIcon(in IconInput, current Icon) (Icon, *IconImage, error) {
	switch in.Kind {
	case "":
		return Icon{}, nil, nil
	case IconBuiltin:
		if in.Value == "" {
			return Icon{}, nil, nil
		}
		if !icons.Has(in.Value) {
			return Icon{}, nil, NewError(errors.ErrInvalid, "icon: unknown icon %q", in.Value)
		}
		color := strings.ToLower(strings.TrimSpace(in.Color))
		if color != "" && !isHexColor(color) {
			return Icon{}, nil, NewError(errors.ErrInvalid, "icon color: must be like #3b82f6")
		}
		icon := Icon{Kind: IconBuiltin, Value: in.Value, Color: color}
		if icon.IsDefault() {
			return Icon{}, nil, nil
		}
		return icon, nil, nil
	case IconEmoji:
		emoji := strings.TrimSpace(in.Value)
		if emoji == "" {
			return Icon{}, nil, nil
		}
		if !icons.HasEmoji(emoji) {
			return Icon{}, nil, NewError(errors.ErrInvalid, "emoji: must be one emoji")
		}
		return Icon{Kind: IconEmoji, Value: emoji}, nil, nil
	case IconCustom:
		if len(in.Image) == 0 {
			if current.Kind != IconCustom {
				return Icon{}, nil, nil
			}
			return current, nil, nil
		}
		if len(in.Image) > MaxIconImage {
			return Icon{}, nil, NewError(errors.ErrInvalid, "image: larger than %d KB", MaxIconImage>>10)
		}
		ct := http.DetectContentType(in.Image)
		if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp", "image/gif"}, ct) {
			return Icon{}, nil, NewError(errors.ErrInvalid, "image: must be PNG, JPEG, WebP or GIF")
		}
		sum := sha256.Sum256(in.Image)
		return Icon{Kind: IconCustom, Value: hex.EncodeToString(sum[:6])},
			&IconImage{ContentType: ct, Data: in.Image}, nil
	default:
		return Icon{}, nil, NewError(errors.ErrInvalid, "icon: kind must be builtin, emoji or custom")
	}
}

// isHexColor reports whether s is a lowercase "#rrggbb".
func isHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
