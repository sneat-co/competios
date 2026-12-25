package competios

import (
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	EventRosterRoleCreator           = string(contract4competios.EventRosterRoleCreator)
	EventRosterRoleCommunityChampion = string(contract4competios.EventRosterRoleCommunityChampion)
)

type EventRosterRolePolicy struct {
	Role       string `json:"role"`
	ExactCount int    `json:"exactCount"`
}

// EventRosterPolicy is configuration, not a game or programme special case.
// A caller expresses a creator/champion party as two role policies.
type EventRosterPolicy struct {
	Roles []EventRosterRolePolicy `json:"roles"`
}

func (p EventRosterPolicy) Validate() error {
	if len(p.Roles) == 0 {
		return ErrInvalidEventRoster
	}
	seen := make(map[string]struct{}, len(p.Roles))
	for _, role := range p.Roles {
		if role.Role == "" || role.ExactCount < 1 {
			return ErrInvalidEventRoster
		}
		if _, exists := seen[role.Role]; exists {
			return ErrInvalidEventRoster
		}
		seen[role.Role] = struct{}{}
	}
	return nil
}

type EventRosterMember struct {
	UserID                   string                   `json:"userID"`
	Role                     string                   `json:"role"`
	CreatorProgrammeRecordID CreatorProgrammeRecordID `json:"creatorProgrammeRecordID,omitempty"`
	QualificationRelationID  QualificationRelationID  `json:"qualificationRelationID,omitempty"`
}

type EventRosterSnapshot struct {
	ID                  EventRosterID `json:"id"`
	TargetCompetitionID CompetitionID `json:"targetCompetitionID"`
	ParticipantID       ParticipantID `json:"participantID"`
	SlotID              string        `json:"slotID"`
	// EntryID is optional for snapshots written by the first roster schema,
	// but every correction binds the durable competition entry it replaces.
	EntryID             EntryID             `json:"entryID,omitempty"`
	Members             []EventRosterMember `json:"members"`
	Policy              EventRosterPolicy   `json:"policy"`
	SupersedesID        EventRosterID       `json:"supersedesID,omitempty"`
	CorrectionReason    string              `json:"correctionReason,omitempty"`
	CorrectionCommandID string              `json:"correctionCommandID,omitempty"`
	CorrectionActorID   string              `json:"correctionActorID,omitempty"`
	AuthorityEvidenceID string              `json:"authorityEvidenceID,omitempty"`
	AdjudicationID      string              `json:"adjudicationID,omitempty"`
	CorrectedAt         time.Time           `json:"correctedAt,omitempty"`
	LockedAt            time.Time           `json:"lockedAt"`
}

// EventRosterLockCommand locks a role-bearing event participant and enrolls
// that same participant in the target competition in one aggregate update.
// It intentionally contains no current-membership assertion: the references
// below are immutable programme and qualification facts.
type EventRosterLockCommand struct {
	CommandID                  string              `json:"commandID"`
	ExpectedCompetitionVersion int64               `json:"expectedCompetitionVersion,omitempty"`
	Roster                     EventRosterSnapshot `json:"roster"`
	Entry                      Entry               `json:"entry"`
}

// snapshot returns the roster that the command stores.
func (command EventRosterLockCommand) snapshot() (EventRosterSnapshot, error) {
	roster, err := command.Roster.canonical()
	if err != nil {
		return EventRosterSnapshot{}, err
	}
	if roster.EntryID == "" {
		roster.EntryID = command.Entry.ID
	}
	return roster.withoutCorrection(), nil
}

// sortedRosterMembers returns the members in the order in which they are stored.
func sortedRosterMembers(members []EventRosterMember) []EventRosterMember {
	members = slices.Clone(members)
	sort.Slice(members, func(i, j int) bool {
		return members[i].Role < members[j].Role || (members[i].Role == members[j].Role && members[i].UserID < members[j].UserID)
	})
	return members
}

func (s EventRosterSnapshot) Validate() error {
	_, err := s.canonical()
	return err
}

