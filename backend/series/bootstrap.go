package series

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// BootstrapStage identifies a durable reference-bootstrap boundary. A retry
// uses a distinct, deterministic command ID at every boundary, so every owner
// can record its own audit receipt without inventing a game-specific workflow.
type BootstrapStage string

const (
	BootstrapStageClaim       BootstrapStage = "claim-bootstrap"
	BootstrapStageSpace       BootstrapStage = "ensure-space"
	BootstrapStageAssociation BootstrapStage = "ensure-official-association"
	BootstrapStageSeries      BootstrapStage = "ensure-series-catalogue"
	BootstrapStageEdition     BootstrapStage = "ensure-edition"
	BootstrapStageCompetition BootstrapStage = "ensure-target-competition"
)

// ReferenceBootstrapCommand is the durable business command for a complete
// reference setup. ActorID comes from the authenticated host context, never a
// client-controlled bootstrap payload.
type ReferenceBootstrapCommand struct {
	ID      string `json:"id"`
	ActorID string `json:"actorID"`
}

// BootstrapProvenance is persisted by every owning port as its command/audit
// evidence. StageCommandID is deterministic for a root command and stage.
type BootstrapProvenance struct {
	RootCommandID  string         `json:"rootCommandID"`
	StageCommandID string         `json:"stageCommandID"`
	ActorID        string         `json:"actorID"`
	Stage          BootstrapStage `json:"stage"`
}

const MaxReferenceBootstrapAuthorityReservationTTL = 5 * time.Minute

const (
	MaxReferenceBootstrapCommandIDLength = 128
	MaxReferenceBootstrapActorIDLength   = 128
	MaxReferenceBootstrapOpaqueIDLength  = 256
	MaxReferenceBootstrapSpaceIDLength   = 128
	MaxReferenceBootstrapDisplayLength   = 200
	ReferenceBootstrapFingerprintLength  = sha256.Size * 2
)

// ReferenceBootstrapAuthorityReservation is trusted, provider-issued proof
// that one current principal may perform one bootstrap stage. Storage ports
// validate and bind it inside their commit; they never call an external
// authority service from a transaction callback.
type ReferenceBootstrapAuthorityReservation struct {
	ProviderID    string `json:"providerID"`
	ReservationID string `json:"reservationID"`
	// CommandDigest is the provider's opaque digest for its bounded command
	// label. It lets a transaction-bound provider validator reconstruct the
	// exact reservation without ever persisting the provider's raw command.
	CommandDigest  string         `json:"commandDigest"`
	RootCommandID  string         `json:"rootCommandID"`
	StageCommandID string         `json:"stageCommandID"`
	ActorID        string         `json:"actorID"`
	SpaceID        SpaceID        `json:"spaceID"`
	Stage          BootstrapStage `json:"stage"`
	Revision       string         `json:"revision"`
	EvidenceID     string         `json:"evidenceID"`
	ReservedAt     time.Time      `json:"reservedAt"`
	ExpiresAt      time.Time      `json:"expiresAt"`
}

// TournamentSeriesSpaceSpec identifies the ordinary Space that owns the
// series. The Space port must ensure the Competios capability atomically with
// the current-authority check; this package never models Space membership.
type TournamentSeriesSpaceSpec struct {
	ID SpaceID `json:"id"`
}

// OfficialAssociationSpec requests a pre-configured, trusted association. A
// nil association is a community series, not a failed official lookup.
type OfficialAssociationSpec struct {
	ID string `json:"id"`
}

// SeriesCatalogueSpec configures the aggregate that feeds the Series public
// catalogue. Its aggregate ID is always the owning Space ID.
type SeriesCatalogueSpec struct {
	Slug              string     `json:"slug"`
	Name              string     `json:"name"`
	Visibility        Visibility `json:"visibility"`
	EditorialRank     int        `json:"editorialRank"`
	ConfirmedCapacity int        `json:"confirmedCapacity"`
}

// EditionSpec is deliberately generic: a host owns calendar/display detail,
// while Competios binds a durable edition ID to this Series.
type EditionSpec struct {
	ID   EditionID `json:"id"`
	Slug string    `json:"slug"`
	Name string    `json:"name"`
}

// TargetCompetitionSpec uses Competios' existing game-agnostic competition
// descriptor. Its ID is stable and its OwnerSpaceID must be the series Space.
type TargetCompetitionSpec struct {
	Input competios.NewCompetitionInput `json:"input"`
}

