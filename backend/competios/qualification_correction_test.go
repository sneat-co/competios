package competios_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

func newCorrectionCompetition(t *testing.T) *competios.Competition {
	t.Helper()
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID: "qualified-party-cup", Name: "Qualified Party Cup", OwnerSpaceID: "owner-space", GameID: "game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4}, CreatedAt: qualificationNow(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return competition
}

func TestQualifiedEventRosterCorrectionIsAtomicAndAppendOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	competitions := memoryrepo.New()
	competition := newCorrectionCompetition(t)
	if err := competitions.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	repository := memoryrepo.NewAtomicQualificationRepository(competitions)
	authorizer, verifier, mirror := &qualificationAuthorizer{}, &qualificationEvidenceVerifier{}, &qualificationMirror{}
	service, err := competios.NewQualificationService(repository, authorizer, verifier, mirror, repository)
	if err != nil {
		t.Fatal(err)
	}
	original := qualificationCommand("qualified-party-original")
	original.TargetCompetitionID = competition.ID
	if _, err := service.AssignQualifiedChampion(ctx, original, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}
	oldRoster, err := competios.NewEventRosterSnapshot("qualified-party-old", competition.ID, "party", "bracket-slot", policy, []competios.EventRosterMember{{UserID: original.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: original.CreatorProgrammeRecordID}, {UserID: original.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: original.RelationID}}, qualificationNow())
	if err != nil {
		t.Fatal(err)
	}
	entry := competios.Entry{ID: "qualified-party-entry", ParticipantID: oldRoster.ParticipantID, Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: original.CreatorUserID}, {UserID: original.ChampionUserID}}, Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "acceptance", AcceptedAt: qualificationNow()}}
	if _, err := service.LockQualifiedEventRoster(ctx, competios.EventRosterLockCommand{CommandID: "qualified-party-lock", Roster: oldRoster, Entry: entry}, "organiser"); err != nil {
		t.Fatal(err)
	}
	current, err := competitions.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	correction := qualificationCommand("qualified-party-correction")
	correction.TargetCompetitionID = competition.ID
	correction.RelationID = "qualified-party-replacement-relation"
	correction.ChampionUserID = "replacement-champion"
	correction.SupersedesID = original.RelationID
	correction.CorrectionReason = "verified source correction"
	replacement, err := competios.NewEventRosterSnapshot("qualified-party-replacement", competition.ID, oldRoster.ParticipantID, oldRoster.SlotID, policy, []competios.EventRosterMember{{UserID: correction.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: correction.CreatorProgrammeRecordID}, {UserID: correction.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: correction.RelationID}}, oldRoster.LockedAt)
	if err != nil {
		t.Fatal(err)
	}
	replacement.EntryID = entry.ID
	// The lock already owns this competition-wide command ID. A correction must
	// fail before it can change either the qualification envelope, outbox, or
	// competition receipt namespace.
	collision := correction
	collision.CommandID = "qualified-party-lock"
	collision.RelationID = "qualified-party-collision-relation"
	collisionRoster := replacement
	collisionRoster.ID = "qualified-party-collision-roster"
	collisionRoster.Members = append([]competios.EventRosterMember(nil), replacement.Members...)
	collisionRoster.Members[1].QualificationRelationID = collision.RelationID
	beforeCollisionState, err := repository.GetQualificationState(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeCollisionCompetition, err := competitions.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{CommandID: collision.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: collision, SupersededRosterID: oldRoster.ID, ReplacementRoster: collisionRoster, EntryID: entry.ID}, qualificationNow().Add(time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("unrelated command reuse = %v", err)
	}
	afterCollisionState, err := repository.GetQualificationState(ctx, competition.ID)
	if err != nil || len(afterCollisionState.Relations) != len(beforeCollisionState.Relations) || len(afterCollisionState.EventRosters.Snapshots) != len(beforeCollisionState.EventRosters.Snapshots) || len(afterCollisionState.Outbox) != len(beforeCollisionState.Outbox) {
		t.Fatalf("collision mutated qualification state = %+v, %v", afterCollisionState, err)
	}
	afterCollisionCompetition, err := competitions.Get(ctx, competition.ID)
	if err != nil || afterCollisionCompetition.Version != beforeCollisionCompetition.Version || afterCollisionCompetition.ProcessedCommands[collision.CommandID].Action != "enroll" || afterCollisionCompetition.Entries[0].Roster[1].UserID != original.ChampionUserID {
		t.Fatalf("collision mutated competition = %+v, %v", afterCollisionCompetition, err)
	}
	outcome, err := service.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{CommandID: correction.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: correction, SupersededRosterID: oldRoster.ID, ReplacementRoster: replacement, EntryID: entry.ID}, qualificationNow().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Replayed || outcome.Relation.ID != correction.RelationID || outcome.Roster.SupersedesID != oldRoster.ID || outcome.Roster.CorrectionActorID != correction.ActorUserID {
		t.Fatalf("correction outcome = %+v", outcome)
	}
	state, err := repository.GetQualificationState(ctx, competition.ID)
	if err != nil || len(state.Relations) != 2 || len(state.EventRosters.Snapshots) != 2 || len(state.Outbox) != 2 || state.EventRosters.EffectiveSnapshot(replacement.ID) == nil || state.EventRosters.Snapshot(oldRoster.ID) == nil {
		t.Fatalf("append-only correction state = %+v, %v", state, err)
	}
	updated, err := competitions.Get(ctx, competition.ID)
	if err != nil {
		t.Fatalf("updated competition = %+v, %v", updated, err)
	}
	foundChampion := false
	for _, member := range updated.Entries[0].Roster {
		foundChampion = foundChampion || member.UserID == correction.ChampionUserID
	}
	if !foundChampion {
		t.Fatalf("effective entry roster = %+v", updated.Entries[0].Roster)
	}
	// A detached/corrupt competition receipt with the same command action and
	// payload hash must not be accepted as a replay of a different correction.
	corruptCompetition, err := competios.CloneCompetition(updated)
	if err != nil {
		t.Fatal(err)
	}
	corruptState, err := competios.CloneQualificationState(state)
	if err != nil {
		t.Fatal(err)
	}
	corruptOutcome := outcome
	corruptOutcome.EntryID = "different-entry"
	encodedCorruptOutcome, err := json.Marshal(corruptOutcome)
	if err != nil {
		t.Fatal(err)
	}
	processed := corruptCompetition.ProcessedCommands[correction.CommandID]
	processed.Outcome = encodedCorruptOutcome
	corruptCompetition.ProcessedCommands[correction.CommandID] = processed
	if _, err := competios.ApplyQualifiedEventRosterCorrection(corruptCompetition, corruptState, competios.QualifiedEventRosterCorrectionCommand{CommandID: correction.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: correction, SupersededRosterID: oldRoster.ID, ReplacementRoster: replacement, EntryID: entry.ID}, qualificationNow().Add(2*time.Minute)); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("detached correction receipt replay = %v", err)
	}
	corruptChampionPresent := false
	for _, member := range corruptCompetition.Entries[0].Roster {
		corruptChampionPresent = corruptChampionPresent || member.UserID == correction.ChampionUserID
	}
	if len(corruptState.Relations) != len(state.Relations) || len(corruptState.EventRosters.Snapshots) != len(state.EventRosters.Snapshots) || len(corruptState.Outbox) != len(state.Outbox) || !corruptChampionPresent {
		t.Fatalf("corrupt replay mutated durable candidates: state=%+v competition=%+v", corruptState, corruptCompetition)
	}
	replay, err := service.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{CommandID: correction.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: correction, SupersededRosterID: oldRoster.ID, ReplacementRoster: replacement, EntryID: entry.ID}, qualificationNow().Add(2*time.Minute))
	if err != nil || !replay.Replayed || len(mirror.relations) != 2 { // initial qualification plus one correction mirror
		t.Fatalf("replay = %+v, mirrors=%d, err=%v", replay, len(mirror.relations), err)
	}
	stale := correction
	stale.CommandID = "qualified-party-stale"
	stale.RelationID = "qualified-party-stale-relation"
	stale.ChampionUserID = "another-champion"
	stale.SupersedesID = correction.RelationID
	stale.CorrectionReason = "later correction"
	if _, err := service.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{CommandID: stale.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: stale, SupersededRosterID: replacement.ID, ReplacementRoster: replacement, EntryID: entry.ID}, qualificationNow().Add(3*time.Minute)); !errors.Is(err, competios.ErrCompetitionStaleVersion) && !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("stale correction error = %v", err)
	}
}

