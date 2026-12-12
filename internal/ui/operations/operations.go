package operations

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/pagination"
	"github.com/ysomad/gigafin/internal/timex"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

type Handler struct{ app *kit.App }

func New(app *kit.App) *Handler { return &Handler{app: app} }

func (h *Handler) Routes() map[string]kit.Handler {
	return map[string]kit.Handler{
		"GET /operations":               h.operations,
		"GET /operations/filter":        h.filter,
		"GET /operations/new":           h.newOperation,
		"GET /operations/batch":         h.batchOperations,
		"POST /operations/batch":        h.updateOperations,
		"GET /operations/split":         h.operationSplit,
		"POST /operations":              h.createOperation,
		"POST /operations/fill":         h.fillOperation,
		"POST /operations/rules":        h.categorizeOperations,
		"POST /operations/sync":         h.syncBanks,
		"GET /operations/{id}/edit":     h.editOperation,
		"POST /operations/{id}":         h.updateOperation,
		"POST /operations/{id}/delete":  h.deleteOperation,
		"GET /operations/{id}/split":    h.splitOperationPage,
		"POST /operations/{id}/split":   h.splitOperation,
		"POST /operations/{id}/unsplit": h.unsplitOperation,
	}
}

func (h *Handler) operations(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	f, err := h.app.FilterFromQuery(q)
	if err != nil {
		return err
	}
	var after domain.OpCursor
	if c := q.Get("cursor"); c != "" {
		if after, err = domain.ParseOpCursor(c); err != nil {
			return domain.NewError(errors.ErrInvalid, "invalid page link")
		}
	}
	// a list reloaded in place keeps the rows it had loaded
	n, _ := strconv.Atoi(r.Header.Get(kit.RowsHeader)) //nolint:errcheck // 0 when not reloaded
	p := pagination.NewParams(after, max(20, n))
	ops, next, err := h.app.Svc.Operations.List(r.Context(), user.ID, f, p)
	if err != nil {
		return err
	}
	days := kit.GroupByDay(ops)
	if f.Sort.ByAmount() && len(ops) > 0 {
		// an order by amount runs days apart, so the rows are listed with their dates
		days = []kit.DayGroup{{Ops: ops}}
	}
	if len(days) > 0 && !p.After.IsZero() && days[0].Date.Equal(p.After.Date) {
		days[0].Continued = true
	}
	if err := h.app.WholeLastDay(r.Context(), user.ID, f, days, next); err != nil {
		return err
	}
	d := opList{
		Days:        days,
		Filter:      f,
		Filtered:    f.IsFiltered(),
		FilterCount: f.Count(),
		Changed:     -1,
		Select:      q.Get("select") == "1",
	}
	// negative counts are not shown
	if n, err := strconv.Atoi(q.Get("changed")); err == nil {
		d.Changed = n
	}
	run := r.URL.Query()
	run.Del("cursor")
	run.Del("changed")
	run.Del("select")
	d.RunURL = "/operations/rules?" + run.Encode()
	d.DoneURL = strings.TrimSuffix("/operations?"+run.Encode(), "?")
	run.Set("select", "1")
	d.SelectURL = "/operations?" + run.Encode()
	reset := url.Values{}
	if f.Sort != "" {
		reset.Set("sort", string(f.Sort))
	}
	if d.Select {
		reset.Set("select", "1")
	}
	d.ResetURL = strings.TrimSuffix("/operations?"+reset.Encode(), "?")
	if !next.IsZero() {
		q.Set("cursor", next.String())
		d.MoreURL = "/operations?" + q.Encode()
	}
	if !p.After.IsZero() && kit.IsHTMX(r) {
		return h.app.Fragment(w, r, http.StatusOK, kit.OpRows(d.Days, d.MoreURL, d.Select))
	}
	if err := h.loadBanks(r, user, &d); err != nil {
		return err
	}
	return kit.Render(
		h.app,
		w,
		r,
		http.StatusOK,
		listPage,
		kit.Page{User: &user, Nav: "operations", Title: "Operations"},
		d,
		kit.Failure{},
	)
}

