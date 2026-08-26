package dal4competios

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
)

const (
	qualificationStatesCollection         = "qualificationStates"
	qualificationOutboxBackfillCollection = "qualificationOutboxBackfill"
	persistedQualificationStateSchemaV1   = 1
)

// Qualification data is its own bounded target-local ledger. Its durable
// outbox is stored in the exact same document as the receipt and relation that
// created it, so a failed Linkage delivery is repairable rather than lost.
type persistedQualificationState struct {
	// The index fields are deliberately outside the opaque ledger payload so a
	// bounded worker can query pending targets without scanning delivered
	// documents. Every writer commits them in the same transaction as Data.
	SchemaVersion       int                     `json:"schemaVersion" firestore:"schemaVersion"`
	TargetCompetitionID competios.CompetitionID `json:"targetCompetitionID" firestore:"targetCompetitionID"`
	HasPendingOutbox    bool                    `json:"hasPendingOutbox" firestore:"hasPendingOutbox"`
	PendingOutboxCount  *int                    `json:"pendingOutboxCount" firestore:"pendingOutboxCount"`
	OldestPendingAt     time.Time               `json:"oldestPendingAt,omitempty" firestore:"oldestPendingAt,omitempty"`
	Data                []byte                  `json:"data" firestore:"data"`
}

type persistedQualificationStateEntry = record.DataWithID[string, *persistedQualificationState]

type persistedQualificationOutboxBackfill struct {
	Cursor string `json:"cursor,omitempty" firestore:"cursor,omitempty"`
}

func qualificationStateKey(target competios.CompetitionID) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), qualificationStatesCollection, string(target))
}

func newPersistedQualificationStateEntry(target competios.CompetitionID) persistedQualificationStateEntry {
	return record.NewDataWithID(string(target), qualificationStateKey(target), new(persistedQualificationState))
}

func newPersistedQualificationStateQueryRecord() record.Record {
	parent := extensionKey()
	key := record.NewIncompleteKey(qualificationStatesCollection, reflect.String, parent)
	return record.NewRecordWithData(key, new(persistedQualificationState))
}

func qualificationOutboxBackfillKey() *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), qualificationOutboxBackfillCollection, "manifest")
}

func newQualificationOutboxBackfillEntry() record.DataWithID[string, *persistedQualificationOutboxBackfill] {
	return record.NewDataWithID("manifest", qualificationOutboxBackfillKey(), new(persistedQualificationOutboxBackfill))
}

func emptyQualificationState(target competios.CompetitionID) *competios.QualificationState {
	return &competios.QualificationState{TargetCompetitionID: target, Receipts: make(map[string]competios.QualificationCommandReceipt)}
}

func validatePersistentQualificationTarget(target competios.CompetitionID) error {
	if target == "" || competios.ValidateCompetitionID(target) != nil || record.ValidateStringID(string(target)) != nil {
		return competios.ErrInvalidQualification
	}
	return nil
}

func decodeQualificationState(target competios.CompetitionID, data []byte) (*competios.QualificationState, error) {
	if len(data) == 0 {
		return nil, competios.ErrInvalidQualification
	}
	var state competios.QualificationState
	if err := json.Unmarshal(data, &state); err != nil || state.TargetCompetitionID != target || state.Validate() != nil {
		return nil, competios.ErrInvalidQualification
	}
	return &state, nil
}

func pendingQualificationOutboxCount(state *competios.QualificationState) int {
	count := 0
	for _, item := range state.Outbox {
		if item.DeliveredAt.IsZero() {
			count++
		}
	}
	return count
}

func oldestPendingQualificationOutboxAt(state *competios.QualificationState) time.Time {
	var oldest time.Time
	for _, item := range state.Outbox {
		if item.DeliveredAt.IsZero() && (oldest.IsZero() || item.Relation.CreatedAt.Before(oldest)) {
			oldest = item.Relation.CreatedAt.UTC()
		}
	}
	return oldest
}

