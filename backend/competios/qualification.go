package competios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

type QualifiedEventRosterCorrectionOutcome struct {
	Relation QualificationRelation `json:"relation"`
	Roster   EventRosterSnapshot   `json:"roster"`
	EntryID  EntryID               `json:"entryID"`
	Replayed bool                  `json:"replayed"`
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
	seen := make(map[QualificationRelationID]struct{}, len(s.Relations))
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
		if _, exists := seen[relation.ID]; exists {
			return ErrInvalidQualification
		}
		seen[relation.ID] = struct{}{}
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
	outboxRelations := make(map[QualificationRelationID]struct{}, len(s.Outbox))
	for _, item := range s.Outbox {
		stored, exists := byID[item.Relation.ID]
		if _, duplicate := outboxRelations[item.Relation.ID]; duplicate || !exists || item.Relation.TargetCompetitionID != s.TargetCompetitionID || item.Relation != stored {
			return ErrInvalidQualification
		}
		outboxRelations[item.Relation.ID] = struct{}{}
	}
	receiptRelations, receiptsValid := s.validateQualificationReceipts(byID)
	if !receiptsValid || len(receiptRelations) != len(byID) || len(outboxRelations) != len(byID) {
		return ErrInvalidQualification
	}
	if s.EventRosters.Validate(s.TargetCompetitionID) != nil {
		return ErrInvalidQualification
	}
	if !s.validateEventRosterQualificationReferences(byID, superseded, receiptRelations) {
		return ErrInvalidQualification
	}
	for _, relation := range s.Relations {
		if _, old := superseded[relation.ID]; old {
			continue
		}
		if creatorRelations[relation.CreatorProgrammeRecordID] != relation.ID {
			return ErrInvalidQualification
		}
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
	if len(raw) == 0 || json.Unmarshal(raw, target) != nil {
		return false
	}
	canonical, err := json.Marshal(target)
	return err == nil && bytes.Equal(canonical, raw)
}

func qualificationRelationMatchesCommand(relation QualificationRelation, command QualificationCommand) bool {
	return relation.ID == command.RelationID && relation.TargetCompetitionID == command.TargetCompetitionID &&
		relation.CreatorProgrammeRecordID == command.CreatorProgrammeRecordID && relation.CreatorUserID == command.CreatorUserID &&
		relation.ChampionUserID == command.ChampionUserID && relation.Evidence == command.Evidence && relation.RuleVersion == command.RuleVersion &&
		relation.ActorUserID == command.ActorUserID && relation.AuthorityEvidenceID == command.AuthorityEvidenceID &&
		relation.SupersedesID == command.SupersedesID && relation.CorrectionReason == command.CorrectionReason && relation.AdjudicationID == command.AdjudicationID
}

func (s *QualificationState) validateQualificationReceipts(relations map[QualificationRelationID]QualificationRelation) (map[QualificationRelationID]struct{}, bool) {
	covered := make(map[QualificationRelationID]struct{}, len(s.Receipts))
	for commandID, receipt := range s.Receipts {
		if commandID == "" {
			return nil, false
		}
		switch receipt.Action {
		case "assign-qualified-champion":
			var command QualificationCommand
			if !canonicalQualificationJSON(receipt.Payload, &command) || command.CommandID != commandID {
				return nil, false
			}
			hash, err := commandPayloadHash(receipt.Action, qualificationPayload(command))
			if err != nil || hash != receipt.PayloadHash {
				return nil, false
			}
			var outcome QualificationOutcome
			if !canonicalQualificationJSON(receipt.Outcome, &outcome) || outcome.Replayed {
				return nil, false
			}
			stored, exists := relations[outcome.Relation.ID]
			if !exists || outcome.Relation != stored || !qualificationRelationMatchesCommand(stored, command) {
				return nil, false
			}
			if _, duplicate := covered[stored.ID]; duplicate {
				return nil, false
			}
			covered[stored.ID] = struct{}{}
		case qualifiedEventRosterCorrectionAction:
			var command QualifiedEventRosterCorrectionCommand
			if !canonicalQualificationJSON(receipt.Payload, &command) || command.CommandID != commandID || command.Qualification.CommandID != commandID || !rosterCorrectionPayloadIsCanonical(command) {
				return nil, false
			}
			hash, err := commandPayloadHash(receipt.Action, command)
			if err != nil || hash != receipt.PayloadHash {
				return nil, false
			}
			var outcome QualifiedEventRosterCorrectionOutcome
			if !canonicalQualificationJSON(receipt.Outcome, &outcome) || outcome.Replayed || outcome.EntryID != command.EntryID {
				return nil, false
			}
			stored, exists := relations[outcome.Relation.ID]
			storedRoster := s.EventRosters.Snapshot(outcome.Roster.ID)
			if !exists || outcome.Relation != stored || !qualificationRelationMatchesCommand(stored, command.Qualification) ||
				storedRoster == nil || !eventRosterSnapshotsEqual(*storedRoster, outcome.Roster) ||
				outcome.Roster.SupersedesID != command.SupersededRosterID || outcome.Roster.EntryID != command.EntryID ||
				outcome.Roster.CorrectionCommandID != commandID || outcome.Roster.CorrectionActorID != command.Qualification.ActorUserID ||
				outcome.Roster.AuthorityEvidenceID != command.Qualification.AuthorityEvidenceID || outcome.Roster.AdjudicationID != command.Qualification.AdjudicationID ||
				!outcome.Roster.CorrectedAt.Equal(outcome.Relation.CreatedAt) {
				return nil, false
			}
			if _, duplicate := covered[stored.ID]; duplicate {
				return nil, false
			}
			covered[stored.ID] = struct{}{}
		default:
			return nil, false
		}
	}
	return covered, true
}

func rosterCorrectionPayloadIsCanonical(command QualifiedEventRosterCorrectionCommand) bool {
	roster := command.ReplacementRoster
	return roster.SupersedesID == "" && roster.CorrectionReason == "" && roster.CorrectionCommandID == "" &&
		roster.CorrectionActorID == "" && roster.AuthorityEvidenceID == "" && roster.AdjudicationID == "" && roster.CorrectedAt.IsZero()
}

func (s *QualificationState) validateEventRosterQualificationReferences(relations map[QualificationRelationID]QualificationRelation, supersededRelations, receiptRelations map[QualificationRelationID]struct{}) bool {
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
			_, receiptExists := receiptRelations[member.QualificationRelationID]
			if !exists || !receiptExists || relation.ChampionUserID != member.UserID || creators[relation.CreatorProgrammeRecordID] != relation.CreatorUserID {
				return false
			}
			if _, historical := supersededRosters[roster.ID]; !historical {
				if _, old := supersededRelations[relation.ID]; old {
					return false
				}
				effective := s.effectiveRelationForCreator(relation.CreatorProgrammeRecordID)
				if effective == nil || effective.ID != relation.ID {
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
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	var clone QualificationState
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return nil, err
	}
	return &clone, nil
}

func (s *QualificationState) effectiveRelationForCreator(recordID CreatorProgrammeRecordID) *QualificationRelation {
	superseded := make(map[QualificationRelationID]struct{}, len(s.Relations))
	for _, relation := range s.Relations {
		if relation.SupersedesID != "" {
			superseded[relation.SupersedesID] = struct{}{}
		}
	}
	for index := len(s.Relations) - 1; index >= 0; index-- {
		relation := &s.Relations[index]
		if relation.CreatorProgrammeRecordID == recordID {
			if _, old := superseded[relation.ID]; !old {
				copy := *relation
				return &copy
			}
		}
	}
	return nil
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

func qualificationPayload(command QualificationCommand) QualificationCommand {
	return command
}

func (s *QualificationState) checkReceipt(command QualificationCommand) (QualificationOutcome, bool, error) {
	if command.CommandID == "" {
		return QualificationOutcome{}, false, ErrInvalidCommand
	}
	hash, err := commandPayloadHash("assign-qualified-champion", qualificationPayload(command))
	if err != nil {
		return QualificationOutcome{}, false, ErrInvalidCommand
	}
	receipt, exists := s.Receipts[command.CommandID]
	if !exists {
		return QualificationOutcome{}, false, nil
	}
	if receipt.Action != "assign-qualified-champion" || receipt.PayloadHash != hash {
		return QualificationOutcome{}, false, ErrCommandConflict
	}
	var outcome QualificationOutcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return QualificationOutcome{}, false, ErrInvalidQualification
	}
	outcome.Replayed = true
	return outcome, true, nil
}

func (s *QualificationState) checkRosterCorrectionReceipt(command QualifiedEventRosterCorrectionCommand) (QualifiedEventRosterCorrectionOutcome, bool, error) {
	if command.CommandID == "" {
		return QualifiedEventRosterCorrectionOutcome{}, false, ErrInvalidCommand
	}
	hash, err := commandPayloadHash(qualifiedEventRosterCorrectionAction, rosterCorrectionPayload(command))
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, false, ErrInvalidCommand
	}
	receipt, exists := s.Receipts[command.CommandID]
	if !exists {
		return QualifiedEventRosterCorrectionOutcome{}, false, nil
	}
	if receipt.Action != "correct-qualified-event-roster" || receipt.PayloadHash != hash {
		return QualifiedEventRosterCorrectionOutcome{}, false, ErrCommandConflict
	}
	var outcome QualifiedEventRosterCorrectionOutcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, false, ErrInvalidQualification
	}
	outcome.Replayed = true
	return outcome, true, nil
}

