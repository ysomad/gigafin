package tbank

import (
	"strconv"
	"strings"
	"time"

	"github.com/ysomad/gigafin/internal/domain"
)

// bankData converts the accounts and operations of the API: the tracked accounts with
// their balances less the holds among ops not yet debited, and the operations of
// those accounts that import, as the rows of a CSV export of the same operations, so
// both dedupe against each other. Failed operations, zero amounts and holds, which may
// still change, are left out. Times are returned in loc.
func bankData(accs []account, ops []operation, loc *time.Location) domain.BankData {
	data := domain.BankData{Records: make(map[string][]domain.Record)}
	byID := make(map[string]domain.BankAccount, len(accs))
	tracked := trackedAccounts(accs)
	for _, a := range accs {
		if !tracked[a.ID] {
			continue
		}
		t := domain.BankAccount{
			ExternalID: a.ID, Name: a.Name, Currency: strings.ToUpper(a.Currency.Name),
			Kind: a.kind(), Balance: a.balance(),
		}
		if t.Kind == domain.AccountCredit {
			t.CreditLimit = a.CreditLimit.Value
		}
		byID[a.ID] = t
	}
	for i, op := range ops {
		t := byID[op.Account]
		switch op.drop(tracked) {
		case "":
		case domain.BankDropPending:
			t.Balance = t.Balance.Sub(op.value())
			byID[op.Account] = t
			continue
		default:
			continue
		}
		r := domain.Record{
			ExternalID: op.ID,
			Line:       i + 1,
			Account:    t.Name,
			Time:       op.at().Truncate(time.Second).In(loc),
			Amount:     op.value(),
			Currency:   t.Currency,
			Category:   op.SpendingCategory.Name,
			Payee:      strings.TrimSpace(op.Description),
			Note:       strings.TrimSpace(op.Message),
		}
		if r.Note == "" {
			r.Note = strings.TrimSpace(op.Payment.Comment)
		}
		if domain.ValidMCC(op.MCC) {
			r.MCC = op.MCC
		}
		data.Records[op.Account] = append(data.Records[op.Account], r)
	}
	for _, a := range accs {
		if t, ok := byID[a.ID]; ok {
			data.Accounts = append(data.Accounts, t)
		}
	}
	return data
}

// bankInspection converts the accounts and operations of the API as they are, each
// operation with why bankData leaves it out. Times are returned in loc.
func bankInspection(accs []account, ops []operation, loc *time.Location) domain.BankInspection {
	var (
		res     domain.BankInspection
		tracked = trackedAccounts(accs)
	)
	for _, a := range accs {
		t := domain.BankRawAccount{
			ExternalID: a.ID, Name: a.Name, Type: a.AccountType, Currency: strings.ToUpper(a.Currency.Name),
			Kind: a.kind(), Tracked: tracked[a.ID], Balance: a.balance(),
			Fields: map[string]string{
				"hidden":      strconv.FormatBool(a.Hidden),
				"moneyAmount": a.MoneyAmount.Value.String(),
				"debtAmount":  a.DebtAmount.Value.String(),
				"creditLimit": a.CreditLimit.Value.String(),
			},
		}
		res.Accounts = append(res.Accounts, t)
	}
	for _, op := range ops {
		r := domain.BankRawOperation{
			ExternalID:        op.ID,
			AccountExternalID: op.Account,
			Time:              op.at().In(loc),
			Amount:            op.value(),
			Currency:          strings.ToUpper(op.AccountAmount.Currency.Name),
			Status:            op.Status,
			Description:       strings.TrimSpace(op.Description),
			MCC:               op.MCC,
			Category:          op.SpendingCategory.Name,
			Drop:              op.drop(tracked),
			Fields: map[string]string{
				"type":    op.Type,
				"source":  op.OperationID.Source,
				"message": strings.TrimSpace(op.Message),
				"comment": strings.TrimSpace(op.Payment.Comment),
			},
		}
		if op.DebitingTime != nil {
			r.Fields["debitingTime"] = time.UnixMilli(op.DebitingTime.Milliseconds).In(loc).Format(time.RFC3339)
		}
		res.Operations = append(res.Operations, r)
	}
	return res
}

// trackedAccounts returns whether each account of accs can sync, by its id.
func trackedAccounts(accs []account) map[string]bool {
	tracked := make(map[string]bool, len(accs))
	for _, a := range accs {
		tracked[a.ID] = a.isTracked()
	}
	return tracked
}
