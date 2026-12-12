package service_test

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/pagination"
	"github.com/ysomad/gigafin/internal/repository"
	"github.com/ysomad/gigafin/internal/repository/repotest"
	"github.com/ysomad/gigafin/internal/service"
	"github.com/ysomad/gigafin/internal/timex"
)

type fixture struct {
	svc       *service.Services
	userID    int64
	card      domain.Account
	cash      domain.Account
	usd       domain.Account
	groceries domain.Category
	cafe      domain.Category
	salary    domain.Category
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	d := repotest.New(t)
	svc := newServices(t, d, timex.System{}, service.Options{})
	uid := newUser(t, d)
	ctx := t.Context()

	f := fixture{svc: svc, userID: uid}
	var err error
	f.card, err = svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	f.cash, err = svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Cash", Currency: "rub"})
	require.NoError(t, err)
	f.usd, err = svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Dollars", Currency: "USD"})
	require.NoError(t, err)

	food, err := svc.Categories.Create(ctx, uid, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.NoError(t, err)
	f.groceries, err = svc.Categories.Create(ctx, uid, food.ID, "", "Groceries", domain.IconInput{})
	require.NoError(t, err)
	f.cafe, err = svc.Categories.Create(ctx, uid, food.ID, "", "Cafe", domain.IconInput{})
	require.NoError(t, err)
	work, err := svc.Categories.Create(ctx, uid, 0, domain.KindIncome, "Work", domain.IconInput{})
	require.NoError(t, err)
	f.salary, err = svc.Categories.Create(ctx, uid, work.ID, domain.KindExpense, "Salary", domain.IconInput{})
	require.NoError(t, err)
	return f
}

func (f fixture) balance(t *testing.T, id int64) string {
	t.Helper()
	a, err := f.svc.Accounts.Get(t.Context(), f.userID, id)
	require.NoError(t, err)
	return a.Balance.Fixed("RUB")
}

func TestCategoryKindInheritedAndTwoLevels(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	assert.Equal(t, domain.KindIncome, f.salary.Kind, "cat2 takes the parent kind")
	_, err := f.svc.Categories.Create(t.Context(), f.userID, f.groceries.ID, "", "Too deep", domain.IconInput{})
	require.ErrorIs(t, err, errors.ErrInvalid)

	_, err = f.svc.Categories.Create(t.Context(), f.userID, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.ErrorIs(t, err, errors.ErrExists)
}

func TestCategoryIcon(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	icon := func(id int64) domain.Icon {
		t.Helper()
		c, _, err := f.svc.Categories.Get(ctx, f.userID, id)
		require.NoError(t, err)
		return c.Icon
	}

	pets, err := f.svc.Categories.Create(ctx, f.userID, 0, domain.KindExpense, "Pets",
		domain.IconInput{Kind: domain.IconBuiltin, Value: "paw", Color: "#22c55e"})
	require.NoError(t, err)
	assert.Equal(t, domain.Icon{Kind: domain.IconBuiltin, Value: "paw", Color: "#22c55e"}, icon(pets.ID))
	assert.Zero(t, icon(f.cafe.ID), "a category has no icon unless set")

	_, err = f.svc.Categories.SetIcon(ctx, f.userID, f.cafe.ID, domain.IconInput{Kind: domain.IconCustom, Image: png})
	require.NoError(t, err)
	custom := icon(f.cafe.ID)
	assert.Equal(t, domain.IconCustom, custom.Kind)
	img, err := f.svc.Categories.IconImage(ctx, f.userID, f.cafe.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.IconImage{ContentType: "image/png", Data: png}, img)

	// the edit form posts a custom icon without a file to keep it
	require.NoError(t, f.svc.Categories.Update(ctx, f.userID, f.cafe.ID, "Coffee", 0,
		domain.IconInput{Kind: domain.IconCustom}, false))
	assert.Equal(t, custom, icon(f.cafe.ID))

	_, err = f.svc.Categories.SetIcon(ctx, f.userID, f.cafe.ID, domain.IconInput{Kind: domain.IconEmoji, Value: "☕"})
	require.NoError(t, err)
	assert.Equal(t, domain.Icon{Kind: domain.IconEmoji, Value: "☕"}, icon(f.cafe.ID))
	_, err = f.svc.Categories.IconImage(ctx, f.userID, f.cafe.ID)
	require.ErrorIs(t, err, errors.ErrNotFound, "the image goes with the custom icon")

	_, err = f.svc.Categories.SetIcon(ctx, f.userID, f.cafe.ID, domain.IconInput{Kind: domain.IconBuiltin, Value: "nope"})
	require.ErrorIs(t, err, errors.ErrInvalid)
	assert.Equal(t, domain.Icon{Kind: domain.IconEmoji, Value: "☕"}, icon(f.cafe.ID), "a failed icon changes nothing")

	// the color of a cat2 goes to its cat1 and the other cat2s of it, which keep their icons
	require.NoError(t, f.svc.Categories.Update(ctx, f.userID, f.groceries.ID, "Groceries", 0,
		domain.IconInput{Kind: domain.IconBuiltin, Value: "paw", Color: "#ef4444"}, true))
	assert.Equal(t, domain.Icon{Kind: domain.IconEmoji, Value: "☕", Color: "#ef4444"}, icon(f.cafe.ID))
	assert.Equal(t, "#ef4444", icon(f.groceries.ParentID).Color)
	assert.Equal(t, "#22c55e", icon(pets.ID).Color, "another group keeps its color")
	// and of a cat1 to its cat2s
	require.NoError(t, f.svc.Categories.Update(ctx, f.userID, f.groceries.ParentID, "Food", 0,
		domain.IconInput{Kind: domain.IconBuiltin, Value: "paw", Color: "#22c55e"}, true))
	assert.Equal(t, "#22c55e", icon(f.cafe.ID).Color)
	assert.Equal(t, "#22c55e", icon(f.groceries.ID).Color)

	_, err = f.svc.Categories.SetIcon(ctx, f.userID+1, f.cafe.ID, domain.IconInput{})
	require.ErrorIs(t, err, errors.ErrNotFound, "another user's category")
}

func TestSplitOperation(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type:       domain.OpExpense,
		AccountID:  f.card.ID,
		CategoryID: f.groceries.ID,
		Amount:     dec("1040"),
		Date:       day(t, "2026-10-05"),
		Time:       "18:48:38",
		Payee:      "Market",
		Note:       "weekly",
	})
	require.NoError(t, err)
	assert.False(t, op.IsSplit())

	parts, err := f.svc.Operations.Split(ctx, f.userID, op.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ID, Amount: dec("700.50")},
		{CategoryID: f.cafe.ID, Amount: dec("339.50"), Note: "coffee"},
	})
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, op.ID, parts[0].ID)
	assert.NotEqual(t, op.ID, parts[1].ID)
	for _, p := range parts {
		assert.Equal(t, op.ID, p.OriginID)
		assert.Equal(t, "18:48", p.Time)
		assert.Equal(t, "Market", p.Payee)
	}
	assert.Equal(t, "700.50", parts[0].Amount.Fixed("RUB"))
	assert.Equal(t, "weekly", parts[0].Note)
	assert.Equal(t, f.cafe.ID, parts[1].CategoryID)
	assert.Equal(t, "coffee", parts[1].Note)
	assert.Equal(t, "-1040.00", f.balance(t, f.card.ID))

	_, err = f.svc.Operations.Split(ctx, f.userID, op.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ID, Amount: dec("700")}, {CategoryID: f.cafe.ID, Amount: dec("1")},
	})
	require.ErrorIs(t, err, errors.ErrInvalid, "parts must add up to the amount")

	// parts are independent operations
	op, err = f.svc.Operations.Update(ctx, f.userID, parts[1].ID, domain.OperationInput{
		Type:       domain.OpExpense,
		AccountID:  f.card.ID,
		CategoryID: f.cafe.ID,
		Amount:     dec("300"),
		Date:       day(t, "2026-10-06"),
	})
	require.NoError(t, err)
	assert.Equal(t, parts[0].ID, op.OriginID, "an edited part stays in its split")
	require.NoError(t, f.svc.Operations.Delete(ctx, f.userID, parts[0].ID))
	assert.Equal(t, "-300.00", f.balance(t, f.card.ID))

	ops, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	require.Len(t, ops, 1)
	assert.True(t, ops[0].IsSplit())
}

