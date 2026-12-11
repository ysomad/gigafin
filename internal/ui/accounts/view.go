package accounts

import (
	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

type accountsData struct {
	Assets      []domain.Account
	Liabilities []domain.Account
	// Archived are the archived accounts of both, shown collapsed.
	Archived []domain.Account
	// Banks are the bank accounts by the account they sync with.
	Banks map[int64]domain.BankAccount
}

type newAccountData struct {
	Form       accountForm
	Currencies []string
	Kinds      []domain.AccountKind
}

// accountForm is decoded from the new account form and the edit form of an account,
// which has no currency, kind and balance.
type accountForm struct {
	Name        string `form:"name"`
	Currency    string `form:"currency"`
	Kind        string `form:"kind"`
	CreditLimit string `form:"credit_limit"`
	Balance     string `form:"balance"`
}

type balanceForm struct {
	Target     string `form:"balance"`
	Date       string `form:"date"`
	CategoryID int64  `form:"category"` // 0 is an adjustment, left out of analytics
}

type accountData struct {
	Account domain.Account
	Edit    accountForm
	Balance balanceForm
	// Linked is the bank account the account syncs with, zero when none.
	Linked domain.BankAccount
	// Days are the first page of the account's operations, MoreURL the next one.
	Days    []kit.DayGroup
	Cats    map[int64]domain.Category
	AccByID map[int64]domain.Account
	// Categories are the category tree the adjust balance form picks from.
	Categories []domain.Category
	MoreURL    string
}
