package ui_test

import (
	"bytes"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/pagination"
	"github.com/ysomad/gigafin/internal/repository/repotest"
	"github.com/ysomad/gigafin/internal/service"
	"github.com/ysomad/gigafin/internal/timex"
	"github.com/ysomad/gigafin/internal/totp"
	"github.com/ysomad/gigafin/internal/ui"
	"github.com/ysomad/gigafin/web"
)

var _session = domain.SessionLifetime{Max: 30 * 24 * time.Hour, Idle: 7 * 24 * time.Hour}

type browser struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
}

// newBrowser serves the UI to a browser with a cookie jar, signed out, for alice with
// password password1234 in Europe/Moscow. configure changes the UI config.
func newBrowser(t *testing.T, configure ...func(*ui.Config)) (browser, *service.Services, int64) {
	t.Helper()
	svc, err := service.New(repotest.New(t), timex.System{}, slog.New(slog.DiscardHandler), service.Options{
		Session: _session,
		TOTPKey: bytes.Repeat([]byte{7}, 32),
	})
	require.NoError(t, err)
	t.Cleanup(svc.Auth.Wait)
	cfg := ui.Config{
		Services: svc, Log: slog.New(slog.DiscardHandler), SessionTTL: _session.Max, MaxUploadSize: 10 << 20,
	}
	for _, c := range configure {
		c(&cfg)
	}
	u, err := ui.New(cfg)
	require.NoError(t, err)
	mux := http.NewServeMux()
	require.NoError(t, u.Register(mux))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	user, err := svc.Auth.CreateUser(t.Context(), "alice", "password1234", "Europe/Moscow", "user")
	require.NoError(t, err)

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := srv.Client()
	client.Jar = jar
	return browser{t: t, srv: srv, client: client}, svc, user.ID
}

// fixture is data of a user made through services: the RUB account Card, the expense
// category Food with Groceries and Cafe, and the income category Salary.
type fixture struct {
	svc       *service.Services
	userID    int64
	card      domain.Account
	food      domain.Category
	groceries domain.Category
	cafe      domain.Category
	salary    domain.Category
}

func newFixture(t *testing.T, svc *service.Services, userID int64) fixture {
	t.Helper()
	ctx := t.Context()
	f := fixture{svc: svc, userID: userID}
	var err error
	f.card, err = svc.Accounts.Create(ctx, userID, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	f.food, err = svc.Categories.Create(ctx, userID, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.NoError(t, err)
	f.groceries, err = svc.Categories.Create(ctx, userID, f.food.ID, "", "Groceries", domain.IconInput{})
	require.NoError(t, err)
	f.cafe, err = svc.Categories.Create(ctx, userID, f.food.ID, "", "Cafe", domain.IconInput{})
	require.NoError(t, err)
	f.salary, err = svc.Categories.Create(ctx, userID, 0, domain.KindIncome, "Salary", domain.IconInput{})
	require.NoError(t, err)
	return f
}

// market creates an expense of amount on Card in Groceries, paid to Market on 2026-10-31.
func (f fixture) market(t *testing.T, amount string) domain.Operation {
	t.Helper()
	op, err := f.svc.Operations.Create(t.Context(), f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, CategoryID: f.groceries.ID, Amount: money.MustParse(amount),
		Date: time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), Payee: "Market",
	})
	require.NoError(t, err)
	return op
}