// canonical returns a valid snapshot in the form in which it is stored: its
// members in order and its times in UTC.
func (s EventRosterSnapshot) canonical() (EventRosterSnapshot, error) {
	locked, err := NewEventRosterSnapshot(
		s.ID,
		s.TargetCompetitionID,
		s.ParticipantID,
		s.SlotID,
		s.Policy,
		s.Members,
		s.LockedAt,
	)
	if err != nil {
		return EventRosterSnapshot{}, err
	}
	if s.SupersedesID != "" {
		if s.CorrectionReason == "" || s.CorrectionCommandID == "" || s.CorrectionActorID == "" || s.AuthorityEvidenceID == "" || s.CorrectedAt.IsZero() {
			return EventRosterSnapshot{}, ErrInvalidEventRoster
		}
	} else if !eventRosterSnapshotsEqual(s, s.withoutCorrection()) {
		return EventRosterSnapshot{}, ErrInvalidEventRoster
	}
	s.Members, s.Policy, s.LockedAt, s.CorrectedAt = locked.Members, locked.Policy, locked.LockedAt, s.CorrectedAt.UTC()
	return s, nil
}

// withoutCorrection returns the snapshot without what explains a correction.
func (s EventRosterSnapshot) withoutCorrection() EventRosterSnapshot {
	s.SupersedesID, s.CorrectionReason, s.CorrectionCommandID, s.CorrectionActorID = "", "", "", ""
	s.AuthorityEvidenceID, s.AdjudicationID, s.CorrectedAt = "", "", time.Time{}
	return s
}

// mayBecome reports whether a correction keeps everything about a snapshot
// that only its members may change.
func (s EventRosterSnapshot) mayBecome(replacement EventRosterSnapshot) bool {
	return s.TargetCompetitionID == replacement.TargetCompetitionID && s.ParticipantID == replacement.ParticipantID &&
		s.SlotID == replacement.SlotID && (s.EntryID == "" || s.EntryID == replacement.EntryID) &&
		s.LockedAt.Equal(replacement.LockedAt) && eventRosterPoliciesEqual(s.Policy, replacement.Policy)
}

func NewEventRosterSnapshot(
	id EventRosterID,
	target CompetitionID,
	participant ParticipantID,
	slotID string,
	policy EventRosterPolicy,
	members []EventRosterMember,
	lockedAt time.Time,
) (EventRosterSnapshot, error) {
	if id == "" || target == "" || participant == "" || slotID == "" || lockedAt.IsZero() || policy.Validate() != nil {
		return EventRosterSnapshot{}, ErrInvalidEventRoster
	}
	counts := make(map[string]int, len(policy.Roles))
	people := make(map[string]struct{}, len(members))
	for _, member := range members {
		if member.UserID == "" || member.Role == "" {
			return EventRosterSnapshot{}, ErrInvalidEventRoster
		}
		if _, duplicate := people[member.UserID]; duplicate {
			return EventRosterSnapshot{}, ErrInvalidEventRoster
		}
		people[member.UserID] = struct{}{}
		counts[member.Role]++
	}
	for _, role := range policy.Roles {
		if counts[role.Role] != role.ExactCount {
			return EventRosterSnapshot{}, ErrInvalidEventRoster
		}
	}
	if len(counts) != len(policy.Roles) {
		return EventRosterSnapshot{}, ErrInvalidEventRoster
	}
	copyMembers := sortedRosterMembers(members)
	copyPolicy := EventRosterPolicy{Roles: append([]EventRosterRolePolicy(nil), policy.Roles...)}
	return EventRosterSnapshot{ID: id, TargetCompetitionID: target, ParticipantID: participant, SlotID: slotID, Members: copyMembers, Policy: copyPolicy, LockedAt: lockedAt.UTC()}, nil
}

// EventRosterBook enforces the single participant and single bracket-slot rule
// for a target competition. Stored snapshots are never rebuilt from membership.
type EventRosterBook struct {
	Snapshots []EventRosterSnapshot `json:"snapshots"`
}