func TestUnsplitOperation(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type:       domain.OpExpense,
		AccountID:  f.card.ID,
		CategoryID: f.groceries.ID,
		Amount:     dec("1040"),
		Date:       day(t, "2026-10-05"),
		Payee:      "Market",
		Note:       "weekly",
		Tags:       []string{"food"},
	})
	require.NoError(t, err)

	_, err = f.svc.Operations.Unsplit(ctx, f.userID, op.ID)
	require.ErrorIs(t, err, errors.ErrInvalid, "an operation that is not split")

	parts, err := f.svc.Operations.Split(ctx, f.userID, op.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ID, Amount: dec("700")}, {CategoryID: f.cafe.ID, Amount: dec("340")},
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Split(ctx, f.userID, parts[1].ID, []domain.SplitPart{
		{CategoryID: f.cafe.ID, Amount: dec("300"), Note: "coffee"}, {CategoryID: f.cafe.ID, Amount: dec("40")},
	})
	require.NoError(t, err)

	merged, err := f.svc.Operations.Unsplit(ctx, f.userID, parts[1].ID)
	require.NoError(t, err)
	assert.Equal(t, op.ID, merged.ID)
	assert.False(t, merged.IsSplit())
	assert.Equal(t, "1040.00", merged.Amount.Fixed("RUB"))
	merged, err = f.svc.Operations.Get(ctx, f.userID, merged.ID)
	require.NoError(t, err)
	assert.Equal(t, f.groceries.ID, merged.CategoryID)
	assert.Equal(t, "weekly; coffee", merged.Note)
	assert.Equal(t, []string{"food"}, merged.Tags)
	assert.Equal(t, "-1040.00", f.balance(t, f.card.ID))

	ops, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	require.Len(t, ops, 1)
	assert.Equal(t, op.ID, ops[0].ID)
}

func TestListOrder(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	create := func(tm string) domain.Operation {
		op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
			Type:       domain.OpExpense,
			AccountID:  f.card.ID,
			CategoryID: f.groceries.ID,
			Amount:     dec("10"),
			Date:       day(t, "2026-11-16"),
			Time:       tm,
		})
		require.NoError(t, err)
		return op
	}
	evening := create("18:00")
	afternoon := create("16:09")
	untimed := create("")
	night := create("20:00")
	// the new part gets an id above every operation of the day
	parts, err := f.svc.Operations.Split(ctx, f.userID, evening.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ID, Amount: dec("6")},
		{CategoryID: f.cafe.ID, Amount: dec("4")},
	})
	require.NoError(t, err)
	want := []int64{night.ID, parts[1].ID, parts[0].ID, afternoon.ID, untimed.ID}

	ops, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	ids := make([]int64, len(ops))
	for i, op := range ops {
		ids[i] = op.ID
	}
	assert.Equal(t, want, ids, "newest time first, parts of a split together, no time last")

	// pages of one item seek through the same order
	var (
		paged []int64
		p     = pagination.NewParams(domain.OpCursor{}, 1)
	)
	for {
		ops, next, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{}, p)
		require.NoError(t, err)
		for _, op := range ops {
			paged = append(paged, op.ID)
		}
		if next.IsZero() {
			break
		}
		p.After, err = domain.ParseOpCursor(next.String())
		require.NoError(t, err)
	}
	assert.Equal(t, want, paged)
}

func TestListSort(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	create := func(in domain.OperationInput) int64 {
		op, err := f.svc.Operations.Create(ctx, f.userID, in)
		require.NoError(t, err)
		return op.ID
	}
	// absolute amounts in minor units: 1000, 5000, 550, 3000, 1000
	a := create(domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, CategoryID: f.groceries.ID, Amount: dec("10"),
		Date: day(t, "2026-10-01"),
	})
	b := create(domain.OperationInput{
		Type: domain.OpIncome, AccountID: f.card.ID, CategoryID: f.salary.ID, Amount: dec("50"),
		Date: day(t, "2026-10-02"),
	})
	c := create(domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.usd.ID, CategoryID: f.cafe.ID, Amount: dec("5.5"),
		Date: day(t, "2026-10-03"),
	})
	d := create(domain.OperationInput{
		Type: domain.OpAdjustment, AccountID: f.card.ID, Amount: dec("-30"), Date: day(t, "2026-10-04"),
	})
	e := create(domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, CategoryID: f.groceries.ID, Amount: dec("10"),
		Date: day(t, "2026-10-05"),
	})

	tests := []struct {
		sort domain.OpSort
		want []int64
	}{
		{"", []int64{e, d, c, b, a}},
		{domain.SortNewestFirst, []int64{e, d, c, b, a}},
		{domain.SortOldestFirst, []int64{a, b, c, d, e}},
		// equal amounts by date as newest_first and oldest_first
		{domain.SortLargestFirst, []int64{b, d, e, a, c}},
		{domain.SortSmallestFirst, []int64{c, a, e, d, b}},
	}
	for _, tt := range tests {
		ops, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{Sort: tt.sort},
			pagination.NewParams(domain.OpCursor{}, 0))
		require.NoError(t, err)
		ids := make([]int64, len(ops))
		for i, op := range ops {
			ids[i] = op.ID
		}
		assert.Equal(t, tt.want, ids, tt.sort)

		// pages of two items seek through the same order
		var (
			paged []int64
			p     = pagination.NewParams(domain.OpCursor{}, 2)
		)
		for {
			ops, next, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{Sort: tt.sort}, p)
			require.NoError(t, err)
			for _, op := range ops {
				paged = append(paged, op.ID)
			}
			if next.IsZero() {
				break
			}
			p.After, err = domain.ParseOpCursor(next.String())
			require.NoError(t, err)
		}
		assert.Equal(t, tt.want, paged, tt.sort)
	}

	_, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{Sort: "date"},
		pagination.NewParams(domain.OpCursor{}, 0))
	require.ErrorIs(t, err, errors.ErrInvalid)
}

func TestOperationValidation(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	tests := []struct {
		name string
		give domain.OperationInput
	}{
		{name: "no amount", give: domain.OperationInput{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"), CategoryID: f.groceries.ID,
		}},
		{name: "income category on expense", give: domain.OperationInput{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
			CategoryID: f.salary.ID, Amount: dec("9"),
		}},
		{name: "too precise", give: domain.OperationInput{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
			CategoryID: f.groceries.ID, Amount: dec("9.001"),
		}},
		{name: "transfer across currencies", give: domain.OperationInput{
			Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.usd.ID, Date: day(t, "2026-10-01"), Amount: dec("10"),
		}},
		{name: "transfer to itself", give: domain.OperationInput{
			Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.card.ID, Date: day(t, "2026-10-01"), Amount: dec("10"),
		}},
		{name: "transfer with category", give: domain.OperationInput{
			Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.cash.ID, Date: day(t, "2026-10-01"), Amount: dec("10"),
			CategoryID: f.groceries.ID,
		}},
		{name: "no date", give: domain.OperationInput{
			Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.cash.ID, Amount: dec("10"),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := f.svc.Operations.Create(t.Context(), f.userID, tt.give)
			require.ErrorIs(t, err, errors.ErrInvalid)
		})
	}
}

func TestTopLevelCategoryOnSplit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
		CategoryID: f.groceries.ParentID, Amount: dec("10"),
	})
	require.NoError(t, err)
	parts, err := f.svc.Operations.Split(ctx, f.userID, op.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ParentID, Amount: dec("9")},
		{CategoryID: f.cafe.ID, Amount: dec("1")},
	})
	require.NoError(t, err)
	assert.Equal(t, f.groceries.ParentID, parts[0].CategoryID)

	reports, _, err := f.svc.Plans.Report(ctx, f.userID, month(t, "2026-10"))
	require.NoError(t, err)
	rows := reports[domain.KindExpense]
	require.Len(t, rows, 2)
	assert.Equal(t, "Food", rows[0].Category.Name)
	assert.Equal(t, "10", rows[0].Spent.String(), "cat1 counts its own operations and its children")
	assert.Equal(t, "Cafe", rows[1].Category.Name)
}