func validatePersistedQualificationIndex(target competios.CompetitionID, persisted *persistedQualificationState, state *competios.QualificationState) error {
	if persisted == nil {
		return competios.ErrInvalidQualification
	}
	// Documents written before the repair worker have no index. Normal target
	// reads remain compatible and their next write atomically migrates them;
	// the worker intentionally cannot discover legacy documents by a full scan.
	if persisted.SchemaVersion == 0 && persisted.TargetCompetitionID == "" && !persisted.HasPendingOutbox && persisted.PendingOutboxCount == nil && persisted.OldestPendingAt.IsZero() {
		return nil
	}
	pending := pendingQualificationOutboxCount(state)
	oldest := oldestPendingQualificationOutboxAt(state)
	if persisted.SchemaVersion != persistedQualificationStateSchemaV1 || persisted.TargetCompetitionID != target || persisted.PendingOutboxCount == nil ||
		*persisted.PendingOutboxCount != pending || persisted.HasPendingOutbox != (pending > 0) || !persisted.OldestPendingAt.Equal(oldest) {
		return competios.ErrInvalidQualification
	}
	return nil
}

func encodeQualificationState(state *competios.QualificationState) ([]byte, error) {
	if state == nil || state.Validate() != nil {
		return nil, competios.ErrInvalidQualification
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, competios.ErrInvalidQualification
	}
	return data, nil
}

func setPersistedQualificationState(entry persistedQualificationStateEntry, state *competios.QualificationState) error {
	data, err := encodeQualificationState(state)
	if err != nil {
		return err
	}
	pending := pendingQualificationOutboxCount(state)
	entry.Data.SchemaVersion = persistedQualificationStateSchemaV1
	entry.Data.TargetCompetitionID = state.TargetCompetitionID
	entry.Data.HasPendingOutbox = pending > 0
	entry.Data.PendingOutboxCount = &pending
	entry.Data.OldestPendingAt = oldestPendingQualificationOutboxAt(state)
	entry.Data.Data = data
	return nil
}

type qualificationStateGetter interface {
	Get(context.Context, record.Record) error
}

func loadQualificationState(ctx context.Context, getter qualificationStateGetter, target competios.CompetitionID) (*competios.QualificationState, bool, error) {
	if err := validatePersistentQualificationTarget(target); err != nil {
		return nil, false, err
	}
	entry := newPersistedQualificationStateEntry(target)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return emptyQualificationState(target), false, nil
		}
		return nil, false, err
	}
	state, err := decodeQualificationState(target, entry.Data.Data)
	if err != nil {
		return nil, true, err
	}
	return state, true, validatePersistedQualificationIndex(target, entry.Data, state)
}

func (r *Repository) GetQualificationState(ctx context.Context, target competios.CompetitionID) (*competios.QualificationState, error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	var result *competios.QualificationState
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		result, _, err = loadQualificationState(ctx, tx, target)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return competios.CloneQualificationState(result)
}

