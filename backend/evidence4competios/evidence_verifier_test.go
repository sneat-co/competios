package evidence4competios

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
)

var errFakeNotFound = errors.New("evidence4competios test: competition not found")

type fakeRepository struct {
	competitions map[competios.CompetitionID]*competios.Competition
	getCalls     int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{competitions: map[competios.CompetitionID]*competios.Competition{}}
}

func (r *fakeRepository) seed(competition *competios.Competition) {
	r.competitions[competition.ID] = competition
}

func (r *fakeRepository) Create(_ context.Context, competition *competios.Competition) error {
	r.competitions[competition.ID] = competition
	return nil
}

func (r *fakeRepository) Get(_ context.Context, competitionID competios.CompetitionID) (*competios.Competition, error) {
	r.getCalls++
	competition, ok := r.competitions[competitionID]
	if !ok {
		return nil, errFakeNotFound
	}
	return competition, nil
}

func (r *fakeRepository) Update(_ context.Context, competitionID competios.CompetitionID, update func(*competios.Competition) error) (*competios.Competition, error) {
	competition := r.competitions[competitionID]
	if err := update(competition); err != nil {
		return nil, err
	}
	return competition, nil
}

var _ competios.Repository = (*fakeRepository)(nil)

func qualifierFixture() *competios.Competition {
	return &competios.Competition{
		ID: "qualifier",
		Entries: []competios.Entry{
			{ID: "winner-entry", Roster: []competios.RosterMember{{UserID: "champion"}, {UserID: "another-champion"}}},
			{ID: "runner-up-entry", Roster: []competios.RosterMember{{UserID: "runner-up"}}},
		},
		Stages: []competios.Stage{{Contests: []competios.Contest{{
			ID:       "final",
			Revision: 1,
			Results: []competios.OrderedResult{{
				ID:        "result",
				ContestID: "final",
				Placements: []competios.Placement{
					{EntryID: "winner-entry", Rank: 1, Status: competios.PlacementStatusFinished},
					{EntryID: "runner-up-entry", Rank: 2, Status: competios.PlacementStatusFinished},
				},
			}},
			EffectiveResultID: "result",
		}}}},
	}
}

func internalEvidenceCommand(championUserID string) competios.QualificationCommand {
	return competios.QualificationCommand{
		CommandID: "cmd-1", TargetCompetitionID: "event", ActorUserID: "organiser",
		ChampionUserID: championUserID,
		Evidence: competios.QualificationEvidence{
			Kind: competios.QualificationSourceCreated, SourceCompetitionID: "qualifier",
			SourceResultID: "result", SourceResultRevision: 1,
		},
	}
}

func boundReservation(command competios.QualificationCommand) competios.QualificationAuthorityReservation {
	return competios.QualificationAuthorityReservation{
		ID: "reservation", CommandID: command.CommandID,
		TargetCompetitionID: command.TargetCompetitionID, ActorUserID: command.ActorUserID,
	}
}

func TestEvidenceVerifier_AcceptsAnyRosterMemberOfTheWinningEntry(t *testing.T) {
	repo := newFakeRepository()
	repo.seed(qualifierFixture())
	verifier, err := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, champion := range []string{"champion", "another-champion"} {
		command := internalEvidenceCommand(champion)
		if err := verifier.VerifyQualificationEvidence(context.Background(), boundReservation(command), command); err != nil {
			t.Fatalf("champion %q rejected: %v", champion, err)
		}
	}
}

func TestEvidenceVerifier_RejectsChampionMismatch(t *testing.T) {
	repo := newFakeRepository()
	repo.seed(qualifierFixture())
	verifier, _ := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
	command := internalEvidenceCommand("not-the-winner")
	if err := verifier.VerifyQualificationEvidence(context.Background(), boundReservation(command), command); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("champion mismatch = %v, want ErrInvalidQualification", err)
	}
	// The runner-up is a real roster member of a real entry, but not the
	// rank-1 winner -- must still be rejected.
	command = internalEvidenceCommand("runner-up")
	if err := verifier.VerifyQualificationEvidence(context.Background(), boundReservation(command), command); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("runner-up champion claim = %v, want ErrInvalidQualification", err)
	}
}

func TestEvidenceVerifier_RejectsStaleOrWrongRevision(t *testing.T) {
	repo := newFakeRepository()
	repo.seed(qualifierFixture())
	verifier, _ := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
	command := internalEvidenceCommand("champion")
	command.Evidence.SourceResultRevision = 2 // the contest is actually at revision 1
	if err := verifier.VerifyQualificationEvidence(context.Background(), boundReservation(command), command); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("stale revision = %v, want ErrInvalidQualification", err)
	}
}