func TestBalancesWithTransferAndAdjustment(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	_, err := f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("1000"), day(t, "2026-10-01"), 0)
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpIncome, AccountID: f.card.ID, Date: day(t, "2026-10-02"),
		CategoryID: f.salary.ID, Amount: dec("500"),
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.cash.ID, Date: day(t, "2026-10-03"), Amount: dec("300"),
	})
	require.NoError(t, err)

	assert.Equal(t, "1200.00", f.balance(t, f.card.ID))
	assert.Equal(t, "300.00", f.balance(t, f.cash.ID))

	op, err := f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("1150.5"), day(t, "2026-10-04"), 0)
	require.NoError(t, err)
	assert.Equal(t, domain.OpAdjustment, op.Type)
	assert.Equal(t, "-49.50", op.Amount.Fixed("RUB"))
	assert.Equal(t, "1150.50", f.balance(t, f.card.ID))

	op, err = f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("1150.5"), day(t, "2026-10-04"), 0)
	require.NoError(t, err)
	assert.Zero(t, op.ID, "no adjustment when balance matches")

	op, err = f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("900"), day(t, "2026-10-02"), 0)
	require.NoError(t, err)
	assert.Equal(t, "-600.00", op.Amount.Fixed("RUB"), "from the balance at the end of the date")
	assert.Equal(t, "550.50", f.balance(t, f.card.ID), "later operations still count")

	err = f.svc.Accounts.Delete(ctx, f.userID, f.cash.ID)
	require.ErrorIs(t, err, errors.ErrConflict)
}

func TestSetBalanceWithCategory(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	op, err := f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("-200"), day(t, "2026-10-01"), f.groceries.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OpExpense, op.Type)
	assert.Equal(t, "200.00", op.Amount.Fixed("RUB"))
	assert.Equal(t, f.groceries.ID, op.CategoryID)
	assert.Equal(t, "-200.00", f.balance(t, f.card.ID))

	op, err = f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("300"), day(t, "2026-10-02"), f.salary.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OpIncome, op.Type)
	assert.Equal(t, "500.00", op.Amount.Fixed("RUB"))
	assert.Equal(t, "300.00", f.balance(t, f.card.ID))

	_, err = f.svc.Accounts.SetBalance(ctx, f.userID, f.card.ID, dec("100"), day(t, "2026-10-02"), f.salary.ID)
	require.ErrorIs(t, err, errors.ErrInvalid, "the balance goes down, salary is income")
	assert.Equal(t, "300.00", f.balance(t, f.card.ID))
}

func TestListOperationsFiltersAndPages(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	for i := 1; i <= 5; i++ {
		cat := f.groceries.ID
		if i%2 == 0 {
			cat = f.cafe.ID
		}
		_, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-0"+strconv.Itoa(i)),
			Payee:      "shop " + strconv.Itoa(i),
			CategoryID: cat, Amount: dec("10"),
		})
		require.NoError(t, err)
	}
	_, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpTransfer, AccountID: f.cash.ID, ToAccountID: f.card.ID, Date: day(t, "2026-10-06"), Amount: dec("1"),
	})
	require.NoError(t, err)

	page, next, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{AccountID: f.card.ID},
		pagination.NewParams(domain.OpCursor{}, 4))
	require.NoError(t, err)
	require.Len(t, page, 4)
	require.NotZero(t, next)
	assert.Equal(t, domain.OpTransfer, page[0].Type, "incoming transfer matches the account filter")

	page, next, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{AccountID: f.card.ID},
		pagination.NewParams(next, 4))
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Zero(t, next)
	assert.Equal(t, day(t, "2026-10-01"), page[1].Date)

	page, _, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{CategoryIDs: []int64{f.cafe.ParentID}},
		pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, page, 5, "cat1 filter matches its children")

	page, _, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{CategoryIDs: []int64{f.cafe.ID}},
		pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, page, 2)

	page, _, err = f.svc.Operations.List(ctx, f.userID,
		domain.Filter{CategoryIDs: []int64{f.cafe.ID, f.cafe.ParentID}}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, page, 5, "categories match any of them, an operation once")

	page, _, err = f.svc.Operations.List(ctx, f.userID,
		domain.Filter{Query: "shop 3", DateFrom: day(t, "2026-10-02")}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, page, 1)

	op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
		Payee: "ПЯТЁРОЧКА", Note: "молоко", CategoryID: f.groceries.ID, Amount: dec("10"),
	})
	require.NoError(t, err)
	for _, q := range []string{"пятерочка", "пят мол", `"Пятёр`} {
		page, _, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{Query: q},
			pagination.NewParams(domain.OpCursor{}, 0))
		require.NoError(t, err, q)
		require.Len(t, page, 1, q)
		assert.Equal(t, op.ID, page[0].ID, q)
	}
	for _, q := range []string{"олоко", "пят хлеб", "50%", "AND", "*"} {
		page, _, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{Query: q},
			pagination.NewParams(domain.OpCursor{}, 0))
		require.NoError(t, err, q)
		assert.Empty(t, page, q)
	}
	in := domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
		Payee: "Магнит", CategoryID: f.groceries.ID, Amount: dec("10"),
	}
	_, err = f.svc.Operations.Update(ctx, f.userID, op.ID, in)
	require.NoError(t, err)
	page, _, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{Query: "магнит"},
		pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, page, 1, "index follows updates")
	require.NoError(t, f.svc.Operations.Delete(ctx, f.userID, op.ID))
	page, _, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{Query: "магнит"},
		pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Empty(t, page, "and deletes")

	_, next, err = f.svc.Operations.List(ctx, f.userID, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 1))
	require.NoError(t, err)
	require.NotZero(t, next)
	assert.Equal(t, day(t, "2026-10-06"), next.Date)
}

func TestSearchOperations(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	lavka, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
		Payee: "Яндекс Лавка", SourcePayee: "YANDEX*5399*LAVKA", MCC: "5411", Note: "ужин",
		CategoryID: f.groceries.ID, Amount: dec("1807.40"), Tags: []string{"Ёлка"},
	})
	require.NoError(t, err)
	transfer, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpTransfer, AccountID: f.cash.ID, ToAccountID: f.card.ID, Date: day(t, "2026-10-02"),
		Note: "в 1807", Amount: dec("50"),
	})
	require.NoError(t, err)

	search := func(q string) []int64 {
		t.Helper()
		page, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{Query: q},
			pagination.NewParams(domain.OpCursor{}, 0))
		require.NoError(t, err, q)
		ids := make([]int64, len(page))
		for i, op := range page {
			ids[i] = op.ID
		}
		return ids
	}
	for q, want := range map[string][]int64{
		"лавка":        {lavka.ID},
		"yandex lavka": {lavka.ID},
		"5411":         {lavka.ID},
		"groc":         {lavka.ID},
		"food ужин":    {lavka.ID},
		"елка":         {lavka.ID},
		"card":         {transfer.ID, lavka.ID},
		"cash":         {transfer.ID},
		"1807":         {transfer.ID, lavka.ID},
		"1807,4":       {lavka.ID},
		"-1807.40":     {lavka.ID},
		"1807.41":      {},
		"50":           {transfer.ID},
		"50 cash":      {transfer.ID},
		"50 card ужин": {},
	} {
		assert.Equal(t, want, search(q), q)
	}

	require.NoError(t, f.svc.Accounts.Update(ctx, f.userID, f.cash.ID, domain.AccountInput{Name: "Wallet"}))
	require.NoError(t, f.svc.Categories.Update(
		ctx, f.userID, f.groceries.ID, "Market", f.groceries.ParentID, domain.IconInput{}, false,
	))
	assert.Equal(t, []int64{transfer.ID}, search("wallet"), "index follows account names")
	assert.Empty(t, search("cash"))
	assert.Equal(t, []int64{lavka.ID}, search("market"), "and category names")
}

func TestPlanReport(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	_, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-05"),
		CategoryID: f.groceries.ID, Amount: dec("300"),
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-05"),
		CategoryID: f.cafe.ID, Amount: dec("200"),
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-11-01"),
		CategoryID: f.cafe.ID, Amount: dec("999"),
	})
	require.NoError(t, err)

	require.NoError(t, f.svc.Plans.Set(
		ctx, f.userID, f.groceries.ParentID, month(t, "2026-10"), "RUB", dec("1000"), true /* repeating */))
	require.NoError(t, f.svc.Plans.Set(
		ctx, f.userID, f.cafe.ID, month(t, "2026-10"), "RUB", dec("150"), true /* repeating */))

	reports, months, err := f.svc.Plans.Report(ctx, f.userID, month(t, "2026-10"), month(t, "2027-01"))
	require.NoError(t, err)
	require.Len(t, months, 4, "operations range widened to include")
	assert.Equal(t, "2027-01", months[0].String())
	assert.Equal(t, "2026-10", months[3].String())
	assert.Empty(t, reports[domain.KindIncome], "no plans or operations")
	rows := reports[domain.KindExpense]
	require.Len(t, rows, 3)

	assert.Equal(t, "Food", rows[0].Category.Name)
	assert.Equal(t, "500", rows[0].Spent.String())
	assert.Equal(t, int64(50), rows[0].Percent())

	assert.Equal(t, "Groceries", rows[1].Category.Name, "more spent goes first")
	assert.False(t, rows[1].HasPlan)

	assert.Equal(t, "Cafe", rows[2].Category.Name)
	assert.Equal(t, "-50", rows[2].Left().String())

	n, err := f.svc.Plans.Fill(ctx, f.userID, month(t, "2026-11"))
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)

	require.NoError(t, f.svc.Plans.Delete(ctx, f.userID, f.cafe.ID, month(t, "2026-11"), "RUB"))
	plans, err := f.svc.Plans.List(ctx, f.userID, month(t, "2026-11"))
	require.NoError(t, err)
	assert.Len(t, plans, 1)
}

