package rules

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

type Handler struct{ app *kit.App }

func New(app *kit.App) *Handler { return &Handler{app: app} }

func (h *Handler) Routes() map[string]kit.Handler {
	return map[string]kit.Handler{
		"GET /rules":              h.rules,
		"GET /rules/new":          h.newRule,
		"GET /rules/filter":       h.filter,
		"POST /rules":             h.createRule,
		"GET /rules/condition":    h.ruleCondition,
		"GET /rules/action":       h.ruleAction,
		"POST /rules/preview":     h.previewRule,
		"POST /rules/learn":       h.learnRules,
		"GET /rules/{id}":         h.rule,
		"POST /rules/{id}":        h.updateRule,
		"POST /rules/{id}/apply":  h.applyRule,
		"POST /rules/{id}/delete": h.deleteRule,
	}
}

// _ruleValueSep separates the values of one_of, not_one_of and between in a condition
// value input.
const _ruleValueSep = "|"

func (h *Handler) rules(w http.ResponseWriter, r *http.Request, user domain.User) error {
	f, category, err := h.ruleFilterFromQuery(r.URL.Query())
	if err != nil {
		return err
	}
	// a category filters by its children too, so only then the tree is needed
	if category != 0 {
		tree, err := h.app.Svc.Categories.Tree(r.Context(), user.ID)
		if err != nil {
			return err
		}
		for _, parent := range tree {
			if parent.ID == category {
				for _, c := range parent.Children {
					f.CategoryIDs = append(f.CategoryIDs, c.ID)
				}
			}
		}
	}
	rules, total, names, err := h.app.Svc.Rules.List(r.Context(), user.ID, f)
	if err != nil {
		return err
	}
	d := rulesData{
		Learned: -1, Filter: f, Filtered: f.IsFiltered(), FilterCount: f.Count(), Category: category,
		Shown: len(rules), Total: total,
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("learned")); err == nil && n >= 0 {
		d.Learned = n
	}
	d.Stages = ruleStages(rules, names)
	return kit.Render(h.app, w, r, http.StatusOK, listPage, kit.Page{User: &user, Nav: "settings", Title: "Rules"}, d,
		kit.Failure{})
}

// filter answers the filter dialog, first opened, with its category and account fields.
func (h *Handler) filter(w http.ResponseWriter, r *http.Request, user domain.User) error {
	f, category, err := h.ruleFilterFromQuery(r.URL.Query())
	if err != nil {
		return err
	}
	d := filterRefs{AccountID: f.AccountID, Category: category}
	if d.Categories, err = h.app.Svc.Categories.Tree(r.Context(), user.ID); err != nil {
		return err
	}
	if d.Accounts, err = h.app.Svc.Accounts.List(r.Context(), user.ID); err != nil {
		return err
	}
	return h.app.Fragment(w, r, http.StatusOK, filterRefFields(d))
}

// ruleStages returns rules grouped by stage, in the order stages run, without empty
// stages, with the ids of categories and accounts in values replaced by their names.
func ruleStages(rules []domain.Rule, refs domain.RuleRefs) []stageRules {
	// ref returns the category or the account name of the id in v of field, v otherwise
	ref := func(field domain.RuleField, v string) refValue {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return refValue{Text: v}
		}
		if c, ok := refs.Categories[id]; ok && field == domain.RuleFieldCategory {
			return refValue{Category: &c}
		}
		if n, ok := refs.Accounts[id]; ok && field == domain.RuleFieldAccount {
			return refValue{Text: n}
		}
		return refValue{Text: v}
	}
	var stages []stageRules
	for _, stage := range domain.RuleStages() {
		s := stageRules{Stage: stage}
		for _, rule := range rules {
			if rule.Stage != stage {
				continue
			}
			v := ruleView{
				ID: rule.ID, Origin: rule.Origin,
				Conds:   make([]cond, len(rule.Conditions)),
				Actions: make([]actionView, len(rule.Actions)),
			}
			for i, c := range rule.Conditions {
				v.Conds[i] = cond{Field: c.Field, Op: c.Op, Any: rule.Match == domain.RuleMatchAny}
				for _, val := range c.Values {
					v.Conds[i].Values = append(v.Conds[i].Values, ref(c.Field, val))
				}
			}
			for i, a := range rule.Actions {
				v.Actions[i] = actionView{Type: a.Type, Value: refValue{Text: a.Value}}
				if a.Type == domain.ActionSetCategory {
					v.Actions[i].Value = ref(domain.RuleFieldCategory, a.Value)
				}
			}
			s.Rules = append(s.Rules, v)
		}
		if len(s.Rules) > 0 {
			stages = append(stages, s)
		}
	}
	return stages
}

