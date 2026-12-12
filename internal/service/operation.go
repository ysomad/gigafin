package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ysomad/gigafin/internal/domain"
	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/pagination"
	"github.com/ysomad/gigafin/internal/repository"
	"github.com/ysomad/gigafin/internal/timex"
)

type Operations struct {
	store       *repository.Store
	clock       timex.Clock
	log         *slog.Logger
	categorizer Categorizer
}

func (s *Operations) Create(ctx context.Context, userID int64, in domain.OperationInput) (domain.Operation, error) {
	ops, err := s.CreateMany(ctx, userID, []domain.OperationInput{in})
	if err != nil {
		return domain.Operation{}, err
	}
	return ops[0], nil
}

// CreateMany validates and stores operations in one transaction, all or none, and
// returns them in order. Rules fill the payee, note and category when they are empty,
// so an expense or income may come without a category. A category the user gave may
// teach a rule, see domain.LearnCategory.
func (s *Operations) CreateMany(
	ctx context.Context, userID int64, ins []domain.OperationInput,
) ([]domain.Operation, error) {
	if len(ins) == 0 {
		return nil, nil
	}
	ruled, err := s.categorizer.Categorize(ctx, userID, ins)
	if err != nil {
		return nil, err
	}
	var (
		ops     = make([]domain.Operation, len(ins))
		learned int
	)
	err = s.store.InTx(ctx, func(r repository.Repos) error {
		refs, err := loadOpRefs(ctx, r, userID)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		for i, in := range ins {
			ops[i], err = createOperation(ctx, r, &refs, userID, domain.FillEmpty(in, ruled[i]), domain.ImportRef{}, now)
			if err != nil && len(ins) > 1 {
				return domain.NewError(err, "operation %d", i+1)
			}
			if err != nil {
				return err
			}
		}
		// only the categories the user gave teach rules, not those rules set
		var byHand []domain.Operation
		for i, op := range ops {
			if ins[i].CategoryID != 0 {
				byHand = append(byHand, op)
			}
		}
		learned, err = learnCategory(ctx, r, userID, byHand, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(ops) == 1 {
		s.log.DebugContext(ctx, "operation created", slog.Int64("user_id", userID),
			slog.Int64("operation_id", ops[0].ID))
	} else {
		s.log.DebugContext(ctx, "operations created",
			slog.Int64("user_id", userID),
			slog.Int("count", len(ops)),
		)
	}
	if learned > 0 {
		s.log.DebugContext(ctx, "rules learned",
			slog.Int64("user_id", userID),
			slog.Int("count", learned),
		)
	}
	return ops, nil
}

// Fill returns in with the empty payee, note and category filled by rules, as Create
// stores it, so a form can show them before saving.
func (s *Operations) Fill(ctx context.Context, userID int64, in domain.OperationInput) (domain.OperationInput, error) {
	ruled, err := s.categorizer.Categorize(ctx, userID, []domain.OperationInput{in})
	if err != nil {
		return domain.OperationInput{}, err
	}
	return domain.FillEmpty(in, ruled[0]), nil
}

// Categorize runs rules on the user's operations matching f, except parts of splits,
// and returns how many operations changed.
func (s *Operations) Categorize(ctx context.Context, userID int64, f domain.Filter) (int, error) {
	if err := f.Validate(); err != nil {
		return 0, err
	}
	all, err := allOperations(ctx, s.store.Read(), userID, f)
	if err != nil {
		return 0, err
	}
	var ops []domain.Operation
	for _, op := range all {
		if !op.IsSplit() {
			ops = append(ops, op)
		}
	}
	ins := make([]domain.OperationInput, len(ops))
	for i, op := range ops {
		ins[i] = op.Input()
	}
	ruled, err := s.categorizer.Categorize(ctx, userID, ins)
	if err != nil {
		return 0, err
	}
	var changed []domain.Operation
	byID := make(map[int64]domain.OperationInput)
	for i, op := range ops {
		in, out := ins[i], ruled[i]
		if in.Payee == out.Payee && in.Note == out.Note && in.CategoryID == out.CategoryID &&
			slices.Equal(in.Tags, out.Tags) {
			continue
		}
		changed = append(changed, op)
		byID[op.ID] = out
	}
	n, err := replaceOperations(ctx, s.store, userID, changed, byID, s.clock.Now())
	if err != nil {
		return n, err
	}
	s.log.InfoContext(ctx, "operations categorized",
		slog.Int64("user_id", userID),
		slog.Int("count", n),
	)
	return n, nil
}

// Update replaces an operation. A part of a split stays in its split. Rules do not
// run, but a changed category or payee may teach a rule, see domain.LearnCategory.
func (s *Operations) Update(
	ctx context.Context, userID, id int64, in domain.OperationInput,
) (domain.Operation, error) {
	var (
		op      domain.Operation
		learned int
	)
	err := s.store.InTx(ctx, func(r repository.Repos) error {
		old, err := r.Operations.Get(ctx, userID, id)
		if err != nil {
			return err
		}
		refs, err := loadOpRefs(ctx, r, userID)
		if err != nil {
			return err
		}
		if op, err = refs.newOperation(in); err != nil {
			return err
		}
		if err := old.CanChangeType(op.Type); err != nil {
			return err
		}
		now := s.clock.Now()
		op.ID, op.OriginID = id, old.OriginID
		if op, err = r.Operations.Update(ctx, userID, op, now); err != nil {
			return err
		}
		if op.CategoryID == old.CategoryID && op.Payee == old.Payee {
			return nil
		}
		learned, err = learnCategory(ctx, r, userID, []domain.Operation{op}, now)
		return err
	})
	if err != nil {
		return op, err
	}
	s.log.DebugContext(ctx, "operation updated",
		slog.Int64("user_id", userID),
		slog.Int64("operation_id", id),
	)
	if learned > 0 {
		s.log.DebugContext(ctx, "rules learned",
			slog.Int64("user_id", userID),
			slog.Int64("operation_id", id),
			slog.Int("count", learned),
		)
	}
	return op, nil
}

// UpdateMany changes the operations of ids by ch in one transaction and returns how
// many changed. An operation ch does not fit, such as a category on a transfer, fails
// them all. Like Update, a changed category or payee may teach a rule.
func (s *Operations) UpdateMany(ctx context.Context, userID int64, ids []int64, ch domain.OpChange) (int, error) {
	const maxIDs = 1000
	if len(ids) == 0 {
		return 0, domain.NewError(errors.ErrInvalid, "operations: none selected")
	}
	if len(ids) > maxIDs {
		return 0, domain.NewError(errors.ErrInvalid, "operations: at most %d", maxIDs)
	}
	if ch.IsZero() {
		return 0, domain.NewError(errors.ErrInvalid, "nothing to change")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var n, learned int
	err := s.store.InTx(ctx, func(r repository.Repos) error {
		old, err := r.Operations.ByIDs(ctx, userID, ids)
		if err != nil {
			return err
		}
		if len(old) != len(ids) {
			return fmt.Errorf("operation: %w", errors.ErrNotFound)
		}
		refs, err := loadOpRefs(ctx, r, userID)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		var learn []domain.Operation
		for _, id := range ids {
			o := old[id]
			op, err := refs.newOperation(ch.Apply(o.Input()))
			if err != nil {
				return domain.NewError(err, "operation %d", id)
			}
			if op.CategoryID == o.CategoryID && op.Payee == o.Payee && op.Note == o.Note &&
				slices.Equal(op.Tags, o.Tags) {
				continue
			}
			op.ID, op.OriginID = o.ID, o.OriginID
			if op, err = r.Operations.Update(ctx, userID, op, now); err != nil {
				return err
			}
			n++
			if op.CategoryID != o.CategoryID || op.Payee != o.Payee {
				learn = append(learn, op)
			}
		}
		learned, err = learnCategory(ctx, r, userID, learn, now)
		return err
	})
	if err != nil {
		return 0, err
	}
	s.log.InfoContext(ctx, "operations updated",
		slog.Int64("user_id", userID),
		slog.Int("count", n),
		slog.Int("rules_learned", learned),
	)
	return n, nil
}

// Split splits an expense or income into parts that add up to its amount and returns
// them, the operation itself first. Each part is an operation of its own afterwards.
func (s *Operations) Split(
	ctx context.Context, userID, id int64, parts []domain.SplitPart,
) ([]domain.Operation, error) {
	var ops []domain.Operation
	err := s.store.InTx(ctx, func(r repository.Repos) error {
		op, err := r.Operations.Get(ctx, userID, id)
		if err != nil {
			return err
		}
		ops, err = splitOperation(ctx, r, userID, op, parts, s.clock.Now())
		return err
	})
	if err != nil {
		return ops, err
	}
	s.log.DebugContext(ctx, "operation split",
		slog.Int64("user_id", userID),
		slog.Int64("operation_id", id),
		slog.Int("parts", len(ops)),
	)
	return ops, nil
}

// Unsplit merges the split operation id is a part of back into one operation and
// returns it, see domain.UnsplitOperation. The other parts are deleted.
func (s *Operations) Unsplit(ctx context.Context, userID, id int64) (domain.Operation, error) {
	var op domain.Operation
	err := s.store.InTx(ctx, func(r repository.Repos) error {
		part, err := r.Operations.Get(ctx, userID, id)
		if err != nil {
			return err
		}
		if !part.IsSplit() {
			return domain.NewError(errors.ErrInvalid, "the operation is not split")
		}
		parts, err := r.Operations.ByOrigin(ctx, userID, part.OriginID, 0 /* none */)
		if err != nil {
			return err
		}
		if op, err = domain.UnsplitOperation(parts); err != nil {
			return err
		}
		now := s.clock.Now()
		if op, err = r.Operations.Update(ctx, userID, op, now); err != nil {
			return err
		}
		for _, p := range parts {
			if p.ID == op.ID {
				continue
			}
			if err := r.Operations.Delete(ctx, userID, p.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return op, err
	}
	s.log.DebugContext(ctx, "operation unsplit",
		slog.Int64("user_id", userID),
		slog.Int64("operation_id", op.ID),
	)
	return op, nil
}

// Delete deletes an operation. Other parts of its split are kept.
func (s *Operations) Delete(ctx context.Context, userID, id int64) error {
	if err := s.store.Write().Operations.Delete(ctx, userID, id); err != nil {
		return err
	}
	s.log.DebugContext(ctx, "operation deleted",
		slog.Int64("user_id", userID),
		slog.Int64("operation_id", id),
	)
	return nil
}

func (s *Operations) Get(ctx context.Context, userID, id int64) (domain.Operation, error) {
	return s.store.Read().Operations.Get(ctx, userID, id)
}

// Totals returns income and expense of all operations matching f per currency.
func (s *Operations) Totals(ctx context.Context, userID int64, f domain.Filter) ([]domain.CashFlow, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return s.store.Read().Operations.Sum(ctx, userID, f)
}

// SplitParts returns the parts of the split of originID, in the order they were created.
// SplitParts returns the parts of split originID but exceptID, 0 for none.
func (s *Operations) SplitParts(ctx context.Context, userID, originID, exceptID int64) ([]domain.Operation, error) {
	return s.store.Read().Operations.ByOrigin(ctx, userID, originID, exceptID)
}

// Tags returns the names of the user's tags, sorted.
func (s *Operations) Tags(ctx context.Context, userID int64) ([]string, error) {
	return s.store.Read().Operations.Tags(ctx, userID)
}

// Months returns the months from the user's first operation to the last one, latest
// first, widened to cover the months of include.
func (s *Operations) Months(ctx context.Context, userID int64, include ...timex.Month) ([]timex.Month, error) {
	first, last, err := s.store.Read().Operations.DateRange(ctx, userID)
	if err != nil {
		return nil, err
	}
	var from, to timex.Month
	if !first.IsZero() {
		from, to = timex.MonthOf(first), timex.MonthOf(last)
	}
	return domain.MonthRange(from, to, include...), nil
}

// List returns a page of operations matching f in the order of f.Sort and the cursor
// of the next page, which is zero on the last page.
func (s *Operations) List(
	ctx context.Context, userID int64, f domain.Filter, p pagination.Params[domain.OpCursor],
) ([]domain.Operation, domain.OpCursor, error) {
	if err := f.Validate(); err != nil {
		return nil, domain.OpCursor{}, err
	}
	ops, err := s.store.Read().Operations.List(ctx, userID, f, p.After, p.PageSize+1)
	if err != nil {
		return nil, domain.OpCursor{}, err
	}
	var cursorErr error
	ops, next := pagination.Cut(ops, p.PageSize, func(op domain.Operation) domain.OpCursor {
		var c domain.OpCursor
		c, cursorErr = op.Cursor(f.Sort)
		return c
	})
	if cursorErr != nil {
		return nil, domain.OpCursor{}, cursorErr
	}
	return ops, next, nil
}

func createOperation(
	ctx context.Context, r repository.Repos, refs *opRefs, userID int64, in domain.OperationInput,
	ref domain.ImportRef, now time.Time,
) (domain.Operation, error) {
	op, err := refs.newOperation(in)
	if err != nil {
		return domain.Operation{}, err
	}
	return r.Operations.Create(ctx, userID, op, ref, now)
}

// splitOperation splits op into parts in the caller's transaction. New parts belong to
// the import of op, but not to its import row.
func splitOperation(
	ctx context.Context, r repository.Repos, userID int64, op domain.Operation, parts []domain.SplitPart,
	now time.Time,
) ([]domain.Operation, error) {
	ids := make([]int64, len(parts))
	for i, p := range parts {
		ids[i] = p.CategoryID
	}
	cats, err := r.Categories.ByIDs(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	split, err := domain.SplitOperation(op, parts, cats)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Operation, len(split))
	for i, part := range split {
		if i == 0 {
			part, err = r.Operations.Update(ctx, userID, part, now)
		} else {
			part, err = r.Operations.Create(ctx, userID, part, domain.ImportRef{ImportID: op.ImportID}, now)
		}
		if err != nil {
			return nil, err
		}
		out[i] = part
	}
	return out, nil
}

// opRefs are the user's accounts, categories and tag names operations refer to,
// loaded once to validate many operations.
type opRefs struct {
	accounts map[int64]domain.Account
	cats     map[int64]domain.Category
	tags     []string
}

func loadOpRefs(ctx context.Context, r repository.Repos, userID int64) (opRefs, error) {
	accounts, err := r.Accounts.List(ctx, userID)
	if err != nil {
		return opRefs{}, err
	}
	refs := opRefs{accounts: make(map[int64]domain.Account, len(accounts))}
	if refs.cats, err = r.Categories.Map(ctx, userID); err != nil {
		return opRefs{}, err
	}
	for _, a := range accounts {
		refs.accounts[a.ID] = a
	}
	if refs.tags, err = r.Operations.Tags(ctx, userID); err != nil {
		return opRefs{}, err
	}
	return refs, nil
}

// newOperation validates in against the accounts and category it refers to. Its new
// tags become known, so the operations after it take their spelling.
func (refs *opRefs) newOperation(in domain.OperationInput) (domain.Operation, error) {
	acc, ok := refs.accounts[in.AccountID]
	if !ok {
		return domain.Operation{}, fmt.Errorf("account: %w", errors.ErrNotFound)
	}
	var to *domain.Account
	if a, ok := refs.accounts[in.ToAccountID]; ok && in.Type == domain.OpTransfer && in.ToAccountID != in.AccountID {
		to = &a
	}
	var cat *domain.Category
	if c, ok := refs.cats[in.CategoryID]; ok {
		cat = &c
	}
	op, err := domain.NewOperation(in, acc, to, cat, refs.tags)
	if err != nil {
		return domain.Operation{}, err
	}
	for _, t := range op.Tags {
		if !slices.ContainsFunc(refs.tags, func(k string) bool { return strings.EqualFold(k, t) }) {
			refs.tags = append(refs.tags, t)
		}
	}
	return op, nil
}