// filter answers the filter dialog, opened or of a type picked, with its fields.
func (h *Handler) filter(w http.ResponseWriter, r *http.Request, user domain.User) error {
	f, err := h.app.FilterFromQuery(r.URL.Query())
	if err != nil {
		return err
	}
	d := opList{Filter: f}
	if d.Accounts, err = h.app.Svc.Accounts.List(r.Context(), user.ID); err != nil {
		return err
	}
	if d.Categories, err = h.app.Svc.Categories.Tree(r.Context(), user.ID); err != nil {
		return err
	}
	if d.Tags, err = h.app.Svc.Operations.Tags(r.Context(), user.ID); err != nil {
		return err
	}
	return h.app.Fragment(w, r, http.StatusOK, filterFields(d))
}

// loadBanks sets in d whether the user syncs a bank and the bank accounts whose
// balance differs from their accounts, which it sets in d.AccByID.
func (h *Handler) loadBanks(r *http.Request, user domain.User, d *opList) error {
	st, err := h.app.Svc.Banks.State(r.Context(), user.ID)
	if err != nil {
		return err
	}
	d.BankSync = slices.ContainsFunc(st.Connections, domain.BankConnection.IsConnected)
	d.SyncDue = st.SyncDue
	d.AccByID = st.Linked
	for _, t := range st.Accounts {
		// a failed sync leaves the synced period as it was, so it dates the last successful one
		if t.SyncedUntil.After(d.BankSyncAt) {
			d.BankSyncAt = t.SyncedUntil
		}
		if t.IsMismatched(st.Linked[t.AccountID]) {
			d.Mismatched = append(d.Mismatched, t)
		}
	}
	return nil
}

func (h *Handler) syncBanks(w http.ResponseWriter, r *http.Request, user domain.User) error {
	ctx := r.Context()
	res, err := h.app.Svc.Banks.SyncAll(ctx, user.ID, user.Location(), true /* force */)
	if err != nil {
		// a failing bank is not a fault of this server; the alert names it
		h.app.Log.WarnContext(ctx, "sync banks", slog.Any("error", err))
		h.app.SetAlert(w, kit.SyncNotice(ctx, res))
	} else {
		h.app.SetNotice(w, kit.SyncNotice(ctx, res))
	}
	kit.Redirect(w, r, "/operations")
	return nil
}

