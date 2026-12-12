package categories

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/pagination"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

type Handler struct {
	app *kit.App
}

func New(app *kit.App) *Handler {
	return &Handler{app: app}
}

func (h *Handler) Routes() map[string]kit.Handler {
	return map[string]kit.Handler{
		"GET /categories":               h.categories,
		"GET /categories/new":           h.newCategory,
		"GET /categories/{id}/icon":     h.iconImage,
		"GET /categories/icons":         h.iconOptions,
		"POST /categories":              h.createCategory,
		"GET /categories/{id}":          h.category,
		"POST /categories/{id}":         h.updateCategory,
		"POST /categories/{id}/archive": h.archiveCategory,
		"POST /categories/{id}/delete":  h.deleteCategory,
	}
}

const (
	_statusActive   = "active"
	_statusArchived = "archived"
)

func (h *Handler) renderCategories(
	w http.ResponseWriter,
	r *http.Request,
	user domain.User,
	title string,
	status int,
	d categoriesData,
	viewErr error,
) error {
	var err error
	if d.Categories, err = h.app.Svc.Categories.Tree(r.Context(), user.ID); err != nil {
		return err
	}
	// a cat2 is of the kind of its cat1; an unknown parent makes a cat1
	if i := slices.IndexFunc(d.Categories, func(c domain.Category) bool { return c.ID == d.Parent }); i >= 0 {
		d.Kind, d.ParentColor = d.Categories[i].Kind, d.Categories[i].Icon.Color
		// a new cat2 opens in the color of its cat1; a posted form has its icon kind
		if d.Icon.Kind == "" {
			d.Icon.Color = d.ParentColor
		}
	} else {
		d.Parent = 0
	}
	if _, err := domain.ParseKind(string(d.Kind)); err != nil {
		d.Kind = domain.KindExpense
	}
	page := newCategoryPage
	if inDialog(r) {
		page = newCategoryDialog
	}
	return kit.Render(h.app, w, r, status, page, kit.Page{User: &user, Nav: "settings", Title: title}, d,
		kit.Failure{Err: viewErr, Form: "category"})
}

func categoryNameError(name string) error {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return domain.NewError(errors.ErrInvalid, "required")
	case utf8.RuneCountInString(name) > domain.MaxTextLen:
		return domain.NewError(errors.ErrInvalid, "too long")
	case strings.Contains(name, domain.CategorySep):
		return domain.NewError(errors.ErrInvalid, "must not contain %q", domain.CategorySep)
	}
	return nil
}

func (h *Handler) categories(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	d := listData{Kind: domain.Kind(q.Get("kind")), Query: q.Get("q"), Status: q.Get("status")}
	if _, err := domain.ParseKind(string(d.Kind)); err != nil {
		d.Kind = ""
	}
	if d.Status != _statusActive && d.Status != _statusArchived {
		d.Status = ""
	}
	tree, err := h.app.Svc.Categories.Tree(r.Context(), user.ID)
	if err != nil {
		return err
	}
	// the categories named with the query and of the status, with the cat1 of a shown
	// cat2; a cat2 is named after its cat1, so the cat2s of a found cat1 show too
	query := strings.ToLower(strings.TrimSpace(d.Query))
	shown := func(c domain.Category, name string) bool {
		if d.Status != "" && c.Archived != (d.Status == _statusArchived) {
			return false
		}
		return strings.Contains(strings.ToLower(name), query)
	}
	for _, k := range domain.Kinds() {
		if d.Kind != "" && k != d.Kind {
			continue
		}
		g := kindGroup{Kind: k}
		for _, p := range domain.ByKind(tree, k) {
			var children []domain.Category
			for _, c := range p.Children {
				if shown(c, domain.FullName(p.Name, c.Name)) {
					children = append(children, c)
				}
			}
			if len(children) > 0 || shown(p, p.Name) {
				p.Children = children
				g.Categories = append(g.Categories, p)
			}
		}
		if len(g.Categories) > 0 {
			d.Groups = append(d.Groups, g)
		}
	}
	return kit.Render(h.app, w, r, http.StatusOK, categoriesPage,
		kit.Page{User: &user, Nav: "settings", Title: "Categories"}, d, kit.Failure{})
}

func (h *Handler) newCategory(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	d := categoriesData{Kind: domain.Kind(q.Get("kind"))}
	d.Parent, _ = strconv.ParseInt(q.Get("parent"), 10, 64) //nolint:errcheck // 0, a cat1, when not a number
	if inDialog(r) {
		d.Back = referer(r)
	}
	return h.renderCategories(w, r, user, "New category", http.StatusOK, d, nil)
}

