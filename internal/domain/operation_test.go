package domain_test

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/timex"
)

func TestValidMCC(t *testing.T) {
	t.Parallel()

	assert.True(t, domain.ValidMCC("5411"))
	assert.True(t, domain.ValidMCC("0742"))
	assert.False(t, domain.ValidMCC(""))
	assert.False(t, domain.ValidMCC("541"))
	assert.False(t, domain.ValidMCC("54a1"))
	assert.False(t, domain.ValidMCC("٥٤١١"), "ASCII digits only")
}

func TestBuildOperationMCC(t *testing.T) {
	t.Parallel()

	date, err := timex.ParseDate("2026-10-29")
	require.NoError(t, err)
	acc := domain.Account{ID: 1, Currency: "RUB"}
	in := domain.OperationInput{
		Type: domain.OpAdjustment, AccountID: 1, Date: date, Amount: money.FromInt(5), MCC: " 5411 ",
	}

	op, err := domain.NewOperation(in, acc, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "5411", op.MCC)

	in.MCC = "54"
	_, err = domain.NewOperation(in, acc, nil, nil, nil)
	require.ErrorIs(t, err, errors.ErrInvalid)
}

func TestBuildOperationCategory(t *testing.T) {
	t.Parallel()

	date, err := timex.ParseDate("2026-10-29")
	require.NoError(t, err)
	acc := domain.Account{ID: 1, Currency: "RUB"}
	food := domain.Category{ID: 10, Kind: domain.KindExpense, Name: "Food"}
	salary := domain.Category{ID: 20, Kind: domain.KindIncome, Name: "Salary"}
	in := domain.OperationInput{
		Type: domain.OpExpense, AccountID: 1, CategoryID: 10, Date: date, Amount: money.FromInt(5),
	}

	op, err := domain.NewOperation(in, acc, nil, &food, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(10), op.CategoryID)

	in.CategoryID = 0
	op, err = domain.NewOperation(in, acc, nil, nil, nil)
	require.NoError(t, err, "an expense may have no category")
	assert.Zero(t, op.CategoryID)
	in.CategoryID = 10

	tests := map[string]struct {
		in  func(domain.OperationInput) domain.OperationInput
		cat *domain.Category
	}{
		"category not found": {in: func(in domain.OperationInput) domain.OperationInput { return in }},
		"wrong kind": {
			in: func(in domain.OperationInput) domain.OperationInput {
				in.CategoryID = 20
				return in
			},
			cat: &salary,
		},
		"zero amount": {
			in: func(in domain.OperationInput) domain.OperationInput {
				in.Amount = money.Amount{}
				return in
			},
			cat: &food,
		},
		"adjustment with category": {
			in: func(in domain.OperationInput) domain.OperationInput {
				in.Type = domain.OpAdjustment
				return in
			},
			cat: &food,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := domain.NewOperation(tt.in(in), acc, nil, tt.cat, nil)
			require.ErrorIs(t, err, errors.ErrInvalid)
		})
	}
}