// ruleFilterFromQuery returns the rules filter of the query q of the rules list and
// the category filtered by, which is in f.CategoryIDs without its children.
func (h *Handler) ruleFilterFromQuery(q url.Values) (domain.RuleFilter, int64, error) {
	var in struct {
		Query    string `form:"q"`
		Stage    string `form:"stage"`
		Origin   string `form:"origin"`
		Field    string `form:"field"`
		Action   string `form:"action"`
		Category int64  `form:"category"` // 0 means all
		Account  int64  `form:"account"`  // 0 means all
	}
	if err := h.app.Decoder.Decode(&in, q); err != nil {
		return domain.RuleFilter{}, 0, domain.NewError(errors.ErrInvalid, "invalid filter")
	}
	f := domain.RuleFilter{
		Query: strings.TrimSpace(in.Query), Stage: domain.RuleStage(in.Stage), Origin: domain.RuleOrigin(in.Origin),
		Field: domain.RuleField(in.Field), Action: domain.ActionType(in.Action), AccountID: in.Account,
	}
	if in.Category != 0 {
		f.CategoryIDs = []int64{in.Category}
	}
	return f, in.Category, nil
}

// newCondRow returns a condition row of field, the first field when it is unknown, and
// op, the first operator of the field when the field does not take it.
func newCondRow(field domain.RuleField, op domain.CondOp, value string) condRow {
	ops, ok := domain.CondOps(field)
	if !ok {
		first := domain.RuleFields()[0]
		field, ops = first.Field, first.Ops
	}
	row := condRow{Field: field, Op: op, Value: value, Ops: ops}
	if !slices.Contains(row.Ops, op) {
		row.Op = row.Ops[0]
	}
	row.ID, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64) //nolint:errcheck // 0 is not an id
	return row
}

func (h *Handler) renderRule(
	w http.ResponseWriter, r *http.Request, user domain.User, status int, f ruleForm, viewErr error,
) error {
	tree, err := h.app.Svc.Categories.Tree(r.Context(), user.ID)
	if err != nil {
		return err
	}
	// the account select of a condition switched to account is fetched with its row
	if slices.ContainsFunc(f.Conditions, func(c condRow) bool { return c.Field == domain.RuleFieldAccount }) {
		if f.Accounts, err = h.app.Svc.Accounts.List(r.Context(), user.ID); err != nil {
			return err
		}
	}
	f.Categories, f.Fields = tree, domain.RuleFields()
	if len(f.Conditions) == 0 {
		f.Conditions = []condRow{newCondRow(domain.RuleFieldPayee, domain.CondIs, "")}
	}
	if len(f.Actions) == 0 {
		f.Actions = []actionRow{{Type: domain.ActionSetCategory}}
	}
	title := "New rule"
	if f.ID != 0 {
		title = "Rule"
	}
	// a rule opened from the list, or added there, is in the dialog of the layout, so
	// the list keeps its scroll
	page := formPage
	if kit.InDialog(r) {
		page = formDialog
	}
	return kit.Render(h.app, w, r, status, page, kit.Page{User: &user, Nav: "settings", Title: title}, f,
		kit.Failure{Err: viewErr, Form: "rule"})
}