// ReferenceBootstrapConfig is the complete immutable reference setup. Reusing
// its command ID with any differing field is rejected by the durable ledger
// before a port is called.
type ReferenceBootstrapConfig struct {
	Command     ReferenceBootstrapCommand `json:"command"`
	Space       TournamentSeriesSpaceSpec `json:"space"`
	Association *OfficialAssociationSpec  `json:"association,omitempty"`
	Series      SeriesCatalogueSpec       `json:"series"`
	Edition     EditionSpec               `json:"edition"`
	Competition TargetCompetitionSpec     `json:"competition"`
}

// ReferenceBootstrapClaim binds a root command ID to a canonical payload
// fingerprint. Implementations must serialize this operation globally by
// command ID and reject a conflicting fingerprint.
type ReferenceBootstrapClaim struct {
	CommandID   string `json:"commandID"`
	Fingerprint string `json:"fingerprint"`
}

type ReferenceBootstrapLedger interface {
	// ClaimReferenceBootstrap MUST validate and bind authority inside the same
	// serialized write that reads/replays/compares the claim. It must perform no
	// external authority call from a storage transaction callback.
	ClaimReferenceBootstrap(context.Context, ReferenceBootstrapClaim, ReferenceBootstrapAuthorityReservation) error
}

// ReferenceBootstrapAuthorizer is checked immediately before every owned
// write. Each concrete Ensure port must repeat the equivalent authority check
// inside its own commit transaction; a preflight alone is not sufficient when
// a role can be revoked concurrently.
type ReferenceBootstrapAuthorizer interface {
	ReserveReferenceBootstrapAuthority(context.Context, BootstrapProvenance, SpaceID) (ReferenceBootstrapAuthorityReservation, error)
}

type EnsureTournamentSeriesSpaceRequest struct {
	Spec                 TournamentSeriesSpaceSpec              `json:"spec"`
	Provenance           BootstrapProvenance                    `json:"provenance"`
	AuthorityReservation ReferenceBootstrapAuthorityReservation `json:"authorityReservation"`
}

// TournamentSeriesSpaceBootstrapPort owns ordinary-Space classification and
// the Competios capability. It must reject any non-ordinary target and perform
// its current-authority check atomically with an actual write.
type TournamentSeriesSpaceBootstrapPort interface {
	EnsureTournamentSeriesSpace(context.Context, EnsureTournamentSeriesSpaceRequest) error
}

type EnsureOfficialAssociationRequest struct {
	SpaceID              SpaceID                                `json:"spaceID"`
	Spec                 OfficialAssociationSpec                `json:"spec"`
	Provenance           BootstrapProvenance                    `json:"provenance"`
	AuthorityReservation ReferenceBootstrapAuthorityReservation `json:"authorityReservation"`
}

// OfficialAssociationBootstrapPort owns trusted association evidence. It must
// never infer official status from a slug, name, or caller-provided boolean.
type OfficialAssociationBootstrapPort interface {
	EnsureTrustedOfficialAssociation(context.Context, EnsureOfficialAssociationRequest) error
}

type EnsureSeriesCatalogueRequest struct {
	SpaceID              SpaceID                                `json:"spaceID"`
	Spec                 SeriesCatalogueSpec                    `json:"spec"`
	Provenance           BootstrapProvenance                    `json:"provenance"`
	AuthorityReservation ReferenceBootstrapAuthorityReservation `json:"authorityReservation"`
}

// SeriesCatalogueBootstrapPort owns the Series aggregate/catalogue record.
type SeriesCatalogueBootstrapPort interface {
	EnsureSeriesCatalogue(context.Context, EnsureSeriesCatalogueRequest) error
}

type EnsureEditionRequest struct {
	SpaceID              SpaceID                                `json:"spaceID"`
	Spec                 EditionSpec                            `json:"spec"`
	Provenance           BootstrapProvenance                    `json:"provenance"`
	AuthorityReservation ReferenceBootstrapAuthorityReservation `json:"authorityReservation"`
}

type EditionBootstrapPort interface {
	EnsureEdition(context.Context, EnsureEditionRequest) error
}

type EnsureTargetCompetitionRequest struct {
	SpaceID              SpaceID                                `json:"spaceID"`
	EditionID            EditionID                              `json:"editionID"`
	Spec                 TargetCompetitionSpec                  `json:"spec"`
	Provenance           BootstrapProvenance                    `json:"provenance"`
	AuthorityReservation ReferenceBootstrapAuthorityReservation `json:"authorityReservation"`
}

