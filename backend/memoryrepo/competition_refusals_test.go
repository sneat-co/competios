package memoryrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

func TestCompetitionWritesRefuseWhatCannotBeRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ensure := func(change func(*Repository, *competios.Competition, *competios.CompetitionCreationReceipt)) func(*testing.T) error {
		return func(t *testing.T) error {
			repository, competition, receipt := protectedCompetition(t)
			change(repository, competition, &receipt)
			_, _, err := repository.EnsureCompetitionCreation(ctx, competition, receipt)
			return err
		}
	}
	stored := func(t *testing.T) (*Repository, *competios.Competition) {
		repository, competition, _ := protectedCompetition(t)
		if err := repository.Create(ctx, competition); err != nil {
			t.Fatal(err)
		}
		return repository, competition
	}
	for name, test := range map[string]struct {
		call func(*testing.T) error
		want error
	}{
		"creation under another identity": {ensure(func(_ *Repository, competition *competios.Competition, _ *competios.CompetitionCreationReceipt) {
			competition.ID = "another"
		}), competios.ErrInvalidCompetition},
		"creation that is not a genesis": {ensure(func(_ *Repository, competition *competios.Competition, _ *competios.CompetitionCreationReceipt) {
			competition.Version = 2
		}), competios.ErrInvalidCompetition},
		"creation after its authority expired": {ensure(func(repository *Repository, _ *competios.Competition, receipt *competios.CompetitionCreationReceipt) {
			repository.competitionCreationClock = func() time.Time { return receipt.Authority.ExpiresAt }
		}), competios.ErrInvalidCompetition},
		"creation over a corrupt source": {ensure(func(repository *Repository, competition *competios.Competition, _ *competios.CompetitionCreationReceipt) {
			repository.state.competitions[competition.ID] = competition
			repository.state.competitionSourceDrafts[competition.ID] = "bad/source"
		}), competios.ErrInvalidCompetition},
		"unencodable competition": {func(t *testing.T) error {
			repository, competition, _ := protectedCompetition(t)
			competition.CreatedAt = unencodable
			return repository.Create(ctx, competition)
		}, nil},
		"update without an identity": {func(t *testing.T) error {
			repository, _ := stored(t)
			_, err := repository.Update(ctx, "", func(*competios.Competition) error { return nil })
			return err
		}, competios.ErrInvalidCompetition},
		"update to an invalid competition": {func(t *testing.T) error {
			repository, competition := stored(t)
			_, err := repository.Update(ctx, competition.ID, func(candidate *competios.Competition) error { candidate.Name = ""; return nil })
			if kept, getErr := repository.Get(ctx, competition.ID); getErr != nil || kept.Name != competition.Name {
				t.Errorf("stored after a refused update = (%+v, %v)", kept, getErr)
			}
			return err
		}, nil},
	} {
		if err := test.call(t); err == nil || test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("%s = %v, want %v", name, err, test.want)
		}
	}
}
