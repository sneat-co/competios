package competios

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type entryApplicationRepositoryStub struct{}

func (entryApplicationRepositoryStub) Create(context.Context, *Competition) error {
	return nil
}

func (entryApplicationRepositoryStub) Get(
	context.Context,
	CompetitionID,
) (*Competition, error) {
	return nil, ErrCompetitionNotFound
}

func (entryApplicationRepositoryStub) Update(
	context.Context,
	CompetitionID,
	func(*Competition) error,
) (*Competition, error) {
	return nil, ErrCompetitionNotFound
}

type entryApplicationAuthorityStub struct{}

func (entryApplicationAuthorityStub) ResolveIndividualEnrollmentIdentity(
	context.Context,
	contract4competios.CallerContext,
) (IndividualEnrollmentIdentity, error) {
	return IndividualEnrollmentIdentity{
		UserID:     "user",
		EvidenceID: "evidence",
	}, nil
}

func (entryApplicationAuthorityStub) ReserveIndividualEnrollmentIdentity(
	_ context.Context,
	_ contract4competios.CallerContext,
	request EnrollmentAuthorityReservationRequest,
) (ReservedIndividualEnrollmentIdentity, error) {
	identity := IndividualEnrollmentIdentity{
		UserID:     "user",
		EvidenceID: "evidence",
	}
	return ReservedIndividualEnrollmentIdentity{
		IndividualEnrollmentIdentity: identity,
		Reservation: managedApplicationTestReservation(
			request,
			identity.UserID,
			"self",
			identity.EvidenceID,
			EnrollmentAuthorityIndividualSelf,
			identity.UserID,
		),
	}, nil
}

func TestIndividualEnrollmentApplicationConstructorAndPureMappings(t *testing.T) {
	repository := entryApplicationRepositoryStub{}
	authority := entryApplicationAuthorityStub{}
	if _, err := NewIndividualEnrollmentApplicationService(
		nil,
		authority,
		nil,
	); !errors.Is(err, ErrPortNotConfigured) {
		t.Fatalf("nil repository = %v, want port not configured", err)
	}
	if _, err := NewIndividualEnrollmentApplicationService(
		repository,
		nil,
		nil,
	); !errors.Is(err, ErrPortNotConfigured) {
		t.Fatalf("nil authority = %v, want port not configured", err)
	}
	service, err := NewIndividualEnrollmentApplicationService(
		repository,
		authority,
		nil,
	)
	if err != nil || service.now().IsZero() {
		t.Fatalf("default clock service = %#v, %v", service, err)
	}

	for name, caller := range map[string]contract4competios.CallerContext{
		"anonymous": {
			Principal: contract4competios.NewAnonymousPrincipal(),
		},
		"authenticated": {
			Principal: contract4competios.NewAuthenticatedPrincipal("actor"),
		},
		"provisional": {
			Principal: contract4competios.NewProvisionalTelegramPrincipal(
				"bot",
				"user",
			),
		},
	} {
		if !validPublicCompetitionCaller(caller) {
			t.Errorf("%s public caller rejected", name)
		}
	}
	for name, caller := range map[string]contract4competios.CallerContext{
		"empty": {},
		"anonymous-actor": {
			Principal: contract4competios.PrincipalRef{
				Kind:    contract4competios.PrincipalAnonymous,
				ActorID: "actor",
			},
		},
		"authenticated-empty": {
			Principal: contract4competios.PrincipalRef{
				Kind: contract4competios.PrincipalAuthenticated,
			},
		},
		"provisional-empty": {
			Principal: contract4competios.PrincipalRef{
				Kind: contract4competios.PrincipalProvisional,
			},
		},
	} {
		if validPublicCompetitionCaller(caller) {
			t.Errorf("%s malformed public caller accepted", name)
		}
	}

	if got := entryStateToContract("unknown"); got != "" {
		t.Fatalf("unknown entry state = %q, want empty", got)
	}
	stale := &CompetitionStaleVersionError{CurrentAggregateVersion: 7}
	if stale.Error() != ErrCompetitionStaleVersion.Error() {
		t.Fatalf("stale error text = %q", stale.Error())
	}
	var mappedStale *contract4competios.StaleVersionError
	if !errors.As(mapIndividualEnrollmentError(stale), &mappedStale) ||
		mappedStale.CurrentAggregateVersion != "v7" {
		t.Fatalf("mapped stale = %#v", mappedStale)
	}
	sentinel := errors.New("storage unavailable")
	for input, want := range map[error]error{
		nil:                        contract4competios.ErrNotFound,
		ErrCompetitionNotFound:     contract4competios.ErrNotFound,
		ErrEntryNotFound:           contract4competios.ErrNotFound,
		ErrCommandConflict:         contract4competios.ErrCommandConflict,
		ErrInvalidCommand:          contract4competios.ErrInvalidTransition,
		ErrInvalidCompetition:      contract4competios.ErrInvalidTransition,
		ErrCompetitionNotEnrolling: contract4competios.ErrInvalidTransition,
		ErrDuplicateParticipant:    contract4competios.ErrInvalidTransition,
		ErrCompetitionFull:         contract4competios.ErrInvalidTransition,
		sentinel:                   sentinel,
	} {
		if got := mapIndividualEnrollmentError(input); !errors.Is(got, want) {
			t.Errorf("mapIndividualEnrollmentError(%v) = %v, want %v", input, got, want)
		}
	}
}
