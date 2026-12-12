package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/gen/sqlc"
	"github.com/ysomad/gigafin/internal/money"
)

// Banks stores the users' connections to banks and their bank accounts.
type Banks struct {
	q *sqlc.Queries
}

func (r *Banks) Connection(ctx context.Context, userID int64, bank domain.Bank) (domain.BankConnection, error) {
	c, err := r.q.GetBankConnection(ctx, sqlc.GetBankConnectionParams{UserID: userID, Bank: string(bank)})
	if err != nil {
		return domain.BankConnection{}, notFound(err, "bank connection")
	}
	return connectionFromRow(c), nil
}

func (r *Banks) Connections(ctx context.Context, userID int64) ([]domain.BankConnection, error) {
	rows, err := r.q.ListBankConnections(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list bank connections: %w", err)
	}
	conns := make([]domain.BankConnection, len(rows))
	for i, c := range rows {
		conns[i] = connectionFromRow(c)
	}
	return conns, nil
}

func (r *Banks) SaveConnection(ctx context.Context, userID int64, c domain.BankConnection, now time.Time) error {
	err := r.q.UpsertBankConnection(ctx, sqlc.UpsertBankConnectionParams{
		UserID:     userID,
		Bank:       string(c.Bank),
		Login:      c.Login,
		Status:     string(c.Status),
		Secret:     c.Secret,
		LastSyncAt: nullUnix(c.LastSyncAt),
		LastError:  c.LastError,
		CreatedAt:  now.Unix(),
	})
	if err != nil {
		return fmt.Errorf("save bank connection: %w", err)
	}
	return nil
}

// DeleteConnection deletes the user's connection to bank; the bank accounts and their
// links are kept for the next sign-in.
func (r *Banks) DeleteConnection(ctx context.Context, userID int64, bank domain.Bank) error {
	if err := r.q.DeleteBankConnection(ctx, sqlc.DeleteBankConnectionParams{
		UserID: userID, Bank: string(bank),
	}); err != nil {
		return fmt.Errorf("delete bank connection: %w", err)
	}
	return nil
}

// State returns the domain.BankState of banks.
func (r *Banks) State(ctx context.Context, userID int64, banks []domain.Bank) (domain.BankState, error) {
	rows, err := r.q.ListBankState(ctx, sqlc.ListBankStateParams{UserID: userID, Banks: bankNames(banks)})
	if err != nil {
		return domain.BankState{}, fmt.Errorf("list bank state: %w", err)
	}
	st := domain.BankState{Linked: make(map[int64]domain.Account)}
	for _, row := range rows {
		bank := domain.Bank(row.Bank)
		if n := len(st.Connections); n == 0 || st.Connections[n-1].Bank != bank {
			c := domain.BankConnection{Bank: bank, Status: domain.BankStatus(row.Status)}
			if row.LastSyncAt.Valid {
				c.LastSyncAt = time.Unix(row.LastSyncAt.Int64, 0)
			}
			st.Connections = append(st.Connections, c)
		}
		if !row.ID.Valid {
			continue
		}
		balance, err := money.FromMinor(row.Balance.Int64, row.Currency.String)
		if err != nil {
			return domain.BankState{}, fmt.Errorf("bank account %d balance: %w", row.ID.Int64, err)
		}
		t := domain.BankAccount{
			ID: row.ID.Int64, Bank: bank, Name: row.Name.String, Currency: row.Currency.String,
			Balance: balance, AccountID: row.AccountID.Int64,
		}
		if row.SyncedUntil.Valid {
			t.SyncedUntil = time.Unix(row.SyncedUntil.Int64, 0)
		}
		st.Accounts = append(st.Accounts, t)
		if !row.AccountName.Valid {
			continue
		}
		balance, err = money.FromMinor(row.AccountBalance.Int64, row.AccountCurrency.String)
		if err != nil {
			return domain.BankState{}, fmt.Errorf("account %d balance: %w", t.AccountID, err)
		}
		st.Linked[t.AccountID] = domain.Account{
			ID: t.AccountID, Name: row.AccountName.String, Currency: row.AccountCurrency.String, Balance: balance,
		}
	}
	return st, nil
}