func TestSplitOperation(t *testing.T) {
	t.Parallel()

	cats := map[int64]domain.Category{
		10: {ID: 10, Kind: domain.KindExpense, Name: "Food"},
		11: {ID: 11, Kind: domain.KindExpense, Name: "Home"},
		20: {ID: 20, Kind: domain.KindIncome, Name: "Salary"},
	}
	op := domain.Operation{
		ID: 7, Type: domain.OpExpense, AccountID: 1, CategoryID: 10, Currency: "RUB",
		Amount: money.MustParse("100.50"), Payee: "Shop", Note: "weekly", MCC: "5411", ImportID: 3,
	}

	parts, err := domain.SplitOperation(op, []domain.SplitPart{
		{CategoryID: 11, Amount: money.MustParse("60.50"), Note: " lamp "},
		{CategoryID: 10, Amount: money.FromInt(40)},
	}, cats)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, int64(7), parts[0].ID)
	assert.Equal(t, int64(11), parts[0].CategoryID)
	assert.Equal(t, "lamp", parts[0].Note)
	assert.Equal(t, int64(0), parts[1].ID)
	assert.Equal(t, int64(10), parts[1].CategoryID)
	assert.Equal(t, "weekly", parts[1].Note, "empty note keeps the operation note")
	for _, p := range parts {
		assert.Equal(t, int64(7), p.OriginID)
		assert.Equal(t, "Shop", p.Payee)
		assert.Equal(t, "5411", p.MCC)
		assert.Equal(t, int64(3), p.ImportID)
	}

	// a part without a category is uncategorized
	uncategorized, err := domain.SplitOperation(op, []domain.SplitPart{
		{CategoryID: 10, Amount: money.FromInt(100)}, {Amount: money.MustParse("0.50")},
	}, cats)
	require.NoError(t, err)
	assert.Equal(t, int64(10), uncategorized[0].CategoryID)
	assert.Equal(t, int64(0), uncategorized[1].CategoryID)

	// splitting a part keeps its split
	parts, err = domain.SplitOperation(parts[1], []domain.SplitPart{
		{CategoryID: 10, Amount: money.FromInt(30)}, {CategoryID: 11, Amount: money.FromInt(10)},
	}, cats)
	require.NoError(t, err)
	assert.Equal(t, int64(7), parts[1].OriginID)

	half := money.MustParse("50.25")
	tests := map[string][]domain.SplitPart{
		"one part":         {{CategoryID: 10, Amount: op.Amount}},
		"sum differs":      {{CategoryID: 10, Amount: half}, {CategoryID: 11, Amount: money.FromInt(1)}},
		"unknown category": {{CategoryID: 10, Amount: half}, {CategoryID: 99, Amount: half}},
		"wrong kind":       {{CategoryID: 10, Amount: half}, {CategoryID: 20, Amount: half}},
		"too precise": {
			{CategoryID: 10, Amount: money.MustParse("50.245")},
			{CategoryID: 11, Amount: money.MustParse("50.255")},
		},
		"negative part": {
			{CategoryID: 10, Amount: money.MustParse("101.50")},
			{CategoryID: 11, Amount: money.FromInt(-1)},
		},
	}
	for name, give := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := domain.SplitOperation(op, give, cats)
			require.ErrorIs(t, err, errors.ErrInvalid)
		})
	}
}

func TestSplitOperation_Transfer(t *testing.T) {
	t.Parallel()

	cats := map[int64]domain.Category{
		10: {ID: 10, Kind: domain.KindExpense, Name: "Food"},
		11: {ID: 11, Kind: domain.KindExpense, Name: "Home"},
	}
	op := domain.Operation{
		ID: 7, Type: domain.OpTransfer, AccountID: 1, Currency: "RUB", Amount: money.MustParse("100.50"),
	}
	half := money.MustParse("50.25")
	_, err := domain.SplitOperation(op, []domain.SplitPart{
		{CategoryID: 10, Amount: half}, {CategoryID: 11, Amount: half},
	}, cats)
	require.ErrorIs(t, err, errors.ErrInvalid, "a transfer is not split")
}

