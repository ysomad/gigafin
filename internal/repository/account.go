package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/gen/sqlc"
	"github.com/ysomad/gigafin/internal/money"
	"github.com/ysomad/gigafin/internal/timex"
)

// Accounts stores accounts. Balances are computed from operations.
type Accounts struct {
	q *sqlc.Queries
}

// List returns all accounts of the user with balances, active first.
func (r *Accounts) List(ctx context.Context, userID int64) ([]domain.Account, error) {
	rows, err := r.q.ListAccounts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	out := make([]domain.Account, len(rows))
	for i, row := range rows {
		if out[i], err = accountFromRow(row.Account, row.Balance); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Currencies returns the currencies of the active accounts, sorted.
func (r *Accounts) Currencies(ctx context.Context, userID int64) ([]string, error) {
	out, err := r.q.ListAccountCurrencies(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list account currencies: %w", err)
	}
	return out, nil
}

// ListWithBanks is List with the bank accounts at banks the accounts sync with, by
// account id, of just what lists show.
func (r *Accounts) ListWithBanks(
	ctx context.Context, userID int64, banks []domain.Bank,
) ([]domain.Account, map[int64]domain.BankAccount, error) {
	rows, err := r.q.ListAccountsWithBank(ctx, sqlc.ListAccountsWithBankParams{UserID: userID, Banks: bankNames(banks)})
	if err != nil {
		return nil, nil, fmt.Errorf("list accounts with bank: %w", err)
	}
	accounts := make([]domain.Account, len(rows))
	linked := make(map[int64]domain.BankAccount)
	for i, row := range rows {
		if accounts[i], err = accountFromRow(row.Account, row.Balance); err != nil {
			return nil, nil, err
		}
		if !row.BankAccountID.Valid {
			continue
		}
		balance, err := money.FromMinor(row.BankBalance.Int64, row.BankCurrency.String)
		if err != nil {
			return nil, nil, fmt.Errorf("bank account %d balance: %w", row.BankAccountID.Int64, err)
		}
		limit, err := money.FromMinor(row.BankCreditLimit.Int64, row.BankCurrency.String)
		if err != nil {
			return nil, nil, fmt.Errorf("bank account %d credit limit: %w", row.BankAccountID.Int64, err)
		}
		t := domain.BankAccount{
			ID: row.BankAccountID.Int64, Bank: domain.Bank(row.Bank.String), Name: row.BankName.String,
			Currency: row.BankCurrency.String, Kind: domain.AccountKind(row.BankKind.String),
			Balance: balance, CreditLimit: limit, AccountID: row.Account.ID,
		}
		if row.BankSyncedUntil.Valid {
			t.SyncedUntil = time.Unix(row.BankSyncedUntil.Int64, 0)
		}
		linked[row.Account.ID] = t
	}
	return accounts, linked, nil
}

func (r *Accounts) Get(ctx context.Context, userID, id int64) (domain.Account, error) {
	row, err := r.q.GetAccount(ctx, sqlc.GetAccountParams{ID: id, UserID: userID})
	if err != nil {
		return domain.Account{}, notFound(err, "account")
	}
	return accountFromRow(row.Account, row.Balance)
}

func (r *Accounts) BalanceAt(
	ctx context.Context, a domain.Account, date time.Time,
) (money.Amount, error) {
	minor, err := r.q.GetAccountBalanceAt(ctx, sqlc.GetAccountBalanceAtParams{
		AccountID: a.ID, Date: timex.FormatDate(date),
	})
	if err != nil {
		return money.Amount{}, fmt.Errorf("get balance at: %w", err)
	}
	return money.FromMinor(minor, a.Currency)
}

func (r *Accounts) Create(
	ctx context.Context, userID int64, a domain.Account, now time.Time,
) (domain.Account, error) {
	limit, err := a.CreditLimit.ToMinor(a.Currency)
	if err != nil {
		return domain.Account{}, fmt.Errorf("credit limit: %w", err)
	}
	row, err := r.q.CreateAccount(ctx, sqlc.CreateAccountParams{
		UserID:      userID,
		Name:        a.Name,
		Currency:    a.Currency,
		Kind:        string(a.Kind),
		CreditLimit: sql.NullInt64{Int64: limit, Valid: limit != 0},
		CreatedAt:   now.Unix(),
	})
	if k, ok := constraint(err); ok {
		return domain.Account{}, fmt.Errorf("account %q: %w", a.Name, k)
	}
	if err != nil {
		return domain.Account{}, fmt.Errorf("create account: %w", err)
	}
	return accountFromRow(row, 0 /* balance */)
}

// Update stores the name, kind and credit limit of a.
func (r *Accounts) Update(ctx context.Context, userID int64, a domain.Account) error {
	limit, err := a.CreditLimit.ToMinor(a.Currency)
	if err != nil {
		return fmt.Errorf("credit limit: %w", err)
	}
	n, err := r.q.UpdateAccount(ctx, sqlc.UpdateAccountParams{
		Name: a.Name, Kind: string(a.Kind), CreditLimit: sql.NullInt64{Int64: limit, Valid: limit != 0},
		ID: a.ID, UserID: userID,
	})
	if k, ok := constraint(err); ok {
		return fmt.Errorf("account %q: %w", a.Name, k)
	}
	return affected(n, err, "update account")
}

// SetArchived archives the account at the given time, or unarchives it for the zero
// time.
func (r *Accounts) SetArchived(ctx context.Context, userID, id int64, at time.Time) error {
	n, err := r.q.SetAccountArchived(ctx, sqlc.SetAccountArchivedParams{
		ArchivedAt: nullUnix(at), ID: id, UserID: userID,
	})
	return affected(n, err, "archive account")
}

func (r *Accounts) CountOperations(ctx context.Context, id int64) (int64, error) {
	n, err := r.q.CountAccountOperations(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("count operations: %w", err)
	}
	return n, nil
}

func (r *Accounts) Delete(ctx context.Context, userID, id int64) error {
	n, err := r.q.DeleteAccount(ctx, sqlc.DeleteAccountParams{ID: id, UserID: userID})
	return affected(n, err, "delete account")
}

// DeleteAll deletes every account of the user. Operations and import mappings must
// be deleted first.
func (r *Accounts) DeleteAll(ctx context.Context, userID int64) error {
	if err := r.q.DeleteUserAccounts(ctx, userID); err != nil {
		return fmt.Errorf("delete accounts: %w", err)
	}
	return nil
}

func accountFromRow(a sqlc.Account, balance int64) (domain.Account, error) {
	acc := domain.Account{
		ID:       a.ID,
		Name:     a.Name,
		Currency: a.Currency,
		Kind:     domain.AccountKind(a.Kind),
		Archived: a.ArchivedAt.Valid,
	}
	var err error
	if acc.Balance, err = money.FromMinor(balance, a.Currency); err != nil {
		return domain.Account{}, fmt.Errorf("account %d balance: %w", a.ID, err)
	}
	if a.CreditLimit.Valid {
		if acc.CreditLimit, err = money.FromMinor(a.CreditLimit.Int64, a.Currency); err != nil {
			return domain.Account{}, fmt.Errorf("account %d credit limit: %w", a.ID, err)
		}
	}
	return acc, nil
}
