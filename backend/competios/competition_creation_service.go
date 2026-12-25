package competios

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// CompetitionCreationService is the protected creation/ensure facade for
// host-managed competitions. Current Space authority is reserved before any
// existing aggregate, replay, or conflict is observed, and the reservation is
// persisted atomically with a newly created Competition.
type CompetitionCreationService struct {
	service   *Service
	creations CompetitionCreationRepository
	authority CompetitionCreationAuthority
	clock     CompetitionClock
}

type CompetitionCreationReceipt struct {
	Request    CompetitionCreationAuthorityRequest `json:"request"`
	Authority  EnrollmentAuthorityReservation      `json:"authority"`
	Delegation *CompetitionCreationDelegation      `json:"delegation,omitempty"`
}

// CloneCompetitionCreationReceipt breaks the optional delegation pointer so
// every adapter preserves durable value semantics.
func CloneCompetitionCreationReceipt(receipt CompetitionCreationReceipt) CompetitionCreationReceipt {
	if receipt.Delegation != nil {
		delegation := *receipt.Delegation
		receipt.Delegation = &delegation
	}
	return receipt
}

const CompetitionCreationDelegationPurposeReferenceBootstrap = "reference-bootstrap-target-competition-v1"

// CompetitionCreationDelegation preserves the upstream bootstrap-stage proof
// when the specialised creation authority issues its commit reservation.
type CompetitionCreationDelegation struct {
	ProviderID    string    `json:"providerID"`
	ReservationID string    `json:"reservationID"`
	RootCommandID string    `json:"rootCommandID"`
	CommandID     string    `json:"commandID"`
	ActorID       string    `json:"actorID"`
	SpaceID       SpaceID   `json:"spaceID"`
	Purpose       string    `json:"purpose"`
	Revision      string    `json:"revision"`
	EvidenceID    string    `json:"evidenceID"`
	ReservedAt    time.Time `json:"reservedAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// CompetitionCreationRepository atomically validates/binds authority and
// creates the aggregate, or returns the existing aggregate without mutation.
// Implementations perform no external calls in their transaction callback.
type CompetitionCreationRepository interface {
	EnsureCompetitionCreation(
		context.Context,
		*Competition,
		CompetitionCreationReceipt,
	) (competition *Competition, created bool, err error)
}

func NewCompetitionCreationService(service *Service, authority CompetitionCreationAuthority, clock CompetitionClock) (*CompetitionCreationService, error) {
	if service == nil || authority == nil {
		return nil, ErrPortNotConfigured
	}
	if clock == nil {
		clock = time.Now
	}
	creations, ok := service.repository.(CompetitionCreationRepository)
	if !ok {
		return nil, ErrPortNotConfigured
	}
	return &CompetitionCreationService{service: service, creations: creations, authority: authority, clock: clock}, nil
}

// EnsureCompetition converges equal immutable configurations even when a new
// authorised root command reaches an already-created aggregate. A stable-ID
// collision with any different immutable field fails closed.
func (s *CompetitionCreationService) EnsureCompetition(
	ctx context.Context,
	caller contract4competios.CallerContext,
	commandID string,
	input NewCompetitionInput,
) (CreateCompetitionOutcome, *Competition, error) {
	return s.ensureCompetition(ctx, caller, commandID, input, nil, nil)
}

func (s *CompetitionCreationService) EnsureCompetitionWithDelegation(
	ctx context.Context,
	caller contract4competios.CallerContext,
	commandID string,
	input NewCompetitionInput,
	delegation CompetitionCreationDelegation,
) (CreateCompetitionOutcome, *Competition, error) {
	return s.ensureCompetition(ctx, caller, commandID, input, &delegation, nil)
}

// EnsureCompetitionUsingRepository preserves the protected Competition
// creation authority and immutable creation receipt while allowing another
// Competios-owned aggregate repository to commit its wrapper and mapping in
// the same transaction. It is the Event/Tournament equivalent of the
// delegated bootstrap seam and never bypasses authority reservation.
func (s *CompetitionCreationService) EnsureCompetitionUsingRepository(
	ctx context.Context,
	caller contract4competios.CallerContext,
	commandID string,
	input NewCompetitionInput,
	repository CompetitionCreationRepository,
) (CreateCompetitionOutcome, *Competition, error) {
	if repository == nil {
		return CreateCompetitionOutcome{}, nil, ErrPortNotConfigured
	}
	return s.ensureCompetition(ctx, caller, commandID, input, nil, repository)
}

// EnsureCompetitionWithDelegationUsingRepository lets a Competios-owned
// transactional adapter commit the Competition together with another generic
// Competios record, such as a Tournament Series Edition binding. The supplied
// repository receives the same validated aggregate and creation receipt as the
// ordinary production repository.
func (s *CompetitionCreationService) EnsureCompetitionWithDelegationUsingRepository(
	ctx context.Context,
	caller contract4competios.CallerContext,
	commandID string,
	input NewCompetitionInput,
	delegation CompetitionCreationDelegation,
	repository CompetitionCreationRepository,
) (CreateCompetitionOutcome, *Competition, error) {
	if repository == nil {
		return CreateCompetitionOutcome{}, nil, ErrPortNotConfigured
	}
	return s.ensureCompetition(ctx, caller, commandID, input, &delegation, repository)
}

func (s *CompetitionCreationService) ensureCompetition(
	ctx context.Context,
	caller contract4competios.CallerContext,
	commandID string,
	input NewCompetitionInput,
	delegation *CompetitionCreationDelegation,
	creationRepository CompetitionCreationRepository,
) (CreateCompetitionOutcome, *Competition, error) {
	if commandID == "" || !validAuthenticatedEnrollmentCaller(caller) || validateCompetitionInput(input) != nil {
		return CreateCompetitionOutcome{}, nil, ErrInvalidCommand
	}
	request := CompetitionCreationAuthorityRequest{CommandID: commandID, CompetitionID: input.ID, OwnerSpaceID: input.OwnerSpaceID, ActorID: string(caller.Principal.ActorID)}
	if delegation != nil && !validCompetitionCreationDelegation(*delegation, request, s.clock().UTC()) {
		return CreateCompetitionOutcome{}, nil, contract4competios.ErrNotFound
	}
	reserved, err := s.authority.ReserveCompetitionCreation(ctx, caller, request)
	if err != nil || !validReservedCompetitionCreation(reserved, request, s.clock().UTC()) {
		return CreateCompetitionOutcome{}, nil, contract4competios.ErrNotFound
	}
	reserved.Reservation = canonicalAuthorityReservation(reserved.Reservation)
	if creationRepository == nil {
		creationRepository = s.creations
		if existing, getErr := s.service.repository.Get(ctx, input.ID); getErr == nil {
			return ensureExistingCompetition(existing, input)
		} else if !errors.Is(getErr, ErrCompetitionNotFound) {
			return CreateCompetitionOutcome{}, nil, getErr
		}
	}
	if err = s.service.rulesets.ValidateCompetition(ctx, rulesetRefFromInput(input)); err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	competition, err := NewCompetitionGenesisCandidate(input, commandID)
	if err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	if !s.clock().UTC().Before(reserved.Reservation.ExpiresAt) {
		return CreateCompetitionOutcome{}, nil, contract4competios.ErrNotFound
	}
	outcome := CreateCompetitionOutcome{CompetitionID: competition.ID}
	stored, created, err := creationRepository.EnsureCompetitionCreation(ctx, competition, CompetitionCreationReceipt{Request: request, Authority: reserved.Reservation, Delegation: delegation})
	if err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	if !created {
		return ensureExistingCompetition(stored, input)
	}
	return outcome, stored, nil
}

// NewCompetitionGenesisCandidate creates the only aggregate shape accepted by
// protected-creation repositories: exactly one, version-one create receipt.
// It is exported for adapter conformance fixtures and never bypasses domain
// command recording.
func NewCompetitionGenesisCandidate(input NewCompetitionInput, commandID string) (*Competition, error) {
	competition, err := NewCompetition(input)
	if err != nil {
		return nil, err
	}
	hash, _, err := competition.checkCommand(commandID, "create-competition", input)
	if err != nil {
		return nil, err
	}
	outcome := CreateCompetitionOutcome{CompetitionID: competition.ID}
	competition.recordCommand(commandID, "create-competition", hash, outcome, input.CreatedAt)
	return competition, nil
}

// creationInput returns the terms that the Competition was created with, apart
// from the defaults that the constructor made explicit.
func (c *Competition) creationInput() NewCompetitionInput {
	return NewCompetitionInput{
		ID:                       c.ID,
		Name:                     c.Name,
		OwnerSpaceID:             c.OwnerSpaceID,
		LeagueSpaceID:            c.LeagueSpaceID,
		GameID:                   c.GameID,
		RulesetVersion:           c.RulesetVersion,
		ParticipantKind:          c.ParticipantKind,
		Visibility:               c.Visibility,
		EnrollmentPolicy:         c.EnrollmentPolicy,
		Format:                   c.Format,
		RosterPolicy:             c.RosterPolicy,
		PostLockWithdrawalPolicy: c.PostLockWithdrawalPolicy,
		ExecutionPolicy:          c.ExecutionPolicy,
		CreatedAt:                c.CreatedAt,
	}
}

func validReservedCompetitionCreation(reserved ReservedCompetitionOrganiserIdentity, request CompetitionCreationAuthorityRequest, now time.Time) bool {
	reservation := reserved.Reservation
	return request.CommandID != "" && request.CompetitionID != "" && request.OwnerSpaceID != "" &&
		reserved.UserID != "" && reserved.SpaceID == request.OwnerSpaceID && reserved.Role != "" && reserved.EvidenceID != "" &&
		reservation.ProviderID != "" && reservation.ReservationID != "" && reservation.CommandID == request.CommandID &&
		reservation.SubjectUserID == reserved.UserID && reservation.ActorRole == reserved.Role &&
		reservation.ScopeID == string(request.OwnerSpaceID) && reservation.Decision == EnrollmentAuthorityCompetitionCreation &&
		reservation.Revision != "" && reservation.EvidenceID == reserved.EvidenceID &&
		!reservation.ReservedAt.IsZero() && !reservation.ExpiresAt.IsZero() && reservation.ExpiresAt.After(reservation.ReservedAt) &&
		reservation.ExpiresAt.Sub(reservation.ReservedAt) <= maxManagedAuthorityReservationTTL &&
		!now.Before(reservation.ReservedAt) && now.Before(reservation.ExpiresAt)
}

func validCompetitionCreationDelegation(delegation CompetitionCreationDelegation, request CompetitionCreationAuthorityRequest, now time.Time) bool {
	return validCompetitionCreationDelegationStructure(delegation, request) &&
		!now.Before(delegation.ReservedAt) && now.Before(delegation.ExpiresAt)
}

func validCompetitionCreationDelegationStructure(delegation CompetitionCreationDelegation, request CompetitionCreationAuthorityRequest) bool {
	return validCompetitionCreationValue(delegation.ProviderID, 256) && validCompetitionCreationValue(delegation.ReservationID, 256) &&
		validCompetitionCreationValue(delegation.RootCommandID, 128) &&
		delegation.CommandID == request.CommandID && delegation.ActorID == request.ActorID && delegation.SpaceID == request.OwnerSpaceID &&
		validCompetitionCreationValue(delegation.ActorID, 128) && validCompetitionCreationValue(string(delegation.SpaceID), 128) &&
		delegation.Purpose == CompetitionCreationDelegationPurposeReferenceBootstrap &&
		validCompetitionCreationValue(delegation.Revision, 256) && validCompetitionCreationValue(delegation.EvidenceID, 256) &&
		!delegation.ReservedAt.IsZero() && !delegation.ExpiresAt.IsZero() && delegation.ExpiresAt.After(delegation.ReservedAt) &&
		delegation.ExpiresAt.Sub(delegation.ReservedAt) <= maxManagedAuthorityReservationTTL
}

// ValidCompetitionCreationReceipt is the transaction-local validation used by
// every repository adapter before it reads or writes a stable Competition ID.
func ValidCompetitionCreationReceiptAt(receipt CompetitionCreationReceipt, now time.Time) bool {
	if !ValidCompetitionCreationReceipt(receipt) {
		return false
	}
	reservation := receipt.Authority
	if now.Before(reservation.ReservedAt) || !now.Before(reservation.ExpiresAt) {
		return false
	}
	return receipt.Delegation == nil || (!now.Before(receipt.Delegation.ReservedAt) && now.Before(receipt.Delegation.ExpiresAt))
}

// ValidCompetitionCreationReceipt validates the immutable persisted shape
// without requiring its short-lived authority windows to still be current.
func ValidCompetitionCreationReceipt(receipt CompetitionCreationReceipt) bool {
	request, reservation := receipt.Request, receipt.Authority
	valid := validCompetitionCreationValue(request.CommandID, 128) && ValidateCompetitionID(request.CompetitionID) == nil &&
		validCompetitionCreationValue(string(request.OwnerSpaceID), 128) && validCompetitionCreationValue(request.ActorID, 128) &&
		validCompetitionCreationValue(reservation.ProviderID, 256) && validCompetitionCreationValue(reservation.ReservationID, 256) &&
		reservation.CommandID == request.CommandID && validCompetitionCreationValue(reservation.SubjectUserID, 256) &&
		validCompetitionCreationValue(reservation.ActorRole, 128) && reservation.ScopeID == string(request.OwnerSpaceID) &&
		reservation.Decision == EnrollmentAuthorityCompetitionCreation && validCompetitionCreationValue(reservation.Revision, 256) &&
		validCompetitionCreationValue(reservation.EvidenceID, 256) &&
		!reservation.ReservedAt.IsZero() && !reservation.ExpiresAt.IsZero() && reservation.ExpiresAt.After(reservation.ReservedAt) &&
		reservation.ExpiresAt.Sub(reservation.ReservedAt) <= maxManagedAuthorityReservationTTL
	if !valid || receipt.Delegation == nil {
		return valid && receipt.Delegation == nil
	}
	return validCompetitionCreationDelegationStructure(*receipt.Delegation, request)
}

// ValidCompetitionGenesisCandidate verifies that a protected creation write is
// the exact version-one aggregate produced by the receipt's create-competition
// command. Authority-window freshness is deliberately checked separately at
// commit time, so replay/repair validation remains possible after expiry.
func ValidCompetitionGenesisCandidate(candidate *Competition, receipt CompetitionCreationReceipt) bool {
	if !ValidCompetitionCreationReceipt(receipt) || !validCompetitionCreationAggregate(candidate, receipt) ||
		candidate.Version != 1 || len(candidate.ProcessedCommands) != 1 {
		return false
	}
	return validCompetitionCreationCommand(candidate, receipt)
}

// ValidLoadedCompetitionCreation verifies an aggregate that may have evolved
// after genesis still retains its immutable, version-one creation receipt.
func ValidLoadedCompetitionCreation(candidate *Competition, receipt CompetitionCreationReceipt) bool {
	return ValidCompetitionCreationReceipt(receipt) && validCompetitionCreationAggregate(candidate, receipt) &&
		validCompetitionCreationCommand(candidate, receipt)
}

func validCompetitionCreationAggregate(candidate *Competition, receipt CompetitionCreationReceipt) bool {
	return candidate != nil && candidate.ID == receipt.Request.CompetitionID &&
		candidate.OwnerSpaceID == receipt.Request.OwnerSpaceID && candidate.Validate() == nil
}

func validCompetitionCreationCommand(candidate *Competition, receipt CompetitionCreationReceipt) bool {
	processed, exists := candidate.ProcessedCommands[receipt.Request.CommandID]
	if !exists || processed.Action != "create-competition" || processed.PreviousAggregateVersion != 0 ||
		processed.ReservedAggregateVersion != 0 || processed.AggregateVersion != 1 ||
		!processed.ProcessedAt.Equal(candidate.CreatedAt) {
		return false
	}
	// The constructor canonicalises an omitted withdrawal policy. The command
	// hash was intentionally recorded from the caller input, so accept either
	// the explicit canonical value or the one legacy-equivalent omission.
	input := candidate.creationInput()
	if processed.PayloadHash != commandPayloadHash("create-competition", input) {
		input.PostLockWithdrawalPolicy = ""
		if processed.PayloadHash != commandPayloadHash("create-competition", input) {
			return false
		}
	}
	var outcome CreateCompetitionOutcome
	return json.Unmarshal(processed.Outcome, &outcome) == nil && !outcome.Replayed && outcome.CompetitionID == candidate.ID
}

func validCompetitionCreationValue(value string, maximum int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= maximum
}

func ensureExistingCompetition(existing *Competition, input NewCompetitionInput) (CreateCompetitionOutcome, *Competition, error) {
	if existing == nil {
		return CreateCompetitionOutcome{}, nil, ErrInvalidCompetition
	}
	candidate, err := NewCompetition(input)
	if err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	if !SameImmutableCompetition(existing, candidate) {
		return CreateCompetitionOutcome{}, nil, ErrCommandConflict
	}
	clone, err := CloneCompetition(existing)
	return CreateCompetitionOutcome{CompetitionID: existing.ID, Replayed: true}, clone, err
}

// SameImmutableCompetition compares the stable configuration used by atomic
// creation repositories when an existing aggregate is encountered.
func SameImmutableCompetition(existing, candidate *Competition) bool {
	return existing != nil && candidate != nil &&
		existing.ID == candidate.ID && existing.Name == candidate.Name && existing.OwnerSpaceID == candidate.OwnerSpaceID &&
		existing.LeagueSpaceID == candidate.LeagueSpaceID && existing.GameID == candidate.GameID &&
		existing.RulesetVersion == candidate.RulesetVersion && existing.ParticipantKind == candidate.ParticipantKind &&
		existing.Visibility == candidate.Visibility && existing.EnrollmentPolicy == candidate.EnrollmentPolicy &&
		existing.Format == candidate.Format && existing.RosterPolicy == candidate.RosterPolicy &&
		existing.PostLockWithdrawalPolicy == candidate.PostLockWithdrawalPolicy && sameExecutionPolicy(existing.ExecutionPolicy, candidate.ExecutionPolicy) && existing.CreatedAt.Equal(candidate.CreatedAt)
}

func sameExecutionPolicy(left, right ExecutionPolicy) bool {
	if left.Kind != right.Kind || (left.ParticipantScheduled == nil) != (right.ParticipantScheduled == nil) || (left.ProviderExecuted == nil) != (right.ProviderExecuted == nil) {
		return false
	}
	if left.ParticipantScheduled != nil && *left.ParticipantScheduled != *right.ParticipantScheduled {
		return false
	}
	return left.ProviderExecuted == nil || *left.ProviderExecuted == *right.ProviderExecuted
}
