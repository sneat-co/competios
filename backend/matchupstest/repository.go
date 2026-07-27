package matchupstest

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/sneat-co/matchups/backend/matchups"
)

type RepositoryFactory func() matchups.Repository

func CheckRepository(factory RepositoryFactory) []error {
	ctx := context.Background()
	var violations []error
	repository := factory()
	competition := contractCompetition()

	if err := repository.Create(ctx, competition); err != nil {
		return []error{fmt.Errorf("create competition: %w", err)}
	}
	if err := repository.Create(ctx, competition); !errors.Is(err, matchups.ErrCompetitionAlreadyExists) {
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
	if _, err := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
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

	updated, err := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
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

	if _, err := repository.Get(ctx, "missing"); !errors.Is(err, matchups.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf(
			"missing get error = %v, want ErrCompetitionNotFound",
			err,
		))
	}
	if _, err := repository.Update(ctx, "missing", func(*matchups.Competition) error {
		return nil
	}); !errors.Is(err, matchups.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf(
			"missing update error = %v, want ErrCompetitionNotFound",
			err,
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
			_, updateErr := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
				candidate.Version++
				return nil
			})
			updateErrors <- updateErr
		}()
	}
	waitGroup.Wait()
	close(updateErrors)
	for updateErr := range updateErrors {
		if updateErr != nil {
			violations = append(violations, fmt.Errorf("concurrent update: %w", updateErr))
		}
	}
	afterConcurrent, err := repository.Get(ctx, competition.ID)
	if err != nil {
		violations = append(violations, fmt.Errorf("get after concurrent updates: %w", err))
	} else if want := beforeConcurrent.Version + concurrentUpdates; afterConcurrent.Version != want {
		violations = append(violations, fmt.Errorf(
			"concurrent updates produced version %d, want %d; updates were not serializable",
			afterConcurrent.Version,
			want,
		))
	}
	return violations
}

func contractCompetition() *matchups.Competition {
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               "repository-contract-cup",
		Name:             "Contract Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "contract-game",
		RulesetVersion:   "v1",
		ParticipantKind:  matchups.ParticipantKindIndividual,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 1,
		},
		CreatedAt: testTime,
	})
	if err != nil {
		panic(err)
	}
	return competition
}
