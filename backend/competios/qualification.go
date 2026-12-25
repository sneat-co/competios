package competios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type QualificationRelationID = contract4competios.QualificationRelationID
type CreatorProgrammeRecordID = contract4competios.CreatorProgrammeRecordID
type EventRosterID = contract4competios.EventRosterID

type QualificationSourceKind string

const (
	QualificationSourceCreated        QualificationSourceKind = "created"
	QualificationSourceLinked         QualificationSourceKind = "linked"
	QualificationSourceExternalManual QualificationSourceKind = "external-manual"
)

// QualificationEvidence is immutable provenance. Internal sources always name
// the exact accepted source result and revision; external sources instead name
// independently verifiable manual evidence and its adjudication reason.
type QualificationEvidence struct {
	Kind                 QualificationSourceKind `json:"kind"`
	SourceCompetitionID  CompetitionID           `json:"sourceCompetitionID,omitempty"`
	SourceResultID       ResultID                `json:"sourceResultID,omitempty"`
	SourceResultRevision int64                   `json:"sourceResultRevision,omitempty"`
	ExternalEvidenceID   string                  `json:"externalEvidenceID,omitempty"`
	ManualReason         string                  `json:"manualReason,omitempty"`
	ConsentEvidenceID    string                  `json:"consentEvidenceID,omitempty"`
}

func (e QualificationEvidence) Validate() error {
	switch e.Kind {
	case QualificationSourceCreated, QualificationSourceLinked:
		if e.SourceCompetitionID == "" || e.SourceResultID == "" || e.SourceResultRevision < 1 ||
			e.ExternalEvidenceID != "" || e.ManualReason != "" {
			return ErrInvalidQualification
		}
	case QualificationSourceExternalManual:
		if e.SourceCompetitionID != "" || e.SourceResultID != "" || e.SourceResultRevision != 0 ||
			e.ExternalEvidenceID == "" || e.ManualReason == "" {
			return ErrInvalidQualification
		}
	default:
		return ErrInvalidQualification
	}
	return nil
}

// QualificationRelation is Competios' typed qualifies-to fact. Qualified-from
// is its inverse projection, not an arbitrary host-defined relationship.
type QualificationRelation struct {
	ID                       QualificationRelationID  `json:"id"`
	TargetCompetitionID      CompetitionID            `json:"targetCompetitionID"`
	CreatorProgrammeRecordID CreatorProgrammeRecordID `json:"creatorProgrammeRecordID"`
	CreatorUserID            string                   `json:"creatorUserID"`
	ChampionUserID           string                   `json:"championUserID"`
	Evidence                 QualificationEvidence    `json:"evidence"`
	RuleVersion              string                   `json:"ruleVersion"`
	ActorUserID              string                   `json:"actorUserID"`
	AuthorityEvidenceID      string                   `json:"authorityEvidenceID"`
	SupersedesID             QualificationRelationID  `json:"supersedesID,omitempty"`
	CorrectionReason         string                   `json:"correctionReason,omitempty"`
	AdjudicationID           string                   `json:"adjudicationID,omitempty"`
	CreatedAt                time.Time                `json:"createdAt"`
}

type QualificationDirection string

const (
	QualificationDirectionQualifiesTo   QualificationDirection = "qualifies-to"
	QualificationDirectionQualifiedFrom QualificationDirection = "qualified-from"
)

type QualificationCommand struct {
	CommandID string `json:"commandID"`
	// ExpectedCompetitionVersion is an optional aggregate fence used by
	// protected organiser operations.  It is deliberately part of the durable
	// command payload: a retry cannot silently turn a decision made against one
	// tournament revision into a mutation of a later revision.
	ExpectedCompetitionVersion    int64                    `json:"expectedCompetitionVersion,omitempty"`
	RelationID                    QualificationRelationID  `json:"relationID"`
	TargetCompetitionID           CompetitionID            `json:"targetCompetitionID"`
	CreatorProgrammeRecordID      CreatorProgrammeRecordID `json:"creatorProgrammeRecordID"`
	CreatorUserID                 string                   `json:"creatorUserID"`
	ChampionUserID                string                   `json:"championUserID"`
	Evidence                      QualificationEvidence    `json:"evidence"`
	RuleVersion                   string                   `json:"ruleVersion"`
	ActorUserID                   string                   `json:"actorUserID"`
	AuthorityEvidenceID           string                   `json:"authorityEvidenceID"`
	SupersedesID                  QualificationRelationID  `json:"supersedesID,omitempty"`
	CorrectionReason              string                   `json:"correctionReason,omitempty"`
	AdjudicationID                string                   `json:"adjudicationID,omitempty"`
	DuplicateChampionResolutionID string                   `json:"duplicateChampionResolutionID,omitempty"`
}