func (h *Handler) fillForm(r *http.Request, user domain.User, f *opForm) error {
	accounts, err := h.app.Svc.Accounts.List(r.Context(), user.ID)
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if a.IsPickable(f.AccountID, f.ToAccountID) {
			f.Accounts = append(f.Accounts, a)
		}
	}
	if f.AllTags, err = h.app.Svc.Operations.Tags(r.Context(), user.ID); err != nil {
		return err
	}
	if kind, ok := f.Type.Kind(); ok {
		tree, err := h.app.Svc.Categories.Tree(r.Context(), user.ID)
		if err != nil {
			return err
		}
		f.Categories = domain.ByKind(tree, kind)
		if f.ID != 0 && f.OriginID != 0 {
			if f.SplitParts, err = h.app.Svc.Operations.SplitParts(r.Context(), user.ID, f.OriginID, f.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *Handler) renderForm(
	w http.ResponseWriter, r *http.Request, user domain.User, status int, f opForm, viewErr error,
) error {
	if err := h.fillForm(r, user, &f); err != nil {
		return err
	}
	v := kit.Page{User: &user, Nav: "operations", Title: "New " + string(f.Type)}
	if f.ID != 0 {
		v.Title, v.TitleArgs = "Operation #%d", []any{f.ID}
	}
	page := formPage
	// an operation opened from a list, or added there, is in the dialog of the layout,
	// which htmx requests the form for alone
	if strings.HasSuffix(r.Header.Get("HX-Target"), "#op-dialog") {
		page = formDialog
	}
	return kit.Render(h.app, w, r, status, page, v, f,
		kit.Failure{Err: viewErr, Form: "operation"})
}

func (h *Handler) newOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	typ, err := domain.ParseOpType(q.Get("type"))
	if err != nil {
		typ = domain.OpExpense
	}
	// switching the type of the form keeps what was typed, sent in the query
	var f opForm
	if err := h.app.Decoder.Decode(&f, q); err != nil {
		return domain.NewError(errors.ErrInvalid, "invalid form")
	}
	f.Type = typ
	// only an adjustment is signed, as the one of a balance that differs from the bank's
	if typ != domain.OpAdjustment {
		f.Amount = strings.TrimPrefix(strings.TrimSpace(f.Amount), "-")
	}
	if f.Date == "" {
		now := time.Now().In(user.Location())
		f.Date, f.Time = timex.FormatDate(now), now.Format("15:04")
	}
	// saving reloads the page the form was opened on, kept as the type is switched
	if ref, err := url.Parse(r.Referer()); err == nil && f.Back == "" && ref.Host == r.Host &&
		ref.Path != "/operations/new" {
		f.Back = ref.RequestURI()
	}
	return h.renderForm(w, r, user, http.StatusOK, f, nil)
}

func (h *Handler) operationSplit(w http.ResponseWriter, r *http.Request, user domain.User) error {
	kind, err := domain.ParseKind(r.URL.Query().Get("type"))
	if err != nil {
		return err
	}
	tree, err := h.app.Svc.Categories.Tree(r.Context(), user.ID)
	if err != nil {
		return err
	}
	return h.app.Fragment(w, r, http.StatusOK, splitRow(domain.ByKind(tree, kind), splitPart{}, false, true, 0, nil))
}

// parseOpForm reads the form into both the raw form, for re-rendering, and the
// domain input, and returns the errors of its invalid inputs.
//
//nolint:cyclop // every input of the form is checked here, so the checks stay together
func (h *Handler) parseOpForm(r *http.Request) (opForm, domain.OperationInput, kit.FieldsError, error) {
	var f opForm
	if err := h.app.DecodeForm(r, &f); err != nil {
		return f, domain.OperationInput{}, nil, err
	}

	errs := kit.FieldsError{}
	in := domain.OperationInput{
		Type:        f.Type,
		AccountID:   f.AccountID,
		ToAccountID: f.ToAccountID,
		CategoryID:  f.CategoryID,
		Time:        strings.TrimSpace(f.Time),
		Payee:       strings.TrimSpace(f.Payee),
		Note:        strings.TrimSpace(f.Note),
		Tags:        strings.Split(f.Tags, ","),
	}
	if in.AccountID == 0 {
		errs["account"] = domain.NewError(errors.ErrInvalid, "required")
	}
	switch {
	case f.Type == domain.OpTransfer && in.ToAccountID == 0:
		errs["to_account"] = domain.NewError(errors.ErrInvalid, "required")
	case f.Type == domain.OpTransfer && in.ToAccountID == in.AccountID:
		errs["to_account"] = domain.NewError(errors.ErrInvalid, "must differ from the source account")
	}
	var err error
	switch in.Amount, err = money.Parse(f.Amount); {
	case strings.TrimSpace(f.Amount) == "":
		errs["amount"] = domain.NewError(errors.ErrInvalid, "required")
	case err != nil:
		errs["amount"] = domain.NewError(errors.ErrInvalid, "enter a number")
	default:
		if err := f.Type.CheckAmount(in.Amount); err != nil {
			errs["amount"] = err
		}
	}
	switch in.Date, err = timex.ParseDate(f.Date); {
	case f.Date == "":
		errs["date"] = domain.NewError(errors.ErrInvalid, "required")
	case err != nil:
		errs["date"] = domain.NewError(errors.ErrInvalid, "must be YYYY-MM-DD")
	}
	if in.Time != "" {
		if _, err := timex.ParseClock(in.Time); err != nil {
			errs["date"] = domain.NewError(errors.ErrInvalid, "time must be HH:MM")
		}
	}
	if utf8.RuneCountInString(in.Payee) > domain.MaxTextLen {
		errs["payee"] = domain.NewError(errors.ErrInvalid, "too long")
	}
	if utf8.RuneCountInString(in.Note) > domain.MaxTextLen {
		errs["note"] = domain.NewError(errors.ErrInvalid, "too long")
	}
	var tags int
	for _, t := range in.Tags {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		tags++
		if utf8.RuneCountInString(t) > domain.MaxTagLen {
			errs["tags"] = domain.NewError(errors.ErrInvalid, "%q: longer than %d characters", t, domain.MaxTagLen)
		}
	}
	if tags > domain.MaxTags {
		errs["tags"] = domain.NewError(errors.ErrInvalid, "at most %d", domain.MaxTags)
	}
	return f, in, errs, nil
}

func (h *Handler) createOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	f, in, errs, err := h.parseOpForm(r)
	if err != nil {
		return err
	}
	if len(errs) > 0 {
		return h.renderForm(w, r, user, http.StatusUnprocessableEntity, f, errs)
	}
	_, err = h.app.Svc.Operations.Create(r.Context(), user.ID, in)
	if kit.IsUserError(err) {
		return h.renderForm(w, r, user, http.StatusUnprocessableEntity, f, err)
	}
	if err != nil {
		return err
	}
	if strings.HasSuffix(r.Header.Get("HX-Target"), "#op-dialog") {
		h.back(w, r, f.Back)
		return nil
	}
	kit.Redirect(w, r, "/operations")
	return nil
}

