package matchupstest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
)

type individualEnrollmentAuthority struct {
	mu     sync.Mutex
	denied map[matchupscontract.ActorID]bool
}

func (a *individualEnrollmentAuthority) ResolveIndividualEnrollmentIdentity(
	_ context.Context,
	caller matchupscontract.CallerContext,
) (matchups.IndividualEnrollmentIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if caller.Principal.Kind != matchupscontract.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		a.denied[caller.Principal.ActorID] {
		return matchups.IndividualEnrollmentIdentity{}, errors.New("unauthorised")
	}
	return matchups.IndividualEnrollmentIdentity{
		UserID:     "user-" + string(caller.Principal.ActorID),
		EvidenceID: "authority-" + string(caller.Principal.ActorID),
	}, nil
}

func (a *individualEnrollmentAuthority) deny(actorID matchupscontract.ActorID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.denied[actorID] = true
}

// CheckIndividualEnrollmentApplication proves the M4a application contract
// against a real repository implementation, including persisted replay,
// waitlist promotion and concurrent optimistic updates.
func CheckIndividualEnrollmentApplication(factory RepositoryFactory) []error {
	ctx := context.Background()
	repository := factory()
	competition, err := matchups.NewCompetitionFromDraftSubmission(
		matchups.NewCompetitionInput{
			ID:               "individual-enrollment-contract",
			Name:             "Individual enrolment contract",
			OwnerSpaceID:     "organiser-space",
			GameID:           "chess-raiders",
			RulesetVersion:   "v1",
			ParticipantKind:  matchups.ParticipantKindIndividual,
			Visibility:       matchups.VisibilityPublic,
			EnrollmentPolicy: matchups.EnrollmentPolicyOpen,
			Format: matchups.Format{
				Kind:           matchups.FormatKindFixedKnockout,
				KnockoutRounds: 1,
			},
			CreatedAt: testTime,
		},
		"individual-enrollment-submit",
	)
	if err != nil {
		return []error{fmt.Errorf("construct individual competition: %w", err)}
	}
	if err := repository.Create(ctx, competition); err != nil {
		return []error{fmt.Errorf("create individual competition: %w", err)}
	}
	var clockMu sync.Mutex
	now := testTime
	authority := &individualEnrollmentAuthority{
		denied: make(map[matchupscontract.ActorID]bool),
	}
	service, err := matchups.NewIndividualEnrollmentApplicationService(
		repository,
		authority,
		func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			now = now.Add(time.Minute)
			return now
		},
	)
	if err != nil {
		return []error{fmt.Errorf("construct individual application: %w", err)}
	}
	var violations []error
	version := matchupscontract.AggregateVersion("v1")
	outcomes := make([]matchupscontract.EntryOutcome, 3)
	for index := range outcomes {
		outcome, requestErr := service.RequestEntry(
			ctx,
			individualRequest(
				competition.ID,
				index+1,
				version,
			),
		)
		if requestErr != nil {
			return append(
				violations,
				fmt.Errorf(
					"request individual entry %d: %w",
					index+1,
					requestErr,
				),
			)
		}
		outcomes[index] = outcome
		version = outcome.Entry.AggregateVersion
	}
	if outcomes[0].Entry.State != matchupscontract.EntryEnrolled ||
		outcomes[1].Entry.State != matchupscontract.EntryEnrolled ||
		outcomes[2].Entry.State != matchupscontract.EntryWaitlisted {
		violations = append(
			violations,
			fmt.Errorf("individual placements = %+v", outcomes),
		)
	}
	withdrawCommand := matchupscontract.WithdrawEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        individualCaller(1),
			CompetitionID: matchupscontract.CompetitionID(competition.ID),
			EntryID:       outcomes[0].Entry.EntryID,
			Metadata: matchupscontract.CommandMetadata{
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
	promoted, err := service.GetEntry(ctx, matchupscontract.GetEntryRequest{
		Caller:        individualCaller(3),
		CompetitionID: matchupscontract.CompetitionID(competition.ID),
		EntryID:       outcomes[2].Entry.EntryID,
		Purpose:       matchupscontract.ProjectionPurposeParticipant,
	})
	if err != nil ||
		promoted.State != matchupscontract.EntryEnrolled ||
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
	if _, replayErr := service.WithdrawEntry(
		ctx,
		withdrawCommand,
	); !errors.Is(replayErr, matchupscontract.ErrNotFound) {
		violations = append(
			violations,
			fmt.Errorf(
				"withdraw replay after authority loss = %v, want not found",
				replayErr,
			),
		)
	}

	concurrent := []matchupscontract.RequestEntryCommand{
		individualRequest(competition.ID, 4, version),
		individualRequest(competition.ID, 5, version),
	}
	type result struct {
		outcome matchupscontract.EntryOutcome
		err     error
	}
	results := make(chan result, len(concurrent))
	var wait sync.WaitGroup
	for _, command := range concurrent {
		wait.Add(1)
		go func() {
			defer wait.Done()
			outcome, requestErr := service.RequestEntry(ctx, command)
			results <- result{outcome: outcome, err: requestErr}
		}()
	}
	wait.Wait()
	close(results)
	successes := 0
	stale := 0
	for result := range results {
		switch {
		case result.err == nil:
			successes++
			version = result.outcome.Entry.AggregateVersion
		case errors.Is(result.err, matchupscontract.ErrStaleVersion):
			stale++
		default:
			violations = append(
				violations,
				fmt.Errorf("concurrent individual request: %v", result.err),
			)
		}
	}
	if successes != 1 || stale != 1 {
		violations = append(
			violations,
			fmt.Errorf(
				"concurrent individual requests = %d success, %d stale; want 1/1",
				successes,
				stale,
			),
		)
	}
	public, publicErr := service.GetCompetition(
		ctx,
		matchupscontract.GetCompetitionRequest{
			Caller: matchupscontract.CallerContext{
				Principal: matchupscontract.NewAnonymousPrincipal(),
			},
			CompetitionID: matchupscontract.CompetitionID(competition.ID),
			Purpose:       matchupscontract.ProjectionPurposePublic,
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

func individualCaller(index int) matchupscontract.CallerContext {
	return matchupscontract.CallerContext{
		Principal: matchupscontract.NewAuthenticatedPrincipal(
			matchupscontract.ActorID(fmt.Sprintf("%d", index)),
		),
	}
}

func individualRequest(
	competitionID matchups.CompetitionID,
	index int,
	version matchupscontract.AggregateVersion,
) matchupscontract.RequestEntryCommand {
	return matchupscontract.RequestEntryCommand{
		EntryCommandBase: matchupscontract.EntryCommandBase{
			Caller:        individualCaller(index),
			CompetitionID: matchupscontract.CompetitionID(competitionID),
			EntryID:       matchupscontract.EntryID(fmt.Sprintf("entry-%d", index)),
			Metadata: matchupscontract.CommandMetadata{
				CommandID: matchupscontract.CommandID(
					fmt.Sprintf("request-individual-%d", index),
				),
				ExpectedAggregateVersion: version,
			},
		},
		Participant: matchupscontract.ParticipantReference{
			Kind:   matchupscontract.ParticipantIndividual,
			UserID: matchupscontract.UserID(fmt.Sprintf("user-%d", index)),
		},
	}
}
