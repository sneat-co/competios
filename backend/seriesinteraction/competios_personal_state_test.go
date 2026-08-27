package seriesinteraction

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type personalQualificationAuthority struct{}

func (personalQualificationAuthority) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	command := authorization.Command
	return competios.QualificationAuthorityReservation{ID: "reservation", CommandID: command.CommandID, TargetCompetitionID: command.TargetCompetitionID, ActorUserID: command.ActorUserID}, nil
}

type personalQualificationEvidence struct{}

func (personalQualificationEvidence) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}

type personalQualificationMirror struct{}

func (personalQualificationMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	return nil
}

type personalQualificationContests struct{}

func (personalQualificationContests) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

type personalBattleIssuer struct{}

func (personalBattleIssuer) IssueTournamentBattleNavigation(context.Context, TournamentBinding, competios.CompetitionID, competios.ContestID, *competios.ExecutionBinding) (string, error) {
	return "nav1.MDEyMzQ1Njc4OWFiY2RlZg", nil
}

func personalStateFixture(t *testing.T) (TournamentBinding, *series.Series, ProductionTournamentCardConfig, *memoryrepo.QualificationRepository) {
	t.Helper()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	config := productionCardConfig(t, &now, &productionAuthorityFixture{})
	aggregate, err := config.SeriesRepository.Get(context.Background(), "space-private-id")
	if err != nil {
		t.Fatal(err)
	}
	binding := TournamentBinding{SpaceID: aggregate.SpaceID, CreatorID: "creator-private-id", EditionID: "edition-private-id", SeriesSlug: "winter-cup", EditionSlug: "season-1"}
	return binding, aggregate, config, memoryrepo.NewQualificationRepository()
}

func personalBattleNavigation(t *testing.T, config ProductionTournamentCardConfig, competitions competios.Repository, qualifications competios.QualificationRepository) *CompetiosTournamentBattleNavigation {
	t.Helper()
	navigation, err := NewCompetiosTournamentBattleNavigation([]byte("abcdefghijklmnopqrstuvwxyz012345"), config.EditionRepository, competitions, qualifications)
	if err != nil {
		t.Fatal(err)
	}
	return navigation
}

func TestCompetiosTournamentPersonalStateProjectsLifecycleAndRedactsPrivateFields(t *testing.T) {
	binding, aggregate, config, qualifications := personalStateFixture(t)
	aggregate.Applications[binding.CreatorID] = series.CreatorApplication{
		CreatorID: binding.CreatorID,
		State:     series.ApplicationApproved,
		Private:   series.PrivateData{Contact: "private@example.test", Motivation: "private motivation"},
		Commitments: map[series.EditionID]series.Commitment{
			binding.EditionID: {State: series.CommitmentConfirmed, EditionID: binding.EditionID, RecipientID: binding.CreatorID, TermsVersion: "terms-v1", History: []series.CommitmentFact{
				{CommandID: "invite", ActorID: "organiser", From: series.CommitmentNone, To: series.CommitmentInvited, At: time.Date(2026, 8, 5, 10, 0, 0, 0, time.UTC)},
				{CommandID: "accept", ActorID: string(binding.CreatorID), From: series.CommitmentInvited, To: series.CommitmentAccepted, At: time.Date(2026, 8, 5, 10, 1, 0, 0, time.UTC)},
				{CommandID: "confirm", ActorID: string(binding.CreatorID), From: series.CommitmentAccepted, To: series.CommitmentConfirmed, At: time.Date(2026, 8, 5, 10, 2, 0, 0, time.UTC)},
			}},
		},
	}
	state, err := NewCompetiosTournamentPersonalState(CompetiosTournamentPersonalStateConfig{Editions: config.EditionRepository, Competitions: config.CompetitionRepository, Qualifications: qualifications, BattleNavigation: personalBattleNavigation(t, config, config.CompetitionRepository, qualifications)})
	if err != nil {
		t.Fatal(err)
	}
	projection, err := state.PersonalTournamentState(context.Background(), binding, aggregate)
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	if projection.NextAction != "open-qualifier" || projection.Qualifier != nil || projection.EntryRoster != nil || projection.Pairing != nil || projection.Completion != nil {
		t.Fatalf("unreached lifecycle projection=%+v", projection)
	}
	encoded, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private@example.test") || strings.Contains(string(encoded), "private motivation") {
		t.Fatalf("private application data leaked: %s", encoded)
	}
}

