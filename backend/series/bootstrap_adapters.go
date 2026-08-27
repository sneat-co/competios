package series

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// ServiceCatalogueBootstrapPort adapts the Series aggregate's existing
// idempotent Create facade to a reference-bootstrap boundary. The Service
// rechecks current Space capability and authority before the aggregate write.
type ServiceCatalogueBootstrapPort struct {
	service *Service
}

func NewServiceCatalogueBootstrapPort(service *Service) (*ServiceCatalogueBootstrapPort, error) {
	if service == nil {
		return nil, ErrPortNotConfigured
	}
	return &ServiceCatalogueBootstrapPort{service: service}, nil
}

func (p *ServiceCatalogueBootstrapPort) EnsureSeriesCatalogue(ctx context.Context, request EnsureSeriesCatalogueRequest) error {
	return p.service.EnsureBootstrapCatalogue(ctx, request)
}

var _ SeriesCatalogueBootstrapPort = (*ServiceCatalogueBootstrapPort)(nil)

// ServiceTargetCompetitionBootstrapPort adapts Competios' existing idempotent
// competition creation facade. Ruleset validation and durable create receipts
// remain in the competition service rather than being reimplemented here.
type ServiceTargetCompetitionBootstrapPort struct {
	service    *competios.CompetitionCreationService
	repository EditionTargetCompetitionRepository
}

func NewServiceTargetCompetitionBootstrapPort(service *competios.CompetitionCreationService, repository EditionTargetCompetitionRepository) (*ServiceTargetCompetitionBootstrapPort, error) {
	if service == nil || repository == nil {
		return nil, ErrPortNotConfigured
	}
	return &ServiceTargetCompetitionBootstrapPort{service: service, repository: repository}, nil
}

func (p *ServiceTargetCompetitionBootstrapPort) EnsureTargetCompetition(ctx context.Context, request EnsureTargetCompetitionRequest) error {
	caller := contract4competios.CallerContext{
		Principal: contract4competios.NewAuthenticatedPrincipal(contract4competios.ActorID(request.Provenance.ActorID)),
		SpaceID:   contract4competios.SpaceID(request.SpaceID),
	}
	authority := request.AuthorityReservation
	delegation := competios.CompetitionCreationDelegation{
		ProviderID: authority.ProviderID, ReservationID: authority.ReservationID, RootCommandID: authority.RootCommandID,
		CommandID: authority.StageCommandID, ActorID: authority.ActorID, SpaceID: competios.SpaceID(authority.SpaceID),
		Purpose: competios.CompetitionCreationDelegationPurposeReferenceBootstrap, Revision: authority.Revision, EvidenceID: authority.EvidenceID,
		ReservedAt: authority.ReservedAt, ExpiresAt: authority.ExpiresAt,
	}
	binding := EditionCompetitionBinding{
		CompetitionID: request.Spec.Input.ID,
		Provenance:    request.Provenance,
		Authority:     request.AuthorityReservation,
	}
	committer := editionTargetCompetitionCommitter{
		repository: p.repository,
		spaceID:    request.SpaceID,
		editionID:  request.EditionID,
		binding:    binding,
	}
	outcome, _, err := p.service.EnsureCompetitionWithDelegationUsingRepository(
		ctx, caller, request.Provenance.StageCommandID, request.Spec.Input, delegation, committer,
	)
	if err != nil {
		return err
	}
	if outcome.CompetitionID != request.Spec.Input.ID {
		return errors.Join(ErrInvalidSeries, competios.ErrInvalidCompetition)
	}
	return nil
}

type editionTargetCompetitionCommitter struct {
	repository EditionTargetCompetitionRepository
	spaceID    SpaceID
	editionID  EditionID
	binding    EditionCompetitionBinding
}

func (c editionTargetCompetitionCommitter) EnsureCompetitionCreation(
	ctx context.Context,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (*competios.Competition, bool, error) {
	return c.repository.EnsureEditionTargetCompetition(ctx, c.spaceID, c.editionID, c.binding, competition, receipt)
}

var _ competios.CompetitionCreationRepository = editionTargetCompetitionCommitter{}

var _ TargetCompetitionBootstrapPort = (*ServiceTargetCompetitionBootstrapPort)(nil)