func (h *Handler) createCategory(w http.ResponseWriter, r *http.Request, user domain.User) error {
	var d categoriesData
	image, err := h.decodeCategoryForm(r, &d, &d.Icon)
	if err != nil {
		return err
	}
	if err := categoryNameError(d.Name); err != nil {
		return h.renderCategories(
			w,
			r,
			user,
			"New category",
			http.StatusUnprocessableEntity,
			d,
			kit.FieldsError{"name": err},
		)
	}
	c, err := h.app.Svc.Categories.Create(r.Context(), user.ID, d.Parent, d.Kind, d.Name, d.Icon.input(image))
	if kit.IsUserError(err) {
		return h.renderCategories(w, r, user, "New category", http.StatusUnprocessableEntity, d, err)
	}
	if err != nil {
		return err
	}
	h.back(w, r, d.Back, "/categories?kind="+string(c.Kind))
	return nil
}

// A nil f shows the category's values in the form, otherwise f holds the values of a
// form post that failed with viewErr.
func (h *Handler) renderCategory(
	w http.ResponseWriter, r *http.Request, user domain.User, id int64, status int, f *categoryData, viewErr error,
) error {
	c, tree, err := h.app.Svc.Categories.Get(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	d := categoryData{Category: c, Name: c.Name, Parent: c.ParentID, Icon: iconFormOf(c)}
	if f != nil {
		d.Name, d.Parent, d.Back, d.ColorGroup = f.Name, f.Parent, f.Back, f.ColorGroup
		// the stored image stays when a new one failed
		d.Icon, d.Icon.Category, d.Icon.Current = f.Icon, c.ID, iconFormOf(c).Current
	}
	d.Parents, d.ParentName = domain.ParentChoices(tree, c)
	parent := cmp.Or(d.Parent, c.ParentID)
	if i := slices.IndexFunc(d.Parents, func(p domain.Category) bool { return p.ID == parent }); i >= 0 {
		d.ParentColor = d.Parents[i].Icon.Color
	}
	v := kit.Page{User: &user, Nav: "settings", Title: "%s", TitleArgs: []any{c.Name}}
	if inDialog(r) {
		if f == nil {
			d.Back = referer(r)
		}
		return kit.Render(h.app, w, r, status, categoryDialog, v, d, kit.Failure{Err: viewErr, Form: "category"})
	}
	// the first page of the operations; the operations list serves the next ones
	ctx := r.Context()
	filter := domain.Filter{CategoryIDs: []int64{c.ID}}
	// a page reloaded in place keeps the rows it had loaded
	n, _ := strconv.Atoi(r.Header.Get(kit.RowsHeader)) //nolint:errcheck // 0 when not reloaded
	ops, next, err := h.app.Svc.Operations.List(
		ctx, user.ID, filter, pagination.NewParams(domain.OpCursor{}, max(20, n)),
	)
	if err != nil {
		return err
	}
	accounts, err := h.app.Svc.Accounts.List(ctx, user.ID)
	if err != nil {
		return err
	}
	d.Days, d.Cats, d.AccByID = kit.GroupByDay(ops), domain.CategoriesByID(tree), domain.AccountsByID(accounts)
	if err := h.app.WholeLastDay(ctx, user.ID, filter, d.Days, next); err != nil {
		return err
	}
	if !next.IsZero() {
		d.MoreURL = fmt.Sprintf("/operations?cat=%d&cursor=%s", c.ID, url.QueryEscape(next.String()))
	}
	return kit.Render(h.app, w, r, status, categoryPage, v, d, kit.Failure{Err: viewErr, Form: "category"})
}

func (h *Handler) category(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	return h.renderCategory(w, r, user, id, http.StatusOK, nil, nil)
}

func (h *Handler) updateCategory(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	var f categoryData
	image, err := h.decodeCategoryForm(r, &f, &f.Icon)
	if err != nil {
		return err
	}
	if err := categoryNameError(f.Name); err != nil {
		return h.renderCategory(w, r, user, id, http.StatusUnprocessableEntity, &f, kit.FieldsError{"name": err})
	}
	err = h.app.Svc.Categories.Update(r.Context(), user.ID, id, f.Name, f.Parent, f.Icon.input(image), f.ColorGroup)
	if kit.IsUserError(err) {
		return h.renderCategory(w, r, user, id, http.StatusUnprocessableEntity, &f, err)
	}
	if err != nil {
		return err
	}
	h.back(w, r, f.Back, "/categories")
	return nil
}

// decodeCategoryForm parses the posted category form of r, multipart for the image of a
// custom icon, into v and its icon into icon, and returns the image chosen, nil when
// none is.
func (h *Handler) decodeCategoryForm(r *http.Request, v any, icon *iconForm) ([]byte, error) {
	// parsed here, since FormValue drops the error of a body over h.app.MaxUpload
	err := r.ParseMultipartForm(h.app.MaxUpload) //nolint:gosec // authed limits the body to h.app.MaxUpload
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, domain.NewError(errors.ErrInvalid, "the file is larger than %d MB", h.app.MaxUpload>>20)
	}
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return nil, domain.NewError(errors.ErrInvalid, "invalid form")
	}
	if err := h.app.DecodeForm(r, v); err != nil {
		return nil, err
	}
	if err := h.app.DecodeForm(r, icon); err != nil {
		return nil, err
	}
	f, _, err := r.FormFile("icon_image")
	if errors.Is(err, http.ErrMissingFile) || errors.Is(err, http.ErrNotMultipart) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("icon image: %w: %w", err, errors.ErrInvalid)
	}
	defer f.Close()
	// one byte over the limit is enough for the service to reject it
	b, err := io.ReadAll(io.LimitReader(f, domain.MaxIconImage+1))
	if err != nil {
		return nil, fmt.Errorf("read icon image: %w", err)
	}
	return b, nil
}