func (r *Repository) UpdateQualificationState(ctx context.Context, target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	if update == nil {
		return nil, competios.ErrInvalidQualification
	}
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	var result *competios.QualificationState
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		state, exists, err := loadQualificationState(ctx, tx, target)
		if err != nil {
			return err
		}
		candidate, err := competios.CloneQualificationState(state)
		if err != nil {
			return err
		}
		if err := update(candidate); err != nil {
			return err
		}
		entry := newPersistedQualificationStateEntry(target)
		if err := setPersistedQualificationState(entry, candidate); err != nil {
			return err
		}
		if exists {
			err = tx.Set(ctx, entry.Record)
		} else {
			err = tx.Insert(ctx, entry.Record)
		}
		if err != nil {
			return err
		}
		result, err = competios.CloneQualificationState(candidate)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// UpdateQualificationStateWithCompetitionVersionFence reads the competition
// revision and qualification ledger in exactly the transaction that commits
// the relation. This closes the organiser pre-read/write TOCTOU window.
func (r *Repository) UpdateQualificationStateWithCompetitionVersionFence(ctx context.Context, target competios.CompetitionID, expected int64, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if expected < 1 || update == nil || validatePersistentQualificationTarget(target) != nil {
		return nil, competios.ErrInvalidQualification
	}
	var result *competios.QualificationState
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		competition, _, err := loadCompetition(ctx, tx, target)
		if err != nil {
			return err
		}
		if competition.Version != expected {
			return competios.ErrCompetitionStaleVersion
		}
		state, exists, err := loadQualificationState(ctx, tx, target)
		if err != nil {
			return err
		}
		candidate, err := competios.CloneQualificationState(state)
		if err != nil {
			return err
		}
		if err = update(candidate); err != nil {
			return err
		}
		entry := newPersistedQualificationStateEntry(target)
		if err := setPersistedQualificationState(entry, candidate); err != nil {
			return err
		}
		if exists {
			err = tx.Set(ctx, entry.Record)
		} else {
			err = tx.Insert(ctx, entry.Record)
		}
		if err != nil {
			return err
		}
		result, err = competios.CloneQualificationState(candidate)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ListPendingQualificationOutboxTargets reads the transactionally maintained
// pending index. It never walks qualification records with zero pending work,
// so old delivered records cannot starve a repair job. The bounded legacy
// backfill runs before this query and makes each migrated pending record
// visible without changing this index-only read path.
func (r *Repository) ListPendingQualificationOutboxTargets(ctx context.Context, limit int) ([]competios.QualificationOutboxTarget, error) {
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	if limit < 1 || limit > competios.MaxQualificationOutboxRepairTargets {
		return nil, competios.ErrInvalidQualification
	}
	var targets []competios.QualificationOutboxTarget
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		// The SDK may retry this callback on a retryable conflict (e.g. Firestore
		// ABORTED); reset so a prior attempt's partial targets never survive into
		// this attempt's return value.
		targets = nil
		parent := extensionKey()
		query := dal.From(dal.NewCollectionRef(qualificationStatesCollection, "", parent)).NewQuery().
			WhereField("hasPendingOutbox", dal.Equal, true).
			OrderBy(dal.AscendingField("oldestPendingAt"), dal.AscendingField("targetCompetitionID")).
			Limit(limit).
			SelectIntoRecord(newPersistedQualificationStateQueryRecord)
		records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, tx, dal.WithLimit(limit))
		if err != nil {
			return err
		}
		targets = make([]competios.QualificationOutboxTarget, 0, len(records))
		for _, item := range records {
			persisted, ok := item.Data().(*persistedQualificationState)
			if !ok || persisted == nil || persisted.TargetCompetitionID == "" ||
				item.Key() == nil || !item.Key().Equal(qualificationStateKey(persisted.TargetCompetitionID)) {
				return competios.ErrInvalidQualification
			}
			state, err := decodeQualificationState(persisted.TargetCompetitionID, persisted.Data)
			if err != nil {
				return err
			}
			if err := validatePersistedQualificationIndex(persisted.TargetCompetitionID, persisted, state); err != nil {
				return err
			}
			if *persisted.PendingOutboxCount < 1 {
				return competios.ErrInvalidQualification
			}
			targets = append(targets, competios.QualificationOutboxTarget{CompetitionID: persisted.TargetCompetitionID, PendingCount: *persisted.PendingOutboxCount})
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return targets, err
}

// MarkQualificationOutboxDelivered is idempotent: a concurrent worker may
// mirror the same relation, but either acknowledgement leaves a durable
// delivered marker and recomputes the pending index in the same transaction.
func (r *Repository) MarkQualificationOutboxDelivered(ctx context.Context, target competios.CompetitionID, relationID competios.QualificationRelationID, deliveredAt time.Time) error {
	if relationID == "" || deliveredAt.IsZero() {
		return competios.ErrInvalidQualification
	}
	_, err := r.UpdateQualificationState(ctx, target, func(state *competios.QualificationState) error {
		for i := range state.Outbox {
			if state.Outbox[i].Relation.ID == relationID {
				if deliveredAt.Before(state.Outbox[i].Relation.CreatedAt) {
					return competios.ErrInvalidQualification
				}
				if state.Outbox[i].DeliveredAt.IsZero() {
					state.Outbox[i].DeliveredAt = deliveredAt.UTC()
				}
				return nil
			}
		}
		return competios.ErrInvalidQualification
	})
	return err
}

// BackfillLegacyQualificationOutboxIndexes advances one durable bounded page
// over pre-index qualification documents. It uses typed document-ID ordering;
// each document rewrite and cursor advance share one transaction, so a crash
// retries the same record and never strands a committed pending relation.
func (r *Repository) BackfillLegacyQualificationOutboxIndexes(ctx context.Context, limit int) error {
	if r == nil || r.DB == nil || limit < 1 || limit > competios.MaxQualificationOutboxRepairTargets {
		return competios.ErrInvalidQualification
	}
	backfill := newQualificationOutboxBackfillEntry()
	if err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		err := tx.Get(ctx, backfill.Record)
		if record.IsNotFound(err) {
			return nil
		}
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		return err
	}
	if backfill.Data.Cursor != "" {
		if _, err := dal.NewDocumentIDCursor(backfill.Data.Cursor); err != nil {
			return competios.ErrInvalidQualification
		}
	}
	parent := extensionKey()
	builder := dal.From(dal.NewCollectionRef(qualificationStatesCollection, "", parent)).NewQuery().
		OrderBy(dal.Ascending(dal.DocumentID())).Limit(limit + 1)
	if backfill.Data.Cursor != "" {
		cursor, _ := dal.NewDocumentIDCursor(backfill.Data.Cursor)
		builder = builder.StartAfter(cursor)
	}
	query := builder.SelectIntoRecord(newPersistedQualificationStateQueryRecord)
	var records []record.Record
	if err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		records, err = dal.ExecuteQueryAndReadAllToRecords(ctx, query, tx, dal.WithLimit(limit+1))
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		return err
	}
	processed := 0
	for _, item := range records {
		if processed == limit {
			break
		}
		id, ok := item.Key().ID.(string)
		if !ok || id == "" || !item.Key().Equal(qualificationStateKey(competios.CompetitionID(id))) {
			return competios.ErrInvalidQualification
		}
		if _, err := dal.NewDocumentIDCursor(id); err != nil {
			return competios.ErrInvalidQualification
		}
		if err := r.backfillQualificationOutboxIndex(ctx, competios.CompetitionID(id)); err != nil {
			return err
		}
		processed++
	}
	return nil
}