func (b EventRosterBook) Validate(target CompetitionID) error {
	byID := make(map[EventRosterID]EventRosterSnapshot, len(b.Snapshots))
	for _, snapshot := range b.Snapshots {
		if snapshot.TargetCompetitionID != target || snapshot.Validate() != nil {
			return ErrInvalidEventRoster
		}
		if _, duplicate := byID[snapshot.ID]; duplicate {
			return ErrInvalidEventRoster
		}
		byID[snapshot.ID] = snapshot
	}
	superseded := make(map[EventRosterID]struct{}, len(b.Snapshots))
	for _, snapshot := range b.Snapshots {
		if snapshot.SupersedesID == "" {
			continue
		}
		old, exists := byID[snapshot.SupersedesID]
		if _, duplicate := superseded[snapshot.SupersedesID]; duplicate || !exists || !old.mayBecome(snapshot) {
			return ErrInvalidEventRoster
		}
		superseded[old.ID] = struct{}{}
	}
	for id := range byID {
		visited := make(map[EventRosterID]struct{}, len(b.Snapshots))
		for current := id; current != ""; current = byID[current].SupersedesID {
			if _, duplicate := visited[current]; duplicate {
				return ErrInvalidEventRoster
			}
			visited[current] = struct{}{}
		}
	}
	seenParticipants := make(map[ParticipantID]struct{}, len(b.Snapshots))
	seenSlots := make(map[string]struct{}, len(b.Snapshots))
	seenPeople := make(map[string]struct{})
	for _, snapshot := range b.Snapshots {
		if _, old := superseded[snapshot.ID]; old {
			continue
		}
		if _, duplicate := seenParticipants[snapshot.ParticipantID]; duplicate {
			return ErrInvalidEventRoster
		}
		if _, duplicate := seenSlots[snapshot.SlotID]; duplicate {
			return ErrInvalidEventRoster
		}
		seenParticipants[snapshot.ParticipantID] = struct{}{}
		seenSlots[snapshot.SlotID] = struct{}{}
		for _, member := range snapshot.Members {
			if _, duplicate := seenPeople[member.UserID]; duplicate {
				return ErrInvalidEventRoster
			}
			seenPeople[member.UserID] = struct{}{}
		}
	}
	return nil
}

// EffectiveSnapshot returns the sole effective snapshot in an append-only
// supersession chain. Historical snapshots remain available through Snapshot.
func (b EventRosterBook) EffectiveSnapshot(id EventRosterID) *EventRosterSnapshot {
	if slices.ContainsFunc(b.Snapshots, func(snapshot EventRosterSnapshot) bool { return snapshot.SupersedesID == id }) {
		return nil
	}
	return b.Snapshot(id)
}

func (b EventRosterBook) Snapshot(id EventRosterID) *EventRosterSnapshot {
	for i := range b.Snapshots {
		if b.Snapshots[i].ID == id {
			stored := cloneEventRosterSnapshot(b.Snapshots[i])
			return &stored
		}
	}
	return nil
}

// cloneEventRosterSnapshot deliberately copies every mutable slice exposed by
// an EventRosterSnapshot. Roster history is immutable; callers of Snapshot or
// EffectiveSnapshot must never receive a view into EventRosterBook storage.
func cloneEventRosterSnapshot(snapshot EventRosterSnapshot) EventRosterSnapshot {
	clone := snapshot
	clone.Members = append([]EventRosterMember(nil), snapshot.Members...)
	clone.Policy.Roles = append([]EventRosterRolePolicy(nil), snapshot.Policy.Roles...)
	return clone
}

func (b EventRosterBook) ReferencesRelation(relationID QualificationRelationID) bool {
	for _, snapshot := range b.Snapshots {
		for _, member := range snapshot.Members {
			if member.QualificationRelationID == relationID {
				return true
			}
		}
	}
	return false
}

func (b *EventRosterBook) Lock(snapshot EventRosterSnapshot) error {
	stored, err := snapshot.canonical()
	if b == nil || err != nil {
		return ErrInvalidEventRoster
	}
	stored = stored.withoutCorrection()
	for _, existing := range b.Snapshots {
		if existing.TargetCompetitionID != stored.TargetCompetitionID {
			continue
		}
		if existing.ID == stored.ID {
			return ErrEventRosterAlreadyLocked
		}
		if b.EffectiveSnapshot(existing.ID) == nil {
			continue
		}
		if existing.ParticipantID == stored.ParticipantID || existing.SlotID == stored.SlotID {
			return ErrEventRosterAlreadyLocked
		}
		for _, existingMember := range existing.Members {
			for _, member := range stored.Members {
				if existingMember.UserID == member.UserID {
					return ErrEventRosterAlreadyLocked
				}
			}
		}
	}
	b.Snapshots = append(b.Snapshots, stored)
	return nil
}

