package api_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/api"
	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/repository/repotest"
	"github.com/ysomad/gigafin/internal/service"
	"github.com/ysomad/gigafin/internal/timex"
)

type client struct {
	t   *testing.T
	srv *httptest.Server
}

func (c client) do(method, path, token, body string) (int, map[string]any) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(
		c.t.Context(),
		method,
		c.srv.URL+api.PathPrefix+path,
		strings.NewReader(body),
	)
	require.NoError(c.t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.srv.Client().Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(c.t, err)
	var out map[string]any
	if len(raw) > 0 {
		require.NoError(c.t, json.Unmarshal(raw, &out), string(raw))
	}
	return resp.StatusCode, out
}

func TestAPI(t *testing.T) {
	t.Parallel()
	svc, err := service.New(repotest.New(t), timex.System{}, slog.New(slog.DiscardHandler), service.Options{
		Session: domain.SessionLifetime{Max: 30 * 24 * time.Hour, Idle: 7 * 24 * time.Hour},
	})
	require.NoError(t, err)
	a := svc.Auth
	h, err := api.New(svc, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.Handle(api.PathPrefix+"/", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t: t, srv: srv}
	ctx := t.Context()

	u, err := a.CreateUser(ctx, "alice", "password1234", "UTC", "user")
	require.NoError(t, err)
	writeKey, _, err := a.CreateAPIKey(ctx, u.ID, "password1234", "w", domain.ScopeWrite, "never")
	require.NoError(t, err)
	readKey, _, err := a.CreateAPIKey(ctx, u.ID, "password1234", "r", domain.ScopeRead, "never")
	require.NoError(t, err)

	for _, tt := range []struct {
		name       string
		giveMethod string
		giveToken  string
		wantStatus int
		wantCode   string
	}{
		{name: "no key", giveMethod: http.MethodGet, wantStatus: http.StatusUnauthorized, wantCode: "unauthorized"},
		{
			name: "bad key", giveMethod: http.MethodGet, giveToken: "gf_nope_nope",
			wantStatus: http.StatusUnauthorized, wantCode: "unauthorized",
		},
		{
			name: "read key writes", giveMethod: http.MethodPost, giveToken: readKey,
			wantStatus: http.StatusForbidden, wantCode: "forbidden",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := client{t: t, srv: srv}
			status, body := c.do(tt.giveMethod, "/accounts", tt.giveToken, `{"name":"Card","currency":"RUB"}`)
			assert.Equal(t, tt.wantStatus, status)
			assert.Equal(t, tt.wantCode, body["code"])
		})
	}

	status, acc := c.do(http.MethodPost, "/accounts", writeKey, `{"name":"Card","currency":"RUB"}`)
	require.Equal(t, http.StatusCreated, status, acc)
	assert.Equal(t, "0.00", acc["balance"])

	status, body := c.do(http.MethodPost, "/accounts", writeKey, `{"name":"Card","currency":"RUB"}`)
	assert.Equal(t, http.StatusConflict, status, body)

	status, food := c.do(http.MethodPost, "/categories", writeKey, `{"name":"Food","kind":"expense"}`)
	require.Equal(t, http.StatusCreated, status, food)
	status, groceries := c.do(http.MethodPost, "/categories", writeKey,
		`{"name":"Groceries","parent_id":`+num(t, food["id"])+`}`)
	require.Equal(t, http.StatusCreated, status, groceries)

	status, pets := c.do(http.MethodPost, "/categories", writeKey,
		`{"name":"Pets","kind":"expense","icon":{"kind":"builtin","value":"paw","color":"#22C55E"}}`)
	require.Equal(t, http.StatusCreated, status, pets)
	assert.Equal(t, map[string]any{"kind": "builtin", "value": "paw", "color": "#22c55e"}, pets["icon"])
	assert.NotContains(t, food, "icon", "no icon is unset")

	// a 1x1 PNG
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	status, body = c.do(http.MethodPut, "/categories/"+num(t, groceries["id"])+"/icon", writeKey,
		`{"kind":"custom","image":"`+png+`"}`)
	require.Equal(t, http.StatusOK, status, body)
	icon, ok := body["icon"].(map[string]any)
	require.True(t, ok, body)
	assert.Equal(t, "custom", icon["kind"])

	status, body = c.do(http.MethodPut, "/categories/"+num(t, groceries["id"])+"/icon", writeKey,
		`{"kind":"custom","image":"PHN2Zz4="}`)
	assert.Equal(t, http.StatusBadRequest, status, "an svg is not an image")
	assert.Equal(t, "bad_request", body["code"])

	status, body = c.do(http.MethodPut, "/categories/"+num(t, groceries["id"])+"/icon", writeKey, `{"kind":"none"}`)
	require.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, "icon")

	status, body = c.do(http.MethodPut, "/categories/"+num(t, groceries["id"])+"/icon", readKey, `{"kind":"none"}`)
	assert.Equal(t, http.StatusForbidden, status, body)

	status, body = c.do(http.MethodGet, "/categories/icons?q=dog&limit=3", readKey, "")
	require.Equal(t, http.StatusOK, status, body)
	items, ok := body["items"].([]any)
	require.True(t, ok, body)
	assert.Equal(t, "dog", items[0])

	status, body = c.do(http.MethodPost, "/operations", writeKey, `{"type":"expense","account_id":`+num(t, acc["id"])+
		`,"date":"2026-10-31","category_id":`+num(t, groceries["id"])+`,"amount":"10.123"}`)
	assert.Equal(t, http.StatusBadRequest, status, body)

	status, body = c.do(http.MethodPost, "/operations", writeKey, `{"type":"bogus"}`)
	assert.Equal(t, http.StatusBadRequest, status, body)
	assert.Equal(t, "bad_request", body["code"])

	status, body = c.do(http.MethodPost, "/accounts", writeKey,
		`{"name":"`+strings.Repeat("x", 2<<20)+`","currency":"RUB"}`)
	assert.Equal(t, http.StatusRequestEntityTooLarge, status, "body over the limit")
	assert.Equal(t, "bad_request", body["code"])

	status, op := c.do(http.MethodPost, "/operations", writeKey, `{"type":"expense","account_id":`+num(t, acc["id"])+
		`,"date":"2026-10-31","time":"12:30","payee":"Shop","category_id":`+num(t, groceries["id"])+`,"amount":"12.5"}`)
	require.Equal(t, http.StatusCreated, status, op)
	assert.Equal(t, "12.50", op["amount"])
	assert.Equal(t, "2026-10-31", op["date"])
	assert.Equal(t, groceries["id"], op["category_id"])
	assert.NotContains(t, op, "origin_id")
	assert.Equal(t, []any{}, op["tags"])
	assert.NotContains(t, op, "updated_at", "not set on create")

	status, split := c.do(http.MethodPost, "/operations/"+num(t, op["id"])+"/split", writeKey,
		`{"parts":[{"category_id":`+num(t, groceries["id"])+`,"amount":"10.5"},{"category_id":`+num(t, food["id"])+
			`,"amount":"2","note":"gum"}]}`)
	require.Equal(t, http.StatusOK, status, split)
	parts, ok := split["items"].([]any)
	require.True(t, ok)
	require.Len(t, parts, 2)
	first, ok := parts[0].(map[string]any)
	require.True(t, ok)
	second, ok := parts[1].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "10.50", first["amount"])
	assert.Equal(t, op["id"], first["origin_id"])
	assert.Equal(t, op["id"], second["origin_id"])
	assert.Equal(t, "gum", second["note"])

	status, body = c.do(http.MethodPost, "/operations/"+num(t, op["id"])+"/split", readKey,
		`{"parts":[{"category_id":1,"amount":"1"},{"category_id":1,"amount":"1"}]}`)
	assert.Equal(t, http.StatusForbidden, status, body)

	status, list := c.do("QUERY", "/operations", readKey, `{"page_size":10}`)
	require.Equal(t, http.StatusOK, status, list)
	assert.Len(t, list["items"], 2)
	status, tagged := c.do(http.MethodPut, "/operations/"+num(t, second["id"]), writeKey,
		`{"type":"expense","account_id":`+num(t, acc["id"])+`,"date":"2026-10-31","category_id":`+num(t, food["id"])+
			`,"amount":"2","tags":["trip"]}`)
	require.Equal(t, http.StatusOK, status, tagged)
	assert.Equal(t, []any{"trip"}, tagged["tags"])
	assert.Contains(t, tagged, "updated_at")
	status, list = c.do("QUERY", "/operations", readKey, `{"filter":{"tags":["trip","none"]}}`)
	require.Equal(t, http.StatusOK, status, list)
	assert.Len(t, list["items"], 1)
	status, list = c.do("QUERY", "/operations", readKey, `{"filter":{"amount_min":"5"}}`)
	require.Equal(t, http.StatusOK, status, list)
	assert.Len(t, list["items"], 1)
	status, list = c.do("QUERY", "/operations", readKey, `{"filter":{"amount_min":"2","amount_max":"2"}}`)
	require.Equal(t, http.StatusOK, status, list)
	assert.Len(t, list["items"], 1)
	status, body = c.do("QUERY", "/operations", readKey, `{"filter":{"amount_min":"5","amount_max":"2"}}`)
	assert.Equal(t, http.StatusBadRequest, status, body)
	for sort, want := range map[string]string{"smallest_first": "2.00", "largest_first": "10.50"} {
		status, list = c.do("QUERY", "/operations", readKey, `{"sort":"`+sort+`","page_size":1}`)
		require.Equal(t, http.StatusOK, status, list)
		items, ok := list["items"].([]any)
		require.True(t, ok)
		require.Len(t, items, 1)
		first, ok := items[0].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, want, first["amount"], sort)
		assert.Contains(t, list, "next_page_cursor", sort)
	}
	status, body = c.do("QUERY", "/operations", readKey, `{"sort":"cheapest"}`)
	assert.Equal(t, http.StatusBadRequest, status, body)

	status, got := c.do(http.MethodGet, "/accounts/"+num(t, acc["id"]), readKey, "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "-12.50", got["balance"])

	balancePath := "/accounts/" + num(t, acc["id"]) + "/balance"
	status, body = c.do(http.MethodPost, balancePath, readKey, `{"balance":"-20","date":"2026-10-31"}`)
	assert.Equal(t, http.StatusForbidden, status, body)
	status, adj := c.do(http.MethodPost, balancePath, writeKey,
		`{"balance":"-20","date":"2026-10-31","category_id":`+num(t, groceries["id"])+`}`)
	require.Equal(t, http.StatusOK, status, adj)
	assert.Equal(t, map[string]any{"balance": "-20.00"}, pick(t, adj["account"], "balance"))
	assert.Equal(t, map[string]any{"type": "expense", "amount": "7.50"}, pick(t, adj["operation"], "type", "amount"))
	status, adj = c.do(http.MethodPost, balancePath, writeKey, `{"balance":"-20","date":"2026-10-31"}`)
	require.Equal(t, http.StatusOK, status, adj)
	assert.NotContains(t, adj, "operation", "the balance already matched")
	status, body = c.do(http.MethodPost, balancePath, writeKey,
		`{"balance":"-10","date":"2026-10-31","category_id":`+num(t, groceries["id"])+`}`)
	assert.Equal(t, http.StatusBadRequest, status, body)
	status, adj = c.do(http.MethodPost, balancePath, writeKey, `{"balance":"-12.50","date":"2026-10-31"}`)
	require.Equal(t, http.StatusOK, status, adj)
	assert.Equal(t, map[string]any{"type": "adjustment"}, pick(t, adj["operation"], "type"))

	status, _ = c.do(http.MethodPut, "/plans", writeKey,
		`{"category_id":`+num(t, food["id"])+`,"month":"2026-10","currency":"RUB","amount":"500"}`)
	assert.Equal(t, http.StatusNoContent, status)
	status, plans := c.do(http.MethodGet, "/plans?month=2026-10", readKey, "")
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, plans["items"], 1)
	status, body = c.do(http.MethodGet, "/plans?month=bad", readKey, "")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, `month: string: no regex match: ^\d{4}-\d{2}$`, body["message"], "no ogen prefix")

	status, body = c.do(http.MethodGet, "/imports", readKey, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, []any{}, body["items"])
	status, body = c.do(http.MethodGet, "/banks/accounts", readKey, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, []any{}, body["items"], "no bank is enabled")
	status, body = c.do(http.MethodGet,
		"/banks/tbank/inspect?from=2026-10-01T00:00:00Z&to=2026-10-02T00:00:00Z", readKey, "")
	assert.Equal(t, http.StatusConflict, status, body)
	assert.Equal(t, "T-Bank: sync is disabled: conflict", body["message"])
	status, body = c.do(http.MethodGet, "/banks/nope/inspect?from=2026-10-01T00:00:00Z&to=2026-10-02T00:00:00Z",
		readKey, "")
	assert.Equal(t, http.StatusBadRequest, status, body)

	status, _ = c.do(http.MethodDelete, "/operations/"+num(t, op["id"]), writeKey, "")
	assert.Equal(t, http.StatusNoContent, status)
	status, body = c.do(http.MethodGet, "/operations/"+num(t, op["id"]), readKey, "")
	assert.Equal(t, http.StatusNotFound, status, body)
}