func (f fixture) expenses(t *testing.T) []domain.Operation {
	t.Helper()
	ops, _, err := f.svc.Operations.List(t.Context(), f.userID, domain.Filter{Type: domain.OpExpense},
		pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	return ops
}

// form is a form to post: each value is a string, a []string or an int64 id.
type form map[string]any

func (f form) values(t *testing.T) url.Values {
	t.Helper()
	v := make(url.Values, len(f))
	for k, val := range f {
		switch val := val.(type) {
		case string:
			v.Set(k, val)
		case []string:
			v[k] = val
		case int64:
			v.Set(k, strconv.FormatInt(val, 10))
		default:
			t.Fatalf("form field %s: unsupported type %T", k, val)
		}
	}
	return v
}

type response struct {
	status int
	header http.Header
	body   string
}

func (b browser) request(method, path string, f form) *http.Request {
	b.t.Helper()
	var body io.Reader
	if f != nil {
		body = strings.NewReader(f.values(b.t).Encode())
	}
	req, err := http.NewRequestWithContext(b.t.Context(), method, b.srv.URL+path, body)
	require.NoError(b.t, err)
	if f != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req
}

func (b browser) do(req *http.Request) response {
	b.t.Helper()
	resp, err := b.client.Do(req)
	require.NoError(b.t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(b.t, err)
	return response{status: resp.StatusCode, header: resp.Header, body: string(body)}
}

func (b browser) get(path string) (int, string) {
	b.t.Helper()
	r := b.do(b.request(http.MethodGet, path, nil))
	return r.status, r.body
}

func (b browser) post(path string, f form) (int, string) {
	b.t.Helper()
	return b.postFrom(path, path, f)
}

// postFrom posts a form as if submitted from the page at from.
func (b browser) postFrom(path, from string, f form) (int, string) {
	b.t.Helper()
	req := b.request(http.MethodPost, path, f)
	req.Header.Set("Referer", b.srv.URL+from)
	r := b.do(req)
	return r.status, r.body
}

// hx posts a form as htmx does.
func (b browser) hx(path string, f form) response {
	b.t.Helper()
	req := b.request(http.MethodPost, path, f)
	req.Header.Set("HX-Request", "true")
	return b.do(req)
}

// upload posts the new import form as multipart from its file step. An empty file
// leaves the file field out.
func (b browser) upload(fields map[string]string, file string) (int, string) {
	b.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(b.t, mw.WriteField(k, v))
	}
	if file != "" {
		fw, err := mw.CreateFormFile("file", "tbank.csv")
		require.NoError(b.t, err)
		_, err = fw.Write([]byte(file))
		require.NoError(b.t, err)
	}
	require.NoError(b.t, mw.Close())
	req, err := http.NewRequestWithContext(b.t.Context(), http.MethodPost, b.srv.URL+"/imports", &buf)
	require.NoError(b.t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Referer", b.srv.URL+"/imports/new?source=tbank")
	r := b.do(req)
	return r.status, r.body
}

func (b browser) login() {
	b.t.Helper()
	status, body := b.post("/login", form{"login": "alice", "password": "password1234"})
	require.Equal(b.t, http.StatusOK, status, body)
}

var (
	_tag   = regexp.MustCompile(`<[^>]*>`)
	_space = regexp.MustCompile(`\s+`)
)

// visible is the text of body a user reads: tags dropped and spaces collapsed.
func visible(body string) string {
	return _space.ReplaceAllString(_tag.ReplaceAllString(body, " "), " ")
}

func fieldError(body, id string) string {
	_, rest, ok := strings.Cut(body, `id="`+id+`"`)
	if !ok {
		return ""
	}
	_, rest, _ = strings.Cut(rest, ">")
	msg, _, _ := strings.Cut(rest, "<")
	return msg
}

func toasts(body string) string {
	_, rest, ok := strings.Cut(body, `id="toasts"`)
	if !ok {
		return ""
	}
	_, rest, _ = strings.Cut(rest, ">")
	inner, _, _ := strings.Cut(rest, "</div>")
	return strings.TrimSpace(visible(inner))
}

func TestStaticCache(t *testing.T) {
	t.Parallel()
	b, _, _ := newBrowser(t)

	// without a cache TTL, as in development, only a versioned URL is kept
	for path, want := range map[string]string{
		"/static/lib/oat.min.js?v=" + web.Version: "public, max-age=31536000, immutable",
		"/static/lib/oat.min.js":                  "no-store",
	} {
		r := b.do(b.request(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, r.status, path)
		assert.Equal(t, want, r.header.Get("Cache-Control"), path)
	}
}

func TestLoginRequired(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)

	status, body := b.get("/operations")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Sign in", "redirected to login")

	status, body = b.post("/login", form{"login": "alice", "password": "wrong"})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "invalid login or password")
	assert.Empty(t, toasts(body), "a business error is shown on its form, not as a toast")

	b.login()
	// both pages show the same empty state
	for _, path := range []string{"/", "/operations"} {
		status, body = b.get(path)
		assert.Equal(t, http.StatusOK, status, path)
		assert.Contains(t, body, "No operations yet.", path)
		assert.Contains(t, visible(body), "Add one", path)
		assert.Contains(t, body, `href="/imports/new"`, path)
	}
}

func TestLoginTwoFactor(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	secret, err := svc.Auth.SetupTwoFactor(t.Context(), userID)
	require.NoError(t, err)
	code, err := totp.Code(secret, totp.Step(time.Now()))
	require.NoError(t, err)
	codes, _, err := svc.Auth.EnableTwoFactor(t.Context(), userID, "password1234", code, "")
	require.NoError(t, err)

	status, body := b.get("/login/2fa")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `id="form-login"`, "no sign-in in progress goes back to the password")

	b.login()
	status, body = b.get("/operations")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `id="form-login"`, "the password alone does not sign in")

	status, body = b.get("/login/2fa")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `id="form-2fa"`)

	status, _ = b.post("/login/2fa", form{"code": "wrong"})
	assert.Equal(t, http.StatusUnprocessableEntity, status)

	status, body = b.post("/login/2fa", form{"code": codes[0]})
	require.Equal(t, http.StatusOK, status, body)
	status, body = b.get("/operations")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "No operations yet.")
}