type QualificationOutcome struct {
	Relation QualificationRelation `json:"relation"`
	Replayed bool                  `json:"replayed"`
}

func (o QualificationOutcome) asReplayed() QualificationOutcome { o.Replayed = true; return o }

const assignQualifiedChampionAction = "assign-qualified-champion"

// QualifiedEventRosterCorrectionCommand is the only command allowed to
// replace an effective qualified party before play. CommandID is shared by the
// qualification receipt and the target competition receipt, preventing a
// detached ledger update from ever becoming the effective fact.
type QualifiedEventRosterCorrectionCommand struct {
	CommandID                  string               `json:"commandID"`
	ExpectedCompetitionVersion int64                `json:"expectedCompetitionVersion"`
	Qualification              QualificationCommand `json:"qualification"`
	SupersededRosterID         EventRosterID        `json:"supersededRosterID"`
	ReplacementRoster          EventRosterSnapshot  `json:"replacementRoster"`
	EntryID                    EntryID              `json:"entryID"`
}

// valid reports whether the parts of the command name the same correction.
func (command QualifiedEventRosterCorrectionCommand) valid() bool {
	return command.CommandID != "" && command.CommandID == command.Qualification.CommandID &&
		command.ExpectedCompetitionVersion > 0 && command.EntryID != "" && command.SupersededRosterID != "" &&
		command.ReplacementRoster.ID != "" && command.ReplacementRoster.EntryID == command.EntryID &&
		command.ReplacementRoster.TargetCompetitionID == command.Qualification.TargetCompetitionID
}

type QualifiedEventRosterCorrectionOutcome struct {
	Relation QualificationRelation `json:"relation"`
	Roster   EventRosterSnapshot   `json:"roster"`
	EntryID  EntryID               `json:"entryID"`
	Replayed bool                  `json:"replayed"`
}

func (o QualifiedEventRosterCorrectionOutcome) asReplayed() QualifiedEventRosterCorrectionOutcome {
	o.Replayed = true
	return o
}

// QualificationOutboxItem is committed with the relation. Delivery is
// explicitly at-least-once: Linkage implementations must deduplicate by the
// immutable relation ID, and an authorised repair can safely replay a pending
// item after a crash between commit and mirror acknowledgement.
type QualificationOutboxItem struct {
	Relation    QualificationRelation `json:"relation"`
	DeliveredAt time.Time             `json:"deliveredAt,omitempty"`
}

type QualificationAuthorization struct {
	Action                      string               `json:"action"`
	Command                     QualificationCommand `json:"command"`
	IsCorrection                bool                 `json:"isCorrection"`
	TargetHasStartedContest     bool                 `json:"targetHasStartedContest"`
	RequiresDuplicateResolution bool                 `json:"requiresDuplicateResolution"`
}

type QualificationAuthorizer interface {
	// ReserveQualificationAuthority runs before any protected target,
	// repository or source-result read. The returned grant is immutable and is
	// bound to the exact command identity used by the transaction.
	ReserveQualificationAuthority(ctx context.Context, authorization QualificationAuthorization) (QualificationAuthorityReservation, error)
}

type QualificationAuthorityReservation struct {
	ID                  string        `json:"id"`
	CommandID           string        `json:"commandID"`
	TargetCompetitionID CompetitionID `json:"targetCompetitionID"`
	ActorUserID         string        `json:"actorUserID"`
}

func (r QualificationAuthorityReservation) binds(command QualificationCommand) bool {
	return r.ID != "" && r.CommandID == command.CommandID &&
		r.TargetCompetitionID == command.TargetCompetitionID && r.ActorUserID == command.ActorUserID
}

