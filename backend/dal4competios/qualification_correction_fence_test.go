package dal4competios

// This file protects the qualification correction fence: a roster correction
// must never land after a contest naming that party has started unless it
// names an existing adjudication on that exact contest, and the fence must be
// re-checked inside the commit transaction rather than trusted from a
// preflight. See Task 3 of spec/plans/backend-test-coverage-headroom.md.
//
// UpdateQualificationStateWithCorrectionFence is otherwise exercised only by
// TestFirestoreEmulator* conformance tests in the firestore-repository CI job,
// which runs without a coverage profile (see the plan's "known measurement
// limit"). This file drives the same fence on dalgo2memory so the normal
// coverage-measuring job can see it.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// qualificationCorrectionFenceFixture builds a two-entry team competition,
// locks its enrolment, binds a qualification relation into the first entry's
// event roster, and then marks that entry's contest started-but-voided with
// exactly one adjudication attached. It stops short of running the contest
// through the provider-execution ingress (package-private, reachable only
// from the authenticated inbound adapter) or completing it through an
// organiser result (which the aggregate always resolves atomically): both
// would obscure the one property this test needs — a contest whose StartedAt
// is set, holding an adjudication the correction fence can check by ID.
func qualificationCorrectionFenceFixture(t *testing.T) (repository *Repository, competitionID competios.CompetitionID, relation competios.QualificationRelation, adjudicationID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository = New(sneatcoretesting.NewInMemoryTestDB())
	service, err := competios.NewService(repository, byeRoundTripPorts{}, permissiveTeamAuthority{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{})
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create-fence", competios.NewCompetitionInput{
		ID: "fence-cup", Name: "Fence Cup", OwnerSpaceID: "space-1", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		RosterPolicy:     competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4},
		ExecutionPolicy:  competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
		CreatedAt:        now,
	})
	if err != nil {
		t.Fatal(err)
	}
	party := competios.Entry{ID: "party-entry", ParticipantID: "party", Kind: competios.ParticipantKindTeam,
		Roster:     []competios.RosterMember{{UserID: "creator"}, {UserID: "champion"}},
		Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "party-acceptance", AcceptedAt: now}}
	other := competios.Entry{ID: "other-entry", ParticipantID: "other", Kind: competios.ParticipantKindTeam,
		Roster:     []competios.RosterMember{{UserID: "other"}},
		Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "other-acceptance", AcceptedAt: now}}
	for _, input := range []struct {
		command string
		entry   competios.Entry
	}{{"enrol-party", party}, {"enrol-other", other}} {
		if _, err := service.Enroll(ctx, competition.ID, input.command, input.entry, now); err != nil {
			t.Fatal(err)
		}
	}

	qualification := competiostest.QualificationFixture("fence-qualification")
	qualification.TargetCompetitionID = competition.ID
	qualification.RelationID = "original-relation"
	relationService, err := competios.NewQualificationService(repository, qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, &qualificationPersistenceMirror{}, qualificationPersistenceContests{})
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := relationService.AssignQualifiedChampion(ctx, qualification, now)
	if err != nil {
		t.Fatal(err)
	}
	relation = outcome.Relation

	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "lead", ExactCount: 1}, {Role: "qualifier", ExactCount: 1}}}
	roster, err := competios.NewEventRosterSnapshot("fence-roster", competition.ID, party.ParticipantID, "slot", policy,
		[]competios.EventRosterMember{
			{UserID: "creator", Role: "lead", CreatorProgrammeRecordID: "creator-record"},
			{UserID: "champion", Role: "qualifier", QualificationRelationID: relation.ID},
		}, now)
	if err != nil {
		t.Fatal(err)
	}
	roster.EntryID = party.ID
	if _, err := repository.UpdateQualificationState(ctx, competition.ID, func(state *competios.QualificationState) error {
		return state.EventRosters.Lock(roster)
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
		Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{party.ID, other.ID}, ActorUserID: "organiser",
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Directly voiding the contest — rather than driving it through the
	// package-private execution-start ingress or an organiser result, which
	// always resolves the contest to Completed — is the only way this
	// repository-level test can produce a contest that carries both a non-zero
	// StartedAt and an adjudication ID without needing the whole authenticated
	// inbound-adapter machinery Task 2 already exercises elsewhere.
	adjudicationID = "void-adjudication"
	votedAt := now.Add(time.Hour)
	if _, err := repository.Update(ctx, competition.ID, func(c *competios.Competition) error {
		target := &c.Stages[0].Contests[0]
		target.StartedAt = votedAt
		target.Status = competios.ContestStatusVoided
		target.Adjudications = append(target.Adjudications, competios.Adjudication{
			ID: adjudicationID, Action: competios.AdjudicationActionVoid,
			ActorUserID: "organiser", Reason: "fixture: simulate a started, unresolved contest",
			AffectedRevision: target.Revision, CreatedAt: votedAt,
		})
		target.Revision++
		// A contest carrying a non-zero StartedAt makes the competition
		// "activated"; Validate() requires the aggregate to have already left
		// CompetitionStatusLocked for CompetitionStatusActive, exactly as the
		// real execution-start path (markExecutionStarted) does.
		if c.Status == competios.CompetitionStatusLocked {
			c.Status = competios.CompetitionStatusActive
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return repository, competition.ID, relation, adjudicationID
}

func TestCorrectionFenceRefusesMissingSupersedesIDBeforeAnyTransaction(t *testing.T) {
	t.Parallel()
	repository, competitionID, _, _ := qualificationCorrectionFenceFixture(t)
	called := false
	command := competios.QualificationCommand{
		CommandID: "correct-no-supersedes", TargetCompetitionID: competitionID,
		CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", ChampionUserID: "replacement",
		RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority",
	}
	if _, err := repository.UpdateQualificationStateWithCorrectionFence(context.Background(), command, func(*competios.QualificationState) error {
		called = true
		return nil
	}); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("missing SupersedesID = %v, want ErrInvalidQualification", err)
	}
	if called {
		t.Fatal("the update callback ran before the fence's own precondition check refused the command")
	}
}

func TestCorrectionFenceRefusesUnadjudicatedStartAndWritesNothing(t *testing.T) {
	t.Parallel()
	repository, competitionID, relation, _ := qualificationCorrectionFenceFixture(t)
	ctx := context.Background()
	before, err := repository.GetQualificationState(ctx, competitionID)
	if err != nil {
		t.Fatal(err)
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	command := competios.QualificationCommand{
		CommandID: "correct-unadjudicated", TargetCompetitionID: competitionID,
		CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", ChampionUserID: "replacement",
		RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority",
		SupersedesID: relation.ID, CorrectionReason: "attempted without adjudication",
	}
	if _, err := repository.UpdateQualificationStateWithCorrectionFence(ctx, command, func(*competios.QualificationState) error {
		called = true
		return nil
	}); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("unadjudicated correction on a started contest = %v, want ErrInvalidQualification", err)
	}
	if called {
		t.Fatal("the update callback ran even though the correction fence should have refused before it")
	}
	after, err := repository.GetQualificationState(ctx, competitionID)
	if err != nil {
		t.Fatal(err)
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeJSON) != string(afterJSON) {
		t.Fatalf("a refused correction mutated the persisted qualification state:\nbefore=%s\nafter=%s", beforeJSON, afterJSON)
	}
}

func TestCorrectionFenceCommitsWhenAdjudicationMatchesTheStartedContest(t *testing.T) {
	t.Parallel()
	repository, competitionID, relation, adjudicationID := qualificationCorrectionFenceFixture(t)
	ctx := context.Background()
	called := false
	command := competios.QualificationCommand{
		CommandID: "correct-adjudicated", TargetCompetitionID: competitionID,
		CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", ChampionUserID: "replacement",
		RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority",
		SupersedesID: relation.ID, AdjudicationID: adjudicationID, CorrectionReason: "verified correction",
	}
	if _, err := repository.UpdateQualificationStateWithCorrectionFence(ctx, command, func(*competios.QualificationState) error {
		called = true
		return nil
	}); err != nil {
		t.Fatalf("adjudicated correction = %v, want nil", err)
	}
	if !called {
		t.Fatal("the update callback never ran even though the correction fence should have let it through")
	}

	// A wrong AdjudicationID naming an adjudication that exists on a different
	// (or no) contest must still be refused: the fence must match the ID to the
	// exact contest that started, not merely to any adjudication anywhere.
	wrong := command
	wrong.CommandID = "correct-wrong-adjudication"
	wrong.AdjudicationID = "some-other-adjudication"
	if _, err := repository.UpdateQualificationStateWithCorrectionFence(ctx, wrong, func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("mismatched adjudication ID = %v, want ErrInvalidQualification", err)
	}
}

// TestHasStartedContestReflectsThePreflightAndIsNotAloneAuthoritative covers
// the exported safe-projection helper the correction fence's own doc comment
// says is deliberately NOT trusted alone: a caller building a preflight
// warning from it must see it flip from false (nothing started) to true
// (something started), matching the same signal
// UpdateQualificationStateWithCorrectionFence re-derives from inside its own
// transaction.
func TestHasStartedContestReflectsThePreflightAndIsNotAloneAuthoritative(t *testing.T) {
	t.Parallel()
	repository, competitionID, _, _ := qualificationCorrectionFenceFixture(t)
	ctx := context.Background()
	started, err := repository.HasStartedContest(ctx, competitionID)
	if err != nil || !started {
		t.Fatalf("HasStartedContest on a started competition = (%v, %v), want (true, nil)", started, err)
	}

	fresh := New(sneatcoretesting.NewInMemoryTestDB())
	service, err := competios.NewService(fresh, byeRoundTripPorts{}, permissiveTeamAuthority{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	_, competition, err := service.CreateCompetition(ctx, "create-unstarted", competios.NewCompetitionInput{
		ID: "unstarted-cup", Name: "Unstarted Cup", OwnerSpaceID: "space-1", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		RosterPolicy:     competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4},
		ExecutionPolicy:  competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}},
		CreatedAt:        now,
	})
	if err != nil {
		t.Fatal(err)
	}
	unstarted, err := repository.HasStartedContest(ctx, competition.ID)
	// Note: intentionally querying the *other* (fence fixture's) repository for
	// this ID must fail closed with not-found rather than reporting false.
	if err == nil {
		t.Fatalf("HasStartedContest for an ID unknown to this repository = (%v, nil), want an error", unstarted)
	}
	unstarted, err = fresh.HasStartedContest(ctx, competition.ID)
	if err != nil || unstarted {
		t.Fatalf("HasStartedContest on a freshly locked, unstarted competition = (%v, %v), want (false, nil)", unstarted, err)
	}
}