func TestCompetiosTournamentPersonalStateFailsClosedOnCorruptCreatorJoin(t *testing.T) {
	binding, aggregate, config, qualifications := personalStateFixture(t)
	delete(aggregate.Applications, binding.CreatorID)
	state, err := NewCompetiosTournamentPersonalState(CompetiosTournamentPersonalStateConfig{Editions: config.EditionRepository, Competitions: config.CompetitionRepository, Qualifications: qualifications, BattleNavigation: personalBattleNavigation(t, config, config.CompetitionRepository, qualifications)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.PersonalTournamentState(context.Background(), binding, aggregate); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("missing creator application err=%v", err)
	}
}

func TestCompetiosTournamentPersonalStateProjectsQualifiedRoleBearingRoster(t *testing.T) {
	binding, aggregate, config, qualifications := personalStateFixture(t)
	competitions := memoryrepo.New()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID:               "competition-private-id",
		Name:             "Season One",
		OwnerSpaceID:     competios.SpaceID(binding.SpaceID),
		GameID:           "game",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindTeam,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindByeCapableKnockoutV1, KnockoutRounds: 3},
		RosterPolicy:     competios.RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2},
		CreatedAt:        now,
	})
	if err != nil {
		t.Fatal(err)
	}
	entry := competios.Entry{ID: "entry-private-id", ParticipantID: "party-private-id", Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: "creator-private-id"}, {UserID: "champion-private-id"}}, Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "evidence", AcceptedAt: now}}
	competition.Entries = []competios.Entry{entry}
	if err := competition.Validate(); err != nil {
		t.Fatalf("competition fixture: %v", err)
	}
	if err := competitions.Create(context.Background(), competition); err != nil {
		t.Fatal(err)
	}
	service, err := competios.NewQualificationService(qualifications, personalQualificationAuthority{}, personalQualificationEvidence{}, personalQualificationMirror{}, personalQualificationContests{})
	if err != nil {
		t.Fatal(err)
	}
	relation, err := service.AssignQualifiedChampion(context.Background(), competios.QualificationCommand{
		CommandID:                "qualify",
		RelationID:               "relation-private-id",
		TargetCompetitionID:      competition.ID,
		CreatorProgrammeRecordID: series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID),
		CreatorUserID:            string(binding.CreatorID),
		ChampionUserID:           "champion-private-id",
		Evidence:                 competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "external-evidence", ManualReason: "verified"},
		RuleVersion:              "v1",
		ActorUserID:              "organiser",
		AuthorityEvidenceID:      "authority",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := competios.NewEventRosterSnapshot("roster-private-id", competition.ID, entry.ParticipantID, "bracket-slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}, []competios.EventRosterMember{{UserID: string(binding.CreatorID), Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID)}, {UserID: "champion-private-id", Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: relation.Relation.ID}}, now)
	if err != nil {
		t.Fatal(err)
	}
	roster.EntryID = entry.ID
	if _, err := qualifications.UpdateQualificationState(context.Background(), competition.ID, func(state *competios.QualificationState) error {
		return state.EventRosters.Lock(roster)
	}); err != nil {
		t.Fatal(err)
	}
	state, err := NewCompetiosTournamentPersonalState(CompetiosTournamentPersonalStateConfig{Editions: config.EditionRepository, Competitions: competitions, Qualifications: qualifications, BattleNavigation: personalBattleNavigation(t, config, competitions, qualifications)})
	if err != nil {
		t.Fatal(err)
	}
	projection, err := state.PersonalTournamentState(context.Background(), binding, aggregate)
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	if projection.Qualifier == nil || projection.EntryRoster == nil || len(projection.EntryRoster.Members) != 2 || projection.Pairing != nil || projection.NextAction != "awaiting-bracket" {
		t.Fatalf("qualified roster projection=%+v", projection)
	}
	encoded, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"entry-private-id", "party-private-id", "relation-private-id", "roster-private-id", "champion-private-id"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("projection leaked %q: %s", private, encoded)
		}
	}
}

func TestCompetiosTournamentCreatorResolverRejectsWrongPrincipal(t *testing.T) {
	binding, aggregate, config, _ := personalStateFixture(t)
	if _, err := config.SeriesRepository.Update(context.Background(), aggregate.SpaceID, func(current *series.Series) error {
		application := current.Applications[binding.CreatorID]
		delete(current.Applications, binding.CreatorID)
		application.CreatorID = "principal-a"
		commitment := application.Commitments[binding.EditionID]
		commitment.RecipientID = application.CreatorID
		application.Commitments[binding.EditionID] = commitment
		current.Applications[application.CreatorID] = application
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resolver, err := NewCompetiosTournamentCreatorResolver(config.SeriesRepository)
	if err != nil {
		t.Fatal(err)
	}
	if creator, err := resolver.ResolveTournamentCreator(context.Background(), Subject{PrincipalRef: "principal-a"}, binding.SpaceID, binding.EditionID); err != nil || creator != "principal-a" {
		t.Fatalf("actual creator resolve=%q err=%v", creator, err)
	}
	if _, err := resolver.ResolveTournamentCreator(context.Background(), Subject{PrincipalRef: "principal-b"}, binding.SpaceID, binding.EditionID); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("wrong principal err=%v", err)
	}
}

func TestCompetiosTournamentPersonalStateRequiresAllReaders(t *testing.T) {
	if _, err := NewCompetiosTournamentPersonalState(CompetiosTournamentPersonalStateConfig{}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("missing readers err=%v", err)
	}
	if _, err := NewCompetiosTournamentCreatorResolver(nil); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("missing creator repository err=%v", err)
	}
}