func TestUnsplitOperation(t *testing.T) {
	t.Parallel()

	part := func(id int64, amount string) domain.Operation {
		return domain.Operation{
			ID: id, OriginID: 7, Type: domain.OpExpense, AccountID: 1, Currency: "RUB",
			Amount: money.MustParse(amount), CategoryID: id,
		}
	}

	op, err := domain.UnsplitOperation([]domain.Operation{part(9, "10"), part(7, "60.50"), part(8, "30")})
	require.NoError(t, err)
	assert.Equal(t, int64(7), op.ID, "the origin is kept")
	assert.Equal(t, int64(7), op.CategoryID)
	assert.Equal(t, int64(0), op.OriginID)
	assert.Equal(t, "100.50", op.Amount.Fixed("RUB"))

	noted := []domain.Operation{part(9, "10"), part(7, "60.50"), part(8, "30"), part(10, "1")}
	noted[0].Note, noted[0].Tags = "lamp", []string{"home", "Trip"}
	noted[1].Note, noted[1].Tags = "weekly", []string{"trip"}
	noted[2].Note = "weekly"
	op, err = domain.UnsplitOperation(noted)
	require.NoError(t, err)
	assert.Equal(t, int64(7), op.CategoryID, "the category of the origin is kept")
	assert.Equal(t, "weekly; lamp", op.Note, "distinct notes after the note of the origin")
	assert.Equal(t, []string{"home", "trip"}, op.Tags)

	op, err = domain.UnsplitOperation([]domain.Operation{part(9, "10"), part(8, "30")})
	require.NoError(t, err)
	assert.Equal(t, int64(8), op.ID, "the earliest part is kept without the origin")
	assert.Equal(t, "40.00", op.Amount.Fixed("RUB"))

	_, err = domain.UnsplitOperation(nil)
	require.ErrorIs(t, err, errors.ErrNotFound)

	moved := part(8, "30")
	moved.AccountID = 2
	_, err = domain.UnsplitOperation([]domain.Operation{part(7, "10"), moved})
	require.ErrorIs(t, err, errors.ErrInvalid)

	long := part(8, "30")
	long.Note = strings.Repeat("a", domain.MaxTextLen)
	other := part(9, "1")
	other.Note = "b"
	_, err = domain.UnsplitOperation([]domain.Operation{part(7, "10"), long, other})
	require.ErrorIs(t, err, errors.ErrInvalid, "notes over the limit together")

	tagged := []domain.Operation{part(7, "10"), part(8, "30")}
	for i := range domain.MaxTags {
		tagged[i%2].Tags = append(tagged[i%2].Tags, fmt.Sprintf("t%d", i))
	}
	tagged[1].Tags = append(tagged[1].Tags, "extra")
	_, err = domain.UnsplitOperation(tagged)
	require.ErrorIs(t, err, errors.ErrInvalid, "tags over the limit together")

	income := part(8, "30")
	income.Type = domain.OpIncome
	_, err = domain.UnsplitOperation([]domain.Operation{part(7, "10"), income})
	require.ErrorIs(t, err, errors.ErrInvalid)
}

func TestBuildOperationTags(t *testing.T) {
	t.Parallel()

	date, err := timex.ParseDate("2026-10-29")
	require.NoError(t, err)
	acc := domain.Account{ID: 1, Currency: "RUB"}
	in := domain.OperationInput{
		Type: domain.OpAdjustment, AccountID: 1, Date: date, Amount: money.FromInt(5),
		Tags: []string{" work ", "", "Vacation  2026", "WORK", "vacation 2026"},
	}

	op, err := domain.NewOperation(in, acc, nil, nil, []string{"Work"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Vacation 2026", "Work"}, op.Tags, "known spelling wins, duplicates ignoring case dropped")

	for name, tags := range map[string][]string{
		"comma":    {"a,b"},
		"too long": {strings.Repeat("x", 51)},
		"too many": {"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"},
	} {
		in.Tags = tags
		_, err = domain.NewOperation(in, acc, nil, nil, nil)
		require.ErrorIs(t, err, errors.ErrInvalid, name)
	}
}

func TestCashFlows(t *testing.T) {
	t.Parallel()

	flows := domain.CashFlows([]domain.TypeSum{
		{Type: domain.OpExpense, Currency: "USD", Total: money.FromInt(3)},
		{Type: domain.OpIncome, Currency: "RUB", Total: money.FromInt(100)},
		{Type: domain.OpExpense, Currency: "RUB", Total: money.FromInt(40)},
		{Type: domain.OpTransfer, Currency: "RUB", Total: money.FromInt(999)},
	})
	require.Len(t, flows, 2)
	assert.Equal(t, "RUB", flows[0].Currency)
	assert.Equal(t, "60", flows[0].Net().String())
	assert.Equal(t, "-3", flows[1].Net().String())
}

func TestOpTypeCheckAmount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		typ    domain.OpType
		amount string
		ok     bool
	}{
		{domain.OpExpense, "10", true},
		{domain.OpExpense, "0", false},
		{domain.OpIncome, "-10", false},
		{domain.OpTransfer, "0", false},
		{domain.OpAdjustment, "-10", true},
		{domain.OpAdjustment, "0", false},
	}
	for _, tt := range tests {
		err := tt.typ.CheckAmount(money.MustParse(tt.amount))
		if tt.ok {
			assert.NoError(t, err, "%s %s", tt.typ, tt.amount)
		} else {
			assert.ErrorIs(t, err, errors.ErrInvalid, "%s %s", tt.typ, tt.amount)
		}
	}
}