func TestAccount_MinorUnits(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()

	status, body := b.post("/accounts", form{"name": "Card", "currency": "RUB", "balance": "1 000,50"})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, visible(body), "1 001 ₽", "minor units hidden and rounded by default")
	assert.NotContains(t, body, "data-minor-units")
	accounts, err := svc.Accounts.List(t.Context(), userID)
	require.NoError(t, err)
	require.Len(t, accounts, 1)
	assert.Equal(t, "1000.50", accounts[0].Balance.Fixed("RUB"), "the balance keeps its minor units")

	status, body = b.get("/accounts/" + strconv.FormatInt(accounts[0].ID, 10))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="1000.50"`, "inputs keep non-zero minor units when they are hidden")

	status, body = b.post("/settings", form{"timezone": "Europe/Moscow", "show_minor_units": "on"})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `name="show_minor_units" checked`)
	status, body = b.get("/accounts")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, visible(body), "1 000.50 ₽")
}

func TestAccount_Duplicate(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	newFixture(t, svc, userID)
	b.login()

	status, body := b.post("/accounts", form{"name": "Card", "currency": "RUB"})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "already exists")
	accounts, err := svc.Accounts.List(t.Context(), userID)
	require.NoError(t, err)
	assert.Len(t, accounts, 1)
}

func TestCategory_Forms(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	tree := func() []domain.Category {
		t.Helper()
		cats, err := svc.Categories.Tree(t.Context(), userID)
		require.NoError(t, err)
		return cats
	}

	status, body := b.post("/categories", form{"kind": "expense", "name": "Food"})
	require.Equal(t, http.StatusOK, status, body)
	cats := tree()
	require.Len(t, cats, 1)
	food := cats[0]
	assert.Equal(t, domain.KindExpense, food.Kind)

	status, body = b.post("/categories", form{"parent": food.ID, "name": "Groceries"})
	require.Equal(t, http.StatusOK, status, body)
	status, body = b.post("/categories", form{"kind": "income", "name": "Salary"})
	require.Equal(t, http.StatusOK, status, body)
	cats = tree()
	require.Len(t, cats, 2)
	require.Len(t, cats[0].Children, 1)
	assert.Equal(t, "Groceries", cats[0].Children[0].Name)
	assert.Equal(t, domain.KindExpense, cats[0].Children[0].Kind, "a subcategory takes the kind of its parent")
	assert.Equal(t, "Salary", cats[1].Name)
	assert.Equal(t, domain.KindIncome, cats[1].Kind)

	// a tampered id is a form error shown on the page, not a silent 0
	status, body = b.postFrom("/categories", "/categories/new", form{"parent": "abc", "name": "Bad"})
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "invalid form")
	assert.Len(t, tree(), 2)
}

func TestOperation_Create(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	b.login()

	status, body := b.get("/operations/new?type=expense")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `name="category"`)
	assert.NotContains(t, body, `name="split_category"`, "only saved operations are split")

	status, body = b.get("/operations/split?type=expense")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Groceries")
	assert.NotContains(t, body, "<html", "a split row is a fragment")

	status, body = b.post("/operations", form{
		"type": "expense", "account": f.card.ID, "date": "2026-10-31", "payee": "Market",
		"category": f.groceries.ID, "amount": "150,25",
	})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Market")
	assert.Contains(t, visible(body), "-150 ₽", "minor units hidden and rounded by default")

	ops := f.expenses(t)
	require.Len(t, ops, 1)
	assert.Equal(t, "150.25", ops[0].Amount.Fixed("RUB"))
	assert.Equal(t, f.groceries.ID, ops[0].CategoryID)
	assert.Equal(t, "Market", ops[0].Payee)
}

func TestOperation_FormErrors(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	b.login()

	status, body := b.post("/operations", form{
		"type": "expense", "account": f.card.ID, "date": "2026-10-31", "category": f.salary.ID, "amount": "10",
	})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "category: category &#34;Salary&#34; is not an expense category")
	assert.Empty(t, toasts(body), "a business error is shown on its form, not as a toast")

	status, body = b.post("/operations", form{
		"type": "expense", "account": f.card.ID, "date": "31.10.2026", "amount": "ten",
	})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	// every invalid input is shown at once
	assert.Equal(t, "enter a number", fieldError(body, "amount-error-expense"))
	assert.Equal(t, "must be YYYY-MM-DD", fieldError(body, "date-error-expense"))

	assert.Empty(t, f.expenses(t), "an invalid form saves nothing")

	status, _ = b.get("/operations/999/edit")
	assert.Equal(t, http.StatusNotFound, status)
}

func TestOperation_Split(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	op := f.market(t, "150.25")
	b.login()
	opPath := "/operations/" + strconv.FormatInt(op.ID, 10)

	status, body := b.get(opPath + "/edit")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `value="150.25"`)
	assert.Contains(t, body, `href="`+opPath+`/split"`)
	status, body = b.get(opPath + "/split")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `name="split_category"`)

	status, body = b.post(opPath+"/split", form{
		"split_category": []string{strconv.FormatInt(f.groceries.ID, 10), strconv.FormatInt(f.cafe.ID, 10)},
		"split_amount":   []string{"100", "1"},
		"split_note":     []string{"", ""},
	})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "parts add up to 101.00, not 150.25", "an error of no input is shown on the form")
	assert.Empty(t, toasts(body))
	assert.Contains(t, body, `value="100"`, "rows are kept")

	status, body = b.post(opPath+"/split", form{
		"split_category": []string{strconv.FormatInt(f.groceries.ID, 10), strconv.FormatInt(f.cafe.ID, 10), ""},
		"split_amount":   []string{"100,25", "50", ""},
		"split_note":     []string{"", "coffee", ""},
	})
	require.Equal(t, http.StatusOK, status, body)
	text := visible(body)
	assert.Contains(t, text, "Groceries")
	assert.Contains(t, text, "Cafe")
	assert.NotContains(t, text, "Food / Groceries", "rows show only the cat2 name")
	assert.Contains(t, body, "Part of a split")
	assert.Contains(t, text, "coffee")

	parts := f.expenses(t)
	require.Len(t, parts, 2, "an empty row is no part")
	for _, p := range parts {
		assert.Equal(t, op.ID, p.OriginID)
	}
	status, body = b.get(opPath + "/split")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Part of a split")
}

func TestExportCSV(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	op := f.market(t, "150.25")
	_, err := svc.Operations.Split(t.Context(), userID, op.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ID, Amount: money.MustParse("100.25")},
		{CategoryID: f.cafe.ID, Amount: money.MustParse("50"), Note: "coffee"},
	})
	require.NoError(t, err)
	b.login()

	r := b.do(b.request(http.MethodGet, "/settings/export?format=csv&from=2026-10-31&to=2026-10-31", nil))
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.Equal(t, "text/csv; charset=utf-8", r.header.Get("Content-Type"))
	assert.Contains(t, r.header.Get("Content-Disposition"), `attachment; filename="gigafin-`)
	lines := strings.Split(strings.TrimSpace(r.body), "\n")
	require.Len(t, lines, 3, "header and the two parts")
	assert.Equal(t, "2026-10-31;;Card;-100.25;RUB;Food / Groceries;Market;;;;"+strconv.FormatInt(op.ID, 10)+";", lines[1])

	status, body := b.get("/settings/export?format=csv&from=2099-01-01")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "date;time;account;amount;currency;category;payee;note;to_account;mcc;origin_id;tags",
		strings.TrimSpace(body), "header only")

	status, body = b.get("/settings/export?format=xlsx")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "unsupported")
}

func TestPages_OK(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	f.market(t, "150.25")
	b.login()

	for _, path := range []string{
		"/accounts", "/accounts/new", "/accounts/" + strconv.FormatInt(f.card.ID, 10),
		"/categories", "/categories/new", "/categories/" + strconv.FormatInt(f.cafe.ID, 10),
		"/plans", "/plans?month=2026-10", "/plans/new?month=2026-10",
		"/imports", "/imports/new", "/settings",
		"/operations?type=expense&q=Mark", "/operations?min=1&max=1+000,50", "/operations/new?type=transfer",
		"/operations/filter?type=expense&cat=-1&min=1",
	} {
		status, body := b.get(path)
		assert.Equal(t, http.StatusOK, status, path+": "+body)
	}
}