func TestBareQualificationCorrectionCannotSupersedeLockedRoster(t *testing.T) {
	t.Parallel()
	service, repository, _, _, _, _ := qualificationService(t)
	ctx := context.Background()
	original := qualificationCommand("bare-correction-original")
	if _, err := service.AssignQualifiedChampion(ctx, original, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	roster, err := competios.NewEventRosterSnapshot("bare-correction-roster", original.TargetCompetitionID, "party", "slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}, []competios.EventRosterMember{{UserID: original.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: original.CreatorProgrammeRecordID}, {UserID: original.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: original.RelationID}}, qualificationNow())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.UpdateQualificationState(ctx, original.TargetCompetitionID, func(state *competios.QualificationState) error { return state.EventRosters.Lock(roster) }); err != nil {
		t.Fatal(err)
	}
	correction := qualificationCommand("bare-correction-replacement")
	correction.RelationID = "bare-correction-replacement-relation"
	correction.ChampionUserID = "replacement"
	correction.SupersedesID = original.RelationID
	correction.CorrectionReason = "source corrected"
	correction.AdjudicationID = "must-not-bypass-atomic-roster-correction"
	if _, err := service.AssignQualifiedChampion(ctx, correction, qualificationNow().Add(time.Minute)); !errors.Is(err, competios.ErrQualifiedRosterCorrectionRequired) {
		t.Fatalf("bare correction = %v", err)
	}
}