// newRule renders an empty rule form, or one setting the category of the payee in the
// query, so an operation can start a rule.
func (h *Handler) newRule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	f := ruleForm{Stage: domain.RuleStageDefault, Match: domain.RuleMatchAll, Applied: -1}
	if kit.InDialog(r) {
		f.Back = kit.Referer(r)
	}
	if payee := strings.TrimSpace(q.Get("payee")); payee != "" {
		f.Conditions = []condRow{newCondRow(domain.RuleFieldPayee, domain.CondIs, payee)}
	}
	if id, err := strconv.ParseInt(q.Get("category"), 10, 64); err == nil {
		f.Actions = []actionRow{{Type: domain.ActionSetCategory, Value: strconv.FormatInt(id, 10), ID: id}}
	}
	return h.renderRule(w, r, user, http.StatusOK, f, nil)
}

func (h *Handler) rule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	applied := -1
	if n, err := strconv.Atoi(r.URL.Query().Get("applied")); err == nil && n >= 0 {
		applied = n
	}
	var back string
	if kit.InDialog(r) {
		back = kit.Referer(r)
	}
	return h.renderSaved(w, r, user, id, applied, back)
}

// renderSaved renders the form of the saved rule id, which just changed applied
// operations, -1 when not applied, opened from the page back.
func (h *Handler) renderSaved(
	w http.ResponseWriter, r *http.Request, user domain.User, id int64, applied int, back string,
) error {
	rule, err := h.app.Svc.Rules.Get(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	f := ruleForm{
		ID: rule.ID, Origin: rule.Origin, Stage: rule.Stage, Match: rule.Match, Applied: applied, Back: back,
	}
	f.Conditions = make([]condRow, len(rule.Conditions))
	for i, c := range rule.Conditions {
		f.Conditions[i] = newCondRow(c.Field, c.Op, strings.Join(c.Values, " "+_ruleValueSep+" "))
	}
	f.Actions = make([]actionRow, len(rule.Actions))
	for i, a := range rule.Actions {
		f.Actions[i] = actionRow{Type: a.Type, Value: a.Value}
		f.Actions[i].ID, _ = strconv.ParseInt(a.Value, 10, 64) //nolint:errcheck // 0 is not an id
	}
	return h.renderRule(w, r, user, http.StatusOK, f, nil)
}

// parseRuleForm reads the form into both the rows, for re-rendering, and the domain
// input, and returns the errors of its invalid inputs. Condition
// rows without a value are dropped; row messages are keyed by the index of the row
// among the ones kept.
//
//nolint:cyclop // every input of the form is checked here, so the checks stay together
func (h *Handler) parseRuleForm(r *http.Request) (ruleForm, domain.RuleInput, kit.FieldsError, error) {
	f := ruleForm{Applied: -1}
	// condition and action rows are added client-side, so they come as parallel lists
	var in struct {
		Back       string   `form:"back"`
		Stage      string   `form:"stage"`
		Match      string   `form:"match"`
		CondFields []string `form:"cond_field"`
		CondOps    []string `form:"cond_op"`
		CondValues []string `form:"cond_value"`
		ActTypes   []string `form:"act_type"`
		ActValues  []string `form:"act_value"`
	}
	if err := h.app.DecodeForm(r, &in); err != nil {
		return f, domain.RuleInput{}, nil, err
	}
	if len(in.CondOps) != len(in.CondFields) || len(in.CondValues) != len(in.CondFields) ||
		len(in.ActValues) != len(in.ActTypes) {
		return f, domain.RuleInput{}, nil, domain.NewError(errors.ErrInvalid, "rule rows do not match")
	}
	errs := kit.FieldsError{}
	f.Back, f.Stage, f.Match = in.Back, domain.RuleStage(in.Stage), domain.RuleMatch(in.Match)
	if !slices.Contains(domain.RuleStages(), f.Stage) {
		errs["stage"] = domain.NewError(errors.ErrInvalid, "choose from the list")
	}
	if f.Match != domain.RuleMatchAll && f.Match != domain.RuleMatchAny {
		errs["match"] = domain.NewError(errors.ErrInvalid, "choose from the list")
	}
	rule := domain.RuleInput{Stage: f.Stage, Match: f.Match}
	for i, field := range in.CondFields {
		if strings.TrimSpace(in.CondValues[i]) == "" {
			continue
		}
		c := domain.Condition{Field: domain.RuleField(field), Op: domain.CondOp(in.CondOps[i])}
		n := "[" + strconv.Itoa(len(f.Conditions)) + "]"
		f.Conditions = append(f.Conditions, newCondRow(c.Field, c.Op, in.CondValues[i]))
		want := 1
		switch c.Op {
		case domain.CondOneOf, domain.CondNotOneOf:
			c.Values, want = strings.Split(in.CondValues[i], _ruleValueSep), 0
		case domain.CondBetween:
			c.Values, want = strings.Split(in.CondValues[i], _ruleValueSep), 2
		default:
			c.Values = []string{in.CondValues[i]}
		}
		rule.Conditions = append(rule.Conditions, c)
		ops, ok := domain.CondOps(c.Field)
		if !ok {
			errs["cond_field"+n] = domain.NewError(errors.ErrInvalid, "choose from the list")
			continue
		}
		if !slices.Contains(ops, c.Op) {
			errs["cond_op"+n] = domain.NewError(errors.ErrInvalid, "choose from the list")
			continue
		}
		if want != 0 && len(c.Values) != want {
			errs["cond_value"+n] = domain.NewError(errors.ErrInvalid, "%s takes %d values", domain.Msg(c.Op), want)
			continue
		}
		for _, v := range c.Values {
			v = strings.TrimSpace(v)
			var err error
			switch {
			case v == "":
				errs["cond_value"+n] = domain.NewError(errors.ErrInvalid, "values must not be empty")
			case utf8.RuneCountInString(v) > domain.MaxTextLen:
				errs["cond_value"+n] = domain.NewError(errors.ErrInvalid, "too long")
			case c.Field == domain.RuleFieldAmount:
				if _, err = money.Parse(v); err != nil {
					errs["cond_value"+n] = domain.NewError(errors.ErrInvalid, "enter a number")
				}
			case c.Op == domain.CondMatches:
				if _, err = regexp.Compile("(?i)" + v); err != nil {
					errs["cond_value"+n] = domain.NewError(errors.ErrInvalid, "%q is not a regular expression", v)
				}
			}
		}
	}
	f.Actions = make([]actionRow, len(in.ActTypes))
	rule.Actions = make([]domain.Action, len(in.ActTypes))
	for i, typ := range in.ActTypes {
		a := domain.Action{Type: domain.ActionType(typ), Value: strings.TrimSpace(in.ActValues[i])}
		f.Actions[i] = actionRow{Type: a.Type, Value: in.ActValues[i]}
		f.Actions[i].ID, _ = strconv.ParseInt(a.Value, 10, 64) //nolint:errcheck // 0 is not an id
		rule.Actions[i] = a
		n := "[" + strconv.Itoa(i) + "]"
		switch {
		case !slices.Contains(domain.ActionTypes(), a.Type):
			errs["act_type"+n] = domain.NewError(errors.ErrInvalid, "choose from the list")
		case utf8.RuneCountInString(a.Value) > domain.MaxTextLen:
			errs["act_value"+n] = domain.NewError(errors.ErrInvalid, "too long")
		case a.Value == "" && a.Type != domain.ActionSetNote:
			errs["act_value"+n] = domain.NewError(errors.ErrInvalid, "required")
		}
	}
	return f, rule, errs, nil
}

func (h *Handler) createRule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	f, in, errs, err := h.parseRuleForm(r)
	if err != nil {
		return err
	}
	if len(errs) > 0 {
		return h.renderRule(w, r, user, http.StatusUnprocessableEntity, f, errs)
	}
	_, err = h.app.Svc.Rules.Create(r.Context(), user.ID, in)
	if kit.IsUserError(err) {
		return h.renderRule(w, r, user, http.StatusUnprocessableEntity, f, err)
	}
	if err != nil {
		return err
	}
	kit.Back(w, r, f.Back, "/rules")
	return nil
}

