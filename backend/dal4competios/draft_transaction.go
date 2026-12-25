package dal4competios

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
)

// draftCommandEnd is what a committed draft command still has to report.
type draftCommandEnd struct {
	// err is returned although the transaction commits, as for a draft that
	// the command found due and expired.
	err error
	// readOnly marks a replay from the ledger, which wrote nothing.
	readOnly bool
}

// runDraftCommand runs one draft command and returns its outcome only after
// the commit. The work may be repeated, so it starts from a zero outcome.
func runDraftCommand[T any](
	ctx context.Context,
	r *Repository,
	work func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (T, error),
) (T, error) {
	var outcome, none T
	var end draftCommandEnd
	err := r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) (err error) {
		end = draftCommandEnd{}
		outcome, err = work(ctx, tx, &end)
		return err
	})
	if err == nil && !end.readOnly {
		err = r.finishDraftResponse(end.err)
	}
	if err != nil {
		return none, err
	}
	return outcome, nil
}

// loadOwnedDraft loads a draft that must belong to the owner and be listed in
// the owner's index.
func loadOwnedDraft(ctx context.Context, getter recordGetter, owner competios.DraftOwner, id competios.DraftID) (*competios.Draft, persistedDraftRecord, persistedDraftOwnerIndex, error) {
	draft, persisted, err := loadDraft(ctx, getter, id)
	if err != nil {
		return nil, persistedDraftRecord{}, persistedDraftOwnerIndex{}, err
	}
	if !ownsDraft(owner, draft) {
		return nil, persistedDraftRecord{}, persistedDraftOwnerIndex{}, competios.ErrDraftNotFound
	}
	index, _, err := loadAndValidateDraftOwnerMembership(ctx, getter, owner, draft, persisted)
	if err != nil {
		return nil, persistedDraftRecord{}, persistedDraftOwnerIndex{}, err
	}
	return draft, persisted, index, nil
}

// writeExpiredDraft stores a draft that has just expired. It leaves the primary
// slot unless the slot names this draft.
func (r *Repository) writeExpiredDraft(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, draft *competios.Draft, persisted persistedDraftRecord, slot *persistedDraftSlot) error {
	if err := writeDraft(ctx, tx, draft, persisted, r.failDraft); err != nil {
		return err
	}
	if slot != nil && slot.DraftID == draft.ID {
		return deleteDraftSlot(ctx, tx, owner, draft.GameID, r.failDraft)
	}
	return nil
}

// endExpired stores a draft that has just expired and ends the command with
// ErrDraftExpired.
func (r *Repository) endExpired(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, draft *competios.Draft, persisted persistedDraftRecord, slot *persistedDraftSlot, end *draftCommandEnd) error {
	if err := r.writeExpiredDraft(ctx, tx, owner, draft, persisted, slot); err != nil {
		return err
	}
	end.err = competios.ErrDraftExpired
	return r.finishDraftCommit()
}

// endDueDraft ends a command on a draft that is expired or due. It reports
// whether it did.
func (r *Repository) endDueDraft(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, draft *competios.Draft, persisted persistedDraftRecord, now time.Time, end *draftCommandEnd) (bool, error) {
	if draft.State == competios.DraftStateExpired {
		return true, competios.ErrDraftExpired
	}
	if now.Before(draft.ExpiresAt) {
		return false, nil
	}
	slot, err := loadDraftSlot(ctx, tx, owner, draft.GameID)
	if err != nil {
		return true, err
	}
	if !draft.ExpireIfDue(now) {
		return true, competios.ErrDraftClosed
	}
	return true, r.endExpired(ctx, tx, owner, draft, persisted, slot, end)
}

// recordLegacyReplay reserves the scoped command of a replay that only an older
// receipt proves. A replay from the ledger is read-only.
func (r *Repository) recordLegacyReplay(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, scope competios.DraftScopedCommand, recorded bool, end *draftCommandEnd) error {
	if recorded {
		end.readOnly = true
		return nil
	}
	namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, owner, scope.GameID)
	if err != nil {
		return err
	}
	if err := writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft); err != nil {
		return err
	}
	return r.finishDraftCommit()
}