type QualificationEvidenceVerifier interface {
	// The verifier must resolve an immutable result revision and prove that its
	// ordered winner is command.ChampionUserID for this exact target/creator
	// claim. It receives the authority reservation so it never reads a protected
	// source repository under an unbound capability.
	VerifyQualificationEvidence(ctx context.Context, reservation QualificationAuthorityReservation, command QualificationCommand) error
}

// QualificationLinkMirror only mirrors Competios' typed fact after it has
// committed. It cannot create or authorise qualification facts.
type QualificationLinkMirror interface {
	MirrorQualification(ctx context.Context, relation QualificationRelation) error
}

type TargetContestState interface {
	HasStartedContest(ctx context.Context, competitionID CompetitionID) (bool, error)
}

type QualificationRepository interface {
	GetQualificationState(ctx context.Context, target CompetitionID) (*QualificationState, error)
	UpdateQualificationState(ctx context.Context, target CompetitionID, update func(*QualificationState) error) (*QualificationState, error)
}

// QualificationCompetitionVersionFence is the transaction-bound form of a
// qualification ledger update.  It is required when an organiser decision was
// rendered from a particular target competition revision.  Implementations
// must read that Competition and the QualificationState in the same
// serializable transaction as update; an application pre-read is not a fence.
type QualificationCompetitionVersionFence interface {
	UpdateQualificationStateWithCompetitionVersionFence(context.Context, CompetitionID, int64, func(*QualificationState) error) (*QualificationState, error)
}

// QualificationCorrectionFence is implemented by production adapters that can
// read the target competition and qualification ledger in one serializable
// transaction. It proves a late correction names a real adjudication, instead
// of treating a non-empty caller string as evidence.
type QualificationCorrectionFence interface {
	// UpdateQualificationStateWithCorrectionFence binds a correction to its
	// complete immutable command. Production implementations must read both the
	// target contest and the affected qualification/locked party in the same
	// transaction as the ledger write; a pre-read is never sufficient.
	UpdateQualificationStateWithCorrectionFence(ctx context.Context, command QualificationCommand, update func(*QualificationState) error) (*QualificationState, error)
}

// QualificationEntryLocker is the production composition boundary for an
// atomic main-entry roster lock. Implementations transact the supplied target
// Competition entry and QualificationState together; a detached ledger is not
// a valid implementation of this optional capability.
type QualificationEntryLocker interface {
	LockQualifiedEventRoster(ctx context.Context, command EventRosterLockCommand, update func(*QualificationState) error) (EnrollOutcome, error)
}

// QualificationRosterCorrector is the protected transaction boundary for a
// correction that changes both competition and qualification facts. A
// repository which only stores the provenance ledger must not implement it.
type QualificationRosterCorrector interface {
	CorrectQualifiedEventRoster(ctx context.Context, command QualifiedEventRosterCorrectionCommand, now time.Time) (QualifiedEventRosterCorrectionOutcome, error)
}

type QualificationCommandReceipt struct {
	Action      string `json:"action"`
	Payload     []byte `json:"payload"`
	PayloadHash string `json:"payloadHash"`
	Outcome     []byte `json:"outcome"`
}

// QualificationState is one target competition's append-only provenance
// ledger. Effective relations are derived by supersession, never edited.
type QualificationState struct {
	TargetCompetitionID CompetitionID                          `json:"targetCompetitionID"`
	Relations           []QualificationRelation                `json:"relations"`
	Receipts            map[string]QualificationCommandReceipt `json:"receipts"`
	Outbox              []QualificationOutboxItem              `json:"outbox,omitempty"`
	EventRosters        EventRosterBook                        `json:"eventRosters,omitempty"`
}

// These are deliberately domain limits, not Firestore's absolute limits. The
// ledger is persisted as one document envelope, so leaving material headroom
// protects against Firestore field/index overhead and future schema additions.
const (
	MaxQualificationRelations    = 128
	MaxQualificationReceipts     = 128
	MaxQualificationOutbox       = 128
	MaxQualificationEventRosters = 64
	maxQualificationStateBytes   = 700 * 1024
)