func (h *Handler) updateRule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	f, in, errs, err := h.parseRuleForm(r)
	if err != nil {
		return err
	}
	f.ID = id
	if len(errs) > 0 {
		return h.renderRule(w, r, user, http.StatusUnprocessableEntity, f, errs)
	}
	_, err = h.app.Svc.Rules.Update(r.Context(), user.ID, id, in)
	if kit.IsUserError(err) {
		return h.renderRule(w, r, user, http.StatusUnprocessableEntity, f, err)
	}
	if err != nil {
		return err
	}
	kit.Back(w, r, f.Back, "/rules")
	return nil
}

func (h *Handler) deleteRule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := h.app.Svc.Rules.Delete(r.Context(), user.ID, id); err != nil {
		return err
	}
	kit.Back(w, r, r.PostFormValue("back"), "/rules")
	return nil
}

func (h *Handler) learnRules(w http.ResponseWriter, r *http.Request, user domain.User) error {
	n, err := h.app.Svc.Rules.Learn(r.Context(), user.ID)
	if err != nil {
		return err
	}
	kit.Redirect(w, r, "/rules?learned="+strconv.Itoa(n))
	return nil
}

func (h *Handler) applyRule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	id, err := kit.PathID(r, "id")
	if err != nil {
		return err
	}
	n, err := h.app.Svc.Rules.Apply(r.Context(), user.ID, id)
	if err != nil {
		return err
	}
	// the dialog stays open on the rule, showing how many operations it changed
	if kit.InDialog(r) {
		return h.renderSaved(w, r, user, id, n, r.PostFormValue("back"))
	}
	kit.Redirect(w, r, "/rules/"+strconv.FormatInt(id, 10)+"?applied="+strconv.Itoa(n))
	return nil
}