// claimNewScope requires a scoped command that nothing has recorded yet. The
// ledger is only an index over the receipts, so an entry without its receipt
// is corruption.
func claimNewScope(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, scope competios.DraftScopedCommand) (*competios.DraftScopedCommandNamespace, error) {
	_, known, err := findDraftScopedCommand(ctx, tx, owner, scope)
	if err != nil {
		return nil, err
	}
	if known {
		return nil, competios.ErrInvalidDraft
	}
	return prepareDraftScopedCommandNamespace(ctx, tx, owner, scope.GameID)
}

// draftOwnerAppendPlan is the place of a new draft in the owner's index.
type draftOwnerAppendPlan struct {
	owner competios.DraftOwner
	// index is the owner index after the draft is added.
	index      persistedDraftOwnerIndex
	pageNumber int
	pageIDs    []competios.DraftID
}

func loadDraftOwnerAppendPlan(ctx context.Context, getter recordGetter, owner competios.DraftOwner, draftID competios.DraftID) (draftOwnerAppendPlan, error) {
	index, exists, err := loadDraftOwnerIndex(ctx, getter, owner)
	if err != nil {
		return draftOwnerAppendPlan{}, err
	}
	if !exists {
		index = persistedDraftOwnerIndex{
			SchemaVersion: draftOwnerSchemaVersion,
			OwnerKind:     normalizedPersistedDraftOwnerKind(owner),
			Subject:       owner.Subject,
			SpaceID:       owner.SpaceID,
			ContextRef:    owner.ContextRef,
		}
	}
	if index.DraftCount >= maxPersistedDraftsPerOwner {
		return draftOwnerAppendPlan{}, competios.ErrInvalidDraft
	}
	// A full last page, or none, means that the draft opens the next page.
	pageNumber := int(index.DraftCount) / maxDraftsPerOwnerPage
	var ids []competios.DraftID
	for page := max(index.PageCount-1, 0); page <= pageNumber; page++ {
		var found bool
		ids, _, found, err = loadDraftOwnerPage(ctx, getter, owner, page)
		if err != nil {
			return draftOwnerAppendPlan{}, err
		}
		if found != (page < index.PageCount) || len(ids) != ownerPageExpectedCount(index, page) {
			return draftOwnerAppendPlan{}, competios.ErrInvalidDraft
		}
	}
	index.PageCount = pageNumber + 1
	index.DraftCount++
	index.Revision++
	return draftOwnerAppendPlan{owner: owner, index: index, pageNumber: pageNumber, pageIDs: append(slices.Clone(ids), draftID)}, nil
}

func (p draftOwnerAppendPlan) write(ctx context.Context, tx dal.ReadwriteTransaction, pageHook, indexHook func(string) error) error {
	if err := writeDraftOwnerPage(ctx, tx, p.owner, p.pageNumber, p.pageIDs, pageHook); err != nil {
		return err
	}
	return writeDraftOwnerIndex(ctx, tx, p.owner, p.index, indexHook)
}

// draftCreation is what the two commands that create a draft have in common.
type draftCreation struct {
	action         competios.DraftCreationAction
	commandID      string
	owner          competios.DraftOwner
	gameID         string
	rulesetVersion string
	draftID        competios.DraftID
	now            time.Time
	// scope and receipt depend on the draft, because a resumed draft keeps its
	// ruleset version.
	scope   func(rulesetVersion string) (competios.DraftScopedCommand, error)
	receipt func(draft *competios.Draft) (competios.DraftCreationReceipt, error)
}

// replay answers a command whose receipt exists.
func (c draftCreation) replay(ctx context.Context, r *Repository, tx dal.ReadwriteTransaction, receipt competios.DraftCreationReceipt, end *draftCommandEnd) (none competios.StartOrResumeDraftOutcome, err error) {
	draft, persisted, err := loadDraft(ctx, tx, receipt.Receipt.Outcome.DraftID)
	if err != nil {
		return none, brokenBy(err, competios.ErrCommandConflict)
	}
	if !ownsDraft(c.owner, draft) || draft.GameID != c.gameID || receipt.Action != c.action {
		return none, competios.ErrCommandConflict
	}
	if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, c.owner, draft, persisted); err != nil {
		return none, err
	}
	if err := competios.ValidateDraftCreationReceiptAgainstDraftForOwner(c.owner, c.gameID, receipt, draft); err != nil {
		return none, err
	}
	// A failure leaves the zero scope, which findDraftScopedCommand refuses.
	scope, _ := c.scope(draft.RulesetVersion)
	recorded, _, err := findDraftScopedCommand(ctx, tx, c.owner, scope)
	if err != nil {
		return none, err
	}
	if draft.State == competios.DraftStateExpired {
		end.err = competios.ErrDraftExpired
		return none, nil
	}
	slot, err := loadDraftSlot(ctx, tx, c.owner, c.gameID)
	if err != nil {
		return none, err
	}
	if draft.ExpireIfDue(c.now) {
		return none, r.endExpired(ctx, tx, c.owner, draft, persisted, slot, end)
	}
	outcome := receipt.Receipt.Outcome
	outcome.Replayed = true
	return outcome, r.recordLegacyReplay(ctx, tx, c.owner, scope, recorded, end)
}