func TestPersonalNextActionCoversEveryApplicationLifecycle(t *testing.T) {
	for _, test := range []struct {
		application series.ApplicationState
		commitment  series.CommitmentState
		want        string
	}{
		{series.ApplicationDraft, series.CommitmentNone, "submit-application"},
		{series.ApplicationSubmitted, series.CommitmentNone, "awaiting-review"},
		{series.ApplicationUnderReview, series.CommitmentNone, "awaiting-review"},
		{series.ApplicationShortlisted, series.CommitmentNone, "awaiting-decision"},
		{series.ApplicationApproved, series.CommitmentNone, "awaiting-invitation"},
		{series.ApplicationApproved, series.CommitmentInvited, "accept-invitation"},
		{series.ApplicationApproved, series.CommitmentAccepted, "awaiting-confirmation"},
		{series.ApplicationApproved, series.CommitmentConfirmed, "open-qualifier"},
		{series.ApplicationDeclined, series.CommitmentRevoked, ""},
		{series.ApplicationWithdrawn, series.CommitmentWithdrawn, ""},
	} {
		if got := personalNextAction(test.application, test.commitment); got != test.want {
			t.Fatalf("application=%q commitment=%q action=%q want=%q", test.application, test.commitment, got, test.want)
		}
	}
}

func TestPersonalTerminalScreensDistinguishLoserAndChampion(t *testing.T) {
	projector := &CompetiosTournamentPersonalState{battleNavigation: personalBattleIssuer{}}
	binding := TournamentBinding{SeriesSlug: "winter-cup", EditionSlug: "season-1"}
	for kind, want := range map[competios.EntryBracketPositionKind]string{competios.EntryBracketPositionEliminated: "eliminated", competios.EntryBracketPositionChampion: "champion", competios.EntryBracketPositionVoided: "voided"} {
		state := TournamentPersonalState{NextAction: "awaiting-bracket"}
		if err := projector.applyBracketPosition(context.Background(), binding, "competition", &competios.EntryBracketPosition{Kind: kind}, &state); err != nil {
			t.Fatal(err)
		}
		if state.Completion == nil || state.Completion.State != want || state.NextAction != "open-history" || state.Pairing != nil || state.Completion.History.Kind != contract4competios.TournamentNavigationHistory {
			t.Fatalf("kind=%q terminal state=%+v", kind, state)
		}
	}
}

func TestPersonalPairingNextActionRequiresMeaningfulBattleHandoff(t *testing.T) {
	projector := &CompetiosTournamentPersonalState{battleNavigation: personalBattleIssuer{}}
	binding := TournamentBinding{SeriesSlug: "winter-cup", EditionSlug: "season-1"}
	execution := &competios.ExecutionBinding{Receipt: contract4competios.ExecutionReceipt{AdapterID: "chess-raiders", ProviderInstanceID: "battle"}}
	for _, test := range []struct {
		name       string
		status     competios.ContestStatus
		execution  *competios.ExecutionBinding
		wantAction string
		wantBattle bool
		wantErr    bool
	}{
		{name: "waiting for opponent", status: competios.ContestStatusPending, wantAction: "awaiting-opponent"},
		{name: "ready before launch", status: competios.ContestStatusReady, wantAction: "awaiting-battle"},
		{name: "ready after execution bind", status: competios.ContestStatusReady, execution: execution, wantAction: "open-pairing", wantBattle: true},
		{name: "started", status: competios.ContestStatusStarted, execution: execution, wantAction: "open-pairing", wantBattle: true},
		{name: "started without launch binding", status: competios.ContestStatusStarted, wantErr: true},
		{name: "awaiting tiebreak", status: competios.ContestStatusAwaitingTiebreak, execution: execution, wantAction: "awaiting-tiebreak", wantBattle: true},
		{name: "awaiting adjudication", status: competios.ContestStatusAwaitingAdjudication, wantAction: "awaiting-adjudication"},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := TournamentPersonalState{NextAction: "awaiting-bracket"}
			err := projector.applyBracketPosition(context.Background(), binding, "competition", &competios.EntryBracketPosition{Kind: competios.EntryBracketPositionPairing, Contest: competios.Contest{ID: "contest", Status: test.status, ExecutionBinding: test.execution}}, &state)
			if test.wantErr {
				if err == nil {
					t.Fatal("invalid pairing state was projected")
				}
				return
			}
			if err != nil || state.Pairing == nil || state.NextAction != test.wantAction || (state.Pairing.Battle.Kind != "") != test.wantBattle {
				t.Fatalf("state=%+v err=%v", state, err)
			}
			if state.NextAction == "open-pairing" && state.Pairing.Battle.Kind != contract4competios.TournamentNavigationBattle {
				t.Fatal("open-pairing was emitted without a battle handoff")
			}
		})
	}
}

var _ competios.QualificationRepository = (*memoryrepo.QualificationRepository)(nil)