func TestPlanReportCurrencies(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	for _, acc := range []int64{f.card.ID, f.usd.ID} {
		_, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
			Type: domain.OpExpense, AccountID: acc, Date: day(t, "2026-10-05"),
			CategoryID: f.cafe.ID, Amount: dec("10"),
		})
		require.NoError(t, err)
	}
	require.NoError(t, f.svc.Plans.Set(
		ctx, f.userID, f.groceries.ID, month(t, "2026-10"), "USD", dec("50"), false /* repeating */))

	reports, months, err := f.svc.Plans.Report(ctx, f.userID, month(t, "2026-10"))
	require.NoError(t, err)
	require.Len(t, months, 1)
	rows := reports[domain.KindExpense]
	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = r.Category.Name + " " + r.Currency + " " + r.Spent.String() + "/" + r.Plan.String()
	}
	assert.Equal(t, []string{
		"Food RUB 10/0", "Cafe RUB 10/0",
		"Food USD 10/0", "Cafe USD 10/0", "Groceries USD 0/50",
	}, got)
}

func TestPlanReportNoCategories(t *testing.T) {
	t.Parallel()

	d := repotest.New(t)
	svc := newServices(t, d, timex.System{}, service.Options{})
	uid := newUser(t, d)

	reports, months, err := svc.Plans.Report(t.Context(), uid, month(t, "2026-10"), month(t, "2026-12"))
	require.NoError(t, err)
	assert.Empty(t, reports[domain.KindExpense])
	assert.Empty(t, reports[domain.KindIncome])
	require.Len(t, months, 3, "the asked months without operations")
}

func TestPlanCarry(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	store := repotest.New(t)
	svc := newServices(t, store, clock, service.Options{})
	uid := newUser(t, store)
	ctx := t.Context()
	food, err := svc.Categories.Create(ctx, uid, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.NoError(t, err)
	cafe, err := svc.Categories.Create(ctx, uid, 0, domain.KindExpense, "Cafe", domain.IconInput{})
	require.NoError(t, err)

	amounts := func(m string) map[int64]string {
		t.Helper()
		plans, err := svc.Plans.List(ctx, uid, month(t, m))
		require.NoError(t, err)
		out := make(map[int64]string, len(plans))
		for _, b := range plans {
			out[b.CategoryID] = b.Amount.String()
		}
		return out
	}

	require.NoError(t, svc.Plans.Set(ctx, uid, food.ID, month(t, "2026-10"), "RUB", dec("10000"), true /* repeating */))
	require.NoError(t, svc.Plans.Set(ctx, uid, cafe.ID, month(t, "2026-10"), "RUB", dec("500"), true /* repeating */))
	// a change of one month is not carried
	require.NoError(t, svc.Plans.Set(ctx, uid, food.ID, month(t, "2026-11"), "RUB", dec("15000"), false /* repeating */))
	// a plan that is no longer repeating stops carrying
	require.NoError(t, svc.Plans.Set(ctx, uid, cafe.ID, month(t, "2026-10"), "RUB", dec("500"), false /* repeating */))
	assert.Equal(t, map[int64]string{food.ID: "15000"}, amounts("2026-11"))
	require.Error(t, svc.Plans.Set(ctx, uid, cafe.ID, month(t, "2026-11"), "RUB", money.Amount{}, true /* repeating */),
		"zero plan is invalid")

	n, err := svc.Plans.CarryAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	assert.Equal(t, map[int64]string{food.ID: "10000"}, amounts("2026-12"))

	// a plan removed after the carry stays removed
	require.NoError(t, svc.Plans.Delete(ctx, uid, food.ID, month(t, "2026-12"), "RUB"))
	n, err = svc.Plans.CarryAll(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Empty(t, amounts("2026-12"))

	// the manual fill ignores carried months
	n, err = svc.Plans.Fill(ctx, uid, month(t, "2026-12"))
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)

	clock.add(30*24*time.Hour + 12*time.Hour) // 2027-01-01 00:00
	n, err = svc.Plans.CarryAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	assert.Equal(t, map[int64]string{food.ID: "10000"}, amounts("2027-01"))
}

func TestAnalytics(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	_, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpIncome, AccountID: f.card.ID, Date: day(t, "2026-10-01"),
		CategoryID: f.salary.ID, Amount: dec("1000"),
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-05"),
		CategoryID: f.groceries.ID, Amount: dec("300"),
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-05"),
		CategoryID: f.cafe.ID, Amount: dec("100"),
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2025-10-31"),
		CategoryID: f.cafe.ID, Amount: dec("999"),
	})
	require.NoError(t, err)

	d, err := f.svc.Analytics.Get(ctx, f.userID, month(t, "2026-10"), month(t, "2026-09"))
	require.NoError(t, err)

	require.Len(t, d.Totals, 2)
	assert.Equal(t, "-399", d.Totals[0].Net().String(), "balance is all time")

	require.Len(t, d.Expenses, 1)
	assert.Equal(t, "Food", d.Expenses[0].Category.Name)
	assert.Equal(t, "400", d.Expenses[0].Spent.String())

	require.Len(t, d.Trends, 1, "operations outside the year are left out")
	require.Len(t, d.Trends[0].Months, 12)
	assert.Equal(t, "2025-11", d.Trends[0].Months[0].Month.String())
	last := d.Trends[0].Last()
	assert.Equal(t, "1000", last.Income.String())
	assert.Equal(t, "400", last.Expense.String())

	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-09-30"),
		CategoryID: f.cafe.ID, Amount: dec("50"),
	})
	require.NoError(t, err)
	for compare, want := range map[string]string{
		"2026-09": "50",  // in the trend
		"2025-10": "999", // before it
		"2026-11": "0",   // after the month
	} {
		d, err = f.svc.Analytics.Get(ctx, f.userID, month(t, "2026-10"), month(t, compare))
		require.NoError(t, err, compare)
		require.Len(t, d.Expenses, 1, compare)
		assert.Equal(t, "400", d.Expenses[0].Spent.String(), compare)
		assert.Equal(t, want, d.Expenses[0].Prev.String(), compare)
		require.Len(t, d.Trends, 1, compare)
		assert.Equal(t, "2025-11", d.Trends[0].Months[0].Month.String(), compare)
		assert.Equal(t, "400", d.Trends[0].Last().Expense.String(), compare, "the compare month is not in the trend")
		assert.Equal(t, "2025-10", d.FirstMonth.String(), compare)
		assert.Equal(t, "2026-10", d.LastMonth.String(), compare)
	}

	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-12-02"),
		CategoryID: f.cafe.ID, Amount: dec("7"),
	})
	require.NoError(t, err)
	d, err = f.svc.Analytics.Get(ctx, f.userID, month(t, "2026-10"), month(t, "2026-09"))
	require.NoError(t, err)
	assert.Equal(t, "2026-12", d.LastMonth.String(), "the last operation is after the month")
	require.Len(t, d.NetWorth, 1)
	nw := d.NetWorth[0].Months
	assert.Equal(t, "2026-10", nw[len(nw)-1].Month.String(), "net worth ends at the month")
	assert.Equal(t, "-449", nw[len(nw)-1].Balance.String(), "and leaves out the operations after it")
}

