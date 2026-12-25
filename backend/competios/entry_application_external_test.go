package competios_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type individualAuthority struct {
	mu         sync.Mutex
	identities map[contract4competios.ActorID]competios.IndividualEnrollmentIdentity
	err        error
	calls      int
}

type updateCountingRepository struct {
	competios.Repository
	mu      sync.Mutex
	updates int
}

func (r *updateCountingRepository) Update(
	ctx context.Context,
	competitionID competios.CompetitionID,
	update func(*competios.Competition) error,
) (*competios.Competition, error) {
	r.mu.Lock()
	r.updates++
	r.mu.Unlock()
	return r.Repository.Update(ctx, competitionID, update)
}

func (a *individualAuthority) ResolveIndividualEnrollmentIdentity(
	_ context.Context,
	caller contract4competios.CallerContext,
) (competios.IndividualEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.err != nil {
		return competios.IndividualEnrollmentIdentity{}, a.err
	}
	identity, exists := a.identities[caller.Principal.ActorID]
	if !exists {
		return competios.IndividualEnrollmentIdentity{}, errors.New("unknown actor")
	}
	return identity, nil
}

func (a *individualAuthority) ReserveIndividualEnrollmentIdentity(
	_ context.Context,
	caller contract4competios.CallerContext,
	request competios.EnrollmentAuthorityReservationRequest,
) (competios.ReservedIndividualEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.err != nil {
		return competios.ReservedIndividualEnrollmentIdentity{}, a.err
	}
	identity, exists := a.identities[caller.Principal.ActorID]
	if !exists {
		return competios.ReservedIndividualEnrollmentIdentity{},
			errors.New("unknown actor")
	}
	return competios.ReservedIndividualEnrollmentIdentity{
		IndividualEnrollmentIdentity: identity,
		Reservation: managedExternalReservation(
			request,
			identity.UserID,
			"self",
			identity.EvidenceID,
			competios.EnrollmentAuthorityIndividualSelf,
			identity.UserID,
		),
	}, nil
}