func (s *QualificationState) Validate() error {
	if s == nil || s.TargetCompetitionID == "" {
		return ErrInvalidQualification
	}
	if len(s.Relations) > MaxQualificationRelations || len(s.Receipts) > MaxQualificationReceipts ||
		len(s.Outbox) > MaxQualificationOutbox || len(s.EventRosters.Snapshots) > MaxQualificationEventRosters {
		return ErrInvalidQualification
	}
	byID := make(map[QualificationRelationID]QualificationRelation, len(s.Relations))
	superseded := make(map[QualificationRelationID]struct{}, len(s.Relations))
	creatorRelations := make(map[CreatorProgrammeRecordID]QualificationRelationID, len(s.Relations))
	for _, relation := range s.Relations {
		if relation.ID == "" || relation.TargetCompetitionID != s.TargetCompetitionID ||
			relation.CreatorProgrammeRecordID == "" || relation.CreatorUserID == "" ||
			relation.ChampionUserID == "" || relation.CreatorUserID == relation.ChampionUserID ||
			relation.RuleVersion == "" || relation.ActorUserID == "" || relation.AuthorityEvidenceID == "" ||
			relation.CreatedAt.IsZero() || relation.Evidence.Validate() != nil {
			return ErrInvalidQualification
		}
		if _, exists := byID[relation.ID]; exists {
			return ErrInvalidQualification
		}
		byID[relation.ID] = relation
		if relation.SupersedesID != "" {
			previous, exists := byID[relation.SupersedesID]
			if !exists || relation.CorrectionReason == "" ||
				previous.CreatorProgrammeRecordID != relation.CreatorProgrammeRecordID ||
				previous.CreatorUserID != relation.CreatorUserID {
				return ErrInvalidQualification
			}
			superseded[relation.SupersedesID] = struct{}{}
		}
		creatorRelations[relation.CreatorProgrammeRecordID] = relation.ID
	}
	// Every creator has one relation in effect.
	for _, relation := range s.Relations {
		if _, old := superseded[relation.ID]; old {
			continue
		}
		if creatorRelations[relation.CreatorProgrammeRecordID] != relation.ID {
			return ErrInvalidQualification
		}
	}
	outboxRelations := make(map[QualificationRelationID]struct{}, len(s.Outbox))
	for _, item := range s.Outbox {
		stored, exists := byID[item.Relation.ID]
		if _, duplicate := outboxRelations[item.Relation.ID]; duplicate || !exists || item.Relation != stored {
			return ErrInvalidQualification
		}
		outboxRelations[item.Relation.ID] = struct{}{}
	}
	receiptRelations, receiptsValid := s.validateQualificationReceipts(byID)
	if !receiptsValid || len(receiptRelations) != len(byID) || len(outboxRelations) != len(byID) {
		return ErrInvalidQualification
	}
	if s.EventRosters.Validate(s.TargetCompetitionID) != nil ||
		!s.validateEventRosterQualificationReferences(byID, superseded) {
		return ErrInvalidQualification
	}
	// Keep the fully serialised envelope comfortably below Firestore's 1 MiB
	// document limit. JSON is the persistence format, so this also bounds every
	// high-entropy receipt/outbox payload rather than assuming gzip will help.
	encoded, err := json.Marshal(s)
	if err != nil || len(encoded) > maxQualificationStateBytes {
		return ErrInvalidQualification
	}
	return nil
}

func canonicalQualificationJSON(raw []byte, target any) bool {
	if json.Unmarshal(raw, target) != nil {
		return false
	}
	canonical, err := json.Marshal(target)
	return err == nil && bytes.Equal(canonical, raw)
}

func qualificationRelationMatchesCommand(relation QualificationRelation, command QualificationCommand) bool {
	claimed := qualificationRelation(command, relation.CreatedAt)
	claimed.CreatedAt = relation.CreatedAt // keeps the location, which == compares
	return relation == claimed
}

