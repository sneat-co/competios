package competiostest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sneat-co/competios/backend/competios"
)

type RepositoryFactory func() competios.Repository

func CheckRepository(factory RepositoryFactory) []error {
	return runChecks(factory, checkRepositoryCommands, checkRepositoryCreateRace, checkRepositoryUpdateRace)
}

func checkRepositoryCommands(repository competios.Repository) (violations []error) {
	ctx := context.Background()
	competition := contractCompetition()
	unsafeID, reservedID := contractCompetition(), contractCompetition()
	unsafeID.ID = "a%2Fb"
	reservedID.ID = competios.DraftCompetitionID("repository-contract-draft")
	create := func(value *competios.Competition) func() error {
		return func() error { return repository.Create(ctx, value) }
	}
	update := func(id competios.CompetitionID, change func(*competios.Competition) error) (*competios.Competition, error) {
		return repository.Update(ctx, id, change)
	}
	rename := func(name string) func(*competios.Competition) error {
		return func(candidate *competios.Competition) error {
			candidate.Name = name
			return nil
		}
	}
	// expect requires the stored name, however callers treat what they are
	// handed.
	expect := func(when, name string) {
		stored, err := repository.Get(ctx, competition.ID)
		if err != nil || stored.Name != name || stored.ID != competition.ID {
			violations = append(violations, fmt.Errorf("get %s = (%+v, %v), want %q", when, stored, err, name))
			return
		}
		stored.Name = "mutated projection"
	}

	violations = checkRefusals([]refusal{
		{"nil create", competios.ErrInvalidCompetition, create(nil)},
		{"malformed create", competios.ErrInvalidCompetition, create(&competios.Competition{ID: "malformed"})},
		{"unsafe-ID create", competios.ErrInvalidCompetition, create(unsafeID)},
		{"unsafe-ID get", competios.ErrInvalidCompetition, func() error { _, err := repository.Get(ctx, unsafeID.ID); return err }},
		{"reserved draft competition-ID create", competios.ErrInvalidCompetition, create(reservedID)},
	})
	if err := repository.Create(ctx, competition); err != nil {
		return append(violations, fmt.Errorf("create competition: %w", err))
	}
	competition.Name = "mutated caller value"
	expect("after create", "Contract Cup")
	expect("after a caller mutation", "Contract Cup")

	sentinel := errors.New("rollback")
	violations = append(violations, checkRefusals([]refusal{
		{"duplicate create", competios.ErrCompetitionAlreadyExists, create(contractCompetition())},
		{"failed update", sentinel, func() error {
			_, err := update(competition.ID, func(candidate *competios.Competition) error {
				candidate.Name = "must roll back"
				return sentinel
			})
			return err
		}},
		{"missing get", competios.ErrCompetitionNotFound, func() error { _, err := repository.Get(ctx, "missing"); return err }},
		{"missing update", competios.ErrCompetitionNotFound, func() error { _, err := update("missing", rename("missing")); return err }},
		{"nil update callback", competios.ErrInvalidCommand, func() error { _, err := update(competition.ID, nil); return err }},
	})...)
	if result, err := update(competition.ID, func(candidate *competios.Competition) error {
		candidate.ID = "changed-by-callback"
		return nil
	}); !errors.Is(err, competios.ErrInvalidCompetition) || result != nil {
		violations = append(violations, fmt.Errorf("identity-changing update = (%v, %v), want (nil, ErrInvalidCompetition)", result, err))
	}
	expect("after refused updates", "Contract Cup")

	updated, err := update(competition.ID, rename("Updated Cup"))
	if err != nil || updated.Name != "Updated Cup" {
		return append(violations, fmt.Errorf("successful update = (%+v, %v)", updated, err))
	}
	updated.Name = "mutated update result"
	expect("after update", "Updated Cup")
	return violations
}

const concurrentCommands = 32

// raced returns how many of the concurrent runs of one command succeeded.
// Serializable stores may surface bounded transaction-abort errors under
// same-document contention, so an error alone is not a violation.
func raced(command func() error) (succeeded int) {
	for _, err := range race(concurrentCommands, func(int) error { return command() }) {
		if err == nil {
			succeeded++
		}
	}
	return succeeded
}

func checkRepositoryCreateRace(repository competios.Repository) []error {
	competition := contractCompetition()
	created := raced(func() error { return repository.Create(context.Background(), competition) })
	if created != 1 {
		return []error{fmt.Errorf("concurrent creates produced %d successful creates, want exactly 1", created)}
	}
	return nil
}

func checkRepositoryUpdateRace(repository competios.Repository) []error {
	ctx, competition := context.Background(), contractCompetition()
	if err := repository.Create(ctx, competition); err != nil {
		return []error{fmt.Errorf("create competition: %w", err)}
	}
	updated := raced(func() error {
		_, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error {
			candidate.Name += "x"
			return nil
		})
		return err
	})
	stored, err := repository.Get(ctx, competition.ID)
	if want := competition.Name + strings.Repeat("x", updated); updated == 0 || err != nil || stored.Name != want {
		return []error{fmt.Errorf("after %d concurrent updates = (%+v, %v), want name %q; updates were not serializable", updated, stored, err, want)}
	}
	return nil
}

func contractCompetition() *competios.Competition {
	return must(competios.NewCompetition(competios.NewCompetitionInput{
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
	}))
}