func (r *Repository) backfillQualificationOutboxIndex(ctx context.Context, target competios.CompetitionID) error {
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		state, exists, err := loadQualificationState(ctx, tx, target)
		if err != nil {
			return err
		}
		manifest := newQualificationOutboxBackfillEntry()
		if err := tx.Get(ctx, manifest.Record); err != nil && !record.IsNotFound(err) {
			return err
		}
		if manifest.Data.Cursor != "" && manifest.Data.Cursor >= string(target) {
			return nil
		}
		if exists {
			entry := newPersistedQualificationStateEntry(target)
			if err := setPersistedQualificationState(entry, state); err != nil {
				return err
			}
			if err := tx.Set(ctx, entry.Record); err != nil {
				return err
			}
		}
		if r.qualificationOutboxBackfillFailureHook != nil {
			if err := r.qualificationOutboxBackfillFailureHook("after-index"); err != nil {
				return err
			}
		}
		manifest.Data.Cursor = string(target)
		if err := tx.Set(ctx, manifest.Record); err != nil {
			return err
		}
		if r.qualificationOutboxBackfillFailureHook != nil {
			return r.qualificationOutboxBackfillFailureHook("after-cursor")
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func competitionHasStartedContest(competition *competios.Competition) bool {
	if competition == nil {
		return false
	}
	for _, stage := range competition.Stages {
		for _, contest := range stage.Contests {
			if !contest.StartedAt.IsZero() || contest.Status == competios.ContestStatusStarted {
				return true
			}
		}
	}
	return false
}

func correctionFenceProvesAffectedParty(competition *competios.Competition, state *competios.QualificationState, command competios.QualificationCommand) bool {
	if competition == nil || state == nil || command.SupersedesID == "" {
		return false
	}
	var superseded *competios.QualificationRelation
	for i := range state.Relations {
		relation := &state.Relations[i]
		if relation.ID == command.SupersedesID && relation.CreatorProgrammeRecordID == command.CreatorProgrammeRecordID && relation.CreatorUserID == command.CreatorUserID {
			superseded = relation
			break
		}
	}
	if superseded == nil {
		return false
	}
	// Corrections made after a target has started must name an adjudication on
	// the exact locked event party, not merely any adjudication in the target.
	participants := make(map[competios.ParticipantID]struct{})
	for _, roster := range state.EventRosters.Snapshots {
		for _, member := range roster.Members {
			if member.CreatorProgrammeRecordID == superseded.CreatorProgrammeRecordID || member.QualificationRelationID == superseded.ID {
				participants[roster.ParticipantID] = struct{}{}
				break
			}
		}
	}
	if len(participants) == 0 {
		// This qualification has not yet been composed into a locked event
		// party. An unrelated target contest must not turn that fact into a
		// retroactive adjudication requirement.
		return true
	}
	affectedStarted := false
	for _, stage := range competition.Stages {
		for _, contest := range stage.Contests {
			if contest.StartedAt.IsZero() && contest.Status != competios.ContestStatusStarted {
				continue
			}
			affected := false
			for _, slot := range contest.Slots {
				for _, entry := range competition.Entries {
					if entry.ID == slot.EntryID {
						_, affected = participants[entry.ParticipantID]
						if affected {
							break
						}
					}
				}
				if affected {
					break
				}
			}
			if !affected {
				continue
			}
			affectedStarted = true
			if command.AdjudicationID == "" {
				continue
			}
			for _, adjudication := range contest.Adjudications {
				if adjudication.ID == command.AdjudicationID {
					return true
				}
			}
		}
	}
	// The transaction observes the party's contest state and ledger together.
	// A start that commits during this correction causes a retry, at which point
	// an adjudication for that party is mandatory.
	return !affectedStarted
}

// HasStartedContest is a safe projection helper. Corrections do not rely on
// this preflight alone: UpdateQualificationStateWithCorrectionFence re-checks
// both the started state and adjudication inside the commit transaction.
func (r *Repository) HasStartedContest(ctx context.Context, target competios.CompetitionID) (bool, error) {
	competition, err := r.Get(ctx, target)
	if err != nil {
		return false, err
	}
	return competitionHasStartedContest(competition), nil
}

func (r *Repository) UpdateQualificationStateWithCorrectionFence(ctx context.Context, command competios.QualificationCommand, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	if update == nil || command.TargetCompetitionID == "" || command.SupersedesID == "" {
		return nil, competios.ErrInvalidQualification
	}
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}
	var result *competios.QualificationState
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		competition, _, err := loadCompetition(ctx, tx, command.TargetCompetitionID)
		if err != nil {
			return err
		}
		state, exists, err := loadQualificationState(ctx, tx, command.TargetCompetitionID)
		if err != nil {
			return err
		}
		if !correctionFenceProvesAffectedParty(competition, state, command) {
			return competios.ErrInvalidQualification
		}
		candidate, err := competios.CloneQualificationState(state)
		if err != nil {
			return err
		}
		if err := update(candidate); err != nil {
			return err
		}
		entry := newPersistedQualificationStateEntry(command.TargetCompetitionID)
		if err := setPersistedQualificationState(entry, candidate); err != nil {
			return err
		}
		if exists {
			err = tx.Set(ctx, entry.Record)
		} else {
			err = tx.Insert(ctx, entry.Record)
		}
		if err != nil {
			return err
		}
		result, err = competios.CloneQualificationState(candidate)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return nil, err
	}
	return result, nil
}

