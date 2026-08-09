package seriesinteraction

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

type battleEnrollmentAuthority struct{}

func (battleEnrollmentAuthority) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}

type battleTeamAuthority struct{}

func (battleTeamAuthority) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return nil
}

type battleAdjudicationAuthority struct{}

func (battleAdjudicationAuthority) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}

type battleResultAuthority struct{}

func (battleResultAuthority) AuthorizeResult(context.Context, competios.Competition, competios.Contest, competios.OrderedResult) error {
	return nil
}

type battleRulesets struct{}

func (battleRulesets) ValidateCompetition(context.Context, competios.RulesetRef) error { return nil }
func (battleRulesets) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error {
	return nil
}
func (battleRulesets) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (battleRulesets) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}

type battleScheduling struct{}

func (battleScheduling) CreateSchedulingRequest(_ context.Context, _ string, _ competios.CompetitionID, contest competios.Contest, _ time.Time, _ time.Time, _ time.Time) (string, error) {
	return "schedule-" + string(contest.ID), nil
}
func (battleScheduling) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}

type battleLauncher struct{}

func (battleLauncher) AdapterID() string { return "chess-raiders" }
func (battleLauncher) GameID() string    { return "chess-raiders" }
func (battleLauncher) LaunchContest(_ context.Context, request contract4competios.LaunchRequest) (contract4competios.LaunchOutcome, error) {
	return contract4competios.LaunchOutcome{GameInstanceID: "battle-" + string(request.ContestID)}, nil
}

type battleStartAuthority struct{}

func (battleStartAuthority) AuthorizeContestStart(context.Context, competios.Competition, competios.Contest, contract4competios.ContestStart) error {
	return nil
}

type battleQualificationAuthority struct{}

func (battleQualificationAuthority) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	command := authorization.Command
	return competios.QualificationAuthorityReservation{ID: "reservation", CommandID: command.CommandID, TargetCompetitionID: command.TargetCompetitionID, ActorUserID: command.ActorUserID}, nil
}

type battleQualificationEvidence struct{}

func (battleQualificationEvidence) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}

type battleQualificationMirror struct{}

func (battleQualificationMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	return nil
}

type battleQualificationContests struct{}

func (battleQualificationContests) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