type TargetCompetitionBootstrapPort interface {
	EnsureTargetCompetition(context.Context, EnsureTargetCompetitionRequest) error
}

type ReferenceBootstrapper struct {
	ledger       ReferenceBootstrapLedger
	authority    ReferenceBootstrapAuthorizer
	spaces       TournamentSeriesSpaceBootstrapPort
	associations OfficialAssociationBootstrapPort
	series       SeriesCatalogueBootstrapPort
	editions     EditionBootstrapPort
	competitions TargetCompetitionBootstrapPort
	clock        func() time.Time
}

func NewReferenceBootstrapper(
	ledger ReferenceBootstrapLedger,
	authority ReferenceBootstrapAuthorizer,
	spaces TournamentSeriesSpaceBootstrapPort,
	associations OfficialAssociationBootstrapPort,
	seriesPort SeriesCatalogueBootstrapPort,
	editions EditionBootstrapPort,
	competitions TargetCompetitionBootstrapPort,
) (*ReferenceBootstrapper, error) {
	return NewReferenceBootstrapperWithClock(ledger, authority, spaces, associations, seriesPort, editions, competitions, time.Now)
}

func NewReferenceBootstrapperWithClock(
	ledger ReferenceBootstrapLedger,
	authority ReferenceBootstrapAuthorizer,
	spaces TournamentSeriesSpaceBootstrapPort,
	associations OfficialAssociationBootstrapPort,
	seriesPort SeriesCatalogueBootstrapPort,
	editions EditionBootstrapPort,
	competitions TargetCompetitionBootstrapPort,
	clock func() time.Time,
) (*ReferenceBootstrapper, error) {
	if ledger == nil || authority == nil || spaces == nil || seriesPort == nil || editions == nil || competitions == nil || clock == nil {
		return nil, ErrPortNotConfigured
	}
	return &ReferenceBootstrapper{
		ledger: ledger, authority: authority, spaces: spaces, associations: associations,
		series: seriesPort, editions: editions, competitions: competitions, clock: clock,
	}, nil
}

// Bootstrap ensures the complete reference setup in ownership order. It has no
// rollback path: each boundary is independently idempotent and stores the
// provenance it receives, so a retry after any partial failure resumes safely.
func (b *ReferenceBootstrapper) Bootstrap(ctx context.Context, config ReferenceBootstrapConfig) error {
	if err := validateReferenceBootstrap(config); err != nil {
		return err
	}
	fingerprint, err := referenceBootstrapFingerprint(config)
	if err != nil {
		return err
	}
	claimProvenance := bootstrapProvenance(config.Command, BootstrapStageClaim)
	claimAuthority, err := b.reserveAuthority(ctx, claimProvenance, config.Space.ID)
	if err != nil {
		return err
	}
	if err = b.ledger.ClaimReferenceBootstrap(ctx, ReferenceBootstrapClaim{CommandID: config.Command.ID, Fingerprint: fingerprint}, claimAuthority); err != nil {
		return err
	}
	space := config.Space.ID
	if err = b.ensure(ctx, config.Command, space, BootstrapStageSpace, func(provenance BootstrapProvenance, authority ReferenceBootstrapAuthorityReservation) error {
		return b.spaces.EnsureTournamentSeriesSpace(ctx, EnsureTournamentSeriesSpaceRequest{Spec: config.Space, Provenance: provenance, AuthorityReservation: authority})
	}); err != nil {
		return err
	}
	if config.Association != nil {
		if b.associations == nil {
			return ErrPortNotConfigured
		}
		if err = b.ensure(ctx, config.Command, space, BootstrapStageAssociation, func(provenance BootstrapProvenance, authority ReferenceBootstrapAuthorityReservation) error {
			return b.associations.EnsureTrustedOfficialAssociation(ctx, EnsureOfficialAssociationRequest{SpaceID: space, Spec: *config.Association, Provenance: provenance, AuthorityReservation: authority})
		}); err != nil {
			return err
		}
	}
	if err = b.ensure(ctx, config.Command, space, BootstrapStageSeries, func(provenance BootstrapProvenance, authority ReferenceBootstrapAuthorityReservation) error {
		return b.series.EnsureSeriesCatalogue(ctx, EnsureSeriesCatalogueRequest{SpaceID: space, Spec: config.Series, Provenance: provenance, AuthorityReservation: authority})
	}); err != nil {
		return err
	}
	if err = b.ensure(ctx, config.Command, space, BootstrapStageEdition, func(provenance BootstrapProvenance, authority ReferenceBootstrapAuthorityReservation) error {
		return b.editions.EnsureEdition(ctx, EnsureEditionRequest{SpaceID: space, Spec: config.Edition, Provenance: provenance, AuthorityReservation: authority})
	}); err != nil {
		return err
	}
	return b.ensure(ctx, config.Command, space, BootstrapStageCompetition, func(provenance BootstrapProvenance, authority ReferenceBootstrapAuthorityReservation) error {
		return b.competitions.EnsureTargetCompetition(ctx, EnsureTargetCompetitionRequest{SpaceID: space, EditionID: config.Edition.ID, Spec: config.Competition, Provenance: provenance, AuthorityReservation: authority})
	})
}