func (h *Handler) editOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	op, err := h.app.Svc.Operations.Get(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	f := opForm{
		ID:          op.ID,
		ImportID:    op.ImportID,
		OriginID:    op.OriginID,
		Type:        op.Type,
		AccountID:   op.AccountID,
		ToAccountID: op.ToAccountID,
		CategoryID:  op.CategoryID,
		Amount:      op.Amount.Fixed(op.Currency),
		Date:        timex.FormatDate(op.Date),
		Time:        op.Time,
		Payee:       op.Payee,
		Note:        op.Note,
		Tags:        strings.Join(op.Tags, ", "),
		SourcePayee: op.SourcePayee,
		Back:        "/operations",
	}
	// the list the edit was opened from, not a page of the operation itself, such as its
	// split
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host &&
		!strings.HasPrefix(ref.Path+"/", "/operations/"+r.PathValue("id")+"/") {
		f.Back = ref.RequestURI()
	}
	// switching the type keeps what was typed, sent in the query with the type switched
	// from; a part of a split keeps its type
	q := r.URL.Query()
	typ, err := domain.ParseOpType(q.Get("type"))
	if err != nil || op.IsSplit() {
		return h.renderForm(w, r, user, http.StatusOK, f, nil)
	}
	from, err := domain.ParseOpType(q.Get("from"))
	if err != nil {
		from = op.Type
	}
	if err := h.app.Decoder.Decode(&f, q); err != nil {
		return domain.NewError(errors.ErrInvalid, "invalid form")
	}
	f.ID, f.ImportID, f.OriginID = op.ID, op.ImportID, op.OriginID
	f.switchType(op, from, typ)
	return h.renderForm(w, r, user, http.StatusOK, f, nil)
}

func (h *Handler) splitOperationPage(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	return h.renderSplit(w, r, user, id, http.StatusOK, nil, nil)
}