func TestOperationSourceDelta(t *testing.T) {
	t.Parallel()

	ten := money.FromInt(10)
	assert.Equal(t, "-10", domain.Operation{Type: domain.OpExpense, Amount: ten}.SourceDelta().String())
	assert.Equal(t, "-10", domain.Operation{Type: domain.OpTransfer, Amount: ten}.SourceDelta().String())
	assert.Equal(t, "10", domain.Operation{Type: domain.OpIncome, Amount: ten}.SourceDelta().String())
	assert.Equal(t, "-10", domain.Operation{Type: domain.OpAdjustment, Amount: ten.Neg()}.SourceDelta().String())
}

func TestOpCursorRoundTrip(t *testing.T) {
	t.Parallel()
	date := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	for _, c := range []domain.OpCursor{
		{Date: date, Time: "18:05", Group: 40, ID: 42},
		{Date: date, Group: 42, ID: 42},
		{Amount: 123456, Date: date, Group: 42, ID: 42},
	} {
		got, err := domain.ParseOpCursor(c.String())
		require.NoError(t, err)
		assert.Equal(t, c, got)
	}
	assert.Equal(t, "MjAyNi0xMC0wNl8xODowNV80MF80Ml8w",
		domain.OpCursor{Date: date, Time: "18:05", Group: 40, ID: 42}.String())

	for _, s := range []string{
		"", "2026-10-06", "2026-10-06_42", "2026-10-06__42_42", "bad__42_42_0", "2026-10-06__x_42_0",
		"2026-10-06__42_x_0", "2026-10-06__42_42_x",
	} {
		_, err := domain.ParseOpCursor(base64.RawURLEncoding.EncodeToString([]byte(s)))
		require.ErrorIs(t, err, errors.ErrInvalid, s)
	}
	_, err := domain.ParseOpCursor("2026-10-06_18:05_40_42")
	require.ErrorIs(t, err, errors.ErrInvalid, "plain text")
}

func TestOperationCanChangeType(t *testing.T) {
	t.Parallel()

	op := domain.Operation{ID: 1, Type: domain.OpExpense}
	require.NoError(t, op.CanChangeType(domain.OpTransfer))

	part := domain.Operation{ID: 2, Type: domain.OpExpense, OriginID: 1}
	require.NoError(t, part.CanChangeType(domain.OpExpense))
	require.ErrorIs(t, part.CanChangeType(domain.OpTransfer), errors.ErrInvalid)
	require.ErrorIs(t, part.CanChangeType(domain.OpIncome), errors.ErrInvalid)
}

func TestOpChange(t *testing.T) {
	t.Parallel()

	in := domain.OperationInput{CategoryID: 3, Payee: "Shop", Note: "milk", Tags: []string{"Home", "food  court"}}
	none := int64(0)
	tests := map[string]struct {
		ch   domain.OpChange
		want domain.OperationInput
	}{
		"keeps": {domain.OpChange{Payee: " ", Note: "\t"}, in},
		"sets": {
			domain.OpChange{CategoryID: &none, Payee: "Market", Note: "eggs"},
			domain.OperationInput{Payee: "Market", Note: "eggs", Tags: in.Tags},
		},
		"tags": {
			domain.OpChange{AddTags: []string{"trip", "home"}, RemoveTags: []string{"HOME", "Food court"}},
			domain.OperationInput{CategoryID: 3, Payee: "Shop", Note: "milk", Tags: []string{"trip", "home"}},
		},
	}
	for name, tt := range tests {
		assert.Equal(t, tt.want, tt.ch.Apply(in), name)
	}
	assert.True(t, domain.OpChange{Payee: " ", AddTags: []string{""}}.IsZero())
	assert.False(t, domain.OpChange{CategoryID: &none}.IsZero())
	assert.False(t, domain.OpChange{RemoveTags: []string{"x"}}.IsZero())
}