func (b *ReferenceBootstrapper) ensure(ctx context.Context, command ReferenceBootstrapCommand, spaceID SpaceID, stage BootstrapStage, ensure func(BootstrapProvenance, ReferenceBootstrapAuthorityReservation) error) error {
	provenance := bootstrapProvenance(command, stage)
	authority, err := b.reserveAuthority(ctx, provenance, spaceID)
	if err != nil {
		return err
	}
	return ensure(provenance, authority)
}

func (b *ReferenceBootstrapper) reserveAuthority(ctx context.Context, provenance BootstrapProvenance, spaceID SpaceID) (ReferenceBootstrapAuthorityReservation, error) {
	reservation, err := b.authority.ReserveReferenceBootstrapAuthority(ctx, provenance, spaceID)
	if err != nil || !ValidReferenceBootstrapAuthorityReservation(reservation, provenance, spaceID, b.clock().UTC()) {
		if err == nil {
			err = ErrReferenceBootstrapAuthority
		}
		return ReferenceBootstrapAuthorityReservation{}, errors.Join(ErrReferenceBootstrapAuthority, err)
	}
	reservation.ReservedAt = reservation.ReservedAt.UTC()
	reservation.ExpiresAt = reservation.ExpiresAt.UTC()
	return reservation, nil
}

func ValidReferenceBootstrapAuthorityReservation(reservation ReferenceBootstrapAuthorityReservation, provenance BootstrapProvenance, spaceID SpaceID, now time.Time) bool {
	return validReferenceBootstrapAuthorityReservationStructure(reservation, provenance, spaceID) &&
		!now.Before(reservation.ReservedAt) && now.Before(reservation.ExpiresAt)
}

func validReferenceBootstrapAuthorityReservationStructure(reservation ReferenceBootstrapAuthorityReservation, provenance BootstrapProvenance, spaceID SpaceID) bool {
	return validReferenceBootstrapProvenance(provenance) &&
		validBoundedBootstrapValue(reservation.ProviderID, MaxReferenceBootstrapOpaqueIDLength) &&
		validBoundedBootstrapValue(reservation.ReservationID, MaxReferenceBootstrapOpaqueIDLength) &&
		validBoundedBootstrapValue(reservation.RootCommandID, MaxReferenceBootstrapCommandIDLength) &&
		validBoundedBootstrapValue(reservation.StageCommandID, MaxReferenceBootstrapOpaqueIDLength) &&
		validBoundedBootstrapValue(reservation.ActorID, MaxReferenceBootstrapActorIDLength) &&
		validBoundedBootstrapValue(string(reservation.SpaceID), MaxReferenceBootstrapSpaceIDLength) &&
		validBoundedBootstrapValue(reservation.Revision, MaxReferenceBootstrapOpaqueIDLength) &&
		validBoundedBootstrapValue(reservation.EvidenceID, MaxReferenceBootstrapOpaqueIDLength) &&
		reservation.RootCommandID == provenance.RootCommandID && reservation.StageCommandID == provenance.StageCommandID &&
		reservation.ActorID == provenance.ActorID && reservation.SpaceID == spaceID && reservation.Stage == provenance.Stage &&
		!reservation.ReservedAt.IsZero() && !reservation.ExpiresAt.IsZero() &&
		reservation.ExpiresAt.After(reservation.ReservedAt) && reservation.ExpiresAt.Sub(reservation.ReservedAt) <= MaxReferenceBootstrapAuthorityReservationTTL
}