// renderSplit renders the split page of expense or income id with parts and splitErr,
// or the operation as the first part when parts is empty.
func (h *Handler) renderSplit(
	w http.ResponseWriter, r *http.Request, user domain.User, id int64, status int, parts []splitPart, splitErr error,
) error {
	op, err := h.app.Svc.Operations.Get(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	kind, ok := op.Type.Kind()
	if !ok {
		return errors.ErrNotFound
	}
	tree, err := h.app.Svc.Categories.Tree(r.Context(), user.ID)
	if err != nil {
		return err
	}
	amount := op.Amount.Fixed(op.Currency)
	if len(parts) == 0 {
		parts = []splitPart{{CategoryID: op.CategoryID, Amount: amount}}
	}
	// a split needs a second part, kept when the form posted without one
	if len(parts) == 1 {
		parts = append(parts, splitPart{})
	}
	d := opSplit{
		Op:         op,
		Amount:     amount,
		Parts:      parts,
		Categories: domain.ByKind(tree, kind),
	}
	page := splitPage
	// opened from the edit dialog, the split replaces it there, returning to the page
	// the dialog is on
	if r.Header.Get("HX-Request-Type") == "partial" {
		page = splitDialog
		if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host {
			d.Back = ref.RequestURI()
		}
	}
	return kit.Render(h.app, w, r, status, page, kit.Page{User: &user, Nav: "operations", Title: "Split"}, d,
		kit.Failure{Err: splitErr, Form: "split"})
}

func (h *Handler) splitOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	// part rows are added client-side, so they come as parallel lists
	var in struct {
		Categories []int64  `form:"split_category"` // 0 is uncategorized
		Amounts    []string `form:"split_amount"`
		Notes      []string `form:"split_note"`
	}
	if err := h.app.DecodeForm(r, &in); err != nil {
		return err
	}
	if len(in.Amounts) != len(in.Categories) || len(in.Notes) != len(in.Categories) {
		return domain.NewError(errors.ErrInvalid, "split parts do not match")
	}
	var rows []splitPart
	for i, cat := range in.Categories {
		row := splitPart{CategoryID: cat, Amount: in.Amounts[i], Note: in.Notes[i]}
		if row.CategoryID == 0 && row.Amount == "" && row.Note == "" {
			continue
		}
		rows = append(rows, row)
	}
	errs := kit.FieldsError{}
	parts := make([]domain.SplitPart, len(rows))
	for i, row := range rows {
		// keys index the rows as re-rendered, which drops the empty ones
		n := "[" + strconv.Itoa(i) + "]"
		switch d, err := money.Parse(row.Amount); {
		case err != nil:
			errs["split_amount"+n] = domain.NewError(errors.ErrInvalid, "enter a number")
		case !d.IsPositive():
			errs["split_amount"+n] = domain.NewError(errors.ErrInvalid, "must be positive")
		default:
			parts[i].Amount = d
		}
		if utf8.RuneCountInString(strings.TrimSpace(row.Note)) > domain.MaxTextLen {
			errs["split_note"+n] = domain.NewError(errors.ErrInvalid, "too long")
		}
		parts[i].CategoryID, parts[i].Note = row.CategoryID, row.Note
	}
	if len(errs) > 0 {
		return h.renderSplit(w, r, user, id, http.StatusUnprocessableEntity, rows, errs)
	}
	_, err = h.app.Svc.Operations.Split(r.Context(), user.ID, id, parts)
	if kit.IsUserError(err) {
		return h.renderSplit(w, r, user, id, http.StatusUnprocessableEntity, rows, err)
	}
	if err != nil {
		return err
	}
	h.back(w, r, r.PostFormValue("back"))
	return nil
}

func (h *Handler) updateOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	f, in, errs, err := h.parseOpForm(r)
	if err != nil {
		return err
	}
	f.ID = id
	if len(errs) > 0 {
		return h.renderForm(w, r, user, http.StatusUnprocessableEntity, f, errs)
	}
	_, err = h.app.Svc.Operations.Update(r.Context(), user.ID, id, in)
	if kit.IsUserError(err) {
		return h.renderForm(w, r, user, http.StatusUnprocessableEntity, f, err)
	}
	if err != nil {
		return err
	}
	h.back(w, r, f.Back)
	return nil
}

// batchOperations answers the form editing the operations checked in the list together.
func (h *Handler) batchOperations(w http.ResponseWriter, r *http.Request, user domain.User) error {
	var f batchForm
	if err := h.app.Decoder.Decode(&f, r.URL.Query()); err != nil {
		return domain.NewError(errors.ErrInvalid, "invalid form")
	}
	if len(f.IDs) == 0 {
		return domain.NewError(errors.ErrInvalid, "operations: none selected")
	}
	// saving returns to the list the operations were selected on, out of the select mode
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host && ref.Path == "/operations" {
		q := ref.Query()
		q.Del("select")
		q.Del("cursor")
		q.Del("changed")
		f.Back = strings.TrimSuffix("/operations?"+q.Encode(), "?")
	}
	return h.renderBatch(w, r, user, http.StatusOK, f, nil)
}

func (h *Handler) renderBatch(
	w http.ResponseWriter, r *http.Request, user domain.User, status int, f batchForm, viewErr error,
) error {
	var err error
	if f.Categories, err = h.app.Svc.Categories.Tree(r.Context(), user.ID); err != nil {
		return err
	}
	if f.AllTags, err = h.app.Svc.Operations.Tags(r.Context(), user.ID); err != nil {
		return err
	}
	v := kit.Page{User: &user, Nav: "operations", Title: "Edit %d operations", TitleArgs: []any{len(f.IDs)}}
	return kit.Render(h.app, w, r, status, batchDialog, v, f, kit.Failure{Err: viewErr, Form: "batch"})
}