func num(t *testing.T, v any) string {
	t.Helper()
	f, ok := v.(float64)
	require.True(t, ok, "id %v is not a number", v)
	return strconv.FormatInt(int64(f), 10)
}

func TestAPIRules(t *testing.T) {
	t.Parallel()
	svc, err := service.New(repotest.New(t), timex.System{}, slog.New(slog.DiscardHandler), service.Options{
		Session: domain.SessionLifetime{Max: 30 * 24 * time.Hour, Idle: 7 * 24 * time.Hour},
	})
	require.NoError(t, err)
	h, err := api.New(svc, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.Handle(api.PathPrefix+"/", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t: t, srv: srv}
	ctx := t.Context()

	u, err := svc.Auth.CreateUser(ctx, "alice", "password1234", "UTC", "user")
	require.NoError(t, err)
	key, _, err := svc.Auth.CreateAPIKey(ctx, u.ID, "password1234", "w", domain.ScopeWrite, "never")
	require.NoError(t, err)
	readKey, _, err := svc.Auth.CreateAPIKey(ctx, u.ID, "password1234", "r", domain.ScopeRead, "never")
	require.NoError(t, err)

	status, acc := c.do(http.MethodPost, "/accounts", key, `{"name":"Card","currency":"RUB"}`)
	require.Equal(t, http.StatusCreated, status, acc)
	status, cafe := c.do(http.MethodPost, "/categories", key, `{"name":"Cafe","kind":"expense"}`)
	require.Equal(t, http.StatusCreated, status, cafe)

	status, settings := c.do(http.MethodGet, "/rules/settings", readKey, "")
	require.Equal(t, http.StatusOK, status, settings)
	assert.Equal(t, true, settings["is_learning"])
	status, _ = c.do(http.MethodPut, "/rules/settings", key, `{"is_learning":false}`)
	require.Equal(t, http.StatusNoContent, status)

	status, body := c.do(http.MethodPost, "/rules", key,
		`{"conditions":[{"field":"payee","op":"between","values":["a"]}],"actions":[{"type":"add_tag","value":"x"}]}`)
	assert.Equal(t, http.StatusBadRequest, status, body)

	status, rule := c.do(http.MethodPost, "/rules", key,
		`{"conditions":[{"field":"payee","op":"contains","values":["coffee"]}],`+
			`"actions":[{"type":"set_category","value":"`+num(t, cafe["id"])+`"}]}`)
	require.Equal(t, http.StatusCreated, status, rule)
	assert.Equal(t, "default", rule["stage"])
	assert.Equal(t, "all", rule["match"])
	assert.Equal(t, "user", rule["origin"])
	id := num(t, rule["id"])

	status, op := c.do(http.MethodPost, "/operations", key, `{"type":"expense","account_id":`+num(t, acc["id"])+
		`,"date":"2026-10-31","payee":"Coffee Like","amount":"5"}`)
	require.Equal(t, http.StatusCreated, status, op)
	assert.Equal(t, cafe["id"], op["category_id"], "the rule fills the category")

	status, list := c.do(http.MethodGet, "/rules", readKey, "")
	require.Equal(t, http.StatusOK, status, list)
	assert.Len(t, list["items"], 1)
	assert.NotContains(t, list, "next_page_cursor", "last page")

	status, second := c.do(http.MethodPost, "/rules", key,
		`{"conditions":[{"field":"payee","op":"is","values":["tea"]}],"actions":[{"type":"add_tag","value":"tea"}]}`)
	require.Equal(t, http.StatusCreated, status, second)
	status, list = c.do(http.MethodGet, "/rules?page_size=1", readKey, "")
	require.Equal(t, http.StatusOK, status, list)
	require.Len(t, list["items"], 1)
	assert.Equal(t, id, list["next_page_cursor"])
	cursor, ok := list["next_page_cursor"].(string)
	require.True(t, ok)
	status, list = c.do(http.MethodGet, "/rules?page_size=1&page_cursor="+cursor, readKey, "")
	require.Equal(t, http.StatusOK, status, list)
	require.Len(t, list["items"], 1)
	page, ok := list["items"].([]any)
	require.True(t, ok)
	last, ok := page[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, second["id"], last["id"])
	assert.NotContains(t, list, "next_page_cursor", "last page")
	status, body = c.do(http.MethodGet, "/rules?page_cursor=x", readKey, "")
	assert.Equal(t, http.StatusBadRequest, status, body)
	status, _ = c.do(http.MethodDelete, "/rules/"+num(t, second["id"]), key, "")
	require.Equal(t, http.StatusNoContent, status)

	status, rule = c.do(http.MethodPut, "/rules/"+id, key,
		`{"stage":"post","match":"any","conditions":[{"field":"amount","op":"gt","values":["1"]}],`+
			`"actions":[{"type":"add_tag","value":"big"}]}`)
	require.Equal(t, http.StatusOK, status, rule)
	assert.Equal(t, "post", rule["stage"])
	assert.Contains(t, rule, "updated_at")

	status, res := c.do(http.MethodPost, "/rules/"+id+"/apply", key, "")
	require.Equal(t, http.StatusOK, status, res)
	assert.InDelta(t, 1, res["changed"], 0)

	status, res = c.do(http.MethodPost, "/rules/run", key, `{}`)
	require.Equal(t, http.StatusOK, status, res)
	assert.InDelta(t, 0, res["changed"], 0, "already tagged")

	status, got := c.do(http.MethodGet, "/operations/"+num(t, op["id"]), readKey, "")
	require.Equal(t, http.StatusOK, status, got)
	assert.Equal(t, []any{"big"}, got["tags"])

	status, body = c.do(http.MethodPost, "/rules/run", readKey, `{}`)
	assert.Equal(t, http.StatusForbidden, status, body)

	status, _ = c.do(http.MethodDelete, "/rules/"+id, key, "")
	assert.Equal(t, http.StatusNoContent, status)
	status, body = c.do(http.MethodGet, "/rules/"+id, key, "")
	assert.Equal(t, http.StatusNotFound, status, body)
}

// pick returns the fields keys of the JSON object v.
func pick(t *testing.T, v any, keys ...string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	require.True(t, ok, "not an object: %v", v)
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		out[k] = m[k]
	}
	return out
}