// validateQualificationReceipts returns the relations that the receipts prove.
func (s *QualificationState) validateQualificationReceipts(relations map[QualificationRelationID]QualificationRelation) (map[QualificationRelationID]struct{}, bool) {
	covered := make(map[QualificationRelationID]struct{}, len(s.Receipts))
	for commandID, receipt := range s.Receipts {
		var relation QualificationRelation
		valid := false
		switch receipt.Action {
		case assignQualifiedChampionAction:
			relation, valid = validateAssignmentReceipt(commandID, receipt)
		case qualifiedEventRosterCorrectionAction:
			relation, valid = s.validateRosterCorrectionReceipt(commandID, receipt)
		}
		stored, exists := relations[relation.ID]
		if _, duplicate := covered[relation.ID]; duplicate || !valid || !exists || relation != stored || commandID == "" {
			return nil, false
		}
		covered[relation.ID] = struct{}{}
	}
	return covered, true
}

func validateAssignmentReceipt(commandID string, receipt QualificationCommandReceipt) (QualificationRelation, bool) {
	var command QualificationCommand
	var outcome QualificationOutcome
	valid := canonicalQualificationJSON(receipt.Payload, &command) && canonicalQualificationJSON(receipt.Outcome, &outcome) &&
		command.CommandID == commandID && receipt.PayloadHash == commandPayloadHash(receipt.Action, command) &&
		!outcome.Replayed && qualificationRelationMatchesCommand(outcome.Relation, command)
	return outcome.Relation, valid
}

func (s *QualificationState) validateRosterCorrectionReceipt(commandID string, receipt QualificationCommandReceipt) (QualificationRelation, bool) {
	var command QualifiedEventRosterCorrectionCommand
	var outcome QualifiedEventRosterCorrectionOutcome
	valid := canonicalQualificationJSON(receipt.Payload, &command) && canonicalQualificationJSON(receipt.Outcome, &outcome) &&
		command.CommandID == commandID && command.Qualification.CommandID == commandID &&
		eventRosterSnapshotsEqual(command.ReplacementRoster, command.ReplacementRoster.withoutCorrection()) &&
		receipt.PayloadHash == commandPayloadHash(receipt.Action, command) &&
		!outcome.Replayed && outcome.EntryID == command.EntryID &&
		qualificationRelationMatchesCommand(outcome.Relation, command.Qualification)
	stored := s.EventRosters.Snapshot(outcome.Roster.ID)
	return outcome.Relation, valid && stored != nil && eventRosterSnapshotsEqual(*stored, outcome.Roster) &&
		outcome.Roster.SupersedesID == command.SupersededRosterID && outcome.Roster.EntryID == command.EntryID &&
		outcome.Roster.CorrectionCommandID == commandID && outcome.Roster.CorrectionActorID == command.Qualification.ActorUserID &&
		outcome.Roster.AuthorityEvidenceID == command.Qualification.AuthorityEvidenceID &&
		outcome.Roster.AdjudicationID == command.Qualification.AdjudicationID &&
		outcome.Roster.CorrectedAt.Equal(outcome.Relation.CreatedAt)
}

func (s *QualificationState) validateEventRosterQualificationReferences(relations map[QualificationRelationID]QualificationRelation, supersededRelations map[QualificationRelationID]struct{}) bool {
	supersededRosters := make(map[EventRosterID]struct{}, len(s.EventRosters.Snapshots))
	for _, roster := range s.EventRosters.Snapshots {
		if roster.SupersedesID != "" {
			supersededRosters[roster.SupersedesID] = struct{}{}
		}
	}
	for _, roster := range s.EventRosters.Snapshots {
		creators := make(map[CreatorProgrammeRecordID]string)
		for _, member := range roster.Members {
			if member.CreatorProgrammeRecordID != "" {
				if _, duplicate := creators[member.CreatorProgrammeRecordID]; duplicate {
					return false
				}
				creators[member.CreatorProgrammeRecordID] = member.UserID
			}
		}
		for _, member := range roster.Members {
			if member.QualificationRelationID == "" {
				continue
			}
			relation, exists := relations[member.QualificationRelationID]
			if !exists || relation.ChampionUserID != member.UserID || creators[relation.CreatorProgrammeRecordID] != relation.CreatorUserID {
				return false
			}
			if _, historical := supersededRosters[roster.ID]; !historical {
				if _, old := supersededRelations[relation.ID]; old {
					return false
				}
			}
		}
	}
	return true
}

