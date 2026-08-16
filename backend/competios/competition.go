package competios

import (
	"strings"
	"time"
)

func NewCompetition(input NewCompetitionInput) (*Competition, error) {
	if err := validateCompetitionInput(input); err != nil {
		return nil, err
	}
	if input.PostLockWithdrawalPolicy == "" {
		input.PostLockWithdrawalPolicy = PostLockWithdrawalPolicyForfeit
	}

	return &Competition{
		ID:                       input.ID,
		Name:                     input.Name,
		OwnerSpaceID:             input.OwnerSpaceID,
		LeagueSpaceID:            input.LeagueSpaceID,
		GameID:                   input.GameID,
		RulesetVersion:           input.RulesetVersion,
		ParticipantKind:          input.ParticipantKind,
		Visibility:               input.Visibility,
		EnrollmentPolicy:         input.EnrollmentPolicy,
		Format:                   input.Format,
		RosterPolicy:             input.RosterPolicy,
		PostLockWithdrawalPolicy: input.PostLockWithdrawalPolicy,
		ExecutionPolicy:          input.ExecutionPolicy,
		Status:                   CompetitionStatusEnrolling,
		ProcessedCommands:        make(map[string]ProcessedCommand),
		CreatedAt:                input.CreatedAt,
	}, nil
}

func validateCompetitionInput(input NewCompetitionInput) error {
	if ValidateCompetitionID(input.ID) != nil ||
		input.Name == "" ||
		input.OwnerSpaceID == "" ||
		input.GameID == "" ||
		input.RulesetVersion == "" ||
		input.CreatedAt.IsZero() {
		return ErrInvalidCompetition
	}
	if input.ParticipantKind != ParticipantKindPerson &&
		input.ParticipantKind != ParticipantKindPair &&
		input.ParticipantKind != ParticipantKindTeam &&
		input.ParticipantKind != ParticipantKindProviderEntity {
		return ErrInvalidCompetition
	}
	if input.Visibility != VisibilityPublic && input.Visibility != VisibilityUnlisted {
		return ErrInvalidCompetition
	}
	switch input.EnrollmentPolicy {
	case EnrollmentPolicyOpen, EnrollmentPolicyApprovalRequired, EnrollmentPolicyInviteOnly:
	default:
		return ErrInvalidCompetition
	}
	if _, err := input.Format.RequiredEntries(); err != nil {
		return err
	}
	if (input.ParticipantKind == ParticipantKindPair || input.ParticipantKind == ParticipantKindTeam) &&
		(input.RosterPolicy.MinTeamMembers < 1 ||
			input.RosterPolicy.MaxTeamMembers < input.RosterPolicy.MinTeamMembers) {
		return ErrInvalidCompetition
	}
	if input.PostLockWithdrawalPolicy == "" {
		input.PostLockWithdrawalPolicy = PostLockWithdrawalPolicyForfeit
	}
	if input.PostLockWithdrawalPolicy != PostLockWithdrawalPolicyForfeit {
		return ErrInvalidCompetition
	}
	// Validate the execution policy only when it has been explicitly set.
	// An empty Kind is permitted at creation time; it is validated at lock.
	if input.ExecutionPolicy.Kind != "" {
		if err := ValidateExecutionPolicy(input.ExecutionPolicy); err != nil {
			return ErrInvalidCompetition
		}
	}
	return nil
}

func (c *Competition) enroll(commandID string, entry Entry, now time.Time) (EnrollOutcome, error) {
	const action = "enroll"
	entry = c.enrollmentReplayPayload(commandID, entry)
	hash, processed, err := c.checkCommand(commandID, action, entry)
	if err != nil {
		return EnrollOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[EnrollOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return EnrollOutcome{}, ErrCompetitionNotEnrolling
	}
	if err := c.validateEntry(entry); err != nil {
		return EnrollOutcome{}, err
	}

	required, err := c.Format.RequiredEntries()
	if err != nil {
		return EnrollOutcome{}, err
	}
	waitlisted := len(c.Entries) >= required
	entry = cloneEntry(entry)
	if waitlisted {
		c.Waitlist = append(c.Waitlist, entry)
	} else {
		c.Entries = append(c.Entries, entry)
	}
	outcome := EnrollOutcome{Waitlisted: waitlisted}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return EnrollOutcome{}, err
	}
	return outcome, nil
}

