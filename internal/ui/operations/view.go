package operations

import (
	"strings"
	"time"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/ui/kit"
)

type opList struct {
	// BankSync is set when the user syncs a bank, to sync it from the list, last
	// successfully at BankSyncAt, zero before the first successful sync.
	BankSync   bool
	BankSyncAt time.Time
	// SyncDue is set when opening the list syncs a bank, see domain.BankState.
	SyncDue bool
	// Mismatched are the bank accounts whose balance differs from the account each
	// syncs with.
	Mismatched []domain.BankAccount
	Days       []kit.DayGroup
	MoreURL    string
	Filter     domain.Filter
	Filtered   bool
	// FilterCount is the number of Filter fields set in the filter dialog, all but Query.
	FilterCount int
	// AccByID are the accounts of Mismatched; Accounts, Categories and Tags are of the
	// filter dialog only.
	AccByID    map[int64]domain.Account
	Accounts   []domain.Account
	Categories []domain.Category
	Tags       []string
	// RunURL runs rules on the operations matching Filter.
	RunURL string
	// ResetURL lists all operations in the order of Filter.
	ResetURL string
	// Changed is the number of operations rules just changed, -1 when they did not run.
	Changed int
	// Select lists the operations as checkboxes to edit together, see batchForm.
	// SelectURL and DoneURL are the list in and out of it.
	Select    bool
	SelectURL string
	DoneURL   string
}

// batchForm is decoded from the form editing the operations of IDs together; its empty
// fields keep what each operation has. Untagged fields are view only.
type batchForm struct {
	IDs []int64 `form:"id"`
	// CategoryID is "0" for none.
	CategoryID string `form:"category"`
	Payee      string `form:"payee"`
	Note       string `form:"note"`
	// AddTags and RemoveTags are comma separated names.
	AddTags    string `form:"add_tags"`
	RemoveTags string `form:"remove_tags"`
	// Back is the list the operations were selected on, out of the select mode.
	Back       string `form:"back"`
	Categories []domain.Category
	AllTags    []string
}

type splitPart struct {
	CategoryID int64
	Amount     string
	Note       string
}

// opForm is decoded from the operation form; untagged fields are view only.
type opForm struct {
	ID int64
	// ImportID and OriginID are posted back only to re-render the form; the service
	// ignores them.
	ImportID    int64         `form:"import_id"`
	OriginID    int64         `form:"origin_id"`
	Type        domain.OpType `form:"type"`
	AccountID   int64         `form:"account"`    // 0 is not found
	ToAccountID int64         `form:"to_account"` // 0 is not found
	CategoryID  int64         `form:"category"`   // 0 is uncategorized
	Amount      string        `form:"amount"`
	Date        string        `form:"date"`
	Time        string        `form:"time"`
	Payee       string        `form:"payee"`
	Note        string        `form:"note"`
	// SourcePayee is the payee as the bank sent it.
	SourcePayee string
	// Tags are comma separated names.
	Tags string `form:"tags"`
	// Back is the page the edit was opened from, which saving, deleting and cancelling
	// return to.
	Back       string `form:"back"`
	Accounts   []domain.Account
	Categories []domain.Category
	AllTags    []string
	// SplitParts are the other parts of the split the operation is a part of.
	SplitParts []domain.Operation
}

// switchType makes the form of the stored operation op, switched from type from, a
// form of type to: the stored category is kept while the kind is the same, the account
// money came into stays on that side, and the amount drops the sign of an adjustment.
func (f *opForm) switchType(op domain.Operation, from, to domain.OpType) {
	f.Type = to
	kind, ok := to.Kind()
	if opKind, opOK := op.Type.Kind(); !ok || !opOK || opKind != kind {
		f.CategoryID = 0
	}
	switch {
	case from == domain.OpIncome && to == domain.OpTransfer:
		// the source is left to pick
		f.AccountID, f.ToAccountID = 0, f.AccountID
	case from == domain.OpTransfer && to == domain.OpIncome && f.ToAccountID != 0:
		f.AccountID = f.ToAccountID
	}
	if to != domain.OpTransfer {
		f.ToAccountID = 0
	}
	if from == domain.OpAdjustment && to != domain.OpAdjustment {
		f.Amount = strings.TrimPrefix(strings.TrimSpace(f.Amount), "-")
	}
}

// opSplit is the split page of a saved expense or income: its parts, the operation as
// the first one until the page is posted.
type opSplit struct {
	Op         domain.Operation
	Amount     string
	Parts      []splitPart
	Categories []domain.Category
	// Back is the page the dialog the split is in was opened on, which splitting
	// reloads, empty on the split page.
	Back string
}