func TestPlans(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	f.market(t, "150.25")
	b.login()
	status, body := b.post("/settings", form{"timezone": "Europe/Moscow", "show_minor_units": "on"})
	require.Equal(t, http.StatusOK, status, body)

	status, body = b.post("/plans", form{
		"month": "2026-10", "category": f.food.ID, "currency": "RUB", "amount": "300", "repeating": "true",
	})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "149.75", "left of food plan")

	status, body = b.post("/plans", form{"month": "2026-11", "category": f.food.ID, "currency": "RUB", "amount": "0"})
	require.Equal(t, http.StatusUnprocessableEntity, status, body)
	assert.Contains(t, body, "must be positive")

	// a delete removes only the month's plan, it does not stop carrying
	status, body = b.post("/plans", form{"month": "2026-11", "category": f.food.ID, "currency": "RUB", "amount": "500"})
	require.Equal(t, http.StatusOK, status, body)
	req := b.request(http.MethodDelete, "/plans?"+form{
		"month": "2026-11", "category": f.food.ID, "currency": "RUB",
	}.values(t).Encode(), nil)
	req.Header.Set("Referer", b.srv.URL+"/plans")
	r := b.do(req)
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.NotContains(t, r.body, `value="500`, "food plan of 2026-11 deleted")
	status, body = b.post("/plans/fill", form{"month": "2026-11"})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="300`, "food plan carried into 2026-11")
}

func TestOperation_Tags(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	op := f.market(t, "150.25")
	b.login()
	opPath := "/operations/" + strconv.FormatInt(op.ID, 10)

	status, body := b.post(opPath, form{
		"type": "expense", "account": f.card.ID, "date": "2026-10-31", "payee": "Market",
		"category": f.groceries.ID, "amount": "100,25", "tags": "trip, food ,",
	})
	require.Equal(t, http.StatusOK, status, body)
	saved, err := svc.Operations.Get(t.Context(), userID, op.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"food", "trip"}, saved.Tags, "tags are trimmed, sorted and empty ones dropped")
	assert.Equal(t, "100.25", saved.Amount.Fixed("RUB"))

	status, body = b.get(opPath + "/edit")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `value="food, trip"`)

	status, body = b.get("/operations?tag=trip&tag=nope")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, visible(body), "-100 ₽", "the operation of the tag is listed")
	assert.Contains(t, body, `name="tag" value="trip"`, "the tag filter is kept until the dialog loads")

	status, body = b.get("/operations/filter?tag=trip&tag=nope")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `value="trip" checked`, "the tag filter is kept")
}

func TestAnalytics(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	f.market(t, "100.25")
	b.login()
	status, body := b.post("/settings", form{"timezone": "Europe/Moscow", "show_minor_units": "on"})
	require.Equal(t, http.StatusOK, status, body)

	status, body = b.get("/?month=2026-10")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Expenses by category")
	assert.Contains(t, body, "Food")
	assert.Contains(t, body, `data-currency="RUB"`)
	assert.Contains(t, body, "data-minor-units", "the chart shows minor units as set")
	assert.Contains(t, body, `"months":[`)
	assert.Contains(t, body, "Top payees")
	assert.Contains(t, body, "Market")
	assert.Contains(t, body, "Expenses by month")
	assert.NotContains(t, body, "networth", "net worth is a line of the income vs expense chart")
	assert.Contains(t, body, `"balance":[`)
	assert.Less(t, strings.Index(body, "Expenses by month"), strings.Index(body, "Top payees"), "payees at the bottom")
	assert.Contains(t, body, `value="2026-09" selected`, "compared with the previous month")

	status, body = b.get("/?month=2026-11&compare=2026-10")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `value="2026-10" selected`)
	assert.Contains(t, visible(body), "-100%", "food spent in the compare month only")
}

func TestCategory_DeleteToast(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	f := newFixture(t, svc, userID)
	b.login()
	foodPath := "/categories/" + strconv.FormatInt(f.food.ID, 10)

	status, body := b.postFrom(foodPath+"/delete", foodPath, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "contains")

	// an htmx action of no form leaves the page as it is and gets the error as a toast
	r := b.hx(foodPath+"/delete", nil)
	assert.Equal(t, http.StatusUnprocessableEntity, r.status)
	assert.Equal(t, "none", r.header.Get("HX-Reswap"))
	assert.True(t, strings.HasPrefix(r.body, `<div id="toasts"`), r.body)
	assert.Contains(t, r.body, `hx-swap-oob="true"`)
	assert.Contains(t, toasts(r.body), "contains")
	assert.NotContains(t, r.body, "<html")

	cats, err := svc.Categories.Tree(t.Context(), userID)
	require.NoError(t, err)
	assert.Len(t, cats, 2, "Food is kept")
}

func TestAPIKey_Create(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()

	status, body := b.postFrom("/settings/api-keys", "/settings",
		form{"name": "script", "scope": "read", "expires": "30", "password": "wrong"})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "wrong password", "key needs the current password")
	assert.Empty(t, toasts(body), "a business error of the form is shown on it")
	assert.NotContains(t, body, "not shown again")

	status, body = b.post("/settings/api-keys",
		form{"name": "script", "scope": "read", "expires": "never", "password": "password1234"})
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "gf_")
	assert.Contains(t, body, "be shown again")
	assert.Contains(t, body, "this device", "current session listed")
	assert.Contains(t, visible(body), "API key, read never", "never used")
	assert.Contains(t, visible(body), "Expires never")

	keys, err := svc.Auth.ListAPIKeys(t.Context(), userID)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Equal(t, domain.ScopeRead, keys[0].Scope)
	assert.Zero(t, keys[0].ExpiresAt, "never expires")
	assert.Zero(t, keys[0].LastUsedAt)
}

func TestChangePassword(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)
	b.login()
	status, body := b.postFrom("/settings/password", "/settings", form{"current": "", "password": "password5678"})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "required", fieldError(body, "current-password-error"))
	status, body = b.postFrom("/settings/password", "/settings", form{"current": "wrong", "password": "password5678"})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "wrong password", fieldError(body, "current-password-error"))
	assert.NotContains(t, body, "invalid login or password", "not the login error")
	assert.Contains(t, body, `name="timezone" value="Europe/Moscow"`, "other forms keep their values")
	status, body = b.postFrom("/settings/password", "/settings",
		form{"current": "password1234", "password": "password1234"})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "must differ from the current password", fieldError(body, "new-password-error"))

	// an htmx post gets just its card, swapped in out of band
	r := b.hx("/settings/password", form{"current": "wrong", "password": "password5678"})
	assert.Equal(t, http.StatusUnprocessableEntity, r.status)
	assert.Contains(t, r.body, `id="settings-password"`)
	assert.Contains(t, r.body, `hx-swap-oob="true"`)
	assert.Equal(t, "wrong password", fieldError(r.body, "current-password-error"))
	assert.NotContains(t, r.body, `id="settings-general"`, "other cards are not rendered")
	assert.Empty(t, toasts(r.body), "shown at the field, not as a toast")

	status, body = b.postFrom("/settings/password", "/settings",
		form{"current": "password1234", "password": "password5678"})
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, toasts(body), "Password changed.")
	_, body = b.get("/settings")
	assert.NotContains(t, body, "Password changed.", "shown once")
}