func newIndividualEnrollmentApplication(
	t *testing.T,
	visibility competios.Visibility,
) (
	*competios.IndividualEnrollmentApplicationService,
	*memoryrepo.Repository,
	*individualAuthority,
	*competios.Competition,
) {
	t.Helper()
	repository := memoryrepo.New()
	competition, err := competios.NewCompetitionFromDraftSubmission(
		competios.NewCompetitionInput{
			ID:               "m4a-cup",
			Name:             "Friendly knockout",
			OwnerSpaceID:     "organiser-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  competios.ParticipantKindPerson,
			Visibility:       visibility,
			EnrollmentPolicy: competios.EnrollmentPolicyOpen,
			Format: competios.Format{
				Kind:           competios.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			CreatedAt: time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC),
		},
		"submit-m4a-cup",
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Create(context.Background(), competition); err != nil {
		t.Fatal(err)
	}
	authority := &individualAuthority{
		identities: make(map[contract4competios.ActorID]competios.IndividualEnrollmentIdentity),
	}
	for index := 1; index <= 5; index++ {
		actorID := contract4competios.ActorID(fmt.Sprintf("actor-%d", index))
		authority.identities[actorID] = competios.IndividualEnrollmentIdentity{
			UserID:     fmt.Sprintf("user-%d", index),
			EvidenceID: fmt.Sprintf("account-session-%d", index),
		}
	}
	now := time.Date(2026, 7, 29, 13, 0, 0, 0, time.UTC)
	service, err := competios.NewIndividualEnrollmentApplicationService(
		repository,
		authority,
		func() time.Time {
			now = now.Add(time.Minute)
			return now
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return service, repository, authority, competition
}

func individualCaller(index int) contract4competios.CallerContext {
	return contract4competios.CallerContext{
		Principal: contract4competios.NewAuthenticatedPrincipal(
			contract4competios.ActorID(fmt.Sprintf("actor-%d", index)),
		),
	}
}

func requestIndividualEntry(
	t *testing.T,
	service *competios.IndividualEnrollmentApplicationService,
	competitionID contract4competios.CompetitionID,
	index int,
	version contract4competios.AggregateVersion,
) contract4competios.EntryOutcome {
	t.Helper()
	outcome, err := service.RequestEntry(
		context.Background(),
		contract4competios.RequestEntryCommand{
			EntryCommandBase: contract4competios.EntryCommandBase{
				Caller:        individualCaller(index),
				CompetitionID: competitionID,
				EntryID: contract4competios.EntryID(
					fmt.Sprintf("entry-%d", index),
				),
				Metadata: contract4competios.CommandMetadata{
					CommandID: contract4competios.CommandID(
						fmt.Sprintf("request-entry-%d", index),
					),
					ExpectedAggregateVersion: version,
				},
			},
			Participant: contract4competios.ParticipantReference{
				Kind:   contract4competios.ParticipantIndividual,
				UserID: contract4competios.UserID(fmt.Sprintf("user-%d", index)),
			},
		},
	)
	if err != nil {
		t.Fatalf("request entry %d: %v", index, err)
	}
	return outcome
}

func TestIndividualEnrollmentApplicationRedactsPublicAndSelfProjections(t *testing.T) {
	t.Parallel()
	service, repository, authority, competition := newIndividualEnrollmentApplication(
		t,
		competios.VisibilityPublic,
	)
	ctx := context.Background()
	public, err := service.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
		Caller: contract4competios.CallerContext{
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		CompetitionID: contract4competios.CompetitionID(competition.ID),
		Purpose:       contract4competios.ProjectionPurposePublic,
	})
	if err != nil ||
		public.AggregateVersion != "v1" ||
		public.Capacity != 2 ||
		public.EnrolledCount != 0 ||
		len(public.Entries) != 0 ||
		public.Waitlist != nil {
		t.Fatalf("initial public projection = %#v, %v", public, err)
	}

	first := requestIndividualEntry(
		t,
		service,
		public.CompetitionID,
		1,
		public.AggregateVersion,
	)
	if first.Entry.State != contract4competios.EntryEnrolled ||
		first.Entry.Participant.ParticipantID != "user-1" ||
		len(first.Entry.History) != 1 ||
		len(first.Entry.AvailableActions) != 1 ||
		first.Entry.AvailableActions[0] != "withdraw-entry" {
		t.Fatalf("first entry outcome = %#v", first)
	}
	self, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        individualCaller(1),
		CompetitionID: public.CompetitionID,
		EntryID:       first.Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposeParticipant,
	})
	if err != nil || self.EntryID != first.Entry.EntryID ||
		len(self.History) != 1 {
		t.Fatalf("self projection = %#v, %v", self, err)
	}
	if _, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        individualCaller(2),
		CompetitionID: public.CompetitionID,
		EntryID:       first.Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposeParticipant,
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("other participant read = %v, want not found", err)
	}

	after, err := service.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
		Caller: contract4competios.CallerContext{
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		CompetitionID: public.CompetitionID,
		Purpose:       contract4competios.ProjectionPurposePublic,
	})
	if err != nil || after.EnrolledCount != 1 ||
		len(after.Entries) != 0 || after.Waitlist != nil {
		t.Fatalf("redacted public projection = %#v, %v", after, err)
	}

	beforeStored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.RequestEntry(ctx, contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(2),
			CompetitionID: public.CompetitionID,
			EntryID:       "forged-entry",
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "forged-participant",
				ExpectedAggregateVersion: after.AggregateVersion,
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:   contract4competios.ParticipantIndividual,
			UserID: "user-1",
		},
	})
	if !errors.Is(err, contract4competios.ErrInvalidTransition) {
		t.Fatalf("forged participant error = %v", err)
	}
	afterStored, err := repository.Get(ctx, competition.ID)
	if err != nil || afterStored.Version != beforeStored.Version ||
		len(afterStored.Entries) != len(beforeStored.Entries) {
		t.Fatalf("forged request mutated aggregate = %#v, %v", afterStored, err)
	}

	authority.mu.Lock()
	authority.err = errors.New("authority revoked")
	authority.mu.Unlock()
	if _, err := service.RequestEntry(ctx, contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(1),
			CompetitionID: public.CompetitionID,
			EntryID:       first.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "request-entry-1",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:   contract4competios.ParticipantIndividual,
			UserID: "user-1",
		},
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("replay after authority loss = %v, want not found", err)
	}
}

