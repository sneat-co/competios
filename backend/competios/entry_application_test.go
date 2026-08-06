package competios

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competioscontract"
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
	competioscontract.CallerContext,
) (IndividualEnrollmentIdentity, error) {
	return IndividualEnrollmentIdentity{
		UserID:     "user",
		EvidenceID: "evidence",
	}, nil
}

func (entryApplicationAuthorityStub) ReserveIndividualEnrollmentIdentity(
	_ context.Context,
	_ competioscontract.CallerContext,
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

	for name, caller := range map[string]competioscontract.CallerContext{
		"anonymous": {
			Principal: competioscontract.NewAnonymousPrincipal(),
		},
		"authenticated": {
			Principal: competioscontract.NewAuthenticatedPrincipal("actor"),
		},
		"provisional": {
			Principal: competioscontract.NewProvisionalTelegramPrincipal(
				"bot",
				"user",
			),
		},
	} {
		if !validPublicCompetitionCaller(caller) {
			t.Errorf("%s public caller rejected", name)
		}
	}
	for name, caller := range map[string]competioscontract.CallerContext{
		"empty": {},
		"anonymous-actor": {
			Principal: competioscontract.PrincipalRef{
				Kind:    competioscontract.PrincipalAnonymous,
				ActorID: "actor",
			},
		},
		"authenticated-empty": {
			Principal: competioscontract.PrincipalRef{
				Kind: competioscontract.PrincipalAuthenticated,
			},
		},
		"provisional-empty": {
			Principal: competioscontract.PrincipalRef{
				Kind: competioscontract.PrincipalProvisional,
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
	var mappedStale *competioscontract.StaleVersionError
	if !errors.As(mapIndividualEnrollmentError(stale), &mappedStale) ||
		mappedStale.CurrentAggregateVersion != "v7" {
		t.Fatalf("mapped stale = %#v", mappedStale)
	}
	sentinel := errors.New("storage unavailable")
	for input, want := range map[error]error{
		nil:                        competioscontract.ErrNotFound,
		ErrCompetitionNotFound:     competioscontract.ErrNotFound,
		ErrEntryNotFound:           competioscontract.ErrNotFound,
		ErrCommandConflict:         competioscontract.ErrCommandConflict,
		ErrInvalidCommand:          competioscontract.ErrInvalidTransition,
		ErrInvalidCompetition:      competioscontract.ErrInvalidTransition,
		ErrCompetitionNotEnrolling: competioscontract.ErrInvalidTransition,
		ErrDuplicateParticipant:    competioscontract.ErrInvalidTransition,
		ErrCompetitionFull:         competioscontract.ErrInvalidTransition,
		sentinel:                   sentinel,
	} {
		if got := mapIndividualEnrollmentError(input); !errors.Is(got, want) {
			t.Errorf("mapIndividualEnrollmentError(%v) = %v, want %v", input, got, want)
		}
	}
}