func TestSettingsHtmx(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)
	b.login()

	// a saved setting answers with the page, of which the form swaps in its card
	r := b.hx("/settings", form{"timezone": "Europe/Moscow", "show_minor_units": "on"})
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.Empty(t, r.header.Get("HX-Location"), "no reload of the whole page")
	assert.Contains(t, r.body, `name="show_minor_units" checked`, "not the settings read before the change")

	r = b.hx("/settings", form{"timezone": "Asia/Tokyo", "show_minor_units": "on"})
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.Empty(t, r.header.Get("HX-Location"))
	assert.Contains(t, r.body, `name="timezone" value="Asia/Tokyo"`, "not the user read before the change")

	r = b.hx("/settings/password", form{"current": "password1234", "password": "password5678"})
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.Empty(t, r.header.Get("HX-Location"))
	assert.Contains(t, toasts(r.body), "Password changed.")
	assert.Contains(t, r.body, `id="settings-access"`)

	// the whole page changes language or theme, <html> included, so it is loaded again
	r = b.hx("/settings", form{"timezone": "Asia/Tokyo", "language": "ru"})
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.Equal(t, "/settings", r.header.Get("HX-Redirect"))
	r = b.hx("/settings", form{"timezone": "Asia/Tokyo", "language": "ru", "theme": "dark"})
	require.Equal(t, http.StatusOK, r.status, r.body)
	assert.Equal(t, "/settings", r.header.Get("HX-Redirect"))
}

func TestRevokeSession(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	other, err := svc.Auth.Login(t.Context(), "alice", "password1234", "OtherBrowser/1.0")
	require.NoError(t, err)

	sessions, err := svc.Auth.ListSessions(t.Context(), userID, other.Token)
	require.NoError(t, err)
	require.Len(t, sessions, 2)
	status, body := b.get("/settings")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "OtherBrowser/1.0")

	var otherID int64
	for _, s := range sessions {
		if s.Current {
			otherID = s.ID
		}
	}
	status, body = b.post("/settings/sessions/"+strconv.FormatInt(otherID, 10)+"/revoke", nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, "OtherBrowser/1.0")
	_, _, err = svc.Auth.SessionUser(t.Context(), other.Token)
	require.ErrorIs(t, err, errors.ErrUnauthorized)
}

func TestRevokeAPIKey(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	_, key, err := svc.Auth.CreateAPIKey(t.Context(), userID, "password1234", "script", domain.ScopeRead, "never")
	require.NoError(t, err)

	status, body := b.get("/settings")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "gf_"+key.Prefix)

	status, body = b.post("/settings/api-keys/"+strconv.FormatInt(key.ID, 10)+"/revoke", nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, "gf_"+key.Prefix, "revoked key is not listed")
}

func TestCreditAccount(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()

	status, body := b.post("/accounts", form{
		"name": "Platinum", "kind": "credit", "currency": "RUB", "balance": "-1000", "credit_limit": "50 000",
	})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Credit and loans")
	assert.Contains(t, visible(body), "49 000 ₽", "available")

	status, body = b.post("/accounts", form{"name": "Cash", "kind": "cash", "currency": "RUB", "credit_limit": "100"})
	require.Equal(t, http.StatusOK, status, "limit ignored for non-credit kinds: "+body)

	accounts, err := svc.Accounts.List(t.Context(), userID)
	require.NoError(t, err)
	card := accounts[1]
	require.Equal(t, "Platinum", card.Name)

	cardPath := "/accounts/" + strconv.FormatInt(card.ID, 10)
	status, body = b.get(cardPath)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="50000"`, "inputs drop zero minor units when they are hidden")
	status, _ = b.post("/settings", form{"timezone": "Europe/Moscow", "show_minor_units": "on"})
	require.Equal(t, http.StatusOK, status)
	status, body = b.get(cardPath)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="50000.00"`)
	status, body = b.postFrom(cardPath, cardPath, form{"name": "Platinum", "kind": "debit", "credit_limit": "60000"})
	require.Equal(t, http.StatusOK, status, body)
	card, err = svc.Accounts.Get(t.Context(), userID, card.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.AccountCredit, card.Kind, "kind kept")
	assert.Equal(t, "60000.00", card.CreditLimit.Fixed(card.Currency))
}