func CloneQualificationState(state *QualificationState) (*QualificationState, error) {
	if state == nil {
		return nil, ErrInvalidQualification
	}
	return cloneJSON(state)
}

func (s *QualificationState) effectiveRelationForCreator(recordID CreatorProgrammeRecordID) *QualificationRelation {
	effective := s.effectiveRelations()
	for index := len(effective) - 1; index >= 0; index-- {
		if effective[index].CreatorProgrammeRecordID == recordID {
			return &effective[index]
		}
	}
	return nil
}

// effectiveRelations returns the relations that no correction has replaced.
func (s *QualificationState) effectiveRelations() []QualificationRelation {
	superseded := make(map[QualificationRelationID]struct{}, len(s.Relations))
	for _, relation := range s.Relations {
		superseded[relation.SupersedesID] = struct{}{}
	}
	effective := make([]QualificationRelation, 0, len(s.Relations))
	for _, relation := range s.Relations {
		if _, old := superseded[relation.ID]; !old {
			effective = append(effective, relation)
		}
	}
	return effective
}

// duplicatesChampion reports whether a command qualifies the champion of
// another creator without a decision that allows it.
func (s *QualificationState) duplicatesChampion(command QualificationCommand) bool {
	return command.DuplicateChampionResolutionID == "" &&
		slices.ContainsFunc(s.effectiveRelations(), func(relation QualificationRelation) bool {
			return relation.CreatorProgrammeRecordID != command.CreatorProgrammeRecordID && relation.ChampionUserID == command.ChampionUserID
		})
}

// EffectiveRelationForCreator returns the current qualified-to fact for one
// creator-programme record. Callers must validate the ledger before treating a
// returned relation as authoritative; this reader deliberately returns an
// immutable copy rather than exposing the append-only backing slice.
func (s *QualificationState) EffectiveRelationForCreator(recordID CreatorProgrammeRecordID) *QualificationRelation {
	if s == nil || recordID == "" {
		return nil
	}
	return s.effectiveRelationForCreator(recordID)
}

func (s *QualificationState) QualifiedFrom(source CompetitionID) []QualificationRelation {
	relations := make([]QualificationRelation, 0)
	for _, relation := range s.Relations {
		if relation.Evidence.SourceCompetitionID == source {
			relations = append(relations, relation)
		}
	}
	sort.Slice(relations, func(i, j int) bool { return relations[i].CreatedAt.Before(relations[j].CreatedAt) })
	return relations
}

func (s *QualificationState) QualifiesTo() []QualificationRelation {
	return append([]QualificationRelation(nil), s.Relations...)
}

func (s *QualificationState) checkReceipt(command QualificationCommand) (QualificationOutcome, bool, error) {
	return replayQualificationReceipt[QualificationOutcome](s, command.CommandID, assignQualifiedChampionAction, command)
}

func (s *QualificationState) checkRosterCorrectionReceipt(command QualifiedEventRosterCorrectionCommand) (QualifiedEventRosterCorrectionOutcome, bool, error) {
	return replayQualificationReceipt[QualifiedEventRosterCorrectionOutcome](s, command.CommandID, qualifiedEventRosterCorrectionAction, rosterCorrectionPayload(command))
}

// replayQualificationReceipt returns the outcome of a command that the ledger
// has recorded.
func replayQualificationReceipt[T commandOutcome[T]](s *QualificationState, commandID, action string, payload any) (outcome T, exists bool, err error) {
	hash := commandPayloadHash(action, payload)
	if commandID == "" || hash == "" {
		return outcome, false, ErrInvalidCommand
	}
	receipt, exists := s.Receipts[commandID]
	if !exists {
		return outcome, false, nil
	}
	if receipt.Action != action || receipt.PayloadHash != hash {
		return outcome, false, ErrCommandConflict
	}
	if json.Unmarshal(receipt.Outcome, &outcome) != nil {
		var none T
		return none, false, ErrInvalidQualification
	}
	return outcome.asReplayed(), true, nil
}