func validReferenceBootstrapProvenance(provenance BootstrapProvenance) bool {
	return validBootstrapStage(provenance.Stage) &&
		validBoundedBootstrapValue(provenance.RootCommandID, MaxReferenceBootstrapCommandIDLength) &&
		validBoundedBootstrapValue(provenance.StageCommandID, MaxReferenceBootstrapOpaqueIDLength) &&
		validBoundedBootstrapValue(provenance.ActorID, MaxReferenceBootstrapActorIDLength) &&
		provenance.StageCommandID == BootstrapStageCommandID(provenance.RootCommandID, provenance.Stage)
}

func validBootstrapStage(stage BootstrapStage) bool {
	switch stage {
	case BootstrapStageClaim, BootstrapStageSpace, BootstrapStageAssociation, BootstrapStageSeries, BootstrapStageEdition, BootstrapStageCompetition:
		return true
	default:
		return false
	}
}

// ValidReferenceBootstrapClaim bounds the durable claim before it becomes a
// Firestore document. The fingerprint is the canonical lower-case SHA-256
// encoding produced by referenceBootstrapFingerprint.
func ValidReferenceBootstrapClaim(claim ReferenceBootstrapClaim) bool {
	if !validBoundedBootstrapValue(claim.CommandID, MaxReferenceBootstrapCommandIDLength) ||
		len(claim.Fingerprint) != ReferenceBootstrapFingerprintLength ||
		claim.Fingerprint != strings.ToLower(claim.Fingerprint) {
		return false
	}
	_, err := hex.DecodeString(claim.Fingerprint)
	return err == nil
}

func validBoundedBootstrapValue(value string, maximum int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= maximum
}

func bootstrapProvenance(command ReferenceBootstrapCommand, stage BootstrapStage) BootstrapProvenance {
	return BootstrapProvenance{
		RootCommandID: command.ID, StageCommandID: BootstrapStageCommandID(command.ID, stage), ActorID: command.ActorID, Stage: stage,
	}
}

// BootstrapStageCommandID deterministically scopes an opaque child command to
// one root command and write boundary. It keeps raw operational IDs out of
// every child receipt while making replays stable across process restarts.
func BootstrapStageCommandID(commandID string, stage BootstrapStage) string {
	sum := sha256.Sum256([]byte("reference-bootstrap-v1\x00" + commandID + "\x00" + string(stage)))
	return "reference-bootstrap-v1-" + hex.EncodeToString(sum[:])
}

func validateReferenceBootstrap(config ReferenceBootstrapConfig) error {
	if !validBoundedBootstrapValue(config.Command.ID, MaxReferenceBootstrapCommandIDLength) ||
		!validBoundedBootstrapValue(config.Command.ActorID, MaxReferenceBootstrapActorIDLength) ||
		!validBoundedBootstrapValue(string(config.Space.ID), MaxReferenceBootstrapSpaceIDLength) ||
		!validSlug(config.Series.Slug) || !validBoundedBootstrapValue(config.Series.Name, MaxReferenceBootstrapDisplayLength) ||
		(config.Series.Visibility != VisibilityPublic && config.Series.Visibility != VisibilityUnlisted) ||
		config.Series.ConfirmedCapacity < 1 || config.Series.ConfirmedCapacity > 65535 ||
		!validBoundedBootstrapValue(string(config.Edition.ID), MaxReferenceBootstrapCommandIDLength) ||
		!validSlug(config.Edition.Slug) || !validBoundedBootstrapValue(config.Edition.Name, MaxReferenceBootstrapDisplayLength) {
		return ErrInvalidSeries
	}
	if config.Association != nil && !validBoundedBootstrapValue(config.Association.ID, MaxReferenceBootstrapCommandIDLength) {
		return ErrInvalidSeries
	}
	competition := config.Competition.Input
	if competition.OwnerSpaceID != competios.SpaceID(config.Space.ID) ||
		len(competition.Name) > MaxReferenceBootstrapDisplayLength ||
		len(competition.OwnerSpaceID) > MaxReferenceBootstrapSpaceIDLength ||
		len(competition.LeagueSpaceID) > MaxReferenceBootstrapSpaceIDLength ||
		len(competition.GameID) > MaxReferenceBootstrapCommandIDLength ||
		len(competition.RulesetVersion) > MaxReferenceBootstrapCommandIDLength {
		return ErrInvalidSeries
	}
	if _, err := competios.NewCompetition(competition); err != nil {
		return errors.Join(ErrInvalidSeries, err)
	}
	return nil
}

func referenceBootstrapFingerprint(config ReferenceBootstrapConfig) (string, error) {
	encoded, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
