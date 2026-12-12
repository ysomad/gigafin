package domain

import (
	"slices"
	"strings"
	"time"

	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/money"
)

// Bank is a bank whose accounts a user syncs operations from.
type Bank string

const BankTBank Bank = "tbank"

func (b Bank) Name() string {
	switch b {
	case BankTBank:
		return "T-Bank"
	default:
		return string(b)
	}
}

// ImportSource returns the source of the imports the bank's syncs stage, which map
// records to accounts and categories as CSV exports of the bank do. A new bank needs
// its source here; without one it is "", which maps nothing.
func (b Bank) ImportSource() ImportSource {
	switch b {
	case BankTBank:
		return ImportSourceTBank
	default:
		return ""
	}
}

// ErrBankLoginRequired is a session the bank no longer accepts; the user must sign in
// again.
const ErrBankLoginRequired errors.Error = "bank session expired"

// Inputs a bank may ask for while signing in, as BankLogin.Step. A bank may ask for
// others, which are asked for as text.
const (
	BankStepOTP      = "otp"
	BankStepPassword = "password"
)

// BankLogin is a sign-in to a bank in progress.
type BankLogin interface {
	// Step is the input the bank asks for next.
	Step() string
}

// BankData is what a bank has for a period: its accounts as of now and the operations
// of the period to import.
type BankData struct {
	// Accounts are the accounts gigafin can sync with, without ID and AccountID. Their
	// Balance is less holds not yet debited, as those are not imported until they are.
	Accounts []BankAccount
	// Records are the operations to import by the ExternalID of their account, as the
	// rows of a CSV export of the bank, so both dedupe against each other. Operations
	// that never import, such as failed ones or holds, are left out.
	Records map[string][]Record
}

// BankInspection is what a bank sends for a period before sync leaves anything out,
// to see why an operation did or did not import.
type BankInspection struct {
	Accounts   []BankRawAccount
	Operations []BankRawOperation
}

// BankRawAccount is an account as the bank sends it.
type BankRawAccount struct {
	ExternalID string
	Name       string
	// Type is the kind of the account as the bank names it.
	Type     string
	Currency string
	// Kind is the kind sync gives the account.
	Kind AccountKind
	// Tracked reports whether the account can sync; operations of others never import.
	Tracked bool
	// Balance is the balance as sync counts it, before holds.
	Balance money.Amount
	// Fields are other fields of the account, by the bank's names.
	Fields map[string]string
}

// BankRawOperation is an operation as the bank sends it.
type BankRawOperation struct {
	ExternalID string
	// AccountExternalID is the account the bank gives the operation, which may be none
	// of its accounts.
	AccountExternalID string
	Time              time.Time
	// Amount is signed in Currency: negative is money out.
	Amount      money.Amount
	Currency    string
	Status      string
	Description string
	MCC         string
	Category    string
	// Drop is why sync leaves the operation out, empty when it imports.
	Drop BankDrop
	// Fields are other fields of the operation, by the bank's names.
	Fields map[string]string
}

// BankDrop is why sync leaves out an operation a bank sends.
type BankDrop string

const (
	// BankDropUnknownAccount is an operation of an account the bank does not list.
	BankDropUnknownAccount BankDrop = "unknown_account"
	// BankDropUntrackedAccount is an operation of an account that cannot sync, such as
	// a hidden one.
	BankDropUntrackedAccount BankDrop = "untracked_account"
	// BankDropStatus is an operation the bank did not complete.
	BankDropStatus BankDrop = "status"
	BankDropZero   BankDrop = "zero"
	// BankDropPending is a hold not yet debited, which may still change.
	BankDropPending BankDrop = "pending"
)

// MaxBankInspection is the longest period a bank inspection reads.
const MaxBankInspection = 31 * 24 * time.Hour

// BankStatus is the state of a connection to a bank.
type BankStatus string

const (
	BankConnected BankStatus = "connected"
	// BankLoginRequired is a connection whose session the bank no longer accepts.
	BankLoginRequired BankStatus = "login_required"
)

// BankState is what lists show of the user's banks: the connections, of just Bank,
// Status and LastSyncAt, the accounts at the connected banks, of just what lists show,
// and the accounts they sync with by id, with their balances.
type BankState struct {
	Connections []BankConnection
	Accounts    []BankAccount
	Linked      map[int64]Account
	// SyncDue is set when a connected bank was last synced a sync interval ago or more,
	// so an automatic sync would sync it.
	SyncDue bool
}

// BankConnection is a user's sign-in to a bank. Login is what the user signs in with,
// such as a phone, and Secret the sealed session.
type BankConnection struct {
	Bank       Bank
	Login      string
	Status     BankStatus
	Secret     []byte
	LastSyncAt time.Time
	// LastError is the failure of the last sync, empty when it succeeded.
	LastError string
}

func (c BankConnection) IsConnected() bool {
	return c.Status == BankConnected
}

// NeedsLogin reports whether the bank no longer accepts the session: the user must
// sign in again.
func (c BankConnection) NeedsLogin() bool {
	return c.Status == BankLoginRequired
}

// BankAccount is an account at a bank as of the last sign-in or sync, and the account
// it syncs with. An account syncs with one bank account at most, chosen when the
// account is created.
type BankAccount struct {
	ID         int64
	Bank       Bank
	ExternalID string
	Name       string
	Currency   string
	Kind       AccountKind
	// Balance is the balance the bank shows less holds not yet debited, which are not
	// imported until they are, so it compares with the balance of the linked account.
	Balance money.Amount
	// CreditLimit is the limit of a credit card, zero for other accounts.
	CreditLimit money.Amount
	// AccountID is the linked account, zero when the bank account is not synced.
	AccountID int64
	// SyncedUntil is the end of the last synced period, zero before the first sync.
	SyncedUntil time.Time
	// SyncedFrom is where the sync of the linked account starts, zero when not linked.
	// Operations before it were in gigafin when it was linked.
	SyncedFrom time.Time
	// TransfersTo is the account transfers with the bank account go to when it is not
	// linked, zero when none.
	TransfersTo int64
}

func (t BankAccount) IsLinked() bool {
	return t.AccountID != 0
}

// LinkedBankAccount returns the bank account of ts the account id syncs with, false
// when it syncs with none.
func LinkedBankAccount(ts []BankAccount, id int64) (BankAccount, bool) {
	i := slices.IndexFunc(ts, func(t BankAccount) bool { return t.IsLinked() && t.AccountID == id })
	if i < 0 {
		return BankAccount{}, false
	}
	return ts[i], true
}

// IsMismatched reports whether a is the linked account and its balance differs from the
// bank's.
func (t BankAccount) IsMismatched(a Account) bool {
	return t.IsLinked() && t.AccountID == a.ID && !t.Balance.Equal(a.Balance)
}

// BankSync is the outcome of syncing one bank or several.
type BankSync struct {
	// NeedsLogin are the banks the user must sign in to again.
	NeedsLogin []Bank
	Failed     []Bank
	// Operations is the number of operations created.
	Operations int
}

// BankLink links the account AccountID, a new one when zero, to sync with the bank
// account BankAccountID.
type BankLink struct {
	AccountID     int64
	BankAccountID int64
}

// NormalizePhone returns a phone number in the international form +79991234567. A
// Russian number may start with 8 or 7.
func NormalizePhone(s string) (string, error) {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
	if len(digits) == 11 && digits[0] == '8' {
		digits = "7" + digits[1:]
	}
	if len(digits) < 11 || len(digits) > 15 {
		return "", NewError(errors.ErrInvalid, "phone: must be like +79991234567")
	}
	return "+" + digits, nil
}
