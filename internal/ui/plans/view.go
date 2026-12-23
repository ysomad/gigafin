package plans

import (
	"strconv"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/timex"
)

type plansData struct {
	Month timex.Month
	// Months are the months with operations, latest first, to pick Month from.
	Months []timex.Month
	// Prev and Next are the adjacent months within Months, empty at its ends.
	Prev string
	Next string
	From string
	To   string
	// Sections are the plans of expenses, then of income.
	Sections []planSection
	// Posted are the values of a plan form post that failed, to fill its inputs again.
	Posted planPost
	// Open is the "category:currency" of the plan whose post failed, its dialog kept open.
	Open string
	// DaysLeft are the days of Month from today on, today included, or 0 when Month is
	// not the current one.
	DaysLeft int
}

// planPost is a posted plan form: the new plan form, with New set, or the form of a
// plan row, whose amount message is keyed by planKey.
type planPost struct {
	New       bool   `form:"new"`
	Category  int64  `form:"category"`
	Month     string `form:"month"`
	Currency  string `form:"currency"`
	Amount    string `form:"amount"`
	Repeating bool   `form:"repeating"`
}

// planSection is the plans of a Kind of categories, with their Totals per currency.
type planSection struct {
	Kind   domain.Kind
	Totals []domain.PlanRow
	// Spent is the total of all categories of Kind by currency, planned or not.
	Spent   map[string]money.Amount
	Planned []domain.PlanRow
}

// planFormData is the new plan page: the form values of Posted, with Month parsed from
// it.
type planFormData struct {
	Month      timex.Month
	Months     []timex.Month
	Categories []domain.Category
	Currencies []string
	Posted     planPost
}

// planKey returns the key of the amount message of the plan row form of category in
// currency.
func planKey(category int64, currency string) string {
	return "amount[" + strconv.FormatInt(category, 10) + ":" + currency + "]"
}