func TestOperationMonths(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	months, err := f.svc.Operations.Months(ctx, f.userID)
	require.NoError(t, err)
	assert.Empty(t, months, "no operations")

	months, err = f.svc.Operations.Months(ctx, f.userID, month(t, "2026-11"))
	require.NoError(t, err)
	require.Len(t, months, 1)
	assert.Equal(t, "2026-11", months[0].String())

	for _, date := range []string{"2026-10-05", "2025-12-31"} {
		_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, date),
			CategoryID: f.cafe.ID, Amount: dec("100"),
		})
		require.NoError(t, err)
	}

	months, err = f.svc.Operations.Months(ctx, f.userID)
	require.NoError(t, err)
	require.Len(t, months, 11, "first to last operation")
	assert.Equal(t, "2026-10", months[0].String(), "latest first")
	assert.Equal(t, "2025-12", months[10].String())

	months, err = f.svc.Operations.Months(ctx, f.userID, month(t, "2027-01"), month(t, "2026-01"))
	require.NoError(t, err)
	require.Len(t, months, 14, "widened to include")
	assert.Equal(t, "2027-01", months[0].String())
	assert.Equal(t, "2025-12", months[13].String())
}

func TestAnalyticsTopPayees(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()
	create := func(typ domain.OpType, account domain.Account, payee, amount string) {
		t.Helper()
		in := domain.OperationInput{
			Type: typ, AccountID: account.ID, Date: day(t, "2026-10-05"), Payee: payee, Amount: dec(amount),
			CategoryID: f.groceries.ID,
		}
		if typ == domain.OpIncome {
			in.CategoryID = f.salary.ID
		}
		_, err := f.svc.Operations.Create(ctx, f.userID, in)
		require.NoError(t, err)
	}
	create(domain.OpExpense, f.card, "Shop", "30")
	create(domain.OpExpense, f.card, "Shop", "20")
	create(domain.OpExpense, f.card, "Cafe", "50") // ties with Shop
	create(domain.OpExpense, f.card, "", "900")
	create(domain.OpIncome, f.card, "Boss", "1000")
	create(domain.OpExpense, f.usd, "Store", "5")
	for i := range 9 {
		create(domain.OpExpense, f.card, fmt.Sprintf("Small %d", i), strconv.Itoa(i+1))
	}

	d, err := f.svc.Analytics.Get(ctx, f.userID, month(t, "2026-10"), month(t, "2026-09"))
	require.NoError(t, err)
	var rub []string
	for _, p := range d.Payees {
		if p.Currency == "RUB" {
			rub = append(rub, p.Payee+" "+p.Total.String())
		}
	}
	assert.Equal(t, []string{
		"Cafe 50", "Shop 50", "Small 8 9", "Small 7 8", "Small 6 7", "Small 5 6", "Small 4 5", "Small 3 4",
		"Small 2 3", "Small 1 2",
	}, rub, "expenses with a payee, top 10, largest first")
	require.Len(t, d.Payees, 11)
	assert.Equal(t, "Store", d.Payees[10].Payee, "per currency")
	assert.Equal(t, int64(2), d.Payees[1].Count)
}

func TestAccountCurrencies(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()
	got, err := f.svc.Accounts.Currencies(ctx, f.userID)
	require.NoError(t, err)
	assert.Equal(t, []string{"RUB", "USD"}, got)

	other, err := f.svc.Auth.CreateUser(ctx, "nobody", "password1234", "UTC", "user")
	require.NoError(t, err)
	got, err = f.svc.Accounts.Currencies(ctx, other.ID)
	require.NoError(t, err)
	assert.Equal(t, money.Currencies(), got, "every currency without accounts")
}

func TestOperationListedFields(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	lunch, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-02"), CategoryID: f.cafe.ID,
		Amount: dec("30"), Tags: []string{"work", "food"},
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.cash.ID, Date: day(t, "2026-10-01"),
		Amount: dec("100"),
	})
	require.NoError(t, err)

	ops, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 10))
	require.NoError(t, err)
	require.Len(t, ops, 2)
	assert.Equal(t, "Card", ops[0].AccountName)
	assert.Equal(t, domain.Category{ID: f.cafe.ID, Name: "Cafe", Icon: f.cafe.Icon}, ops[0].Category)
	assert.Equal(t, []string{"food", "work"}, ops[0].Tags)
	assert.Equal(t, "Cash", ops[1].ToAccountName)
	assert.Zero(t, ops[1].Category, "a transfer has no category")
	assert.Empty(t, ops[1].Tags)

	got, err := f.svc.Operations.Get(ctx, f.userID, lunch.ID)
	require.NoError(t, err)
	assert.Equal(t, ops[0], got)
}

func TestTags(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	trip, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"), CategoryID: f.cafe.ID,
		Amount: dec("30"), Tags: []string{"Vacation 2026", "food"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Vacation 2026", "food"}, trip.Tags)
	assert.True(t, trip.UpdatedAt.IsZero(), "not set on create")
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpIncome, AccountID: f.card.ID, Date: day(t, "2026-10-02"), CategoryID: f.salary.ID,
		Amount: dec("100"), Tags: []string{"vacation 2026"},
	})
	require.NoError(t, err)
	_, err = f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-03"), CategoryID: f.cafe.ID, Amount: dec("7"),
	})
	require.NoError(t, err)

	tags, err := f.svc.Operations.Tags(ctx, f.userID)
	require.NoError(t, err)
	assert.Equal(t, []string{"Vacation 2026", "food"}, tags, "a case variant joins the tag")

	vacation := domain.Filter{Tags: []string{"Vacation 2026"}}
	ops, _, err := f.svc.Operations.List(ctx, f.userID, vacation, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, ops, 2)
	totals, err := f.svc.Operations.Totals(ctx, f.userID, vacation)
	require.NoError(t, err)
	require.Len(t, totals, 1)
	assert.Equal(t, "30", totals[0].Expense.String())
	assert.Equal(t, "70", totals[0].Net().String())

	parts, err := f.svc.Operations.Split(ctx, f.userID, trip.ID, []domain.SplitPart{
		{CategoryID: f.cafe.ID, Amount: dec("20")}, {CategoryID: f.groceries.ID, Amount: dec("10")},
	})
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, trip.Tags, parts[1].Tags, "parts keep the tags")

	_, err = f.svc.Operations.Update(ctx, f.userID, parts[0].ID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"), CategoryID: f.cafe.ID, Amount: dec("20"),
	})
	require.NoError(t, err)
	require.NoError(t, f.svc.Operations.Delete(ctx, f.userID, parts[1].ID))
	tags, err = f.svc.Operations.Tags(ctx, f.userID)
	require.NoError(t, err)
	assert.Equal(t, []string{"Vacation 2026"}, tags, "a tag no operation has is deleted")
}