// create stores a new draft. The caller has read everything else that the
// transaction needs, and writes it in alongside.
func (c draftCreation) create(ctx context.Context, r *Repository, tx dal.ReadwriteTransaction, alongside func(*competios.Draft) error) (none competios.StartOrResumeDraftOutcome, err error) {
	plan, err := loadDraftOwnerAppendPlan(ctx, tx, c.owner, c.draftID)
	draft, draftErr := competios.NewDraftForOwner(c.draftID, c.owner, c.gameID, c.rulesetVersion, c.now.UTC())
	if err := cmp.Or(err, draftErr); err != nil {
		return none, err
	}
	scope, _ := c.scope(c.rulesetVersion)
	namespace, err := claimNewScope(ctx, tx, c.owner, scope)
	if err != nil {
		return none, err
	}
	if err := alongside(draft); err != nil {
		return none, err
	}
	if err := writeDraft(ctx, tx, draft, persistedDraftRecord{OwnerPage: plan.pageNumber}, r.failDraft); err != nil {
		return none, err
	}
	if err := plan.write(ctx, tx, r.failDraft, r.failDraft); err != nil {
		return none, err
	}
	return c.record(ctx, r, tx, draft, scope, namespace)
}

// record stores the receipt of the command.
func (c draftCreation) record(ctx context.Context, r *Repository, tx dal.ReadwriteTransaction, draft *competios.Draft, scope competios.DraftScopedCommand, namespace *competios.DraftScopedCommandNamespace) (none competios.StartOrResumeDraftOutcome, err error) {
	// A failure leaves the zero receipt, which its writer refuses.
	receipt, _ := c.receipt(draft)
	if err := writeDraftStartReceipt(ctx, tx, c.owner, c.gameID, receipt, r.failDraft); err != nil {
		return none, err
	}
	if err := writeDraftScopedCommandWithNamespace(ctx, tx, c.owner, scope, namespace, r.failDraft); err != nil {
		return none, err
	}
	return receipt.Receipt.Outcome, r.finishDraftCommit()
}

// requireDraftAbsent refuses to create a draft under an ID that is taken.
func requireDraftAbsent(ctx context.Context, getter recordGetter, id competios.DraftID) error {
	_, _, err := loadDraft(ctx, getter, id)
	if errors.Is(err, competios.ErrDraftNotFound) {
		return nil
	}
	if err == nil {
		return competios.ErrInvalidDraft
	}
	return err
}

// replaySubmission answers a submission that has already created its
// competition.
func replaySubmission(draft *competios.Draft, submitted competios.DraftMutationOutcome, stored *competios.DraftMutationResult, competition *competios.Competition, persisted persistedCompetitionRecord) (competios.DraftSubmissionOutcome, error) {
	if err := validateStoredDraftMutationResult(draft, stored); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	if competition == nil || !submitted.Replayed || persisted.SourceDraftID != draft.ID ||
		competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
		return competios.DraftSubmissionOutcome{}, competios.ErrInvalidCompetition
	}
	return competios.DraftSubmissionOutcome{Replayed: true, Draft: submitted, CompetitionID: competition.ID}, nil
}

// newSubmission derives the records of a submission from its draft. Without a
// competition that matches the draft it returns none, which the writers refuse.
func newSubmission(draft *competios.Draft, submission competios.DraftSubmission, commandID string, newResult func(*competios.Draft, string) (competios.DraftMutationResult, error)) (*competios.Competition, competios.DraftMutationResult) {
	competition, err := competios.NewCompetitionFromDraftSubmission(submission.CompetitionInput, commandID)
	result, resultErr := newResult(draft, commandID)
	if errors.Join(err, resultErr) != nil || competios.ValidateCompetitionMatchesSubmittedDraft(draft, competition) != nil {
		return nil, competios.DraftMutationResult{}
	}
	return competition, result
}