// Supersede appends a replacement roster without mutating the old snapshot.
func (b *EventRosterBook) Supersede(snapshot EventRosterSnapshot) error {
	stored, err := snapshot.canonical()
	if b == nil || err != nil {
		return ErrInvalidEventRoster
	}
	old := b.EffectiveSnapshot(stored.SupersedesID)
	if old == nil || !old.mayBecome(stored) {
		return ErrInvalidEventRoster
	}
	if b.Snapshot(stored.ID) != nil {
		return ErrEventRosterAlreadyLocked
	}
	b.Snapshots = append(b.Snapshots, stored)
	return b.Validate(stored.TargetCompetitionID)
}

// LockQualifiedEventRoster is the domain half of the production atomic
// transaction. The adapter supplies the transaction; this function keeps all
// roster and enrolment invariants in Competios.
func LockQualifiedEventRoster(competition *Competition, book *EventRosterBook, command EventRosterLockCommand) (EnrollOutcome, error) {
	roster, err := command.snapshot()
	if err != nil || competition == nil || command.CommandID == "" || roster.TargetCompetitionID != competition.ID || roster.ParticipantID != command.Entry.ParticipantID {
		return EnrollOutcome{}, ErrInvalidEventRoster
	}
	if roster.EntryID != command.Entry.ID || book == nil || book.Validate(competition.ID) != nil {
		return EnrollOutcome{}, ErrInvalidEventRoster
	}
	if existing := book.Snapshot(roster.ID); existing != nil {
		if !eventRosterSnapshotsEqual(*existing, roster) {
			return EnrollOutcome{}, ErrEventRosterAlreadyLocked
		}
		return competition.enroll(command.CommandID, command.Entry, command.Roster.LockedAt)
	}
	if command.ExpectedCompetitionVersion > 0 && competition.Version != command.ExpectedCompetitionVersion {
		return EnrollOutcome{}, ErrCompetitionStaleVersion
	}
	if err := book.Lock(roster); err != nil {
		return EnrollOutcome{}, err
	}
	return competition.enroll(command.CommandID, command.Entry, command.Roster.LockedAt)
}

func eventRosterSnapshotsEqual(a, b EventRosterSnapshot) bool {
	return a.ID == b.ID && a.TargetCompetitionID == b.TargetCompetitionID && a.ParticipantID == b.ParticipantID &&
		a.SlotID == b.SlotID && a.EntryID == b.EntryID && a.SupersedesID == b.SupersedesID &&
		a.CorrectionReason == b.CorrectionReason && a.CorrectionCommandID == b.CorrectionCommandID &&
		a.CorrectionActorID == b.CorrectionActorID && a.AuthorityEvidenceID == b.AuthorityEvidenceID &&
		a.AdjudicationID == b.AdjudicationID && a.CorrectedAt.Equal(b.CorrectedAt) && a.LockedAt.Equal(b.LockedAt) &&
		slices.Equal(a.Members, b.Members) && slices.Equal(a.Policy.Roles, b.Policy.Roles)
}

func eventRosterPoliciesEqual(a, b EventRosterPolicy) bool {
	if len(a.Roles) != len(b.Roles) {
		return false
	}
	counts := make(map[string]int, len(a.Roles))
	for _, role := range a.Roles {
		counts[role.Role] = role.ExactCount
	}
	for _, role := range b.Roles {
		if counts[role.Role] != role.ExactCount {
			return false
		}
	}
	return true
}

var (
	ErrInvalidEventRoster       = errors.New("competios: invalid event roster")
	ErrEventRosterAlreadyLocked = errors.New("competios: event roster participant or slot already locked")
)