func TestImportUpload(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)
	b.login()

	status, body := b.get("/imports/new")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="tbank"`)
	status, body = b.get("/imports/new?source=tbank")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `name="content"`)

	csv := `"Имя счёта";"Номер карты";"Дата операции";"Сумма операции";"Валюта операции";"Сумма в валюте счёта";` +
		`"Валюта счёта";"Статус";"Категория по-умолчанию";"Ваша категория";"MCC";"Описание";"Сообщение"` + "\n" +
		`"Black";"*1";"29.10.2026 18:48:38";"-1040,00";"RUB";"-1040,00";"RUB";"Ок";"Супермаркеты";"";"";"Самокат";""` + "\n" +
		`"Black";"*1";"29.10.2026 19:00:00";"-50,00";"RUB";"-50,00";"RUB";"FAILED";"Такси";"";"";"Яндекс Go";""` + "\n"

	status, body = b.upload(map[string]string{"source": "tbank"}, csv)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Create new account", "lands on the accounts step")

	status, body = b.get("/imports/1/preview")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Самокат")
	assert.Contains(t, body, `id="skipped"`)
	assert.Contains(t, body, "Яндекс Go")
	assert.Contains(t, body, "FAILED")
	assert.Contains(t, body, "disabled", "import is disabled until mapped")

	status, body = b.post("/imports/1/accounts", form{
		"acc_name": "Black", "acc_currency": "RUB", "acc_id": "0", "acc_new": "Black",
		"acc_kind": "debit", "acc_limit": "",
	})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Create new category", "lands on the categories step")

	status, body = b.post("/imports/1/categories", form{
		"cat_name": "Супермаркеты", "cat_kind": "expense", "cat_id": "0", "cat_new": "Food / Groceries",
	})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Самокат", "lands on the preview step")

	status, body = b.get("/imports/1")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Самокат", "mapped import continues at preview")
	assert.Contains(t, body, "Import 1 row")
	assert.NotContains(t, body, "disabled")

	status, body = b.post("/imports/1/commit", nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Undo import")
	assert.Contains(t, body, "Самокат", "committed import still shows its rows")

	status, _ = b.get("/imports/1/commit")
	assert.Equal(t, http.StatusNotFound, status, "commit is no separate step")

	status, body = b.get("/imports/1/accounts")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Undo import", "committed import has no mapping steps")

	status, _ = b.get("/imports/1/nope")
	assert.Equal(t, http.StatusNotFound, status)

	status, body = b.get("/operations")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, visible(body), "-1 040 ₽")
	status, body = b.get("/operations/filter")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Food / Groceries", `"Parent / Child" created a nested category`)
}

func TestImportPaste(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)
	b.login()

	csv := `"Имя счёта";"Номер карты";"Дата операции";"Сумма операции";"Валюта операции";"Сумма в валюте счёта";` +
		`"Валюта счёта";"Статус";"Категория по-умолчанию";"Ваша категория";"MCC";"Описание";"Сообщение"` + "\n" +
		`"Black";"*1";"29.10.2026 18:48:38";"-1040,00";"RUB";"-1040,00";"RUB";"Ок";"Супермаркеты";"";"";"Самокат";""` + "\n"

	status, body := b.upload(map[string]string{"source": "tbank", "content": csv}, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "pasted.csv")
	assert.Contains(t, body, "Create new account")

	status, body = b.upload(map[string]string{"source": "tbank"}, "")
	require.Equal(t, http.StatusUnprocessableEntity, status, body)
	assert.Equal(t, "choose a CSV file or paste its content", fieldError(body, "file-error"))

	status, body = b.upload(map[string]string{"content": csv}, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "choose what to import")
}

func TestImportSources(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()

	status, body := b.get("/imports/new")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="zenmoney"`)
	assert.Contains(t, body, `value="gigafin"`)
	status, body = b.get("/imports/new?source=gigafin")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "to_account")

	card, err := svc.Accounts.Create(t.Context(), userID, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	gigafin := "date;time;account;amount;currency;category;payee;note;to_account\n" +
		"2026-10-29;18:48;Card;-100;RUB;Food;Shop;;\n" +
		"2026-10-29;19:00;Card;-50;RUB;;;;Cash\n"
	status, body = b.upload(map[string]string{"source": "gigafin", "content": gigafin}, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="`+strconv.FormatInt(card.ID, 10)+`" selected`,
		"an account of the same name is preselected")

	status, body = b.get("/imports/1/preview")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Card → Cash")

	zen := "date;categoryName;payee;comment;outcomeAccountName;outcome;outcomeCurrencyShortTitle;" +
		"incomeAccountName;income;incomeCurrencyShortTitle;createdDate;changedDate;qrCode\n" +
		`2026-10-29;"Transport / Taxi";"YANDEX";;"Black";"425";RUB;"Black";"0";RUB;"2026-10-29 22:13:18";;` + "\n"
	status, body = b.upload(map[string]string{"source": "zenmoney"}, zen)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Create new account", "lands on the accounts step")

	status, body = b.upload(map[string]string{"source": "zenmoney", "content": gigafin}, "")
	require.Equal(t, http.StatusUnprocessableEntity, status, body)
	assert.Contains(t, body, "not a Zenmoney CSV export")
	assert.Contains(t, body, "2026-10-29;18:48;Card", "the pasted content is kept")
}

func TestDeleteAllData(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()

	_, err := svc.Accounts.Create(t.Context(), userID, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)

	status, body := b.get("/settings")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Danger zone")

	status, body = b.postFrom("/settings/delete-data", "/settings", form{"password": "wrong"})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "wrong password")
	accounts, err := svc.Accounts.List(t.Context(), userID)
	require.NoError(t, err)
	assert.Len(t, accounts, 1, "nothing deleted on a wrong password")

	status, body = b.postFrom("/settings/delete-data", "/settings", form{"password": "password1234"})
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `href="/accounts/new"`, "still signed in, on the accounts page")
	assert.Contains(t, body, "No accounts yet")
	accounts, err = svc.Accounts.List(t.Context(), userID)
	require.NoError(t, err)
	assert.Empty(t, accounts)
}

func TestBackup(t *testing.T) {
	t.Parallel()

	const passphrase = "correct horse battery"

	t.Run("not allowed", func(t *testing.T) {
		t.Parallel()

		b, _, _ := newBrowser(t)
		b.login()
		status, body := b.get("/settings")
		require.Equal(t, http.StatusOK, status)
		assert.NotContains(t, body, `action="/settings/backup"`, "hidden from users not allowed")

		status, body = b.postFrom("/settings/backup", "/settings",
			form{"password": "password1234", "passphrase": passphrase})
		require.Equal(t, http.StatusOK, status, "back to the settings page")
		assert.Contains(t, toasts(body), "backups are forbidden")
		assert.NotContains(t, body, "age-encryption.org/v1")
	})

	t.Run("allowed", func(t *testing.T) {
		t.Parallel()

		b, svc, _ := newBrowser(t)
		require.NoError(t, svc.Auth.SetRoleByLogin(t.Context(), "alice", "admin"))
		b.login()

		status, body := b.get("/settings")
		require.Equal(t, http.StatusOK, status)
		assert.Contains(t, body, `action="/settings/backup"`)

		status, body = b.postFrom("/settings/backup", "/settings", form{"password": "", "passphrase": ""})
		require.Equal(t, http.StatusUnprocessableEntity, status)
		assert.Equal(t, "required", fieldError(body, "backup-password-error"))
		assert.Equal(t, "required", fieldError(body, "backup-passphrase-error"))

		status, body = b.postFrom("/settings/backup", "/settings", form{"password": "password1234", "passphrase": "short"})
		require.Equal(t, http.StatusUnprocessableEntity, status)
		assert.Contains(t, fieldError(body, "backup-passphrase-error"), "must be at least")

		status, body = b.postFrom("/settings/backup", "/settings", form{"password": "wrong", "passphrase": passphrase})
		require.Equal(t, http.StatusUnprocessableEntity, status)
		assert.Equal(t, "wrong password", fieldError(body, "backup-password-error"))
		assert.Empty(t, toasts(body), "shown at the field, not as a toast")

		r := b.do(b.request(http.MethodPost, "/settings/backup", form{"password": "password1234", "passphrase": passphrase}))
		require.Equal(t, http.StatusOK, r.status, r.body)
		assert.Regexp(t, `^attachment; filename="gigafin-\d{4}-\d{2}-\d{2}\.db\.age"$`,
			r.header.Get("Content-Disposition"))
		assert.True(t, strings.HasPrefix(r.body, "age-encryption.org/v1\n"), "age encrypted")
	})
}

func TestErrorNotFromURL(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)
	b.login()

	_, body := b.get("/accounts?error=Your+account+is+locked")
	assert.NotContains(t, body, "Your account is locked", "messages come from the server only")
}

func TestSecureCookies(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t, func(c *ui.Config) { c.SecureCookies = true })

	// served directly: a client following the redirect would drop the cookie of the
	// first response
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/login",
		strings.NewReader(form{"login": "alice", "password": "password1234"}.values(t).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	b.srv.Config.Handler.ServeHTTP(rec, req)

	res := rec.Result()
	defer res.Body.Close()
	cookies := res.Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "__Host-gigafin_session", cookies[0].Name)
	assert.True(t, cookies[0].Secure)
	assert.True(t, cookies[0].HttpOnly)
}

func TestImportRates(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	ctx := t.Context()

	status, body := b.get("/imports/new?source=rates")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `action="/imports/rates"`)

	file := "date,from,to,rate\n2026-10-01,USD,RUB,90\n2026-10-03,USD,RUB,91\n"
	_, body = b.postFrom("/imports/rates", "/imports/new?source=rates", form{"content": file})
	assert.Contains(t, body, "exchange rates are off", "rates must be on")

	err := svc.Settings.Set(ctx, userID, domain.Settings{RateSource: domain.RateSourceCBR, PrimaryCurrency: "RUB"})
	require.NoError(t, err)
	require.NoError(t, svc.Rates.Set(ctx, userID, "USD", "2026-10-02", "85"))

	status, body = b.postFrom("/imports/rates", "/imports/new?source=rates", form{"content": file})
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "3 daily rates · 2 new · 1 change a stored rate")
	assert.Contains(t, visible(body), "changed", "the carried 2 October rate replaces 85")
	latest, err := svc.Rates.Latest(ctx, userID, domain.RateSourceCBR)
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, "2026-10-02", timex.FormatDate(latest[0].Date), "preview stores nothing")

	status, body = b.postFrom("/imports/rates/commit", "/imports/rates", form{"content": file})
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Imported 3 daily rates.")
	latest, err = svc.Rates.Latest(ctx, userID, domain.RateSourceCBR)
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, "2026-10-03", timex.FormatDate(latest[0].Date))
	assert.True(t, latest[0].Manual)
}

func TestLanguage(t *testing.T) {
	t.Parallel()

	b, _, _ := newBrowser(t)

	req := b.request(http.MethodGet, "/login", nil)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")
	body := b.do(req).body
	assert.Contains(t, body, `lang="ru"`, "a signed-out page follows the browser")
	assert.Contains(t, body, "Войти")

	b.login()
	_, body = b.get("/settings")
	assert.Contains(t, body, `lang="en"`, "English by default")

	_, body = b.post("/settings", form{"timezone": "Europe/Moscow", "language": "ru"})
	assert.Contains(t, body, `lang="ru"`)
	assert.Contains(t, body, "Настройки")

	_, body = b.post("/settings", form{"timezone": "Europe/Moscow", "language": "xx"})
	assert.Equal(t, "выберите из списка", fieldError(body, "language-error"), "errors are translated")

	_, body = b.post("/settings", form{"timezone": "Europe/Moscow", "language": ""})
	assert.Contains(t, body, `lang="en"`, "empty follows the browser")
}

func TestRulesFlow(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	ctx := t.Context()

	acc, err := svc.Accounts.Create(ctx, userID, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	cafe, err := svc.Categories.Create(ctx, userID, 0, domain.KindExpense, "Cafe", domain.IconInput{})
	require.NoError(t, err)
	food, err := svc.Categories.Create(ctx, userID, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.NoError(t, err)
	op, err := svc.Operations.Create(ctx, userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: acc.ID, CategoryID: food.ID, Amount: money.FromInt(300),
		Date: time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC), Payee: "Coffee Like",
	})
	require.NoError(t, err)

	status, body := b.get("/rules")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "No rules yet")
	status, body = b.get("/settings")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `name="auto_category_rules" checked`, "rules are learned by default")

	status, body = b.get("/rules/new?payee=Coffee+Like&category=" + strconv.FormatInt(cafe.ID, 10))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="Coffee Like"`)

	status, body = b.get("/rules/condition?cond_field=category&cond_op=one_of")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `name="cond_value"`)
	assert.Contains(t, body, `value="one_of" selected`)
	assert.Contains(t, body, `data-label="Cafe"`)
	status, body = b.get("/rules/action?act_type=set_payee")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="set_payee" selected`)

	rule := form{
		"stage": "default", "match": "all",
		"cond_field": []string{"payee", "amount"}, "cond_op": []string{"contains", "between"},
		"cond_value": []string{"coffee", "100 | 500"},
		"act_type":   []string{"set_category", "add_tag"}, "act_value": []string{strconv.FormatInt(cafe.ID, 10), "coffee"},
	}
	status, body = b.post("/rules/preview", rule)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Matches 1 operation")

	status, body = b.post("/rules", form{
		"stage": "default", "match": "all", "cond_field": "amount", "cond_op": "between",
		"cond_value": "1", "act_type": "add_tag", "act_value": "x",
	})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "between takes 2 values", "a condition error is shown in its row")

	status, body = b.post("/rules", rule)
	require.Equal(t, http.StatusOK, status, body)
	text := visible(body)
	assert.Contains(t, text, "Payee contains coffee")
	assert.Contains(t, text, "Amount is between 100 | 500")
	assert.Contains(t, text, "Set category Cafe")
	assert.Contains(t, text, "Add tag coffee")
	rules, _, err := svc.Rules.List(ctx, userID, domain.RuleFilter{}, nil)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	assert.Equal(t, []string{"100", "500"}, rules[0].Conditions[1].Values)
	rulePath := "/rules/" + strconv.FormatInt(rules[0].ID, 10)

	status, body = b.get(rulePath)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="100 | 500"`)

	status, body = b.post(rulePath+"/apply", nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Changed 1 operation.")
	got, err := svc.Operations.Get(ctx, userID, op.ID)
	require.NoError(t, err)
	assert.Equal(t, cafe.ID, got.CategoryID)
	assert.Equal(t, []string{"coffee"}, got.Tags)

	// the payee fills an empty category on the new operation form
	status, body = b.post("/operations/fill", form{
		"type": "expense", "account": acc.ID, "payee": "coffee house", "amount": "200", "date": "2026-10-30",
	})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `value="`+strconv.FormatInt(cafe.ID, 10)+`" selected`)
	assert.Contains(t, body, `value="coffee"`)

	status, body = b.post("/operations/rules?account="+strconv.FormatInt(acc.ID, 10), nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "Rules changed 0 operations.")

	status, body = b.post("/settings", form{"timezone": "Europe/Moscow"})
	require.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, `name="auto_category_rules" checked`)

	status, body = b.post(rulePath+"/delete", nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "No rules yet")
}

