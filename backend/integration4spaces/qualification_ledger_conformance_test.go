package integration4spaces

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/evidence4competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
)

// fakeQualificationRepository is a minimal in-memory competios.QualificationRepository
// and competios.TargetContestState. It is the deliberate "fake for the rest"
// half of this conformance check: only the authorizer and evidence verifier
// under test need to be real.
type fakeQualificationRepository struct {
	mu     sync.Mutex
	states map[competios.CompetitionID]*competios.QualificationState
}

func newFakeQualificationRepository() *fakeQualificationRepository {
	return &fakeQualificationRepository{states: map[competios.CompetitionID]*competios.QualificationState{}}
}

func (r *fakeQualificationRepository) GetQualificationState(_ context.Context, target competios.CompetitionID) (*competios.QualificationState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.states[target]
	if !ok {
		return &competios.QualificationState{TargetCompetitionID: target}, nil
	}
	return competios.CloneQualificationState(state)
}

func (r *fakeQualificationRepository) UpdateQualificationState(_ context.Context, target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.states[target]
	if !ok {
		state = &competios.QualificationState{TargetCompetitionID: target}
	} else {
		cloned, err := competios.CloneQualificationState(state)
		if err != nil {
			return nil, err
		}
		state = cloned
	}
	if err := update(state); err != nil {
		return nil, err
	}
	if err := state.Validate(); err != nil {
		return nil, err
	}
	r.states[target] = state
	return competios.CloneQualificationState(state)
}

func (r *fakeQualificationRepository) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

var _ competios.QualificationRepository = (*fakeQualificationRepository)(nil)
var _ competios.TargetContestState = (*fakeQualificationRepository)(nil)

type fakeQualificationLinkMirror struct {
	mu        sync.Mutex
	relations []competios.QualificationRelation
}

func (m *fakeQualificationLinkMirror) MirrorQualification(_ context.Context, relation competios.QualificationRelation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.relations = append(m.relations, relation)
	return nil
}

var _ competios.QualificationLinkMirror = (*fakeQualificationLinkMirror)(nil)

// qualificationLedgerFixture mirrors competiostest.QualificationFixture's
// source facts exactly: TargetCompetitionID "event", evidence naming source
// competition "qualifier", result "result" at revision 1. Its rank-1 entry's
// roster deliberately names BOTH command.ChampionUserID values the
// conformance suite exercises (the original fixture's "champion" and the
// conflicting-payload sub-case's "another-champion") -- a legitimate shape
// for a real team result, not a weakening of the verifier: any UserID NOT on
// this roster is still rejected (see evidence4competios's own negative
// tests).
func qualificationLedgerFixtureRepository() *fakeRepositoryForConformance {
	repo := newFakeRepositoryForConformance()
	repo.competitions["qualifier"] = &competios.Competition{
		ID: "qualifier",
		Entries: []competios.Entry{
			{ID: "winner-entry", Roster: []competios.RosterMember{{UserID: "champion"}, {UserID: "another-champion"}}},
			{ID: "runner-up-entry", Roster: []competios.RosterMember{{UserID: "someone-else"}}},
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
	return repo
}

// fakeRepositoryForConformance is a minimal competios.Repository backing
// only Get, which is all evidence4competios.EvidenceVerifier needs.
type fakeRepositoryForConformance struct {
	competitions map[competios.CompetitionID]*competios.Competition
}

func newFakeRepositoryForConformance() *fakeRepositoryForConformance {
	return &fakeRepositoryForConformance{competitions: map[competios.CompetitionID]*competios.Competition{}}
}

func (r *fakeRepositoryForConformance) Create(_ context.Context, competition *competios.Competition) error {
	r.competitions[competition.ID] = competition
	return nil
}

func (r *fakeRepositoryForConformance) Get(_ context.Context, competitionID competios.CompetitionID) (*competios.Competition, error) {
	competition, ok := r.competitions[competitionID]
	if !ok {
		return nil, competios.ErrCompetitionNotFound
	}
	return competition, nil
}

func (r *fakeRepositoryForConformance) Update(_ context.Context, competitionID competios.CompetitionID, update func(*competios.Competition) error) (*competios.Competition, error) {
	competition := r.competitions[competitionID]
	if err := update(competition); err != nil {
		return nil, err
	}
	return competition, nil
}

var _ competios.Repository = (*fakeRepositoryForConformance)(nil)

func TestCheckQualificationLedger_WithRealAuthorizerAndEvidenceVerifier(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	factory := func() competiostest.QualificationLedger {
		coreStub := &authorityStub{reservation: contract4spaceus.Reservation{
			ID: "reservation", EvidenceID: "evidence", CommandDigest: "digest", SpaceID: "crcc", ActorID: "organiser",
			Capability: CapabilityNamespace(), Purpose: "assign-qualified-champion", Stage: stageQualificationAuthority,
			IssuedAt: now, ExpiresAt: now.Add(time.Minute), TTL: time.Minute,
		}}
		authority, err := NewQualificationAuthority(QualificationAuthorityConfig{
			Authority: coreStub, SpaceID: "crcc", RequiredRole: "owner", Now: func() time.Time { return now.Add(30 * time.Second) },
		})
		if err != nil {
			t.Fatal(err)
		}
		verifier, err := evidence4competios.NewEvidenceVerifier(evidence4competios.EvidenceVerifierConfig{Repository: qualificationLedgerFixtureRepository()})
		if err != nil {
			t.Fatal(err)
		}
		repository := newFakeQualificationRepository()
		service, err := competios.NewQualificationService(repository, authority, verifier, &fakeQualificationLinkMirror{}, repository)
		if err != nil {
			t.Fatal(err)
		}
		return service
	}
	if violations := competiostest.CheckQualificationLedger(factory); len(violations) != 0 {
		t.Fatalf("qualification ledger conformance violations: %v", violations)
	}
}