func TestIndividualEnrollmentApplicationWithdrawsPromotesAndReplays(t *testing.T) {
	t.Parallel()
	service, repository, _, competition := newIndividualEnrollmentApplication(
		t,
		competios.VisibilityPublic,
	)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	first := requestIndividualEntry(t, service, competitionID, 1, "v1")
	second := requestIndividualEntry(
		t,
		service,
		competitionID,
		2,
		first.Entry.AggregateVersion,
	)
	third := requestIndividualEntry(
		t,
		service,
		competitionID,
		3,
		second.Entry.AggregateVersion,
	)
	if third.Entry.State != contract4competios.EntryWaitlisted ||
		third.Entry.WaitlistPosition != 1 {
		t.Fatalf("third entry = %#v, want first waitlisted", third.Entry)
	}

	withdrawCommand := contract4competios.WithdrawEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(1),
			CompetitionID: competitionID,
			EntryID:       first.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "withdraw-entry-1",
				ExpectedAggregateVersion: third.Entry.AggregateVersion,
			},
		},
	}
	withdrawn, err := service.WithdrawEntry(ctx, withdrawCommand)
	if err != nil ||
		withdrawn.Entry.State != contract4competios.EntryWithdrawn ||
		len(withdrawn.Entry.AvailableActions) != 0 {
		t.Fatalf("withdrawn = %#v, %v", withdrawn, err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || len(stored.Withdrawals) != 1 {
		t.Fatalf("stored withdrawal = %#v, %v", stored, err)
	}
	withdrawalCommand := stored.ProcessedCommands["withdraw-entry-1"]
	var withdrawalOutcome struct {
		Entry struct {
			History []struct {
				ActorUserID         string `json:"actorUserID"`
				AuthorityEvidenceID string `json:"authorityEvidenceID"`
			} `json:"history"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(withdrawalCommand.Outcome, &withdrawalOutcome); err != nil ||
		len(withdrawalOutcome.Entry.History) != 2 ||
		withdrawalOutcome.Entry.History[1].ActorUserID != "user-1" ||
		withdrawalOutcome.Entry.History[1].AuthorityEvidenceID !=
			"account-session-1" {
		t.Fatalf("withdrawal authority audit = %#v, %v", withdrawalOutcome, err)
	}
	promoted, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        individualCaller(3),
		CompetitionID: competitionID,
		EntryID:       third.Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposeParticipant,
	})
	if err != nil || promoted.State != contract4competios.EntryEnrolled ||
		promoted.WaitlistPosition != 0 || len(promoted.History) != 2 {
		t.Fatalf("promoted = %#v, %v", promoted, err)
	}
	public, err := service.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
		Caller: contract4competios.CallerContext{
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		CompetitionID: competitionID,
		Purpose:       contract4competios.ProjectionPurposePublic,
	})
	if err != nil || public.EnrolledCount != 2 || public.WaitlistedCount != 0 {
		t.Fatalf("public counts after promotion = %#v, %v", public, err)
	}

	replayed, err := service.WithdrawEntry(ctx, withdrawCommand)
	if err != nil || !replayed.Replayed ||
		replayed.Entry.AggregateVersion != withdrawn.Entry.AggregateVersion ||
		replayed.Entry.State != contract4competios.EntryWithdrawn {
		t.Fatalf("withdraw replay = %#v, %v", replayed, err)
	}
	stale := contract4competios.WithdrawEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(2),
			CompetitionID: competitionID,
			EntryID:       second.Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "withdraw-stale",
				ExpectedAggregateVersion: third.Entry.AggregateVersion,
			},
		},
	}
	_, err = service.WithdrawEntry(ctx, stale)
	var staleError *contract4competios.StaleVersionError
	if !errors.As(err, &staleError) ||
		staleError.CurrentAggregateVersion != public.AggregateVersion {
		t.Fatalf("stale withdrawal = %#v, %v", staleError, err)
	}
	stale.Caller = individualCaller(4)
	stale.Metadata.CommandID = "withdraw-other-entry"
	stale.Metadata.ExpectedAggregateVersion = public.AggregateVersion
	if _, err := service.WithdrawEntry(ctx, stale); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("other participant withdrawal = %v, want not found", err)
	}
}

func TestIndividualEnrollmentApplicationHidesUnlistedAndUnsupportedPurposes(t *testing.T) {
	t.Parallel()
	service, repository, authority, competition := newIndividualEnrollmentApplication(
		t,
		competios.VisibilityUnlisted,
	)
	ctx := context.Background()
	competitionID := contract4competios.CompetitionID(competition.ID)
	if _, err := service.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
		Caller: contract4competios.CallerContext{
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		CompetitionID: competitionID,
		Purpose:       contract4competios.ProjectionPurposePublic,
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unlisted public read = %v, want not found", err)
	}
	if _, err := service.RequestEntry(ctx, contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(1),
			CompetitionID: competitionID,
			EntryID:       "unlisted-entry",
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "request-unlisted",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:   contract4competios.ParticipantIndividual,
			UserID: "user-1",
		},
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unlisted entry request = %v, want not found", err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Version != 1 || len(stored.Entries) != 0 {
		t.Fatalf("unlisted request mutated aggregate = %#v, %v", stored, err)
	}
	if _, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        individualCaller(1),
		CompetitionID: competitionID,
		EntryID:       "unlisted-entry",
		Purpose:       contract4competios.ProjectionPurposeOrganiser,
	}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("unsupported purpose = %v, want not found", err)
	}
	authority.mu.Lock()
	calls := authority.calls
	authority.mu.Unlock()
	if calls < 2 {
		t.Fatalf("protected requests resolved authority %d times, want at least 2", calls)
	}
}

func TestIndividualEnrollmentApplicationReplayUsesReadOnlyPreflight(t *testing.T) {
	t.Parallel()
	_, repository, authority, competition := newIndividualEnrollmentApplication(
		t,
		competios.VisibilityPublic,
	)
	tracking := &updateCountingRepository{Repository: repository}
	service, err := competios.NewIndividualEnrollmentApplicationService(
		tracking,
		authority,
		func() time.Time {
			return time.Date(2026, 7, 29, 14, 0, 0, 0, time.UTC)
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	command := contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(1),
			CompetitionID: contract4competios.CompetitionID(competition.ID),
			EntryID:       "read-only-replay-entry",
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "read-only-replay",
				ExpectedAggregateVersion: "v1",
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:   contract4competios.ParticipantIndividual,
			UserID: "user-1",
		},
	}
	first, err := service.RequestEntry(context.Background(), command)
	if err != nil || first.Replayed {
		t.Fatalf("first request = %#v, %v", first, err)
	}
	authority.mu.Lock()
	rotated := authority.identities["actor-1"]
	rotated.EvidenceID = "rotated-account-session-1"
	authority.identities["actor-1"] = rotated
	authority.mu.Unlock()
	replayed, err := service.RequestEntry(context.Background(), command)
	if err != nil || !replayed.Replayed {
		t.Fatalf("replayed request = %#v, %v", replayed, err)
	}
	tracking.mu.Lock()
	updates := tracking.updates
	tracking.mu.Unlock()
	if updates != 1 {
		t.Fatalf("repository updates = %d, want one initial mutation only", updates)
	}
	stored, err := repository.Get(context.Background(), competition.ID)
	if err != nil ||
		stored.Entries[0].Acceptance.EvidenceID != "account-session-1" {
		t.Fatalf("stored replay authority = %#v, %v", stored, err)
	}
	conflict := command
	conflict.EntryID = "conflicting-entry"
	if _, err := service.RequestEntry(
		context.Background(),
		conflict,
	); !errors.Is(err, contract4competios.ErrCommandConflict) {
		t.Fatalf("read-only command conflict = %v", err)
	}
	tracking.mu.Lock()
	updates = tracking.updates
	tracking.mu.Unlock()
	if updates != 1 {
		t.Fatalf("conflict repository updates = %d, want one", updates)
	}
}
