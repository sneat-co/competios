package competiostest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/sneat-co/competios/backend/competios"
)

type RepositoryFactory func() competios.Repository

func CheckRepository(factory RepositoryFactory) []error {
	ctx := context.Background()
	var violations []error
	repository := factory()
	if err := repository.Create(ctx, nil); !errors.Is(err, competios.ErrInvalidCompetition) {
		violations = append(violations, fmt.Errorf(
			"nil create error = %v, want ErrInvalidCompetition",
			err,
		))
	}
	competition := contractCompetition()
	malformed := &competios.Competition{ID: "malformed"}
	if err := repository.Create(ctx, malformed); !errors.Is(err, competios.ErrInvalidCompetition) {
		violations = append(violations, fmt.Errorf(
			"malformed create error = %v, want ErrInvalidCompetition",
			err,
		))
	}
	unsafeID := contractCompetition()
	unsafeID.ID = "a%2Fb"
	if err := repository.Create(ctx, unsafeID); !errors.Is(err, competios.ErrInvalidCompetition) {
		violations = append(violations, fmt.Errorf(
			"unsafe-ID create error = %v, want ErrInvalidCompetition",
			err,
		))
	}
	if _, err := repository.Get(ctx, unsafeID.ID); !errors.Is(err, competios.ErrInvalidCompetition) {
		violations = append(violations, fmt.Errorf(
			"unsafe-ID get error = %v, want ErrInvalidCompetition",
			err,
		))
	}
	reservedID := contractCompetition()
	reservedID.ID = competios.DraftCompetitionID("repository-contract-draft")
	if err := repository.Create(ctx, reservedID); !errors.Is(err, competios.ErrInvalidCompetition) {
		violations = append(violations, fmt.Errorf(
			"reserved draft competition-ID create error = %v, want ErrInvalidCompetition",
			err,
		))
	}

	if err := repository.Create(ctx, competition); err != nil {
		return []error{fmt.Errorf("create competition: %w", err)}
	}
	if err := repository.Create(ctx, competition); !errors.Is(err, competios.ErrCompetitionAlreadyExists) {
		violations = append(violations, fmt.Errorf(
			"duplicate create error = %v, want ErrCompetitionAlreadyExists",
			err,
		))
	}

	competition.Name = "mutated caller value"
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		violations = append(violations, fmt.Errorf("get competition: %w", err))
	} else if stored.Name != "Contract Cup" {
		violations = append(violations, errors.New("create did not isolate caller mutations"))
	}

	if stored != nil {
		stored.Name = "mutated projection"
		again, getErr := repository.Get(ctx, competition.ID)
		if getErr != nil {
			violations = append(violations, fmt.Errorf("second get competition: %w", getErr))
		} else if again.Name != "Contract Cup" {
			violations = append(violations, errors.New("get returned mutable stored state"))
		}
	}

	sentinel := errors.New("rollback")
	if _, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
		candidate.Name = "must roll back"
		return sentinel
	}); !errors.Is(err, sentinel) {
		violations = append(violations, fmt.Errorf("update error = %v, want rollback sentinel", err))
	}
	afterRollback, err := repository.Get(ctx, competition.ID)
	if err != nil {
		violations = append(violations, fmt.Errorf("get after rollback: %w", err))
	} else if afterRollback.Name != "Contract Cup" {
		violations = append(violations, errors.New("failed update partially committed"))
	}

	updated, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
		candidate.Name = "Updated Cup"
		return nil
	})
	if err != nil {
		violations = append(violations, fmt.Errorf("successful update: %w", err))
	} else {
		updated.Name = "mutated update result"
		afterUpdate, getErr := repository.Get(ctx, competition.ID)
		if getErr != nil {
			violations = append(violations, fmt.Errorf("get after update: %w", getErr))
		} else if afterUpdate.Name != "Updated Cup" {
			violations = append(violations, errors.New("update returned mutable stored state"))
		}
	}

	if _, err := repository.Get(ctx, "missing"); !errors.Is(err, competios.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf(
			"missing get error = %v, want ErrCompetitionNotFound",
			err,
		))
	}
	if _, err := repository.Update(ctx, "missing", func(*competios.Competition) error {
		return nil
	}); !errors.Is(err, competios.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf(
			"missing update error = %v, want ErrCompetitionNotFound",
			err,
		))
	}
	if _, err := repository.Update(ctx, competition.ID, nil); !errors.Is(err, competios.ErrInvalidCommand) {
		violations = append(violations, fmt.Errorf(
			"nil update callback error = %v, want ErrInvalidCommand",
			err,
		))
	}
	if result, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
		candidate.ID = "changed-by-callback"
		return nil
	}); !errors.Is(err, competios.ErrInvalidCompetition) || result != nil {
		violations = append(violations, fmt.Errorf(
			"identity-changing update = (%v, %v), want (nil, ErrInvalidCompetition)",
			result,
			err,
		))
	}
	afterIdentityChange, err := repository.Get(ctx, competition.ID)
	if err != nil {
		violations = append(violations, fmt.Errorf("get after identity-changing update: %w", err))
	} else if afterIdentityChange.ID != competition.ID {
		violations = append(violations, fmt.Errorf(
			"identity-changing update stored ID %q under key %q",
			afterIdentityChange.ID,
			competition.ID,
		))
	}

	raceCompetition := contractCompetition()
	raceCompetition.ID = "repository-create-race"
	const concurrentCreates = 32
	var createWaitGroup sync.WaitGroup
	createErrors := make(chan error, concurrentCreates)
	for range concurrentCreates {
		createWaitGroup.Add(1)
		go func() {
			defer createWaitGroup.Done()
			createErrors <- repository.Create(ctx, raceCompetition)
		}()
	}
	createWaitGroup.Wait()
	close(createErrors)
	created := 0
	for createErr := range createErrors {
		switch {
		case createErr == nil:
			created++
		case errors.Is(createErr, competios.ErrCompetitionAlreadyExists):
		default:
			// Serializable stores may surface bounded transaction-abort errors
			// under same-document contention. The caller can retry them; the
			// repository invariant is that at most one create commits.
		}
	}
	if created != 1 {
		violations = append(violations, fmt.Errorf(
			"concurrent creates produced %d successful creates, want exactly 1",
			created,
		))
	}

	const concurrentUpdates = 32
	beforeConcurrent, err := repository.Get(ctx, competition.ID)
	if err != nil {
		violations = append(violations, fmt.Errorf("get before concurrent updates: %w", err))
		return violations
	}
	var waitGroup sync.WaitGroup
	updateErrors := make(chan error, concurrentUpdates)
	for range concurrentUpdates {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			_, updateErr := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
				candidate.Name += "x"
				return nil
			})
			updateErrors <- updateErr
		}()
	}
	waitGroup.Wait()
	close(updateErrors)
	successfulUpdates := 0
	for updateErr := range updateErrors {
		if updateErr == nil {
			successfulUpdates++
		}
	}
	if successfulUpdates == 0 {
		violations = append(violations, errors.New("all concurrent updates failed"))
	}
	afterConcurrent, err := repository.Get(ctx, competition.ID)
	if err != nil {
		violations = append(violations, fmt.Errorf("get after concurrent updates: %w", err))
	} else if want := beforeConcurrent.Name + strings.Repeat("x", successfulUpdates); afterConcurrent.Name != want {
		violations = append(violations, fmt.Errorf(
			"concurrent updates produced name %q, want %q; updates were not serializable",
			afterConcurrent.Name,
			want,
		))
	}
	return violations
}

func contractCompetition() *competios.Competition {
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID:               "repository-contract-cup",
		Name:             "Contract Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "contract-game",
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindPerson,
		Visibility:       competios.VisibilityUnlisted,
		EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{
			Kind:           competios.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		ExecutionPolicy: competios.ExecutionPolicy{
			Kind:                 competios.ExecutionPolicyKindParticipantScheduled,
			ParticipantScheduled: &competios.ParticipantScheduledPolicy{},
		},
		CreatedAt: testTime,
	})
	if err != nil {
		panic(err)
	}
	return competition
}