func TestListByAmount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	for _, in := range []domain.OperationInput{
		{Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-01"), CategoryID: f.cafe.ID, Amount: dec("2.1")},
		{Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-02"), CategoryID: f.cafe.ID, Amount: dec("2")},
		{Type: domain.OpExpense, AccountID: f.usd.ID, Date: day(t, "2026-10-03"), CategoryID: f.cafe.ID, Amount: dec("500")},
		{Type: domain.OpAdjustment, AccountID: f.cash.ID, Date: day(t, "2026-10-04"), Amount: dec("-3")},
	} {
		_, err := f.svc.Operations.Create(ctx, f.userID, in)
		require.NoError(t, err)
	}
	amounts := func(fl domain.Filter) []string {
		t.Helper()
		ops, _, err := f.svc.Operations.List(ctx, f.userID, fl, pagination.NewParams(domain.OpCursor{}, 0))
		require.NoError(t, err)
		out := make([]string, len(ops))
		for i, op := range ops {
			out[i] = op.Amount.String()
		}
		return out
	}

	assert.Equal(t, []string{"-3", "2.1"},
		amounts(domain.Filter{
			AmountMin: money.NullAmount{Amount: dec("2.005"), Valid: true},
			AmountMax: money.NullAmount{Amount: dec("3"), Valid: true},
		}),
		"min rounds up to the currency, adjustments by absolute amount")
	assert.Equal(t, []string{"500"}, amounts(domain.Filter{AmountMin: money.NullAmount{Amount: dec("100"), Valid: true}}),
		"any currency")

	_, _, err := f.svc.Operations.List(ctx, f.userID, domain.Filter{
		AmountMin: money.NullAmount{Amount: dec("5"), Valid: true},
		AmountMax: money.NullAmount{Amount: dec("1"), Valid: true},
	}, pagination.NewParams(domain.OpCursor{}, 0))
	require.ErrorIs(t, err, errors.ErrInvalid)
}

func TestAnalyticsReports(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	for _, in := range []domain.OperationInput{
		{Type: domain.OpIncome, AccountID: f.usd.ID, Date: day(t, "2025-01-01"), CategoryID: f.salary.ID, Amount: dec("10")},
		{
			Type: domain.OpIncome, AccountID: f.card.ID, Date: day(t, "2026-09-01"),
			CategoryID: f.salary.ID, Amount: dec("1000"),
		},
		{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-09-10"),
			CategoryID: f.groceries.ID, Amount: dec("200"), Payee: "Shop",
		},
		{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-05"),
			CategoryID: f.groceries.ID, Amount: dec("300"), Payee: "Shop",
		},
		{
			Type: domain.OpExpense, AccountID: f.card.ID, Date: day(t, "2026-10-06"),
			CategoryID: f.cafe.ID, Amount: dec("100"), Payee: "Bar",
		},
		{
			Type: domain.OpTransfer, AccountID: f.card.ID, ToAccountID: f.cash.ID,
			Date: day(t, "2026-10-02"), Amount: dec("50"),
		},
	} {
		_, err := f.svc.Operations.Create(ctx, f.userID, in)
		require.NoError(t, err)
	}

	d, err := f.svc.Analytics.Get(ctx, f.userID, month(t, "2026-10"), month(t, "2026-09"))
	require.NoError(t, err)

	require.Len(t, d.Expenses, 1)
	assert.Equal(t, "400", d.Expenses[0].Spent.String())
	assert.Equal(t, "200", d.Expenses[0].Prev.String())
	assert.Equal(t, int64(100), d.Expenses[0].Change())

	require.Len(t, d.Payees, 2)
	assert.Equal(t, "Shop", d.Payees[0].Payee)
	assert.Equal(t, "300", d.Payees[0].Total.String())
	assert.Equal(t, int64(1), d.Payees[0].Count)
	assert.Equal(t, "Bar", d.Payees[1].Payee)

	require.Len(t, d.TrendMonths, 12)
	require.Len(t, d.CategoryTrends, 1)
	food := d.CategoryTrends[0]
	assert.Equal(t, "Food", food.Category.Name)
	assert.Equal(t, "200", food.Months[10].String())
	assert.Equal(t, "400", food.Months[11].String())
	assert.Equal(t, "600", food.Total.String())

	require.Len(t, d.NetWorth, 2)
	rub := d.NetWorth[0]
	assert.Equal(t, "RUB", rub.Currency)
	assert.True(t, rub.Months[0].Balance.IsZero())
	assert.Equal(t, "800", rub.Months[10].Balance.String())
	assert.Equal(t, "400", rub.Months[11].Balance.String(), "a transfer between own accounts nets out")
	assert.Equal(t, "USD", d.NetWorth[1].Currency)
	assert.Equal(t, "10", d.NetWorth[1].Months[0].Balance.String(), "balance before the year counts")
}

func TestUserIsolation(t *testing.T) {
	t.Parallel()

	d := repotest.New(t)
	svc := newServices(t, d, timex.System{}, service.Options{})
	ctx := t.Context()
	u, err := svc.Auth.CreateUser(ctx, "alice", "password1234", "UTC", "user")
	require.NoError(t, err)
	alice, bob := u.ID, newUser(t, d)

	acc, err := svc.Accounts.Create(ctx, alice, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	food, err := svc.Categories.Create(ctx, alice, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.NoError(t, err)
	groceries, err := svc.Categories.Create(ctx, alice, food.ID, "", "Groceries", domain.IconInput{})
	require.NoError(t, err)
	op, err := svc.Operations.Create(ctx, alice, domain.OperationInput{
		Type: domain.OpExpense, AccountID: acc.ID, Date: day(t, "2026-10-01"),
		CategoryID: groceries.ID, Amount: dec("1"),
	})
	require.NoError(t, err)

	_, err = svc.Accounts.Get(ctx, bob, acc.ID)
	require.ErrorIs(t, err, errors.ErrNotFound)
	_, err = svc.Operations.Get(ctx, bob, op.ID)
	require.ErrorIs(t, err, errors.ErrNotFound)
	require.ErrorIs(t, svc.Operations.Delete(ctx, bob, op.ID), errors.ErrNotFound)

	bobAcc, err := svc.Accounts.Create(ctx, bob, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err, "names are unique per user")
	_, err = svc.Operations.Create(ctx, bob, domain.OperationInput{
		Type: domain.OpExpense, AccountID: bobAcc.ID, Date: day(t, "2026-10-01"),
		CategoryID: groceries.ID, Amount: dec("1"),
	})
	require.ErrorIs(t, err, errors.ErrInvalid, "cannot use another user's category")

	ops, _, err := svc.Operations.List(ctx, bob, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Empty(t, ops)
}

func TestDeleteAllData(t *testing.T) {
	t.Parallel()

	d := repotest.New(t)
	svc := newServices(t, d, timex.System{}, service.Options{})
	imp := svc.Imports
	ctx := t.Context()
	u, err := svc.Auth.CreateUser(ctx, "alice", "password1234", "UTC", "user")
	require.NoError(t, err)
	alice, bob := u.ID, newUser(t, d)

	seed := func(uid int64) {
		card, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Card", Currency: "RUB"})
		require.NoError(t, err)
		cash, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Cash", Currency: "RUB"})
		require.NoError(t, err)
		food, err := svc.Categories.Create(ctx, uid, 0, domain.KindExpense, "Food", domain.IconInput{})
		require.NoError(t, err)
		cafe, err := svc.Categories.Create(ctx, uid, food.ID, "", "Cafe", domain.IconInput{})
		require.NoError(t, err)
		op, err := svc.Operations.Create(ctx, uid, domain.OperationInput{
			Type: domain.OpExpense, AccountID: card.ID, Date: day(t, "2026-10-01"), CategoryID: food.ID, Amount: dec("3"),
		})
		require.NoError(t, err)
		_, err = svc.Operations.Split(ctx, uid, op.ID, []domain.SplitPart{
			{CategoryID: food.ID, Amount: dec("1")}, {CategoryID: cafe.ID, Amount: dec("2")},
		})
		require.NoError(t, err)
		_, err = svc.Operations.Create(ctx, uid, domain.OperationInput{
			Type: domain.OpTransfer, AccountID: card.ID, ToAccountID: cash.ID, Date: day(t, "2026-10-02"), Amount: dec("5"),
		})
		require.NoError(t, err)
		require.NoError(t, svc.Plans.Set(ctx, uid, food.ID, month(t, "2026-10"), "RUB", dec("100"), false /* repeating */))

		csv := `"Имя счёта";"Номер карты";"Дата операции";"Сумма операции";"Валюта операции";` +
			`"Сумма в валюте счёта";"Валюта счёта";"Статус";"Категория по-умолчанию";"Ваша категория";"MCC";` +
			`"Описание";"Сообщение"` + "\n" +
			`"Black";"";"29.10.2026 18:48:38";"-10,00";"RUB";"-10,00";"RUB";"Ок";"Такси";"";"";"Такси";""` + "\n"
		im, err := imp.Upload(ctx, uid, domain.ImportSourceTBank, "x.csv", strings.NewReader(csv), time.UTC)
		require.NoError(t, err)
		require.NoError(t, imp.SaveMapping(ctx, uid, im.ID,
			[]domain.AccountChoice{{Name: "Black", Currency: "RUB", AccountID: card.ID}},
			[]domain.CategoryChoice{{Name: "Такси", Kind: domain.KindExpense, Cat1: "Transport", Cat2: "Taxi"}}))
		_, err = imp.Commit(ctx, uid, im.ID, time.UTC)
		require.NoError(t, err)
	}
	seed(alice)
	seed(bob)

	require.ErrorIs(t, svc.Data.DeleteAll(ctx, alice, "wrong password"), errors.ErrUnauthorized)
	require.NoError(t, svc.Data.DeleteAll(ctx, alice, "password1234"))

	accounts, err := svc.Accounts.List(ctx, alice)
	require.NoError(t, err)
	assert.Empty(t, accounts)
	cats, err := svc.Categories.Tree(ctx, alice)
	require.NoError(t, err)
	assert.Empty(t, cats)
	ops, _, err := svc.Operations.List(ctx, alice, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Empty(t, ops)
	plans, err := svc.Plans.List(ctx, alice, month(t, "2026-10"))
	require.NoError(t, err)
	assert.Empty(t, plans)
	imports, err := imp.List(ctx, alice)
	require.NoError(t, err)
	assert.Empty(t, imports)

	accounts, err = svc.Accounts.List(ctx, bob)
	require.NoError(t, err)
	assert.Len(t, accounts, 2, "other users keep their data")
	ops, _, err = svc.Operations.List(ctx, bob, domain.Filter{}, pagination.NewParams(domain.OpCursor{}, 0))
	require.NoError(t, err)
	assert.Len(t, ops, 4, "2 split parts, a transfer and an import")
	imports, err = imp.List(ctx, bob)
	require.NoError(t, err)
	assert.Len(t, imports, 1)

	_, err = svc.Accounts.Create(ctx, alice, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err, "names are free again")
}

func TestAccountKinds(t *testing.T) {
	t.Parallel()

	d := repotest.New(t)
	svc := newServices(t, d, timex.System{}, service.Options{})
	ctx := t.Context()
	uid := newUser(t, d)

	debit, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Debit", Currency: "RUB"})
	require.NoError(t, err)
	assert.Equal(t, domain.AccountDebit, debit.Kind, "debit by default")
	assert.False(t, debit.Kind.IsLiability())

	card, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{
		Name: "Credit", Currency: "RUB", Kind: domain.AccountCredit, CreditLimit: dec("50000"),
	})
	require.NoError(t, err)
	assert.True(t, card.Kind.IsLiability())
	_, err = svc.Accounts.SetBalance(ctx, uid, card.ID, dec("-1200.50"), day(t, "2026-10-01"), 0)
	require.NoError(t, err)
	card, err = svc.Accounts.Get(ctx, uid, card.ID)
	require.NoError(t, err)
	assert.Equal(t, "1200.5", card.Owed().String())
	assert.Equal(t, "48799.5", card.Available().String())
	assert.Equal(t, "50000", card.CreditLimit.String())

	tests := []struct {
		name string
		give domain.AccountInput
	}{
		{name: "unknown kind", give: domain.AccountInput{Name: "X", Currency: "RUB", Kind: "debt"}},
		{
			name: "negative limit",
			give: domain.AccountInput{Name: "X", Currency: "RUB", Kind: domain.AccountCredit, CreditLimit: dec("-1")},
		},
		{
			name: "limit precision",
			give: domain.AccountInput{
				Name:        "X",
				Currency:    "RUB",
				Kind:        domain.AccountCredit,
				CreditLimit: dec("1.001"),
			},
		},
		{name: "empty name", give: domain.AccountInput{Currency: "RUB", Kind: domain.AccountCredit}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := svc.Accounts.Create(t.Context(), uid, tt.give)
			require.ErrorIs(t, err, errors.ErrInvalid)
		})
	}

	err = svc.Accounts.Update(ctx, uid, card.ID, domain.AccountInput{Name: "Old card", Kind: domain.AccountDebit})
	require.NoError(t, err)
	card, err = svc.Accounts.Get(ctx, uid, card.ID)
	require.NoError(t, err)
	assert.Equal(t, "Old card", card.Name)
	assert.Equal(t, domain.AccountCredit, card.Kind, "kind kept")
	assert.True(t, card.CreditLimit.IsZero(), "limit cleared")
	assert.Equal(t, "RUB", card.Currency)

	err = svc.Accounts.Update(ctx, uid, card.ID, domain.AccountInput{Name: "Debit", Kind: domain.AccountDebit})
	require.ErrorIs(t, err, errors.ErrExists)
	err = svc.Accounts.Update(ctx, uid, 999, domain.AccountInput{Name: "Y"})
	require.ErrorIs(t, err, errors.ErrNotFound)
}

func TestBadImportPattern(t *testing.T) {
	t.Parallel()

	_, err := service.New(repotest.New(t), timex.System{}, slog.New(slog.DiscardHandler), service.Options{
		Session: _session,
		Import:  service.ImportOptions{LoanPattern: `(`},
	})
	require.ErrorContains(t, err, "loan account pattern")
}

func TestDataBackup(t *testing.T) {
	t.Parallel()

	d := repotest.New(t)
	svc := newServices(t, d, timex.System{}, service.Options{})
	ctx := t.Context()
	alice, err := svc.Auth.CreateUser(ctx, "alice", "password1234", "UTC", "admin")
	require.NoError(t, err)
	bob, err := svc.Auth.CreateUser(ctx, "bob", "password1234", "UTC", "user")
	require.NoError(t, err)
	_, err = svc.Accounts.Create(ctx, bob.ID, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	const passphrase = "correct horse battery"

	dir := t.TempDir()
	_, err = svc.Data.Backup(ctx, bob, "password1234", passphrase, dir)
	require.ErrorIs(t, err, errors.ErrForbidden)
	_, err = svc.Data.Backup(ctx, alice, "password1234", "short", dir)
	require.ErrorIs(t, err, errors.ErrInvalid)
	_, err = svc.Data.Backup(ctx, alice, "wrong password", passphrase, dir)
	require.ErrorIs(t, err, errors.ErrUnauthorized)

	enc, err := svc.Data.Backup(ctx, alice, "password1234", passphrase, dir)
	require.NoError(t, err)
	defer enc.Close()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the encrypted file is left")

	id, err := age.NewScryptIdentity(passphrase)
	require.NoError(t, err)
	plain, err := age.Decrypt(enc, id)
	require.NoError(t, err)
	restored := filepath.Join(t.TempDir(), "restored.db")
	out, err := os.Create(restored)
	require.NoError(t, err)
	_, err = io.Copy(out, plain)
	require.NoError(t, err)
	require.NoError(t, out.Close())

	store, err := repository.Open(ctx, restored, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	accounts, err := store.Read().Accounts.List(ctx, bob.ID)
	require.NoError(t, err)
	require.Len(t, accounts, 1, "the backup holds every user's data")
	assert.Equal(t, "Card", accounts[0].Name)
}

// TestSumMatchesList guards SumFilteredOperations against drifting from the conditions
// of ListOperations: for every filter field, the totals equal the sums of the listed
// operations.
func TestSumMatchesList(t *testing.T) {
	t.Parallel()

	store := repotest.New(t)
	svc := newServices(t, store, timex.System{}, service.Options{})
	uid := newUser(t, store)
	ctx := t.Context()

	card, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Card", Currency: "RUB"})
	require.NoError(t, err)
	cash, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Cash", Currency: "RUB"})
	require.NoError(t, err)
	usd, err := svc.Accounts.Create(ctx, uid, domain.AccountInput{Name: "Dollars", Currency: "USD"})
	require.NoError(t, err)
	food, err := svc.Categories.Create(ctx, uid, 0, domain.KindExpense, "Food", domain.IconInput{})
	require.NoError(t, err)
	cafe, err := svc.Categories.Create(ctx, uid, food.ID, "", "Cafe", domain.IconInput{})
	require.NoError(t, err)

	for _, in := range []domain.OperationInput{
		{
			Type: domain.OpExpense, AccountID: card.ID, CategoryID: food.ID, Amount: dec("100"),
			Date: day(t, "2026-10-01"), Payee: "Market", Tags: []string{"home"},
		},
		{
			Type: domain.OpExpense, AccountID: card.ID, CategoryID: cafe.ID, Amount: dec("250.50"),
			Date: day(t, "2026-10-05"), Payee: "Coffee Bar", Note: "latte",
		},
		{Type: domain.OpExpense, AccountID: cash.ID, Amount: dec("40"), Date: day(t, "2026-10-10")},
		{
			Type: domain.OpIncome, AccountID: card.ID, Amount: dec("5000"), Date: day(t, "2026-10-15"),
			Payee: "Work", Tags: []string{"job", "home"},
		},
		{
			Type: domain.OpExpense, AccountID: usd.ID, Amount: dec("12.34"), Date: day(t, "2026-10-20"),
			Payee: "Coffee Shop",
		},
		{
			Type: domain.OpTransfer, AccountID: card.ID, ToAccountID: cash.ID, Amount: dec("300"),
			Date: day(t, "2026-10-25"),
		},
	} {
		_, err := svc.Operations.Create(ctx, uid, in)
		require.NoError(t, err)
	}

	amount := func(s string) money.NullAmount { return money.NullAmount{Amount: dec(s), Valid: true} }
	tests := []struct {
		name string
		give domain.Filter
	}{
		{name: "none"},
		{name: "account", give: domain.Filter{AccountID: cash.ID}},
		{name: "category", give: domain.Filter{CategoryIDs: []int64{food.ID}}},
		{name: "uncategorized", give: domain.Filter{Uncategorized: true}},
		{name: "category or uncategorized", give: domain.Filter{CategoryIDs: []int64{food.ID}, Uncategorized: true}},
		{name: "type", give: domain.Filter{Type: domain.OpExpense}},
		{name: "dates", give: domain.Filter{DateFrom: day(t, "2026-10-05"), DateTo: day(t, "2026-10-15")}},
		{name: "query", give: domain.Filter{Query: "coffee"}},
		{name: "amounts", give: domain.Filter{AmountMin: amount("12.34"), AmountMax: amount("300")}},
		{name: "tags", give: domain.Filter{Tags: []string{"home"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ops, err := store.Read().Operations.List(t.Context(), uid, tt.give, domain.OpCursor{}, 100)
			require.NoError(t, err)
			require.NotEmpty(t, ops)
			sums := make([]domain.TypeSum, len(ops))
			for i, op := range ops {
				sums[i] = domain.TypeSum{Type: op.Type, Currency: op.Currency, Total: op.Amount}
			}
			want := map[string]string{}
			for _, c := range domain.CashFlows(sums) {
				want[c.Currency] = c.Income.String() + " " + c.Expense.String()
			}

			flows, err := store.Read().Operations.Sum(t.Context(), uid, tt.give)
			require.NoError(t, err)
			got := map[string]string{}
			for _, c := range flows {
				got[c.Currency] = c.Income.String() + " " + c.Expense.String()
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestUpdateChangesType(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type:        domain.OpExpense,
		AccountID:   f.card.ID,
		CategoryID:  f.groceries.ID,
		Amount:      dec("46750"),
		Date:        day(t, "2026-11-27"),
		Payee:       "Loan payment",
		SourcePayee: "Досрочное погашение кредита",
		MCC:         "9999",
	})
	require.NoError(t, err)

	in := op.Input()
	in.Type, in.ToAccountID = domain.OpTransfer, f.cash.ID
	_, err = f.svc.Operations.Update(ctx, f.userID, op.ID, in)
	require.ErrorIs(t, err, errors.ErrInvalid, "a transfer has no category")

	in.CategoryID = 0
	op, err = f.svc.Operations.Update(ctx, f.userID, op.ID, in)
	require.NoError(t, err)
	assert.Equal(t, domain.OpTransfer, op.Type)
	assert.Equal(t, f.cash.ID, op.ToAccountID)
	assert.Zero(t, op.CategoryID)
	stored, err := f.svc.Operations.Get(ctx, f.userID, op.ID)
	require.NoError(t, err)
	assert.Equal(t, "Досрочное погашение кредита", stored.SourcePayee, "the bank payee is kept")
	assert.Equal(t, "9999", stored.MCC, "the mcc is kept")
	assert.Equal(t, "-46750.00", f.balance(t, f.card.ID))
	assert.Equal(t, "46750.00", f.balance(t, f.cash.ID))

	// back to income on the destination, which needs an income category
	in = op.Input()
	in.Type, in.AccountID, in.ToAccountID, in.CategoryID = domain.OpIncome, f.cash.ID, 0, f.salary.ID
	op, err = f.svc.Operations.Update(ctx, f.userID, op.ID, in)
	require.NoError(t, err)
	assert.Equal(t, domain.OpIncome, op.Type)
	assert.Equal(t, "0.00", f.balance(t, f.card.ID))
	assert.Equal(t, "46750.00", f.balance(t, f.cash.ID))
}

func TestUpdateKeepsSplitPartType(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
		Type: domain.OpExpense, AccountID: f.card.ID, CategoryID: f.groceries.ID,
		Amount: dec("100"), Date: day(t, "2026-10-05"),
	})
	require.NoError(t, err)
	parts, err := f.svc.Operations.Split(ctx, f.userID, op.ID, []domain.SplitPart{
		{CategoryID: f.groceries.ID, Amount: dec("60")}, {CategoryID: f.cafe.ID, Amount: dec("40")},
	})
	require.NoError(t, err)

	in := parts[1].Input()
	in.Type, in.ToAccountID, in.CategoryID = domain.OpTransfer, f.cash.ID, 0
	_, err = f.svc.Operations.Update(ctx, f.userID, parts[1].ID, in)
	require.ErrorIs(t, err, errors.ErrInvalid)
	assert.Equal(t, "-100.00", f.balance(t, f.card.ID), "the part is unchanged")
}

func TestUpdateMany(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()
	ops := f.svc.Operations

	create := func(in domain.OperationInput) domain.Operation {
		t.Helper()
		in.AccountID, in.Date = f.card.ID, day(t, "2026-10-01")
		op, err := ops.Create(ctx, f.userID, in)
		require.NoError(t, err)
		return op
	}
	coffee := create(domain.OperationInput{
		Type: domain.OpExpense, Amount: dec("5"), Payee: "Coffee", Tags: []string{"Trip", "work"},
	})
	lunch := create(domain.OperationInput{Type: domain.OpExpense, Amount: dec("15"), Note: "with Bob"})
	transfer := create(domain.OperationInput{Type: domain.OpTransfer, Amount: dec("10"), ToAccountID: f.cash.ID})
	parts, err := ops.Split(ctx, f.userID, lunch.ID, []domain.SplitPart{
		{Amount: dec("10")}, {Amount: dec("5")},
	})
	require.NoError(t, err)

	cafe := f.cafe.ID
	n, err := ops.UpdateMany(ctx, f.userID, []int64{coffee.ID, parts[0].ID, coffee.ID}, domain.OpChange{
		CategoryID: &cafe, Payee: "Cafe", AddTags: []string{"lunch", "trip"}, RemoveTags: []string{"WORK"},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	got, err := ops.Get(ctx, f.userID, coffee.ID)
	require.NoError(t, err)
	assert.Equal(t, cafe, got.CategoryID)
	assert.Equal(t, "Cafe", got.Payee)
	assert.Equal(t, []string{"Trip", "lunch"}, got.Tags)
	got, err = ops.Get(ctx, f.userID, parts[0].ID)
	require.NoError(t, err)
	assert.Equal(t, cafe, got.CategoryID)
	assert.Equal(t, "with Bob", got.Note, "an empty note is kept")
	assert.Equal(t, lunch.ID, got.OriginID, "a part stays in its split")

	n, err = ops.UpdateMany(ctx, f.userID, []int64{coffee.ID}, domain.OpChange{Payee: "Cafe"})
	require.NoError(t, err)
	assert.Zero(t, n, "unchanged")

	salary := f.salary.ID
	for name, tt := range map[string]struct {
		ids []int64
		ch  domain.OpChange
		err error
	}{
		"category on a transfer": {[]int64{coffee.ID, transfer.ID}, domain.OpChange{CategoryID: &cafe}, errors.ErrInvalid},
		"category of other kind": {[]int64{coffee.ID}, domain.OpChange{CategoryID: &salary}, errors.ErrInvalid},
		"nothing to change":      {[]int64{coffee.ID}, domain.OpChange{Payee: " "}, errors.ErrInvalid},
		"none selected":          {nil, domain.OpChange{Payee: "x"}, errors.ErrInvalid},
		"not found":              {[]int64{coffee.ID, 9999}, domain.OpChange{Payee: "x"}, errors.ErrNotFound},
	} {
		_, err := ops.UpdateMany(ctx, f.userID, tt.ids, tt.ch)
		require.ErrorIs(t, err, tt.err, name)
	}
	got, err = ops.Get(ctx, f.userID, coffee.ID)
	require.NoError(t, err)
	assert.Equal(t, "Cafe", got.Payee, "a failed batch changes none")
}

func TestUpdateManyLearns(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := t.Context()

	dates := []string{"2026-10-01", "2026-10-02", "2026-10-03"}
	ids := make([]int64, 0, len(dates))
	for _, d := range dates {
		op, err := f.svc.Operations.Create(ctx, f.userID, domain.OperationInput{
			Type: domain.OpExpense, AccountID: f.card.ID, Amount: dec("100"), Date: day(t, d), Payee: "Samokat",
		})
		require.NoError(t, err)
		ids = append(ids, op.ID)
	}
	groceries := f.groceries.ID
	_, err := f.svc.Operations.UpdateMany(ctx, f.userID, ids, domain.OpChange{CategoryID: &groceries})
	require.NoError(t, err)
	rules, _, _, err := f.svc.Rules.List(ctx, f.userID, domain.RuleFilter{})
	require.NoError(t, err)
	require.Len(t, rules, 1)
	assert.True(t, rules[0].UsesCategory(groceries))
}