func TestEditSwitchesType(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	ctx := t.Context()
	card, err := svc.Accounts.Create(ctx, userID, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	_, err = svc.Accounts.Create(ctx, userID, domain.AccountInput{Name: "Debts", Currency: "RUB"})
	require.NoError(t, err)
	gifts, err := svc.Categories.Create(ctx, userID, 0, domain.KindIncome, "Gifts", domain.IconInput{})
	require.NoError(t, err)
	op, err := svc.Operations.Create(ctx, userID, domain.OperationInput{
		Type: domain.OpIncome, AccountID: card.ID, CategoryID: gifts.ID, Amount: money.MustParse("2000"),
		Date: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), Payee: "Friend",
	})
	require.NoError(t, err)
	opPath := "/operations/" + strconv.FormatInt(op.ID, 10)

	status, body := b.get(opPath + "/edit")
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, opPath+"/edit?type=transfer&amp;from=income", "the type can be switched")

	q := form{
		"type": "transfer", "from": "income", "account": card.ID, "amount": "1500",
		"date": "2026-05-02", "payee": "Friend back",
	}
	status, body = b.get(opPath + "/edit?" + q.values(t).Encode())
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `name="to_account"`)
	assert.Contains(t, body, `<option value="">`, "the source is left to pick")
	assert.Contains(t, body, `value="1500"`, "what was typed is kept")
	assert.Contains(t, body, `value="Friend back"`)
	assert.NotContains(t, body, `name="category"`)
	_, to, ok := strings.Cut(body, `name="to_account"`)
	require.True(t, ok)
	assert.Contains(t, to, `value="`+strconv.FormatInt(card.ID, 10)+`" selected`,
		"money came into the account, so it is the destination")

	// an adjustment is signed, an expense is not
	q = form{"type": "expense", "from": "adjustment", "account": card.ID, "amount": "-30"}
	status, body = b.get(opPath + "/edit?" + q.values(t).Encode())
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `value="30"`)
	assert.NotContains(t, body, `name="to_account"`)

	// a saved expense may be left without a category
	status, body = b.post(opPath, form{
		"type": "expense", "account": card.ID, "amount": "2000", "date": "2026-05-01", "category": "0",
	})
	require.Equal(t, http.StatusOK, status, body)
	saved, err := svc.Operations.Get(ctx, userID, op.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OpExpense, saved.Type)
	assert.Zero(t, saved.CategoryID)
}