// iconImage serves the image of the custom icon of a category. Its URL changes with
// the image, so browsers keep it for good.
// iconOptions is a page of the icon picker, see iconPage. The picked icon comes as the
// hidden inputs of the form, icon_kind and icon_value.
func (h *Handler) iconOptions(w http.ResponseWriter, r *http.Request, _ domain.User) error {
	q := r.URL.Query()
	p := iconPage{Tab: q.Get("tab"), Query: q.Get("q"), Group: q.Get("group")}
	p.Page, _ = strconv.Atoi(q.Get("page")) //nolint:errcheck // the first page when not a number
	kind := domain.IconBuiltin
	if p.Tab == "emojis" {
		kind = domain.IconEmoji
	} else {
		p.Tab = "icons"
	}
	if domain.IconKind(q.Get("icon_kind")) == kind {
		p.Picked = q.Get("icon_value")
	}
	p.load()
	return kit.Render(h.app, w, r, http.StatusOK, iconOptionsPage, kit.Page{}, p, kit.Failure{})
}

func (h *Handler) iconImage(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	img, err := h.app.Svc.Categories.IconImage(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", img.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	if _, err := w.Write(img.Data); err != nil {
		h.app.Log.DebugContext(r.Context(), "write response", slog.Any("error", err))
	}
	return nil
}

func (h *Handler) archiveCategory(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := r.ParseForm(); err != nil {
		return domain.NewError(errors.ErrInvalid, "invalid form")
	}
	if err := h.app.Svc.Categories.Archive(r.Context(), user.ID, id, r.PostFormValue("archived") == "1"); err != nil {
		return err
	}
	h.back(w, r, r.PostFormValue("back"), "/categories/"+r.PathValue("id"))
	return nil
}

func (h *Handler) deleteCategory(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := r.ParseForm(); err != nil {
		return domain.NewError(errors.ErrInvalid, "invalid form")
	}
	if err := h.app.Svc.Categories.Delete(r.Context(), user.ID, id); err != nil {
		return err
	}
	h.back(w, r, r.PostFormValue("back"), "/categories")
	return nil
}

// inDialog tells a request for the form of a category in the dialog of the layout,
// opened from the list, from one for its page.
func inDialog(r *http.Request) bool {
	return strings.HasSuffix(r.Header.Get("HX-Target"), "#op-dialog")
}

// referer is the page a request is sent from, the list a dialog is opened from.
func referer(r *http.Request) string {
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host {
		return ref.RequestURI()
	}
	return ""
}

// back reloads the main of page back, the list a category form in the dialog is on,
// in place, as operations do: the dialog closes and the list keeps its scroll. A form
// on its own page, without back, goes to page instead.
func (h *Handler) back(w http.ResponseWriter, r *http.Request, back, page string) {
	if back == "" || !kit.IsHTMX(r) || !strings.HasPrefix(back, "/") ||
		strings.HasPrefix(back, "//") || strings.HasPrefix(back, "/\\") {
		kit.Redirect(w, r, page)
		return
	}
	loc, err := json.Marshal(map[string]string{
		"path": back, "target": "#main", "select": "#main", "swap": "outerSync", "push": "false",
	})
	if err != nil {
		kit.Redirect(w, r, page)
		return
	}
	w.Header().Set("HX-Location", string(loc))
	w.WriteHeader(http.StatusOK)
}