// enrollAtVersion is the protected organiser form of enrollment. Command
// replay is resolved before the aggregate fence so a retried successful HTTP
// request remains idempotent even after later desk mutations have advanced the
// competition.
func (c *Competition) enrollAtVersion(commandID string, entry Entry, expectedVersion int64, now time.Time) (EnrollOutcome, error) {
	const action = "enroll"
	entry = c.enrollmentReplayPayload(commandID, entry)
	_, processed, err := c.checkCommand(commandID, action, entry)
	if err != nil {
		return EnrollOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[EnrollOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if expectedVersion < 1 || c.Version != expectedVersion {
		return EnrollOutcome{}, ErrCompetitionStaleVersion
	}
	return c.enroll(commandID, entry, now)
}

// TournamentEnrollmentEvidencePrefix is what an organiser desk enrolment cites
// as its acceptance evidence. It is declared here, beside the replay rule that
// must recognise it, because a desk that invents its own prefix silently loses
// idempotency: its retries would carry a fresh server clock reading and fail
// the command hash instead of converging.
const TournamentEnrollmentEvidencePrefix = "tournament:"

// legacyHappeningEnrollmentEvidencePrefix is the retired calendar-era spelling.
// The producer is gone, but Entries accepted under it are persisted, so their
// retries must keep replaying.
const legacyHappeningEnrollmentEvidencePrefix = "happening:"

// RegistrationEnrollmentEvidencePrefix is what a participant's own Event
// registration cites. It joins the same replay rule rather than starting a
// second one, because a self-service retry has exactly the moving-clock
// problem the desk had: the acceptance time is minted by the server, so it
// cannot be part of what a resumed command must match.
const RegistrationEnrollmentEvidencePrefix = "event-registration:"

// enrollmentReplayPayload restores only the server-generated acceptance time
// for a retried organiser-desk enrolment. Its immutable stored Entry is the
// authority for that timestamp. The original command hash therefore stays
// backward compatible, while every caller-controlled field (including public
// display consent) must still match or the Idempotency-Key fails closed.
func (c *Competition) enrollmentReplayPayload(commandID string, entry Entry) Entry {
	processed, exists := c.ProcessedCommands[commandID]
	if !exists || processed.Action != "enroll" || !serverMintedEnrollmentAcceptance(entry.Acceptance) {
		return entry
	}
	stored := c.storedEntryByID(entry.ID)
	if stored == nil {
		return entry
	}
	entry.Acceptance.AcceptedAt = stored.Acceptance.AcceptedAt
	return entry
}

func organiserDeskEnrollmentEvidence(evidenceID string) bool {
	return strings.HasPrefix(evidenceID, TournamentEnrollmentEvidencePrefix) ||
		strings.HasPrefix(evidenceID, legacyHappeningEnrollmentEvidencePrefix)
}

// serverMintedEnrollmentAcceptance names the acceptances whose timestamp the
// server, not the caller, produced. Only those may have their stored time
// restored on replay; a caller-supplied acceptance must keep matching exactly.
func serverMintedEnrollmentAcceptance(acceptance EntryAcceptance) bool {
	switch acceptance.ActorRole {
	case "organiser":
		return organiserDeskEnrollmentEvidence(acceptance.EvidenceID)
	case "self", "captain":
		return strings.HasPrefix(acceptance.EvidenceID, RegistrationEnrollmentEvidencePrefix)
	default:
		return false
	}
}

func (c *Competition) withdraw(commandID string, entryID EntryID, now time.Time) (WithdrawalOutcome, error) {
	const action = "withdraw"
	hash, processed, err := c.checkCommand(commandID, action, entryID)
	if err != nil {
		return WithdrawalOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[WithdrawalOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if c.Status == CompetitionStatusEnrolling {
		if index := entryIndex(c.Entries, entryID); index >= 0 {
			if len(c.Waitlist) > 0 {
				promoted := c.Waitlist[0]
				managed, managedIndex, managedErr :=
					c.managedAttemptByEntryID(promoted.ID)
				if managedErr != nil {
					return WithdrawalOutcome{}, managedErr
				}
				if managedIndex >= 0 &&
					(managed.State != ManagedEntryStateWaitlisted ||
						managed.AcceptedEntry == nil ||
						!entriesEqual(*managed.AcceptedEntry, promoted) ||
						len(managed.History) >=
							maxManagedTransitionsPerAttempt-1) {
					return WithdrawalOutcome{}, ErrInvalidCompetition
				}
			}
			withdrawn := cloneEntry(c.Entries[index])
			c.Entries = append(c.Entries[:index], c.Entries[index+1:]...)
			outcome := WithdrawalOutcome{}
			if len(c.Waitlist) > 0 {
				promoted := c.Waitlist[0]
				c.Waitlist = c.Waitlist[1:]
				c.Entries = append(c.Entries, promoted)
				outcome.PromotedEntryID = promoted.ID
			}
			c.Withdrawals = append(c.Withdrawals, WithdrawalRecord{
				CommandID:       commandID,
				EntrySnapshot:   withdrawn,
				PromotedEntryID: outcome.PromotedEntryID,
				WithdrawnAt:     now,
			})
			if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
				return WithdrawalOutcome{}, err
			}
			return outcome, nil
		}
		if index := entryIndex(c.Waitlist, entryID); index >= 0 {
			withdrawn := cloneEntry(c.Waitlist[index])
			c.Waitlist = append(c.Waitlist[:index], c.Waitlist[index+1:]...)
			outcome := WithdrawalOutcome{WasWaitlisted: true}
			c.Withdrawals = append(c.Withdrawals, WithdrawalRecord{
				CommandID:     commandID,
				EntrySnapshot: withdrawn,
				WasWaitlisted: true,
				WithdrawnAt:   now,
			})
			if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
				return WithdrawalOutcome{}, err
			}
			return outcome, nil
		}
		return WithdrawalOutcome{}, ErrEntryNotFound
	}
	outcome, err := c.applyPostLockWithdrawal(commandID, entryID, now)
	if err != nil {
		return WithdrawalOutcome{}, err
	}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return WithdrawalOutcome{}, err
	}
	return outcome, nil
}

// applyPostLockWithdrawal owns the shared in-aggregate forfeit/adjudication
// mechanics. The caller records exactly one command receipt in its own command
// vocabulary after this mutation succeeds.
func (c *Competition) applyPostLockWithdrawal(
	commandID string,
	entryID EntryID,
	now time.Time,
) (WithdrawalOutcome, error) {
	if c.Status != CompetitionStatusLocked &&
		c.Status != CompetitionStatusActive {
		return WithdrawalOutcome{}, ErrCompetitionNotLocked
	}
	if c.PostLockWithdrawalPolicy != PostLockWithdrawalPolicyForfeit {
		return WithdrawalOutcome{}, ErrInvalidCompetition
	}
	index := entryIndex(c.Entries, entryID)
	if index < 0 {
		return WithdrawalOutcome{}, ErrEntryNotFound
	}
	if !c.Entries[index].WithdrawnAt.IsZero() {
		return WithdrawalOutcome{}, ErrEntryAlreadyWithdrawn
	}
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := &c.Stages[stageIndex].Contests[contestIndex]
			if contestHasEntry(contest, entryID) &&
				(contest.PendingScheduling != nil ||
					contest.PendingExecution != nil) {
				return WithdrawalOutcome{}, ErrExternalOperationPending
			}
		}
	}
	affected := make([]*Contest, 0)
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := &c.Stages[stageIndex].Contests[contestIndex]
			if contest.Status == ContestStatusCompleted ||
				contest.Status == ContestStatusVoided ||
				!contestHasEntry(contest, entryID) {
				continue
			}
			affected = append(affected, contest)
		}
	}
	if len(affected) == 0 {
		return WithdrawalOutcome{}, ErrContestNotFound
	}
	for _, withdrawal := range c.Withdrawals {
		if !withdrawal.PostLock {
			continue
		}
		for _, contest := range affected {
			for _, affectedContestID := range withdrawal.AwaitingAdjudicationContestIDs {
				if affectedContestID == contest.ID {
					return WithdrawalOutcome{}, ErrWithdrawalConflict
				}
			}
		}
	}
	c.Entries[index].WithdrawnAt = now
	outcome := WithdrawalOutcome{PostLock: true}
	for _, contest := range affected {
		contest.Status = ContestStatusAwaitingAdjudication
		contest.Revision++
		outcome.AwaitingAdjudicationContestIDs = append(
			outcome.AwaitingAdjudicationContestIDs,
			contest.ID,
		)
	}
	c.Withdrawals = append(c.Withdrawals, WithdrawalRecord{
		CommandID:     commandID,
		EntrySnapshot: cloneEntry(c.Entries[index]),
		PostLock:      true,
		AwaitingAdjudicationContestIDs: append(
			[]ContestID(nil),
			outcome.AwaitingAdjudicationContestIDs...,
		),
		WithdrawnAt: now,
	})
	return outcome, nil
}