func (h *Handler) updateOperations(w http.ResponseWriter, r *http.Request, user domain.User) error {
	var f batchForm
	if err := h.app.DecodeForm(r, &f); err != nil {
		return err
	}
	ch := domain.OpChange{
		Payee:      f.Payee,
		Note:       f.Note,
		AddTags:    strings.Split(f.AddTags, ","),
		RemoveTags: strings.Split(f.RemoveTags, ","),
	}
	if f.CategoryID != "" {
		id, err := strconv.ParseInt(f.CategoryID, 10, 64)
		if err != nil {
			return domain.NewError(errors.ErrInvalid, "invalid form")
		}
		ch.CategoryID = &id
	}
	n, err := h.app.Svc.Operations.UpdateMany(r.Context(), user.ID, f.IDs, ch)
	if kit.IsUserError(err) {
		return h.renderBatch(w, r, user, http.StatusUnprocessableEntity, f, err)
	}
	if err != nil {
		return err
	}
	h.app.SetNotice(w, kit.T(r.Context(), "Changed %d operations.", n))
	h.back(w, r, f.Back)
	return nil
}

func (h *Handler) deleteOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := r.ParseForm(); err != nil {
		return domain.NewError(errors.ErrInvalid, "invalid form")
	}
	if err := h.app.Svc.Operations.Delete(r.Context(), user.ID, id); err != nil {
		return err
	}
	h.back(w, r, r.PostFormValue("back"))
	return nil
}

// back returns to the page back, the operations list by default, after an operation is
// saved or deleted. From the dialog of the layout it reloads the main of the page, which
// closes the dialog, in place: with the rows the page has loaded, so the operation is
// shown in its day and the page keeps its scroll.
func (h *Handler) back(w http.ResponseWriter, r *http.Request, back string) {
	back = cmp.Or(back, "/operations")
	if r.Header.Get("HX-Request-Type") != "partial" || !strings.HasPrefix(back, "/") ||
		strings.HasPrefix(back, "//") || strings.HasPrefix(back, "/\\") {
		kit.Redirect(w, r, back)
		return
	}
	loc, err := json.Marshal(map[string]any{
		"path":    back,
		"target":  "#main",
		"select":  "#main",
		"swap":    "outerSync",
		"push":    "false",
		"headers": map[string]string{kit.RowsHeader: r.PostFormValue("rows")},
	})
	if err != nil {
		kit.Redirect(w, r, back)
		return
	}
	w.Header().Set("HX-Location", string(loc))
	w.WriteHeader(http.StatusOK)
}

// unsplitOperation merges the split operation id is a part of and opens the merged
// operation, or from the edit dialog returns to the page the dialog is on.
func (h *Handler) unsplitOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	op, err := h.app.Svc.Operations.Unsplit(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	if r.Header.Get("HX-Request-Type") == "partial" {
		h.back(w, r, r.PostFormValue("back"))
		return nil
	}
	kit.Redirect(w, r, fmt.Sprintf("/operations/%d/edit", op.ID))
	return nil
}

func (h *Handler) categorizeOperations(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	f, err := h.app.FilterFromQuery(q)
	if err != nil {
		return err
	}
	n, err := h.app.Svc.Operations.Categorize(r.Context(), user.ID, f)
	if err != nil {
		return err
	}
	q.Del("cursor")
	q.Set("changed", strconv.Itoa(n))
	kit.Redirect(w, r, "/operations?"+q.Encode())
	return nil
}

// fillOperation re-renders the new operation form with the empty fields rules fill.
func (h *Handler) fillOperation(w http.ResponseWriter, r *http.Request, user domain.User) error {
	// the form is being filled in, so its invalid inputs are no error yet
	f, in, _, err := h.parseOpForm(r) //nolint:errcheck // input messages are not shown here
	if err != nil {
		return err
	}
	filled, err := h.app.Svc.Operations.Fill(r.Context(), user.ID, in)
	if err != nil {
		return err
	}
	f.Payee, f.Note, f.CategoryID = filled.Payee, filled.Note, filled.CategoryID
	var tags []string
	for _, t := range filled.Tags {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	f.Tags = strings.Join(tags, ", ")
	return h.renderForm(w, r, user, http.StatusOK, f, nil)
}