// rosterCorrectionPayload is what a retry of the correction repeats: the rest
// of the roster is derived from the command.
func rosterCorrectionPayload(command QualifiedEventRosterCorrectionCommand) QualifiedEventRosterCorrectionCommand {
	command.ReplacementRoster = command.ReplacementRoster.withoutCorrection()
	command.ReplacementRoster.Members = sortedRosterMembers(command.ReplacementRoster.Members)
	return command
}

func (s *QualificationState) appendRelation(command QualificationCommand, now time.Time) (QualificationOutcome, error) {
	relation, err := s.newRelation(command, now)
	if err != nil {
		return QualificationOutcome{}, err
	}
	outcome := QualificationOutcome{Relation: relation}
	s.record(command.CommandID, assignQualifiedChampionAction, command, relation, outcome)
	return outcome, nil
}

// newRelation returns the relation that a command adds to the ledger.
func (s *QualificationState) newRelation(command QualificationCommand, now time.Time) (QualificationRelation, error) {
	if command.RelationID == "" || command.TargetCompetitionID != s.TargetCompetitionID ||
		command.CreatorProgrammeRecordID == "" || command.CreatorUserID == "" || command.ChampionUserID == "" ||
		command.CreatorUserID == command.ChampionUserID || command.RuleVersion == "" || command.ActorUserID == "" ||
		command.AuthorityEvidenceID == "" || now.IsZero() || command.Evidence.Validate() != nil ||
		slices.ContainsFunc(s.Relations, func(relation QualificationRelation) bool { return relation.ID == command.RelationID }) {
		return QualificationRelation{}, ErrInvalidQualification
	}
	var currentID QualificationRelationID
	if current := s.effectiveRelationForCreator(command.CreatorProgrammeRecordID); current != nil {
		currentID = current.ID
	}
	if command.SupersedesID != currentID || (command.SupersedesID == "") != (command.CorrectionReason == "") {
		return QualificationRelation{}, ErrInvalidQualification
	}
	return qualificationRelation(command, now), nil
}

func qualificationRelation(command QualificationCommand, createdAt time.Time) QualificationRelation {
	return QualificationRelation{
		ID: command.RelationID, TargetCompetitionID: command.TargetCompetitionID,
		CreatorProgrammeRecordID: command.CreatorProgrammeRecordID, CreatorUserID: command.CreatorUserID,
		ChampionUserID: command.ChampionUserID, Evidence: command.Evidence, RuleVersion: command.RuleVersion,
		ActorUserID: command.ActorUserID, AuthorityEvidenceID: command.AuthorityEvidenceID,
		SupersedesID: command.SupersedesID, CorrectionReason: command.CorrectionReason,
		AdjudicationID: command.AdjudicationID, CreatedAt: createdAt.UTC(),
	}
}

// record stores a relation with the receipt of its command and queues it for
// the mirror. A payload or an outcome without a JSON form leaves an empty
// receipt, which Validate refuses.
func (s *QualificationState) record(commandID, action string, payload any, relation QualificationRelation, outcome any) {
	if s.Receipts == nil {
		s.Receipts = make(map[string]QualificationCommandReceipt)
	}
	encodedPayload, _ := json.Marshal(payload)
	encodedOutcome, _ := json.Marshal(outcome)
	s.Relations = append(s.Relations, relation)
	s.Receipts[commandID] = QualificationCommandReceipt{Action: action, Payload: encodedPayload, PayloadHash: commandPayloadHash(action, payload), Outcome: encodedOutcome}
	s.Outbox = append(s.Outbox, QualificationOutboxItem{Relation: relation})
}

var (
	ErrInvalidQualification = errors.New("competios: invalid qualification")
	ErrDuplicateChampion    = errors.New("competios: champion already assigned in target competition")
	// ErrQualifiedRosterCorrectionRequired prevents a relation-only correction
	// from leaving a locked event roster pointing at superseded provenance.
	ErrQualifiedRosterCorrectionRequired = errors.New("competios: qualified roster correction must be atomic")
	// ErrQualificationRosterCorrectionRequiresAdjudication is a typed route,
	// not permission to rewrite a started contest or its historical lineup.
	ErrQualificationRosterCorrectionRequiresAdjudication = errors.New("competios: qualified roster correction requires adjudication")
)