// Accounts returns the user's accounts at every bank, by bank and name.
func (r *Banks) Accounts(ctx context.Context, userID int64) ([]domain.BankAccount, error) {
	rows, err := r.q.ListBankAccounts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list bank accounts: %w", err)
	}
	out := make([]domain.BankAccount, len(rows))
	for i, a := range rows {
		if out[i], err = bankAccountFromRow(a); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AccountsAt returns the user's accounts at banks, each not linked with TransfersTo set to
// the account its transfers map to in the imports of its bank.
func (r *Banks) AccountsAt(ctx context.Context, userID int64, banks []domain.Bank) ([]domain.BankAccount, error) {
	sources := make(map[domain.Bank]domain.ImportSource, len(banks))
	for _, b := range banks {
		sources[b] = b.ImportSource()
	}
	js, err := json.Marshal(sources)
	if err != nil {
		return nil, fmt.Errorf("marshal import sources: %w", err)
	}
	rows, err := r.q.ListBankAccountsAt(ctx, sqlc.ListBankAccountsAtParams{
		Sources: string(js), UserID: userID, Banks: bankNames(banks),
	})
	if err != nil {
		return nil, fmt.Errorf("list bank accounts at banks: %w", err)
	}
	out := make([]domain.BankAccount, len(rows))
	for i, row := range rows {
		if out[i], err = bankAccountFromRow(row.BankAccount); err != nil {
			return nil, err
		}
		out[i].TransfersTo = row.TransfersTo.Int64
	}
	return out, nil
}

// Linked returns the bank account at one of banks that account id syncs with,
// errors.ErrNotFound when there is none.
func (r *Banks) Linked(ctx context.Context, userID, id int64, banks []domain.Bank) (domain.BankAccount, error) {
	row, err := r.q.GetLinkedBankAccount(ctx, sqlc.GetLinkedBankAccountParams{
		AccountID: sql.NullInt64{Int64: id, Valid: true}, UserID: userID, Banks: bankNames(banks),
	})
	if err != nil {
		return domain.BankAccount{}, notFound(err, "bank account")
	}
	return bankAccountFromRow(row)
}

func bankAccountFromRow(a sqlc.BankAccount) (domain.BankAccount, error) {
	balance, err := money.FromMinor(a.Balance, a.Currency)
	if err != nil {
		return domain.BankAccount{}, fmt.Errorf("bank account %d balance: %w", a.ID, err)
	}
	limit, err := money.FromMinor(a.CreditLimit, a.Currency)
	if err != nil {
		return domain.BankAccount{}, fmt.Errorf("bank account %d credit limit: %w", a.ID, err)
	}
	t := domain.BankAccount{
		ID:          a.ID,
		Bank:        domain.Bank(a.Bank),
		ExternalID:  a.ExternalID,
		Name:        a.Name,
		Currency:    a.Currency,
		Kind:        domain.AccountKind(a.Kind),
		Balance:     balance,
		CreditLimit: limit,
		AccountID:   a.AccountID.Int64,
	}
	if a.SyncedUntil.Valid {
		t.SyncedUntil = time.Unix(a.SyncedUntil.Int64, 0)
	}
	if a.SyncedFrom.Valid {
		t.SyncedFrom = time.Unix(a.SyncedFrom.Int64, 0)
	}
	return t, nil
}

func bankNames(banks []domain.Bank) []string {
	out := make([]string, len(banks))
	for i, b := range banks {
		out[i] = string(b)
	}
	return out
}

// SaveAccount creates a bank account, by its bank and external id, or updates its
// name, currency, kind and balance; the link and the synced period are kept.
func (r *Banks) SaveAccount(ctx context.Context, userID int64, a domain.BankAccount, now time.Time) error {
	balance, err := a.Balance.ToMinor(a.Currency)
	if err != nil {
		return fmt.Errorf("bank account %s balance: %w", a.ExternalID, err)
	}
	limit, err := a.CreditLimit.ToMinor(a.Currency)
	if err != nil {
		return fmt.Errorf("bank account %s credit limit: %w", a.ExternalID, err)
	}
	err = r.q.UpsertBankAccount(ctx, sqlc.UpsertBankAccountParams{
		UserID:      userID,
		Bank:        string(a.Bank),
		ExternalID:  a.ExternalID,
		Name:        a.Name,
		Currency:    a.Currency,
		Kind:        string(a.Kind),
		Balance:     balance,
		CreditLimit: limit,
		CreatedAt:   now.Unix(),
	})
	if err != nil {
		return fmt.Errorf("save bank account: %w", err)
	}
	return nil
}

// Link links the bank account id to accountID for good. It fails with
// errors.ErrConflict when the bank account syncs with an account already and
// errors.ErrExists when the account syncs with another bank account.
func (r *Banks) Link(ctx context.Context, userID, id, accountID int64, from, now time.Time) error {
	n, err := r.q.LinkBankAccount(ctx, sqlc.LinkBankAccountParams{
		AccountID:  sql.NullInt64{Int64: accountID, Valid: true},
		SyncedFrom: nullUnix(from),
		UpdatedAt:  sql.NullInt64{Int64: now.Unix(), Valid: true},
		UserID:     userID,
		ID:         id,
	})
	if k, ok := constraint(err); ok {
		return fmt.Errorf("link bank account: %w", k)
	}
	if err != nil {
		return fmt.Errorf("link bank account: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("link bank account: %w", errors.ErrConflict)
	}
	return nil
}

func (r *Banks) SetSyncedUntil(ctx context.Context, userID, id int64, until, now time.Time) error {
	err := r.q.SetBankAccountSyncedUntil(ctx, sqlc.SetBankAccountSyncedUntilParams{
		SyncedUntil: nullUnix(until),
		UpdatedAt:   sql.NullInt64{Int64: now.Unix(), Valid: true},
		UserID:      userID,
		ID:          id,
	})
	if err != nil {
		return fmt.Errorf("set bank synced period: %w", err)
	}
	return nil
}

func (r *Banks) DeleteAll(ctx context.Context, userID int64) error {
	if err := r.q.DeleteBankAccounts(ctx, userID); err != nil {
		return fmt.Errorf("delete bank accounts: %w", err)
	}
	if err := r.q.DeleteBankConnections(ctx, userID); err != nil {
		return fmt.Errorf("delete bank connections: %w", err)
	}
	return nil
}

func connectionFromRow(c sqlc.BankConnection) domain.BankConnection {
	conn := domain.BankConnection{
		Bank:      domain.Bank(c.Bank),
		Login:     c.Login,
		Status:    domain.BankStatus(c.Status),
		Secret:    c.Secret,
		LastError: c.LastError,
	}
	if c.LastSyncAt.Valid {
		conn.LastSyncAt = time.Unix(c.LastSyncAt.Int64, 0)
	}
	return conn
}