func (h *Handler) previewRule(w http.ResponseWriter, r *http.Request, user domain.User) error {
	const limit = 20
	var d rulePreview
	// invalid inputs are shown on saving; the preview shows what the service rejects
	_, in, _, err := h.parseRuleForm(r) //nolint:errcheck // input messages are not shown here
	if err != nil {
		d.Error = err
		return h.app.Fragment(w, r, http.StatusOK, previewList(d))
	}
	ops, total, err := h.app.Svc.Rules.Preview(r.Context(), user.ID, in, limit)
	if kit.IsUserError(err) {
		d.Error = err
		return h.app.Fragment(w, r, http.StatusOK, previewList(d))
	}
	if err != nil {
		return err
	}
	d.Total, d.Days = total, kit.GroupByDay(ops)
	return h.app.Fragment(w, r, http.StatusOK, previewList(d))
}

// ruleCondition renders a new condition row, or the row of the field in the query
// when its field changes.
func (h *Handler) ruleCondition(w http.ResponseWriter, r *http.Request, user domain.User) error {
	q := r.URL.Query()
	row := newCondRow(domain.RuleField(q.Get("cond_field")), domain.CondOp(q.Get("cond_op")), "")
	var (
		tree     []domain.Category
		accounts []domain.Account
		err      error
	)
	switch row.Field {
	case domain.RuleFieldCategory:
		tree, err = h.app.Svc.Categories.Tree(r.Context(), user.ID)
	case domain.RuleFieldAccount:
		accounts, err = h.app.Svc.Accounts.List(r.Context(), user.ID)
	default: // a text or a type value, no lists
	}
	if err != nil {
		return err
	}
	return h.app.Fragment(w, r, http.StatusOK, condFields(row, domain.RuleFields(), tree, accounts, 0, nil))
}

// ruleAction renders a new action row, or the row of the type in the query when its
// type changes.
func (h *Handler) ruleAction(w http.ResponseWriter, r *http.Request, user domain.User) error {
	typ := domain.ActionType(r.URL.Query().Get("act_type"))
	if !slices.Contains(domain.ActionTypes(), typ) {
		typ = domain.ActionSetCategory
	}
	var tree []domain.Category
	if typ == domain.ActionSetCategory {
		var err error
		if tree, err = h.app.Svc.Categories.Tree(r.Context(), user.ID); err != nil {
			return err
		}
	}
	return h.app.Fragment(w, r, http.StatusOK, actionFields(actionRow{Type: typ}, tree, 0, nil))
}
