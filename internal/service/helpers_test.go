package service_test

import (
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/repository"
	"github.com/ysomad/gigafin/internal/service"
	"github.com/ysomad/gigafin/internal/timex"
)

// _session is the session lifetime of the tests: 30 days, 7 of them idle.
var _session = domain.SessionLifetime{Max: 30 * 24 * time.Hour, Idle: 7 * 24 * time.Hour}

var _logins atomic.Int64

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newUser(t *testing.T, store *repository.Store) int64 {
	t.Helper()
	login := "user" + strconv.FormatInt(_logins.Add(1), 10)
	u, err := store.Write().Users.Create(t.Context(), login, "x", "UTC", domain.RoleUser, time.Now())
	require.NoError(t, err)
	return u.ID
}

// newServices returns services over store on clock that log nowhere. opts gets
// _session and the loan and credit import patterns (?i)loan and (?i)credit unless it
// sets them.
func newServices(t *testing.T, store *repository.Store, clock timex.Clock, opts service.Options) *service.Services {
	t.Helper()
	if opts.Session == (domain.SessionLifetime{}) {
		opts.Session = _session
	}
	if opts.Import.LoanPattern == "" {
		opts.Import.LoanPattern = `(?i)loan`
	}
	if opts.Import.CreditPattern == "" {
		opts.Import.CreditPattern = `(?i)credit`
	}
	s, err := service.New(store, clock, slog.New(slog.DiscardHandler), opts)
	require.NoError(t, err)
	// before the store of the test closes, cleanups running last first
	t.Cleanup(s.Auth.Wait)
	return s
}

func dec(s string) money.Amount {
	return money.MustParse(s)
}

func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := timex.ParseDate(s)
	require.NoError(t, err)
	return d
}

func month(t *testing.T, s string) timex.Month {
	t.Helper()
	m, err := timex.ParseMonth(s)
	require.NoError(t, err)
	return m
}