func TestEvidenceVerifier_RejectsUnknownResultID(t *testing.T) {
	repo := newFakeRepository()
	repo.seed(qualifierFixture())
	verifier, _ := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
	command := internalEvidenceCommand("champion")
	command.Evidence.SourceResultID = "no-such-result"
	if err := verifier.VerifyQualificationEvidence(context.Background(), boundReservation(command), command); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("unknown result = %v, want ErrInvalidQualification", err)
	}
}

func TestEvidenceVerifier_RejectsExternalManualEvidence(t *testing.T) {
	repo := newFakeRepository()
	verifier, _ := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
	command := competios.QualificationCommand{
		CommandID: "cmd-1", TargetCompetitionID: "event", ActorUserID: "organiser", ChampionUserID: "champion",
		Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "ext-1", ManualReason: "manual proof"},
	}
	err := verifier.VerifyQualificationEvidence(context.Background(), boundReservation(command), command)
	if !errors.Is(err, ErrExternalManualEvidenceUnsupported) {
		t.Fatalf("external-manual evidence = %v, want ErrExternalManualEvidenceUnsupported", err)
	}
	if repo.getCalls != 0 {
		t.Fatalf("external-manual evidence read the repository %d times, want 0", repo.getCalls)
	}
}

func TestEvidenceVerifier_RejectsUnboundReservationBeforeAnyRead(t *testing.T) {
	repo := newFakeRepository()
	repo.seed(qualifierFixture())
	verifier, _ := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
	command := internalEvidenceCommand("champion")
	unbound := boundReservation(command)
	unbound.ActorUserID = "someone-else"
	if err := verifier.VerifyQualificationEvidence(context.Background(), unbound, command); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("unbound reservation = %v, want ErrInvalidQualification", err)
	}
	if repo.getCalls != 0 {
		t.Fatalf("unbound reservation read the repository %d times, want 0", repo.getCalls)
	}
}

func TestNewEvidenceVerifier_FailsClosedWithoutARepository(t *testing.T) {
	if _, err := NewEvidenceVerifier(EvidenceVerifierConfig{}); err == nil {
		t.Fatal("missing repository accepted")
	}
}

func TestEvidenceVerifier_FailsClosedOnUnverifiableSource(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		mutate  func(*competios.Competition)
		command func(*competios.QualificationCommand)
		want    error
	}{
		"malformed evidence":       {command: func(c *competios.QualificationCommand) { c.Evidence.SourceResultID = "" }, want: competios.ErrInvalidQualification},
		"unknown evidence kind":    {command: func(c *competios.QualificationCommand) { c.Evidence.Kind = "rumour" }, want: competios.ErrInvalidQualification},
		"result without a winner":  {mutate: func(c *competios.Competition) { c.Stages[0].Contests[0].Results[0].Placements[0].Rank = 2 }, want: competios.ErrInvalidQualification},
		"winner without an entry":  {mutate: func(c *competios.Competition) { c.Entries = c.Entries[1:] }, want: competios.ErrInvalidQualification},
		"source read as no record": {command: func(c *competios.QualificationCommand) { c.Evidence.SourceCompetitionID = "absent" }, want: competios.ErrInvalidQualification},
		"source read failure":      {command: func(c *competios.QualificationCommand) { c.Evidence.SourceCompetitionID = "missing" }, want: errFakeNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo, source, command := newFakeRepository(), qualifierFixture(), internalEvidenceCommand("champion")
			if test.mutate != nil {
				test.mutate(source)
			}
			if test.command != nil {
				test.command(&command)
			}
			repo.seed(source)
			repo.competitions["absent"] = nil
			verifier, err := NewEvidenceVerifier(EvidenceVerifierConfig{Repository: repo})
			if err != nil {
				t.Fatal(err)
			}
			if err = verifier.VerifyQualificationEvidence(t.Context(), boundReservation(command), command); !errors.Is(err, test.want) {
				t.Fatalf("err = %v, want %v", err, test.want)
			}
		})
	}
}

func TestEvidenceVerifier_UnconfiguredIsSafe(t *testing.T) {
	t.Parallel()
	command := internalEvidenceCommand("champion")
	for _, verifier := range []*EvidenceVerifier{nil, {}} {
		if err := verifier.VerifyQualificationEvidence(t.Context(), boundReservation(command), command); !errors.Is(err, competios.ErrPortNotConfigured) {
			t.Fatalf("err = %v, want ErrPortNotConfigured", err)
		}
	}
}