func rosterCorrectionPayload(command QualifiedEventRosterCorrectionCommand) QualifiedEventRosterCorrectionCommand {
	command.ReplacementRoster.SupersedesID = ""
	command.ReplacementRoster.CorrectionReason = ""
	command.ReplacementRoster.CorrectionCommandID = ""
	command.ReplacementRoster.CorrectionActorID = ""
	command.ReplacementRoster.AuthorityEvidenceID = ""
	command.ReplacementRoster.AdjudicationID = ""
	command.ReplacementRoster.CorrectedAt = time.Time{}
	return command
}

func (s *QualificationState) appendRelation(command QualificationCommand, now time.Time) (QualificationOutcome, error) {
	if s == nil || command.RelationID == "" || command.TargetCompetitionID != s.TargetCompetitionID ||
		command.CreatorProgrammeRecordID == "" || command.CreatorUserID == "" || command.ChampionUserID == "" ||
		command.CreatorUserID == command.ChampionUserID || command.RuleVersion == "" || command.ActorUserID == "" ||
		command.AuthorityEvidenceID == "" || now.IsZero() || command.Evidence.Validate() != nil {
		return QualificationOutcome{}, ErrInvalidQualification
	}
	if replay, replayed, err := s.checkReceipt(command); err != nil {
		return QualificationOutcome{}, err
	} else if replayed {
		return replay, nil
	}
	for _, relation := range s.Relations {
		if relation.ID == command.RelationID {
			return QualificationOutcome{}, ErrInvalidQualification
		}
	}
	if current := s.effectiveRelationForCreator(command.CreatorProgrammeRecordID); current != nil {
		if command.SupersedesID != current.ID || command.CorrectionReason == "" {
			return QualificationOutcome{}, ErrInvalidQualification
		}
	} else if command.SupersedesID != "" || command.CorrectionReason != "" {
		return QualificationOutcome{}, ErrInvalidQualification
	}
	relation := QualificationRelation{
		ID: command.RelationID, TargetCompetitionID: command.TargetCompetitionID,
		CreatorProgrammeRecordID: command.CreatorProgrammeRecordID, CreatorUserID: command.CreatorUserID,
		ChampionUserID: command.ChampionUserID, Evidence: command.Evidence, RuleVersion: command.RuleVersion,
		ActorUserID: command.ActorUserID, AuthorityEvidenceID: command.AuthorityEvidenceID,
		SupersedesID: command.SupersedesID, CorrectionReason: command.CorrectionReason,
		AdjudicationID: command.AdjudicationID, CreatedAt: now.UTC(),
	}
	outcome := QualificationOutcome{Relation: relation}
	payload, err := json.Marshal(qualificationPayload(command))
	if err != nil {
		return QualificationOutcome{}, ErrInvalidQualification
	}
	encoded, err := json.Marshal(outcome)
	if err != nil {
		return QualificationOutcome{}, ErrInvalidQualification
	}
	if s.Receipts == nil {
		s.Receipts = make(map[string]QualificationCommandReceipt)
	}
	s.Relations = append(s.Relations, relation)
	hash, _ := commandPayloadHash("assign-qualified-champion", qualificationPayload(command))
	s.Receipts[command.CommandID] = QualificationCommandReceipt{Action: "assign-qualified-champion", Payload: payload, PayloadHash: hash, Outcome: encoded}
	return outcome, nil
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