func TestCategoryIcon(t *testing.T) {
	t.Parallel()

	b, svc, userID := newBrowser(t)
	b.login()
	ctx := t.Context()

	// a form without a file is not multipart
	status, body := b.post("/categories", form{
		"kind": "expense", "name": "Pets", "icon_kind": "builtin", "icon_value": "paw", "icon_color": "#22c55e",
	})
	require.Equal(t, http.StatusOK, status, body)

	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"kind": "expense", "name": "Cafe", "icon_kind": "custom"} {
		require.NoError(t, mw.WriteField(k, v))
	}
	fw, err := mw.CreateFormFile("icon_image", "cafe.png")
	require.NoError(t, err)
	_, err = fw.Write(png)
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.srv.URL+"/categories", &buf)
	require.NoError(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	r := b.do(req)
	require.Equal(t, http.StatusOK, r.status, r.body)

	cats, err := svc.Categories.Tree(ctx, userID)
	require.NoError(t, err)
	icons := map[string]domain.Category{}
	for _, c := range cats {
		icons[c.Name] = c
	}
	assert.Equal(t, domain.Icon{Kind: domain.IconBuiltin, Value: "paw", Color: "#22c55e"}, icons["Pets"].Icon)
	require.Equal(t, domain.IconCustom, icons["Cafe"].Icon.Kind)

	r = b.do(b.request(http.MethodGet,
		"/categories/"+strconv.FormatInt(icons["Cafe"].ID, 10)+"/icon?v="+icons["Cafe"].Icon.Value, nil))
	require.Equal(t, http.StatusOK, r.status)
	assert.Equal(t, string(png), r.body)
	assert.Equal(t, "image/png", r.header.Get("Content-Type"))
	assert.Equal(t, "nosniff", r.header.Get("X-Content-Type-Options"))
	assert.Contains(t, r.header.Get("Content-Security-Policy"), "sandbox")

	status, _ = b.get("/categories/" + strconv.FormatInt(icons["Pets"].ID, 10) + "/icon")
	assert.Equal(t, http.StatusNotFound, status, "no image for a built-in icon")
}