func newBattleCompetition(t *testing.T, repository *memoryrepo.Repository, now time.Time, rounds int) (*competios.Service, *competios.Competition) {
	t.Helper()
	service, err := competios.NewService(repository, battleEnrollmentAuthority{}, battleTeamAuthority{}, battleAdjudicationAuthority{}, battleResultAuthority{}, battleRulesets{}, battleScheduling{}, battleLauncher{})
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(context.Background(), "create", competios.NewCompetitionInput{ID: "competition-private-id", Name: "Season One", OwnerSpaceID: "space-private-id", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: rounds}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2}, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	seeding := make([]competios.EntryID, 0, 1<<rounds)
	for index := 0; index < 1<<rounds; index++ {
		creator := "creator-" + string(rune('a'+index))
		if index == 0 {
			creator = "creator-private-id"
		}
		champion := "champion-" + string(rune('a'+index))
		entry := competios.Entry{ID: competios.EntryID("entry-" + creator), ParticipantID: competios.ParticipantID("party-" + creator), Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: creator}, {UserID: champion}}, Acceptance: competios.EntryAcceptance{ActorUserID: creator, ActorRole: "captain", EvidenceID: "evidence-" + creator, AcceptedAt: now}}
		if _, err := service.Enroll(context.Background(), competition.ID, "enroll-"+creator, entry, now.Add(time.Duration(index+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		seeding = append(seeding, entry.ID)
	}
	if _, err := service.LockEnrollment(context.Background(), competition.ID, "lock", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: seeding, ActorUserID: "organiser"}, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	return service, competition
}

func battleContest(t *testing.T, competition *competios.Competition, contestID competios.ContestID) competios.Contest {
	t.Helper()
	for _, stage := range competition.Stages {
		for _, contest := range stage.Contests {
			if contest.ID == contestID {
				return contest
			}
		}
	}
	t.Fatalf("contest %q not found", contestID)
	return competios.Contest{}
}

func battleEntry(t *testing.T, competition *competios.Competition, entryID competios.EntryID) competios.Entry {
	t.Helper()
	for _, entry := range competition.Entries {
		if entry.ID == entryID {
			return entry
		}
	}
	t.Fatalf("entry %q not found", entryID)
	return competios.Entry{}
}

func battleContestForEntry(t *testing.T, contests []competios.Contest, entryID competios.EntryID) competios.Contest {
	t.Helper()
	for _, contest := range contests {
		for _, slot := range contest.Slots {
			if slot.EntryID == entryID {
				return contest
			}
		}
	}
	t.Fatalf("contest for entry %q not found", entryID)
	return competios.Contest{}
}

func launchBattleContest(t *testing.T, service *competios.Service, competitionID competios.CompetitionID, contestID competios.ContestID, at time.Time) competios.Contest {
	t.Helper()
	competition, err := service.GetCompetition(context.Background(), competitionID)
	if err != nil {
		t.Fatal(err)
	}
	contest := battleContest(t, competition, contestID)
	commandSuffix := string(contest.ID)
	if _, err := service.RequestScheduling(context.Background(), competition.ID, "schedule-"+commandSuffix, contest.ID, at, at.Add(time.Hour), at.Add(30*time.Minute), at.Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConfirmSchedule(context.Background(), competition.ID, "confirm-"+commandSuffix, contest.ID, at.Add(10*time.Minute), at.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	lineups := make([]competios.LineupSnapshot, 0, len(contest.Slots))
	sides := make([]competios.SideAssignmentInput, 0, len(contest.Slots))
	for index, slot := range contest.Slots {
		entry := battleEntry(t, competition, slot.EntryID)
		lineups = append(lineups, competios.LineupSnapshot{EntryID: entry.ID, Members: append([]competios.RosterMember(nil), entry.Roster...)})
		sides = append(sides, competios.SideAssignmentInput{EntryID: entry.ID, Side: []string{"white", "black"}[index]})
	}
	if _, err := service.LockLineups(context.Background(), competition.ID, "lineups-"+commandSuffix, contest.ID, lineups, at); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LaunchContest(context.Background(), competition.ID, "launch-"+commandSuffix, contest.ID, sides, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	return battleContest(t, competition, contest.ID)
}

func completeBattleContest(t *testing.T, service *competios.Service, competitionID competios.CompetitionID, contest competios.Contest, winner competios.EntryID) {
	t.Helper()
	if contest.GameBinding == nil {
		t.Fatal("contest has no game binding")
	}
	startedAt := contest.Scheduling.ConfirmedStartAt
	start := contract4competios.ContestStart{ID: contract4competios.ContestStartID("start-" + string(contest.ID)), CompetitionID: contract4competios.CompetitionID(competitionID), ContestID: contract4competios.ContestID(contest.ID), GameAdapterID: contest.GameBinding.AdapterID, GameInstanceID: contest.GameBinding.GameInstanceID, StartedAt: startedAt}
	if _, err := (competios.ContestStartSinkAdapter{Service: service, Authorizer: battleStartAuthority{}}).SubmitContestStart(context.Background(), "start-command-"+string(contest.ID), start); err != nil {
		t.Fatal(err)
	}
	placements := make([]competios.Placement, 0, len(contest.Slots))
	placements = append(placements, competios.Placement{EntryID: winner, Rank: 1, Status: competios.PlacementStatusFinished})
	for _, slot := range contest.Slots {
		if slot.EntryID != winner {
			placements = append(placements, competios.Placement{EntryID: slot.EntryID, Rank: 2, Status: competios.PlacementStatusFinished})
		}
	}
	result := competios.OrderedResult{ID: competios.ResultID("result-" + string(contest.ID)), ContestID: contest.ID, RulesetVersion: "v1", GameAdapterID: contest.GameBinding.AdapterID, GameInstanceID: contest.GameBinding.GameInstanceID, Placements: placements, SubmittedAt: startedAt.Add(time.Minute)}
	if _, err := service.SubmitResult(context.Background(), competitionID, "result-command-"+string(contest.ID), result, startedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func bindBattleCreator(t *testing.T, repository *memoryrepo.QualificationRepository, competition *competios.Competition, binding TournamentBinding, now time.Time) {
	t.Helper()
	entry := battleEntry(t, competition, "entry-creator-private-id")
	service, err := competios.NewQualificationService(repository, battleQualificationAuthority{}, battleQualificationEvidence{}, battleQualificationMirror{}, battleQualificationContests{})
	if err != nil {
		t.Fatal(err)
	}
	recordID := series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID)
	relation, err := service.AssignQualifiedChampion(context.Background(), competios.QualificationCommand{CommandID: "qualify", RelationID: "relation", TargetCompetitionID: competition.ID, CreatorProgrammeRecordID: recordID, CreatorUserID: string(binding.CreatorID), ChampionUserID: entry.Roster[1].UserID, Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "external-evidence", ManualReason: "verified"}, RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority"}, now)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := competios.NewEventRosterSnapshot("roster", competition.ID, entry.ParticipantID, "bracket-slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}, []competios.EventRosterMember{{UserID: string(binding.CreatorID), Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: recordID}, {UserID: entry.Roster[1].UserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: relation.Relation.ID}}, now)
	if err != nil {
		t.Fatal(err)
	}
	roster.EntryID = entry.ID
	if _, err := repository.UpdateQualificationState(context.Background(), competition.ID, func(state *competios.QualificationState) error { return state.EventRosters.Lock(roster) }); err != nil {
		t.Fatal(err)
	}
}

func launchedBattleCompetition(t *testing.T, repository *memoryrepo.Repository, now time.Time) (*competios.Competition, competios.Contest) {
	t.Helper()
	service, competition := newBattleCompetition(t, repository, now, 1)
	contest := launchBattleContest(t, service, competition.ID, competition.Stages[0].Contests[0].ID, now.Add(10*time.Minute))
	competition, err := service.GetCompetition(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	return competition, contest
}

func TestBattleNavigationIssueValidateResolveAndRejectSubstitution(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	config := productionCardConfig(t, &now, authority)
	competitions := memoryrepo.New()
	competition, contest := launchedBattleCompetition(t, competitions, now)
	registry, _ := productionRegistry(t, &now, config.BindingKey, authority)
	subject, binding, bindingRef := productionBinding(t, registry, now)
	qualifications := memoryrepo.NewQualificationRepository()
	bindBattleCreator(t, qualifications, competition, binding, now)
	navigation, err := NewCompetiosTournamentBattleNavigation(config.BindingKey, config.EditionRepository, competitions, qualifications)
	if err != nil {
		t.Fatal(err)
	}
	registry.battleNavigation = navigation
	stored := StoredInteraction{BotProfileID: binding.BotProfileID, PrincipalRef: binding.Principal, TelegramUserRef: binding.Telegram, Purpose: binding.Purpose, Surface: binding.Surface, OperationRef: binding.OperationRef, BindingRef: bindingRef, ExpectedVersion: "v7", ExpiresAt: binding.ExpiresAt}
	opaqueRef, err := navigation.IssueTournamentBattleNavigation(context.Background(), binding, competition.ID, contest.ID, contest.GameBinding)
	if err != nil || strings.Contains(opaqueRef, contest.GameBinding.GameInstanceID) || strings.Contains(opaqueRef, string(contest.ID)) {
		t.Fatalf("issue opaque ref=%q err=%v", opaqueRef, err)
	}
	target := contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: binding.SeriesSlug, EditionSlug: binding.EditionSlug, OpaqueRef: opaqueRef}
	if err := registry.ValidatePersonalNavigation(context.Background(), subject, stored, target); err != nil {
		t.Fatalf("validate issued navigation: %v", err)
	}
	resolved, err := registry.ResolveTournamentBattleNavigation(context.Background(), subject, stored, target)
	if err != nil || resolved.AdapterID != "chess-raiders" || resolved.BattleID != contest.GameBinding.GameInstanceID {
		t.Fatalf("resolved=%+v err=%v", resolved, err)
	}
	forged := target
	forged.OpaqueRef = "nav1.MDEyMzQ1Njc4OWFiY2RlZg"
	if err := registry.ValidatePersonalNavigation(context.Background(), subject, stored, forged); err == nil {
		t.Fatal("syntactically valid substituted nav1 was accepted")
	}
	if _, err := registry.ResolveTournamentBattleNavigation(context.Background(), subject, stored, forged); err == nil {
		t.Fatal("substituted nav1 resolved")
	}
}

func TestProductionBattleHandoffResolvesTelegramCardThroughWebAdapter(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	config := productionCardConfig(t, &now, authority)
	competitions := memoryrepo.New()
	competition, contest := launchedBattleCompetition(t, competitions, now)
	qualifications := memoryrepo.NewQualificationRepository()
	bindBattleCreator(t, qualifications, competition, TournamentBinding{SpaceID: "space-private-id", CreatorID: "creator-private-id"}, now)
	config.CompetitionRepository = competitions
	config.QualificationRepository = qualifications
	assembled, err := NewProductionTournamentSeriesCard(config)
	if err != nil {
		t.Fatal(err)
	}
	subject := contract4competios.InteractionSubject{PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}
	card, err := assembled.Application.OpenTournamentSeriesCard(context.Background(), contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: subject, SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := config.InteractionRepository.Get(context.Background(), hashHandle(contract4competios.InteractionHandle(card.LaunchHandle)))
	if err != nil {
		t.Fatal(err)
	}
	binding, err := assembled.registry.open(stored.BindingRef)
	if err != nil {
		t.Fatal(err)
	}
	navigation := assembled.registry.battleNavigation
	ref, err := navigation.IssueTournamentBattleNavigation(context.Background(), binding, competition.ID, contest.ID, contest.GameBinding)
	if err != nil {
		t.Fatal(err)
	}
	target := contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: binding.SeriesSlug, EditionSlug: binding.EditionSlug, OpaqueRef: ref}
	resolved, err := assembled.ResolveTournamentBattleNavigation(context.Background(), ResolveTournamentBattleNavigationRequest{BotProfileID: "bot-a", Subject: subject, LaunchHandle: card.LaunchHandle, Target: target})
	if err != nil || resolved.AdapterID != contest.GameBinding.AdapterID || resolved.BattleID != contest.GameBinding.GameInstanceID {
		t.Fatalf("web handoff resolved=%+v err=%v", resolved, err)
	}
	wrongSubject := subject
	wrongSubject.PrincipalRef = "principal-b"
	if _, err := assembled.ResolveTournamentBattleNavigation(context.Background(), ResolveTournamentBattleNavigationRequest{BotProfileID: "bot-a", Subject: wrongSubject, LaunchHandle: card.LaunchHandle, Target: target}); err == nil {
		t.Fatal("web handoff accepted a substituted subject")
	}
	if _, err := config.InteractionRepository.Update(context.Background(), stored.Hash, func(value *StoredInteraction) error {
		value.RevokedAt = now.UTC()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := assembled.ResolveTournamentBattleNavigation(context.Background(), ResolveTournamentBattleNavigationRequest{BotProfileID: "bot-a", Subject: subject, LaunchHandle: card.LaunchHandle, Target: target}); err == nil {
		t.Fatal("web handoff accepted a revoked launch handle")
	}
}

func TestBattleNavigationRejectsEarlierRoundAfterCreatorAdvances(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	config := productionCardConfig(t, &now, authority)
	competitions := memoryrepo.New()
	service, competition := newBattleCompetition(t, competitions, now, 2)
	registry, _ := productionRegistry(t, &now, config.BindingKey, authority)
	subject, binding, bindingRef := productionBinding(t, registry, now)
	qualifications := memoryrepo.NewQualificationRepository()
	bindBattleCreator(t, qualifications, competition, binding, now)
	navigation, err := NewCompetiosTournamentBattleNavigation(config.BindingKey, config.EditionRepository, competitions, qualifications)
	if err != nil {
		t.Fatal(err)
	}
	registry.battleNavigation = navigation
	stored := StoredInteraction{BotProfileID: binding.BotProfileID, PrincipalRef: binding.Principal, TelegramUserRef: binding.Telegram, Purpose: binding.Purpose, Surface: binding.Surface, OperationRef: binding.OperationRef, BindingRef: bindingRef, ExpectedVersion: "v7", ExpiresAt: binding.ExpiresAt}
	creatorEntryID := competios.EntryID("entry-creator-private-id")
	first := battleContestForEntry(t, competition.Stages[0].Contests, creatorEntryID)
	first = launchBattleContest(t, service, competition.ID, first.ID, now.Add(10*time.Minute))
	oldRef, err := navigation.IssueTournamentBattleNavigation(context.Background(), binding, competition.ID, first.ID, first.GameBinding)
	if err != nil {
		t.Fatal(err)
	}
	oldTarget := contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: binding.SeriesSlug, EditionSlug: binding.EditionSlug, OpaqueRef: oldRef}
	completeBattleContest(t, service, competition.ID, first, creatorEntryID)
	if _, err := registry.ResolveTournamentBattleNavigation(context.Background(), subject, stored, oldTarget); err == nil {
		t.Fatal("completed earlier-round battle remained current while the final awaited an opponent")
	}

	competition, err = service.GetCompetition(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range competition.Stages[0].Contests {
		if other.ID == first.ID {
			continue
		}
		other = launchBattleContest(t, service, competition.ID, other.ID, now.Add(40*time.Minute))
		completeBattleContest(t, service, competition.ID, other, other.Slots[0].EntryID)
	}
	competition, err = service.GetCompetition(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	position, err := competition.CurrentEntryBracketPosition(creatorEntryID)
	if err != nil || position == nil || position.Kind != competios.EntryBracketPositionPairing || position.Contest.StageIndex != 1 || position.Contest.Status != competios.ContestStatusReady {
		t.Fatalf("current final position=%+v err=%v", position, err)
	}
	final := launchBattleContest(t, service, competition.ID, position.Contest.ID, now.Add(70*time.Minute))
	currentRef, err := navigation.IssueTournamentBattleNavigation(context.Background(), binding, competition.ID, final.ID, final.GameBinding)
	if err != nil {
		t.Fatal(err)
	}
	currentTarget := oldTarget
	currentTarget.OpaqueRef = currentRef
	resolved, err := registry.ResolveTournamentBattleNavigation(context.Background(), subject, stored, currentTarget)
	if err != nil || resolved.BattleID != final.GameBinding.GameInstanceID {
		t.Fatalf("current final target=%+v err=%v", resolved, err)
	}
	if err := registry.ValidatePersonalNavigation(context.Background(), subject, stored, oldTarget); err == nil {
		t.Fatal("earlier-round nav1 validated after the current final launched")
	}
	if _, err := registry.ResolveTournamentBattleNavigation(context.Background(), subject, stored, oldTarget); err == nil {
		t.Fatal("earlier-round nav1 resolved after the current final launched")
	}
}

// newUnlockedBattleCompetition deliberately stops before LockEnrollment so the
// production-card journey can observe the real enrolment/bracket transition.
func newUnlockedBattleCompetition(t *testing.T, repository *memoryrepo.Repository, now time.Time) (*competios.Service, *competios.Competition) {
	t.Helper()
	service, err := competios.NewService(repository, battleEnrollmentAuthority{}, battleTeamAuthority{}, battleAdjudicationAuthority{}, battleResultAuthority{}, battleRulesets{}, battleScheduling{}, battleLauncher{})
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(context.Background(), "create", competios.NewCompetitionInput{ID: "competition-private-id", Name: "Season One", OwnerSpaceID: "space-private-id", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2}, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 2; index++ {
		creator := "creator-" + string(rune('a'+index))
		if index == 0 {
			creator = "creator-private-id"
		}
		champion := "champion-" + string(rune('a'+index))
		entry := competios.Entry{ID: competios.EntryID("entry-" + creator), ParticipantID: competios.ParticipantID("party-" + creator), Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: creator}, {UserID: champion}}, Acceptance: competios.EntryAcceptance{ActorUserID: creator, ActorRole: "captain", EvidenceID: "evidence-" + creator, AcceptedAt: now}}
		if _, err := service.Enroll(context.Background(), competition.ID, "enroll-"+creator, entry, now.Add(time.Duration(index+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	competition, err = service.GetCompetition(context.Background(), competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	return service, competition
}

func refreshCallbackFromCard(t *testing.T, card contract4competios.TournamentSeriesCard) contract4competios.InteractionCallback {
	t.Helper()
	for _, action := range card.Actions {
		if action.Kind == contract4competios.TournamentSeriesCardActionRefresh && action.Callback != nil {
			return *action.Callback
		}
	}
	t.Fatalf("card has no refresh callback: %+v", card)
	return contract4competios.InteractionCallback{}
}

func battleTargetFromCard(t *testing.T, card contract4competios.TournamentSeriesCard) contract4competios.TournamentNavigationTarget {
	t.Helper()
	for _, action := range card.Actions {
		if action.Kind == contract4competios.TournamentSeriesCardActionOpenBattle && action.Handoff != nil {
			return action.Handoff.Target
		}
	}
	t.Fatalf("card has no battle handoff: %+v", card)
	return contract4competios.TournamentNavigationTarget{}
}

func assertStaleCardCallback(t *testing.T, assembled *ProductionTournamentCard, request contract4competios.OpenTournamentSeriesCardRequest, callback contract4competios.InteractionCallback, wantAction string) {
	t.Helper()
	outcome, err := assembled.service.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Surface: request.Surface, Callback: callback})
	if err != nil || outcome.Status != contract4competios.InteractionOutcomeStale || outcome.Projection == nil || outcome.Projection.NextAction != wantAction {
		t.Fatalf("stale callback outcome=%+v err=%v want next action %q", outcome, err, wantAction)
	}
}

func refreshJourneyCard(t *testing.T, assembled *ProductionTournamentCard, request contract4competios.OpenTournamentSeriesCardRequest, handle contract4competios.TournamentLaunchHandle, wantAction string) contract4competios.TournamentSeriesCard {
	t.Helper()
	card, err := assembled.Application.RefreshTournamentSeriesCard(context.Background(), contract4competios.RefreshTournamentSeriesCardRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, LaunchHandle: handle, Surface: request.Surface})
	if err != nil || card.Personal == nil || card.Personal.NextAction != wantAction {
		t.Fatalf("fresh card=%+v err=%v want next action %q", card, err, wantAction)
	}
	return card
}

func TestProductionTournamentCardRejectsEveryStaleSourceCallbackAcrossRealBattleJourney(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	configured := productionCardConfig(t, &now, authority)
	competitions := memoryrepo.New()
	service, competition := newUnlockedBattleCompetition(t, competitions, now)
	qualifications := memoryrepo.NewQualificationRepository()
	configured.CompetitionRepository = competitions
	configured.QualificationRepository = qualifications
	// Exercise the production defaults: a creator is resolved only from the
	// bound Series application, and personal state/navigation come from the
	// real Competios repositories below.
	configured.Creators = nil
	configured.PersonalState = nil
	if _, err := configured.SeriesRepository.Update(ctx, "space-private-id", func(aggregate *series.Series) error {
		application := aggregate.Applications["creator-private-id"]
		commitment := application.Commitments["edition-private-id"]
		commitment.State = series.CommitmentConfirmed
		commitment.History = append(commitment.History,
			series.CommitmentFact{CommandID: "accept-journey", ActorID: "creator-private-id", From: series.CommitmentInvited, To: series.CommitmentAccepted, At: now.Add(time.Minute)},
			series.CommitmentFact{CommandID: "confirm-journey", ActorID: "organiser", From: series.CommitmentAccepted, To: series.CommitmentConfirmed, At: now.Add(2 * time.Minute)},
		)
		application.Commitments["edition-private-id"] = commitment
		aggregate.Applications["creator-private-id"] = application
		aggregate.Version++
		return nil
	}); err != nil {
		t.Fatalf("prepare valid confirmed commitment: %v", err)
	}
	assembled, err := NewProductionTournamentSeriesCard(configured)
	if err != nil {
		t.Fatal(err)
	}
	request := contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: contract4competios.InteractionSubject{PrincipalRef: "creator-private-id", TelegramUserRef: "telegram-a"}, SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram}
	card, err := assembled.Application.OpenTournamentSeriesCard(ctx, request)
	if err != nil || card.Personal == nil || card.Personal.NextAction != "open-qualifier" {
		t.Fatalf("initial safe card=%+v err=%v", card, err)
	}

	creatorEntry := battleEntry(t, competition, "entry-creator-private-id")
	recordID := series.CreatorProgrammeRecordID("space-private-id", "creator-private-id")
	qualificationService, err := competios.NewQualificationService(qualifications, battleQualificationAuthority{}, battleQualificationEvidence{}, battleQualificationMirror{}, battleQualificationContests{})
	if err != nil {
		t.Fatal(err)
	}
	prior := refreshCallbackFromCard(t, card)
	relation, err := qualificationService.AssignQualifiedChampion(ctx, competios.QualificationCommand{CommandID: "qualify-journey", RelationID: "relation-journey", TargetCompetitionID: competition.ID, CreatorProgrammeRecordID: recordID, CreatorUserID: "creator-private-id", ChampionUserID: creatorEntry.Roster[1].UserID, Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "journey-evidence", ManualReason: "verified"}, RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority"}, now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("assign real qualification: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "awaiting-roster")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "awaiting-roster")

	roster, err := competios.NewEventRosterSnapshot("roster-journey", competition.ID, creatorEntry.ParticipantID, "bracket-slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}, []competios.EventRosterMember{{UserID: "creator-private-id", Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: recordID}, {UserID: creatorEntry.Roster[1].UserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: relation.Relation.ID}}, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	roster.EntryID = creatorEntry.ID
	prior = refreshCallbackFromCard(t, card)
	if _, err := qualifications.UpdateQualificationState(ctx, competition.ID, func(state *competios.QualificationState) error { return state.EventRosters.Lock(roster) }); err != nil {
		t.Fatalf("lock exact roster/entry: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "awaiting-bracket")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "awaiting-bracket")

	prior = refreshCallbackFromCard(t, card)
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock-journey", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-creator-private-id", "entry-creator-b"}, ActorUserID: "organiser"}, now.Add(5*time.Minute)); err != nil {
		t.Fatalf("lock real bracket: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "awaiting-battle")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "awaiting-battle")

	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := competition.Stages[0].Contests[0]
	prior = refreshCallbackFromCard(t, card)
	if _, err := service.RequestScheduling(ctx, competition.ID, "schedule-journey", contest.ID, now.Add(10*time.Minute), now.Add(11*time.Minute), now.Add(10*time.Minute+30*time.Second), now.Add(6*time.Minute)); err != nil {
		t.Fatalf("schedule contest: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "awaiting-battle")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "awaiting-battle")

	prior = refreshCallbackFromCard(t, card)
	if _, err := service.ConfirmSchedule(ctx, competition.ID, "confirm-journey", contest.ID, now.Add(10*time.Minute), now.Add(7*time.Minute)); err != nil {
		t.Fatalf("confirm contest schedule: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "awaiting-battle")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "awaiting-battle")

	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest = battleContest(t, competition, contest.ID)
	lineups := make([]competios.LineupSnapshot, 0, len(contest.Slots))
	sides := make([]competios.SideAssignmentInput, 0, len(contest.Slots))
	for index, slot := range contest.Slots {
		entry := battleEntry(t, competition, slot.EntryID)
		lineups = append(lineups, competios.LineupSnapshot{EntryID: entry.ID, Members: append([]competios.RosterMember(nil), entry.Roster...)})
		sides = append(sides, competios.SideAssignmentInput{EntryID: entry.ID, Side: []string{"white", "black"}[index]})
	}
	prior = refreshCallbackFromCard(t, card)
	if _, err := service.LockLineups(ctx, competition.ID, "lineups-journey", contest.ID, lineups, now.Add(8*time.Minute)); err != nil {
		t.Fatalf("lock real lineups: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "awaiting-battle")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "awaiting-battle")

	prior = refreshCallbackFromCard(t, card)
	if _, err := service.LaunchContest(ctx, competition.ID, "launch-journey", contest.ID, sides, now.Add(9*time.Minute)); err != nil {
		t.Fatalf("launch contest: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "open-pairing")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "open-pairing")
	battleTarget := battleTargetFromCard(t, card)
	if _, err := assembled.ResolveTournamentBattleNavigation(ctx, ResolveTournamentBattleNavigationRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, LaunchHandle: card.LaunchHandle, Target: battleTarget}); err != nil {
		t.Fatalf("current issued nav1 did not resolve: %v", err)
	}

	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest = battleContest(t, competition, contest.ID)
	prior = refreshCallbackFromCard(t, card)
	start := contract4competios.ContestStart{ID: "start-journey", CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID), GameAdapterID: contest.GameBinding.AdapterID, GameInstanceID: contest.GameBinding.GameInstanceID, StartedAt: contest.Scheduling.ConfirmedStartAt}
	if _, err := (competios.ContestStartSinkAdapter{Service: service, Authorizer: battleStartAuthority{}}).SubmitContestStart(ctx, "start-command-journey", start); err != nil {
		t.Fatalf("start launched contest: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "open-pairing")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "open-pairing")

	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest = battleContest(t, competition, contest.ID)
	prior = refreshCallbackFromCard(t, card)
	result := competios.OrderedResult{ID: "result-journey", ContestID: contest.ID, RulesetVersion: "v1", GameAdapterID: contest.GameBinding.AdapterID, GameInstanceID: contest.GameBinding.GameInstanceID, Placements: []competios.Placement{{EntryID: creatorEntry.ID, Rank: 1, Status: competios.PlacementStatusFinished}, {EntryID: contest.Slots[1].EntryID, Rank: 2, Status: competios.PlacementStatusFinished}}, SubmittedAt: contest.Scheduling.ConfirmedStartAt.Add(time.Minute)}
	if contest.Slots[0].EntryID != creatorEntry.ID {
		result.Placements[0].EntryID, result.Placements[1].EntryID = result.Placements[1].EntryID, result.Placements[0].EntryID
	}
	if _, err := service.SubmitResult(ctx, competition.ID, "result-command-journey", result, result.SubmittedAt); err != nil {
		t.Fatalf("submit terminal result: %v", err)
	}
	assertStaleCardCallback(t, assembled, request, prior, "open-history")
	card = refreshJourneyCard(t, assembled, request, card.LaunchHandle, "open-history")
	if card.Personal.Completion == nil || card.Personal.Completion.State != "champion" {
		t.Fatalf("terminal card did not project champion completion: %+v", card.Personal)
	}
	if _, err := assembled.ResolveTournamentBattleNavigation(ctx, ResolveTournamentBattleNavigationRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, LaunchHandle: card.LaunchHandle, Target: battleTarget}); err == nil {
		t.Fatal("completed battle nav1 remained valid")
	}
}