func writeCompetitionInTransaction(ctx context.Context, tx dal.ReadwriteTransaction, competition *competios.Competition, previous persistedCompetitionRecord) error {
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		return err
	}
	persisted.SourceDraftID = previous.SourceDraftID
	entry := newPersistedCompetitionEntry(competition.ID)
	*entry.Data = persisted
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for i, data := range chunks {
		chunk := newPersistedCompetitionChunkEntry(competition.ID, i)
		chunk.Data.Data = data
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	for i := len(chunks); i < previous.ChunkCount; i++ {
		if err := tx.Delete(ctx, competitionChunkKey(competition.ID, i)); err != nil {
			return err
		}
	}
	return nil
}

// LockQualifiedEventRoster commits the verified ledger state, immutable event
// roster snapshot, and competition enrolment in one Firestore transaction.
func (r *Repository) LockQualifiedEventRoster(ctx context.Context, command competios.EventRosterLockCommand, update func(*competios.QualificationState) error) (competios.EnrollOutcome, error) {
	if update == nil || command.CommandID == "" || command.Roster.TargetCompetitionID == "" {
		return competios.EnrollOutcome{}, competios.ErrInvalidQualification
	}
	target := command.Roster.TargetCompetitionID
	if err := validatePersistentQualificationTarget(target); err != nil {
		return competios.EnrollOutcome{}, err
	}
	if r == nil || r.DB == nil {
		return competios.EnrollOutcome{}, competios.ErrPortNotConfigured
	}
	release, err := r.acquireCompetitionUpdate(ctx, target)
	if err != nil {
		return competios.EnrollOutcome{}, err
	}
	defer release()
	var outcome competios.EnrollOutcome
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// The SDK may retry this callback on a retryable conflict (e.g. Firestore
		// ABORTED); reset so a prior attempt's outcome never survives into this
		// attempt's return value if this attempt fails before recomputing it.
		outcome = competios.EnrollOutcome{}
		competition, previous, err := loadCompetition(ctx, tx, target)
		if err != nil {
			return err
		}
		state, exists, err := loadQualificationState(ctx, tx, target)
		if err != nil {
			return err
		}
		candidate, err := competios.CloneQualificationState(state)
		if err != nil {
			return err
		}
		if err := update(candidate); err != nil {
			return err
		}
		outcome, err = competios.LockQualifiedEventRoster(competition, &candidate.EventRosters, command)
		if err != nil {
			return err
		}
		stateEntry := newPersistedQualificationStateEntry(target)
		if err := setPersistedQualificationState(stateEntry, candidate); err != nil {
			return err
		}
		if exists {
			err = tx.Set(ctx, stateEntry.Record)
		} else {
			err = tx.Insert(ctx, stateEntry.Record)
		}
		if err != nil {
			return err
		}
		return writeCompetitionInTransaction(ctx, tx, competition, previous)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return outcome, err
}

