package competiostest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type individualEnrollmentAuthority struct {
	mu     sync.Mutex
	denied map[contract4competios.ActorID]bool
}

func (a *individualEnrollmentAuthority) ResolveIndividualEnrollmentIdentity(
	_ context.Context,
	caller contract4competios.CallerContext,
) (competios.IndividualEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if caller.Principal.Kind != contract4competios.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		a.denied[caller.Principal.ActorID] {
		return competios.IndividualEnrollmentIdentity{}, errors.New("unauthorised")
	}
	return competios.IndividualEnrollmentIdentity{
		UserID:     "user-" + string(caller.Principal.ActorID),
		EvidenceID: "authority-" + string(caller.Principal.ActorID),
	}, nil
}

func (a *individualEnrollmentAuthority) deny(actorID contract4competios.ActorID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.denied[actorID] = true
}

// CheckIndividualEnrollmentApplication proves the M4a application contract
// against a real repository implementation, including persisted replay,
// waitlist promotion and concurrent optimistic updates.
func CheckIndividualEnrollmentApplication(factory RepositoryFactory) []error {
	return runChecks(factory, checkIndividualEnrollmentApplication)
}

func checkIndividualEnrollmentApplication(repository competios.Repository) []error {
	ctx := context.Background()
	competition := must(competios.NewCompetitionFromDraftSubmission(
		competios.NewCompetitionInput{
			ID:               "individual-enrollment-contract",
			Name:             "Individual enrolment contract",
			OwnerSpaceID:     "organiser-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  competios.ParticipantKindPerson,
			Visibility:       competios.VisibilityPublic,
			EnrollmentPolicy: competios.EnrollmentPolicyOpen,
			Format: competios.Format{
				Kind:           competios.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			ExecutionPolicy: competios.ExecutionPolicy{
				Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
				ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
			},
			CreatedAt: testTime,
		},
		"individual-enrollment-submit",
	))
	if err := repository.Create(ctx, competition); err != nil {
		return []error{fmt.Errorf("create individual competition: %w", err)}
	}
	var clockMu sync.Mutex
	now := testTime
	authority := &individualEnrollmentAuthority{
		denied: make(map[contract4competios.ActorID]bool),
	}
	service := must(competios.NewIndividualEnrollmentApplicationService(
		repository,
		authority,
		func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			now = now.Add(time.Minute)
			return now
		},
	))
	var violations []error
	version := contract4competios.AggregateVersion("v1")
	outcomes := make([]contract4competios.EntryOutcome, 3)
	for index, placement := range []contract4competios.EntryState{
		contract4competios.EntryEnrolled, contract4competios.EntryEnrolled, contract4competios.EntryWaitlisted,
	} {
		outcome, err := service.RequestEntry(ctx, individualRequest(competition.ID, index+1, version))
		if err != nil || outcome.Entry.State != placement {
			return append(violations, fmt.Errorf("request individual entry %d = (%+v, %w), want %s", index+1, outcome, err, placement))
		}
		outcomes[index] = outcome
		version = outcome.Entry.AggregateVersion
	}
	withdrawCommand := contract4competios.WithdrawEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(1),
			CompetitionID: contract4competios.CompetitionID(competition.ID),
			EntryID:       outcomes[0].Entry.EntryID,
			Metadata: contract4competios.CommandMetadata{
				CommandID:                "withdraw-individual-1",
				ExpectedAggregateVersion: version,
			},
		},
	}
	withdrawn, err := service.WithdrawEntry(ctx, withdrawCommand)
	if err != nil {
		return append(violations, fmt.Errorf("withdraw individual entry: %w", err))
	}
	version = withdrawn.Entry.AggregateVersion
	promoted, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
		Caller:        individualCaller(3),
		CompetitionID: contract4competios.CompetitionID(competition.ID),
		EntryID:       outcomes[2].Entry.EntryID,
		Purpose:       contract4competios.ProjectionPurposeParticipant,
	})
	if err != nil ||
		promoted.State != contract4competios.EntryEnrolled ||
		len(promoted.History) != 2 {
		violations = append(
			violations,
			fmt.Errorf("promoted individual projection = %+v, %v", promoted, err),
		)
	}
	replayed, err := service.WithdrawEntry(ctx, withdrawCommand)
	if err != nil || !replayed.Replayed ||
		replayed.Entry.AggregateVersion != withdrawn.Entry.AggregateVersion {
		violations = append(
			violations,
			fmt.Errorf("withdraw replay = %+v, %v", replayed, err),
		)
	}
	authority.deny("1")
	violations = append(violations, checkRefusals([]refusal{
		{"withdraw replay after authority loss", contract4competios.ErrNotFound, func() error {
			_, err := service.WithdrawEntry(ctx, withdrawCommand)
			return err
		}},
	})...)

	concurrent := []contract4competios.RequestEntryCommand{
		individualRequest(competition.ID, 4, version),
		individualRequest(competition.ID, 5, version),
	}
	violations = append(violations, checkRace("concurrent individual requests", 1, contract4competios.ErrStaleVersion,
		race(len(concurrent), func(contender int) error {
			_, err := service.RequestEntry(ctx, concurrent[contender])
			return err
		}))...)
	public, publicErr := service.GetCompetition(
		ctx,
		contract4competios.GetCompetitionRequest{
			Caller: contract4competios.CallerContext{
				Principal: contract4competios.NewAnonymousPrincipal(),
			},
			CompetitionID: contract4competios.CompetitionID(competition.ID),
			Purpose:       contract4competios.ProjectionPurposePublic,
		},
	)
	if publicErr != nil ||
		public.EnrolledCount != 2 ||
		public.WaitlistedCount != 1 ||
		len(public.Entries) != 0 ||
		public.Waitlist != nil {
		violations = append(
			violations,
			fmt.Errorf("redacted public lifecycle = %+v, %v", public, publicErr),
		)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil || stored.Version != 6 ||
		len(stored.Entries) != 2 ||
		len(stored.Waitlist) != 1 ||
		stored.Validate() != nil {
		violations = append(
			violations,
			fmt.Errorf("stored individual lifecycle = %+v, %v", stored, err),
		)
	}
	return violations
}

func individualCaller(index int) contract4competios.CallerContext {
	return contract4competios.CallerContext{
		Principal: contract4competios.NewAuthenticatedPrincipal(
			contract4competios.ActorID(fmt.Sprintf("%d", index)),
		),
	}
}

func individualRequest(
	competitionID competios.CompetitionID,
	index int,
	version contract4competios.AggregateVersion,
) contract4competios.RequestEntryCommand {
	return contract4competios.RequestEntryCommand{
		EntryCommandBase: contract4competios.EntryCommandBase{
			Caller:        individualCaller(index),
			CompetitionID: contract4competios.CompetitionID(competitionID),
			EntryID:       contract4competios.EntryID(fmt.Sprintf("entry-%d", index)),
			Metadata: contract4competios.CommandMetadata{
				CommandID: contract4competios.CommandID(
					fmt.Sprintf("request-individual-%d", index),
				),
				ExpectedAggregateVersion: version,
			},
		},
		Participant: contract4competios.ParticipantReference{
			Kind:   contract4competios.ParticipantIndividual,
			UserID: contract4competios.UserID(fmt.Sprintf("user-%d", index)),
		},
	}
}
