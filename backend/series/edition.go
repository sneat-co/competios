package series

import (
	"context"
	"errors"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

type EditionCreationAudit struct {
	Provenance BootstrapProvenance                    `json:"provenance"`
	Authority  ReferenceBootstrapAuthorityReservation `json:"authority"`
}

type EditionCompetitionBinding struct {
	CompetitionID competios.CompetitionID                `json:"competitionID"`
	Provenance    BootstrapProvenance                    `json:"provenance"`
	Authority     ReferenceBootstrapAuthorityReservation `json:"authority"`
}

// Edition is the Competios-owned immutable Series season/edition record. The
// target binding is write-once; changing it requires a new Edition ID.
type Edition struct {
	SpaceID SpaceID                    `json:"spaceID"`
	ID      EditionID                  `json:"id"`
	Slug    string                     `json:"slug"`
	Name    string                     `json:"name"`
	Created EditionCreationAudit       `json:"created"`
	Target  *EditionCompetitionBinding `json:"target,omitempty"`
}

type CompetitionSeriesReference struct {
	SeriesSpaceID SpaceID   `json:"seriesSpaceID"`
	EditionID     EditionID `json:"editionID"`
}

// CompetitionWithSeriesReference is an additive read projection for callers
// that need the optional Series/Edition link beside a Competition. Keeping the
// reference in this projection preserves source compatibility for positional
// literals of the released competios.Competition aggregate.
type CompetitionWithSeriesReference struct {
	Competition *competios.Competition      `json:"competition"`
	Series      *CompetitionSeriesReference `json:"series,omitempty"`
}

const MaxEditionSummaryPageSize = 50

// EditionSummary is the bounded public discovery projection. Authority audit
// data stays on the aggregate and is never required by catalogue clients.
type EditionSummary struct {
	// Deliberately route-safe: the public catalogue must not disclose storage
	// identifiers, target identifiers, or bootstrap authority/audit material.
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// EditionSummaryPage is ordered by public Edition slug. NextPageToken is the
// last slug in this page and must be passed back unchanged by callers.
type EditionSummaryPage struct {
	Editions      []EditionSummary `json:"editions"`
	NextPageToken string           `json:"nextPageToken,omitempty"`
}

// EditionRepository owns both the immutable Edition and its unique target
// index. Both writes validate authority at their transaction's commit clock.
type EditionRepository interface {
	EnsureEdition(context.Context, Edition, time.Time) (edition Edition, created bool, err error)
	GetEdition(context.Context, SpaceID, EditionID) (Edition, error)
	GetEditionBySlug(context.Context, SpaceID, string) (EditionSummary, error)
	ListEditionSummaries(context.Context, SpaceID, string, int) (EditionSummaryPage, error)
	GetCompetitionSeriesReference(context.Context, competios.CompetitionID) (CompetitionSeriesReference, error)
}

// EditionSlugIdentityRepository is the narrow, trusted internal join used by
// transports which have already resolved a public Series to its Space. Unlike
// GetEditionBySlug, it returns the aggregate ID needed by protected commands.
// Implementations must validate the slug index and the Edition aggregate as
// one read; callers still re-read the aggregate before using the result.
//
// This is intentionally separate from EditionRepository: public discovery
// stays unable to learn storage identifiers, while a host-composed facade can
// prove the complete Space/slug/ID closure.
type EditionSlugIdentityRepository interface {
	GetEdition(context.Context, SpaceID, EditionID) (Edition, error)
	ResolveEditionIDBySlug(context.Context, SpaceID, string) (EditionID, error)
}

// SeriesSlugResolver is the narrow catalogue port needed by public Edition
// discovery. The client supplies public slugs; the owning Space ID remains an
// internal join key.
type SeriesSlugResolver interface {
	GetBySlug(context.Context, string) (*Series, error)
}

// EditionTargetCompetitionRepository commits the Edition forward binding,
// globally unique target index, protected Competition creation receipt, and
// Competition aggregate as one transaction. Implementations reject every
// mixed pre-existing state.
type EditionTargetCompetitionRepository interface {
	EnsureEditionTargetCompetition(
		context.Context,
		SpaceID,
		EditionID,
		EditionCompetitionBinding,
		*competios.Competition,
		competios.CompetitionCreationReceipt,
	) (competition *competios.Competition, created bool, err error)
}

type EditionService struct {
	repository EditionRepository
	clock      func() time.Time
}

// EditionDiscoveryService joins the public Series slug to its internal Space
// ID before reading an Edition. No host- or game-specific identifier crosses
// this contract.
type EditionDiscoveryService struct {
	series   SeriesSlugResolver
	editions EditionRepository
}

func NewEditionDiscoveryService(seriesResolver SeriesSlugResolver, editions EditionRepository) (*EditionDiscoveryService, error) {
	if seriesResolver == nil || editions == nil {
		return nil, ErrPortNotConfigured
	}
	return &EditionDiscoveryService{series: seriesResolver, editions: editions}, nil
}

func (s *EditionDiscoveryService) GetEditionBySlug(ctx context.Context, seriesSlug, editionSlug string) (EditionSummary, error) {
	spaceID, err := s.resolveSeriesSpaceID(ctx, seriesSlug)
	if err != nil {
		return EditionSummary{}, err
	}
	return s.editions.GetEditionBySlug(ctx, spaceID, editionSlug)
}

func (s *EditionDiscoveryService) ListEditionSummaries(ctx context.Context, seriesSlug, pageToken string, limit int) (EditionSummaryPage, error) {
	spaceID, err := s.resolveSeriesSpaceID(ctx, seriesSlug)
	if err != nil {
		return EditionSummaryPage{}, err
	}
	return s.editions.ListEditionSummaries(ctx, spaceID, pageToken, limit)
}

func (s *EditionDiscoveryService) resolveSeriesSpaceID(ctx context.Context, slug string) (SpaceID, error) {
	if !validSlug(slug) {
		return "", ErrInvalidSeries
	}
	catalogue, err := s.series.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if catalogue == nil || catalogue.Visibility != VisibilityPublic {
		// Missing and unlisted catalogues intentionally have the same public
		// result. In particular, do not call the Edition repository first.
		return "", ErrSeriesNotFound
	}
	if catalogue.Slug != slug || !validBoundedBootstrapValue(string(catalogue.SpaceID), MaxReferenceBootstrapSpaceIDLength) {
		return "", ErrInvalidSeries
	}
	return catalogue.SpaceID, nil
}

func NewEditionService(repository EditionRepository, clock func() time.Time) (*EditionService, error) {
	if repository == nil {
		return nil, ErrPortNotConfigured
	}
	if clock == nil {
		clock = time.Now
	}
	return &EditionService{repository: repository, clock: clock}, nil
}

func (s *EditionService) EnsureEdition(ctx context.Context, request EnsureEditionRequest) error {
	edition := Edition{
		SpaceID: request.SpaceID, ID: request.Spec.ID, Slug: request.Spec.Slug, Name: request.Spec.Name,
		Created: EditionCreationAudit{Provenance: request.Provenance, Authority: request.AuthorityReservation},
	}
	now := s.clock().UTC()
	if !ValidEditionAtCommit(edition, now) {
		return ErrInvalidSeries
	}
	stored, _, err := s.repository.EnsureEdition(ctx, edition, now)
	if err != nil {
		return err
	}
	if stored.SpaceID != edition.SpaceID || stored.ID != edition.ID || stored.Slug != edition.Slug || stored.Name != edition.Name {
		return ErrCommandConflict
	}
	return nil
}

func (s *EditionService) GetEdition(ctx context.Context, spaceID SpaceID, editionID EditionID) (Edition, error) {
	return s.repository.GetEdition(ctx, spaceID, editionID)
}

func (s *EditionService) GetEditionBySlug(ctx context.Context, spaceID SpaceID, slug string) (EditionSummary, error) {
	return s.repository.GetEditionBySlug(ctx, spaceID, slug)
}

func (s *EditionService) ListEditionSummaries(ctx context.Context, spaceID SpaceID, pageToken string, limit int) (EditionSummaryPage, error) {
	return s.repository.ListEditionSummaries(ctx, spaceID, pageToken, limit)
}

func (s *EditionService) GetCompetitionSeriesReference(ctx context.Context, competitionID competios.CompetitionID) (CompetitionSeriesReference, error) {
	return s.repository.GetCompetitionSeriesReference(ctx, competitionID)
}

// ProjectCompetition adds the optional Series/Edition reference without
// changing the released Competition aggregate shape.
func (s *EditionService) ProjectCompetition(ctx context.Context, competition *competios.Competition) (CompetitionWithSeriesReference, error) {
	clone, err := competios.CloneCompetition(competition)
	if err != nil {
		return CompetitionWithSeriesReference{}, err
	}
	projection := CompetitionWithSeriesReference{Competition: clone}
	reference, err := s.repository.GetCompetitionSeriesReference(ctx, clone.ID)
	if errors.Is(err, ErrEditionNotFound) {
		return projection, nil
	}
	if err != nil {
		return CompetitionWithSeriesReference{}, err
	}
	projection.Series = &reference
	return projection, nil
}

// ValidEditionAtCommit is the transaction-local validation shared by all
// EditionRepository adapters.
func ValidEditionAtCommit(edition Edition, now time.Time) bool {
	return validBoundedBootstrapValue(string(edition.SpaceID), MaxReferenceBootstrapSpaceIDLength) &&
		validBoundedBootstrapValue(string(edition.ID), MaxReferenceBootstrapCommandIDLength) && validSlug(edition.Slug) &&
		validBoundedBootstrapValue(edition.Name, MaxReferenceBootstrapDisplayLength) && edition.Target == nil &&
		edition.Created.Provenance.Stage == BootstrapStageEdition &&
		ValidReferenceBootstrapAuthorityReservation(edition.Created.Authority, edition.Created.Provenance, edition.SpaceID, now)
}

// ValidEditionBindingAtCommit is the transaction-local validation shared by
// all EditionRepository adapters.
func ValidEditionBindingAtCommit(spaceID SpaceID, editionID EditionID, binding EditionCompetitionBinding, now time.Time) bool {
	return validBoundedBootstrapValue(string(spaceID), MaxReferenceBootstrapSpaceIDLength) &&
		validBoundedBootstrapValue(string(editionID), MaxReferenceBootstrapCommandIDLength) &&
		competios.ValidateCompetitionID(binding.CompetitionID) == nil &&
		binding.Provenance.Stage == BootstrapStageCompetition &&
		ValidReferenceBootstrapAuthorityReservation(binding.Authority, binding.Provenance, spaceID, now)
}

// ValidEditionCompetitionCreationReceipt binds the generic protected
// Competition receipt exactly to the Edition's immutable target audit.
func ValidEditionCompetitionCreationReceipt(
	receipt competios.CompetitionCreationReceipt,
	binding EditionCompetitionBinding,
	spaceID SpaceID,
) bool {
	if !competios.ValidCompetitionCreationReceipt(receipt) || receipt.Delegation == nil ||
		binding.Provenance.Stage != BootstrapStageCompetition ||
		!reservationStructurallyBinds(binding.Authority, binding.Provenance, spaceID) {
		return false
	}
	request, delegation := receipt.Request, receipt.Delegation
	return request.CompetitionID == binding.CompetitionID && request.OwnerSpaceID == competios.SpaceID(spaceID) &&
		request.CommandID == binding.Provenance.StageCommandID && request.ActorID == binding.Provenance.ActorID &&
		delegation.ProviderID == binding.Authority.ProviderID && delegation.ReservationID == binding.Authority.ReservationID &&
		delegation.RootCommandID == binding.Provenance.RootCommandID && delegation.CommandID == binding.Provenance.StageCommandID &&
		delegation.ActorID == binding.Provenance.ActorID && delegation.SpaceID == competios.SpaceID(spaceID) &&
		delegation.Purpose == competios.CompetitionCreationDelegationPurposeReferenceBootstrap &&
		delegation.Revision == binding.Authority.Revision && delegation.EvidenceID == binding.Authority.EvidenceID &&
		delegation.ReservedAt.Equal(binding.Authority.ReservedAt) && delegation.ExpiresAt.Equal(binding.Authority.ExpiresAt)
}

// EditionSummaryFromEdition returns the public projection after validating the
// persisted aggregate. A malformed aggregate never becomes catalogue data.
func EditionSummaryFromEdition(edition Edition) (EditionSummary, error) {
	if ValidatePersistedEdition(edition) != nil {
		return EditionSummary{}, ErrInvalidSeries
	}
	return EditionSummary{Slug: edition.Slug, Name: edition.Name}, nil
}

// EditionSummaryMatchesEdition verifies both the public fields and optional
// Competition reference against the authoritative Edition aggregate.
func EditionSummaryMatchesEdition(summary EditionSummary, edition Edition) bool {
	expected, err := EditionSummaryFromEdition(edition)
	return err == nil && summary == expected
}

func ValidEditionSummaryPageRequest(spaceID SpaceID, pageToken string, limit int) bool {
	return validBoundedBootstrapValue(string(spaceID), MaxReferenceBootstrapSpaceIDLength) &&
		(pageToken == "" || validSlug(pageToken)) && limit > 0 && limit <= MaxEditionSummaryPageSize
}

// ValidatePersistedEdition rejects malformed or partially written Edition
// records before an adapter exposes them to the domain service.
func ValidatePersistedEdition(edition Edition) error {
	if !validBoundedBootstrapValue(string(edition.SpaceID), MaxReferenceBootstrapSpaceIDLength) ||
		!validBoundedBootstrapValue(string(edition.ID), MaxReferenceBootstrapCommandIDLength) || !validSlug(edition.Slug) ||
		!validBoundedBootstrapValue(edition.Name, MaxReferenceBootstrapDisplayLength) ||
		edition.Created.Provenance.Stage != BootstrapStageEdition ||
		!reservationStructurallyBinds(edition.Created.Authority, edition.Created.Provenance, edition.SpaceID) {
		return ErrInvalidSeries
	}
	if edition.Target != nil && (competios.ValidateCompetitionID(edition.Target.CompetitionID) != nil || edition.Target.Provenance.Stage != BootstrapStageCompetition ||
		!reservationStructurallyBinds(edition.Target.Authority, edition.Target.Provenance, edition.SpaceID)) {
		return ErrInvalidSeries
	}
	return nil
}

func reservationStructurallyBinds(reservation ReferenceBootstrapAuthorityReservation, provenance BootstrapProvenance, spaceID SpaceID) bool {
	return validReferenceBootstrapAuthorityReservationStructure(reservation, provenance, spaceID)
}

var _ EditionBootstrapPort = (*EditionService)(nil)