// CorrectQualifiedEventRoster is intentionally one transaction across the
// competition chunks and target-local provenance ledger. Splitting these
// writes could publish a champion relation whose effective roster still names
// the old person.
func (r *Repository) CorrectQualifiedEventRoster(ctx context.Context, command competios.QualifiedEventRosterCorrectionCommand, now time.Time) (competios.QualifiedEventRosterCorrectionOutcome, error) {
	if command.CommandID == "" || command.Qualification.TargetCompetitionID == "" || command.ReplacementRoster.TargetCompetitionID != command.Qualification.TargetCompetitionID {
		return competios.QualifiedEventRosterCorrectionOutcome{}, competios.ErrInvalidQualification
	}
	target := command.Qualification.TargetCompetitionID
	if err := validatePersistentQualificationTarget(target); err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	if r == nil || r.DB == nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, competios.ErrPortNotConfigured
	}
	release, err := r.acquireCompetitionUpdate(ctx, target)
	if err != nil {
		return competios.QualifiedEventRosterCorrectionOutcome{}, err
	}
	defer release()
	var outcome competios.QualifiedEventRosterCorrectionOutcome
	err = r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// The SDK may retry this callback on a retryable conflict (e.g. Firestore
		// ABORTED); reset so a prior attempt's outcome never survives into this
		// attempt's return value if this attempt fails before recomputing it.
		outcome = competios.QualifiedEventRosterCorrectionOutcome{}
		competition, previous, err := loadCompetition(ctx, tx, target)
		if err != nil {
			return err
		}
		state, exists, err := loadQualificationState(ctx, tx, target)
		if err != nil {
			return err
		}
		if r.qualificationCorrectionReadHook != nil {
			r.qualificationCorrectionReadHook(target)
		}
		candidate, err := competios.CloneQualificationState(state)
		if err != nil {
			return err
		}
		outcome, err = competios.ApplyQualifiedEventRosterCorrection(competition, candidate, command, now)
		if err != nil {
			return err
		}
		stateEntry := newPersistedQualificationStateEntry(target)
		if err := setPersistedQualificationState(stateEntry, candidate); err != nil {
			return err
		}
		if exists {
			if err := tx.Set(ctx, stateEntry.Record); err != nil {
				return err
			}
		} else if err := tx.Insert(ctx, stateEntry.Record); err != nil {
			return err
		}
		return writeCompetitionInTransaction(ctx, tx, competition, previous)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return outcome, err
}

var _ competios.QualificationRepository = (*Repository)(nil)
var _ competios.QualificationOutboxScanner = (*Repository)(nil)
var _ competios.QualificationOutboxAcknowledger = (*Repository)(nil)
var _ competios.QualificationEntryLocker = (*Repository)(nil)
var _ competios.QualificationRosterCorrector = (*Repository)(nil)
var _ competios.QualificationCorrectionFence = (*Repository)(nil)
var _ competios.TargetContestState = (*Repository)(nil)