func contestHasEntry(contest *Contest, entryID EntryID) bool {
	for _, slot := range contest.Slots {
		if slot.EntryID == entryID {
			return true
		}
	}
	return false
}

func (c *Competition) lockEnrollment(
	commandID string,
	seeding SeedInput,
	now time.Time,
) (LockEnrollmentOutcome, error) {
	const action = "lock-enrollment"
	hash, processed, err := c.checkCommand(commandID, action, seeding)
	if err != nil {
		return LockEnrollmentOutcome{}, err
	}
	required, err := c.Format.RequiredEntries()
	if err != nil {
		return LockEnrollmentOutcome{}, err
	}
	if processed != nil {
		outcome, err := replayOutcome[LockEnrollmentOutcome](processed)
		outcome.Replayed = true
		return outcome, err
	}
	if seeding.ExpectedCompetitionVersion > 0 && c.Version != seeding.ExpectedCompetitionVersion {
		return LockEnrollmentOutcome{}, ErrCompetitionStaleVersion
	}
	if c.Status != CompetitionStatusEnrolling {
		return LockEnrollmentOutcome{}, ErrCompetitionNotEnrolling
	}
	// The execution policy must be explicitly selected before terms freeze.
	// An empty policy kind signals that no profile was chosen; this is a
	// hard stop because the aggregate would otherwise freeze without any
	// defined execution model, making every contest unlaunchable.
	if err := ValidateExecutionPolicy(c.ExecutionPolicy); err != nil {
		return LockEnrollmentOutcome{}, ErrExecutionPolicyRequired
	}
	minimumEntries, err := c.Format.MinimumEntriesToLock()
	if err != nil {
		return LockEnrollmentOutcome{}, err
	}
	if len(c.Entries) < minimumEntries {
		c.Status = CompetitionStatusCancelled
		c.CancelledAt = now
		outcome := LockEnrollmentOutcome{
			Cancelled:       true,
			RequiredEntries: required,
		}
		if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
			return LockEnrollmentOutcome{}, err
		}
		return outcome, nil
	}
	if c.Format.Kind != FormatKindByeCapableKnockoutV1 &&
		c.Format.Kind != FormatKindRoundRobin &&
		len(c.Entries) != required {
		return LockEnrollmentOutcome{}, ErrCompetitionFull
	}
	if c.Format.Kind != FormatKindRoundRobin && len(c.Entries) > required {
		return LockEnrollmentOutcome{}, ErrCompetitionFull
	}

	placements, err := seedFormatEntries(c.Format, c.Entries, seeding)
	if err != nil {
		return LockEnrollmentOutcome{}, err
	}
	stages, err := buildScheduleStages(c.ID, c.Format, placements)
	if err != nil {
		return LockEnrollmentOutcome{}, err
	}
	c.Stages = stages
	c.Seeding = &SeedingSnapshot{
		Policy:            seeding.Policy,
		RandomSeed:        seeding.RandomSeed,
		AdminOrder:        append([]EntryID(nil), seeding.AdminOrder...),
		RankingSnapshotID: seeding.RankingSnapshotID,
		Placements:        append([]EntryID(nil), placements...),
		ActorUserID:       seeding.ActorUserID,
		FrozenAt:          now,
	}
	c.Status = CompetitionStatusLocked
	c.LockedAt = now
	outcome := LockEnrollmentOutcome{RequiredEntries: required}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return LockEnrollmentOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) validateEntry(entry Entry) error {
	if entry.ID == "" ||
		entry.ParticipantID == "" ||
		entry.Acceptance.ActorUserID == "" ||
		entry.Acceptance.ActorRole == "" ||
		entry.Acceptance.EvidenceID == "" ||
		entry.Acceptance.AcceptedAt.IsZero() ||
		entry.Kind != c.ParticipantKind {
		return ErrInvalidEntry
	}
	for _, existing := range append(append([]Entry(nil), c.Entries...), c.Waitlist...) {
		if existing.ID == entry.ID || existing.ParticipantID == entry.ParticipantID {
			return ErrDuplicateParticipant
		}
	}
	for _, withdrawal := range c.Withdrawals {
		if withdrawal.EntrySnapshot.ID == entry.ID &&
			withdrawal.EntrySnapshot.ParticipantID != entry.ParticipantID {
			return ErrDuplicateParticipant
		}
	}

	rosterIDs := make(map[string]struct{}, len(entry.Roster))
	for _, member := range entry.Roster {
		if member.UserID == "" {
			return ErrInvalidEntry
		}
		if _, exists := rosterIDs[member.UserID]; exists {
			return ErrDuplicateRosterMember
		}
		rosterIDs[member.UserID] = struct{}{}
	}
	if entry.Kind == ParticipantKindPerson {
		if len(entry.Roster) != 0 {
			return ErrInvalidEntry
		}
		return nil
	}
	if len(entry.Roster) < c.RosterPolicy.MinTeamMembers ||
		len(entry.Roster) > c.RosterPolicy.MaxTeamMembers {
		return ErrInvalidEntry
	}
	for _, existing := range append(append([]Entry(nil), c.Entries...), c.Waitlist...) {
		for _, member := range existing.Roster {
			if _, duplicate := rosterIDs[member.UserID]; duplicate {
				return ErrDuplicateRosterMember
			}
		}
	}
	return nil
}

func entryIndex(entries []Entry, entryID EntryID) int {
	for i := range entries {
		if entries[i].ID == entryID {
			return i
		}
	}
	return -1
}

func cloneEntry(entry Entry) Entry {
	entry.Roster = append([]RosterMember(nil), entry.Roster...)
	return entry
}

// SetExecutionPolicy assigns the closed execution-policy union to an enrolling
// competition. It validates the policy before applying it and refuses to
// mutate a frozen competition (any status other than enrolling).
//
// Callers: application service before lockEnrollment; draft-submission wiring
// when the draft carries a profile selection.
func (c *Competition) SetExecutionPolicy(policy ExecutionPolicy) error {
	if c.Status != CompetitionStatusEnrolling {
		return ErrExecutionPolicyImmutable
	}
	if err := ValidateExecutionPolicy(policy); err != nil {
		return err
	}
	c.ExecutionPolicy = policy
	return nil
}
