package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// creationRepositoryStub answers a creation without a store.
type creationRepositoryStub struct {
	competition *competios.Competition
	created     bool
}

func (r creationRepositoryStub) EnsureCompetitionCreation(context.Context, *competios.Competition, competios.CompetitionCreationReceipt) (*competios.Competition, bool, error) {
	return r.competition, r.created, nil
}

// refusingRulesets refuses the terms of every Competition once it has an error.
type refusingRulesets struct {
	fakeRulesets
	err error
}

func (r *refusingRulesets) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return r.err
}

func TestProtectedCreationIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unavailable := errors.New("unavailable")
	type desk struct {
		service  *competios.CompetitionCreationService
		store    *staleReadRepository
		rulesets *refusingRulesets
		input    competios.NewCompetitionInput
		clock    []time.Time
	}
	ensure := func(desk *desk) error {
		_, _, err := desk.service.EnsureCompetition(ctx, competitionCreationCaller(), "command", desk.input)
		return err
	}
	for _, test := range []struct {
		name string
		call func(*desk) error
		want error
	}{
		{"input that is no Competition", func(desk *desk) error { desk.input.Name = ""; return ensure(desk) }, competios.ErrInvalidCommand},
		{"input without a stored form", func(desk *desk) error {
			desk.input.CreatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
			return ensure(desk)
		}, competios.ErrInvalidCommand},
		{"store that fails", func(desk *desk) error { desk.store.getErr = unavailable; return ensure(desk) }, unavailable},
		{"ruleset that refuses it", func(desk *desk) error { desk.rulesets.err = unavailable; return ensure(desk) }, unavailable},
		{"authority that expires meanwhile", func(desk *desk) error {
			desk.clock = []time.Time{serviceTestNow, serviceTestNow.Add(time.Hour)}
			return ensure(desk)
		}, contract4competios.ErrNotFound},
		{"delegation of another command", func(desk *desk) error {
			_, _, err := desk.service.EnsureCompetitionWithDelegation(ctx, competitionCreationCaller(), "command", desk.input, competios.CompetitionCreationDelegation{})
			return err
		}, contract4competios.ErrNotFound},
		{"no repository", func(desk *desk) error {
			_, _, err := desk.service.EnsureCompetitionUsingRepository(ctx, competitionCreationCaller(), "command", desk.input, nil)
			return err
		}, competios.ErrPortNotConfigured},
		{"no repository for a delegation", func(desk *desk) error {
			_, _, err := desk.service.EnsureCompetitionWithDelegationUsingRepository(ctx, competitionCreationCaller(), "command", desk.input, competios.CompetitionCreationDelegation{}, nil)
			return err
		}, competios.ErrPortNotConfigured},
		{"repository that has nothing", func(desk *desk) error {
			_, _, err := desk.service.EnsureCompetitionUsingRepository(ctx, competitionCreationCaller(), "command", desk.input, creationRepositoryStub{})
			return err
		}, competios.ErrInvalidCompetition},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			desk := &desk{store: &staleReadRepository{Repository: memoryrepo.New()}, rulesets: &refusingRulesets{}, input: protectedCompetitionInput(), clock: []time.Time{serviceTestNow}}
			base, err := competios.NewService(desk.store, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, desk.rulesets, &fakeScheduling{}, &fakeExecutionProvider{})
			if err != nil {
				t.Fatal(err)
			}
			desk.service, err = competios.NewCompetitionCreationService(base, &competitionCreationAuthority{now: serviceTestNow}, func() time.Time {
				now := desk.clock[0]
				if len(desk.clock) > 1 {
					desk.clock = desk.clock[1:]
				}
				return now
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := test.call(desk); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestProtectedCreationNeedsItsPorts(t *testing.T) {
	t.Parallel()
	authority := &competitionCreationAuthority{now: time.Now()}
	build := func(repository competios.Repository) (*competios.CompetitionCreationService, error) {
		base, err := competios.NewService(repository, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{}, &fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{})
		if err != nil {
			t.Fatal(err)
		}
		return competios.NewCompetitionCreationService(base, authority, nil)
	}
	if service, err := competios.NewCompetitionCreationService(nil, authority, nil); service != nil || !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("without a service = %v, %v", service, err)
	}
	if service, err := build(struct{ competios.Repository }{memoryrepo.New()}); service != nil || !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("with a repository that cannot create = %v, %v", service, err)
	}
	service, err := build(memoryrepo.New())
	if err != nil {
		t.Fatal(err)
	}
	// Without a clock the service uses the time of the machine, at which the
	// reservation is current.
	if outcome, _, err := service.EnsureCompetition(context.Background(), competitionCreationCaller(), "command", protectedCompetitionInput()); err != nil || outcome.CompetitionID != protectedCompetitionInput().ID {
		t.Errorf("creation = %+v, %v", outcome, err)
	}
}

func TestCreationReceiptMustMatchTheGenesis(t *testing.T) {
	t.Parallel()
	input := protectedCompetitionInput()
	receipt := competios.CompetitionCreationReceipt{
		Request: competios.CompetitionCreationAuthorityRequest{CommandID: "command", CompetitionID: input.ID, OwnerSpaceID: input.OwnerSpaceID, ActorID: "organiser"},
		Authority: competios.EnrollmentAuthorityReservation{
			ProviderID: "spaces", ReservationID: "reservation", CommandID: "command", SubjectUserID: "user", ActorRole: "organiser", ScopeID: string(input.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence", ReservedAt: serviceTestNow, ExpiresAt: serviceTestNow.Add(time.Minute),
		},
	}
	genesis := func(change func(*competios.NewCompetitionInput)) *competios.Competition {
		t.Helper()
		input := protectedCompetitionInput()
		if change != nil {
			change(&input)
		}
		candidate, err := competios.NewCompetitionGenesisCandidate(input, "command")
		if err != nil {
			t.Fatal(err)
		}
		return candidate
	}
	if !competios.ValidCompetitionGenesisCandidate(genesis(nil), receipt) || !competios.ValidLoadedCompetitionCreation(genesis(nil), receipt) {
		t.Fatal("the genesis of a receipt is refused")
	}
	other := genesis(nil)
	other.ProcessedCommands["other"] = other.ProcessedCommands["command"]
	if competios.ValidCompetitionGenesisCandidate(other, receipt) {
		t.Error("a genesis has two commands")
	}
	foreign := receipt
	foreign.Request.CommandID, foreign.Authority.CommandID = "foreign", "foreign"
	if competios.ValidLoadedCompetitionCreation(genesis(nil), foreign) {
		t.Error("a receipt matches a Competition that another command created")
	}
	renamed := genesis(nil)
	renamed.Name = "Renamed"
	if competios.ValidLoadedCompetitionCreation(renamed, receipt) {
		t.Error("a receipt matches a Competition with another name")
	}
	selected := genesis(nil)
	if err := selected.SetExecutionPolicy(competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}}); err != nil {
		t.Fatal(err)
	}
	if !competios.ValidLoadedCompetitionCreation(selected, receipt) {
		t.Error("a Competition loses its receipt when its execution policy is selected")
	}
	if candidate, err := competios.NewCompetitionGenesisCandidate(competios.NewCompetitionInput{}, "command"); candidate != nil || !errors.Is(err, competios.ErrInvalidCompetition) {
		t.Errorf("genesis of nothing = %+v, %v", candidate, err)
	}
	if competios.ValidCompetitionCreationReceiptAt(competios.CompetitionCreationReceipt{}, serviceTestNow) {
		t.Error("an empty receipt is valid")
	}
}
