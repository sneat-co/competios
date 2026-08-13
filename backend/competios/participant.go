package competios

import (
	"context"
	"time"
)

// ParticipantVersionID identifies an immutable participant version.
type ParticipantVersionID string

// Participant is a reusable Competios identity with an owner principal, kind,
// optional provider reference (for provider-entity kinds), viewer-safe profile
// and moderation state. It is a separate aggregate from a competition entry.
//
// OwnerPrincipal is the opaque authenticated subject of the person or
// organisation that owns this participant identity.
// ProviderRef is set only for provider-entity kinds. It is the opaque
// game-owned identity for this bot/agent, never a display name.
type Participant struct {
	ID              ParticipantID   `json:"id"`
	Kind            ParticipantKind `json:"kind"`
	OwnerPrincipal  string          `json:"ownerPrincipal"`
	ProviderRef     string          `json:"providerRef,omitempty"`
	DisplayName     string          `json:"displayName,omitempty"`
	ModerationState string          `json:"moderationState,omitempty"`
	CreatedAt       time.Time       `json:"createdAt"`
}

// ParticipantVersion is immutable and belongs to exactly one Participant. It
// carries a provider/version reference, canonical artifact digest, manifest
// schema identifier, generic capability/source attributes and a provenance
// receipt, but no game mechanics.
//
// ProviderVersionRef is the opaque game-owned version identity, e.g. a Chess
// Raiders bot version handle.
// ArtifactDigest is the Chess-retained artifact digest (sha256: prefixed) of
// the exact executable closure validated and retained by the provider.
// ManifestSchemaID identifies the manifest schema the provider used during
// the validate-and-retain step.
// ProvenanceReceipt is the opaque game-issued validate-and-retain receipt
// digest that proves the closure was accepted.
type ParticipantVersion struct {
	ID                 ParticipantVersionID `json:"id"`
	ParticipantID      ParticipantID        `json:"participantID"`
	ProviderVersionRef string               `json:"providerVersionRef,omitempty"`
	ArtifactDigest     string               `json:"artifactDigest,omitempty"`
	ManifestSchemaID   string               `json:"manifestSchemaID,omitempty"`
	ProvenanceReceipt  string               `json:"provenanceReceipt,omitempty"`
	CreatedAt          time.Time            `json:"createdAt"`
}

// ParticipantRepository is the port for reusable participant aggregates.
// Implementations are responsible for ensuring participant IDs are unique and
// that the stored kind is one of the supported ParticipantKind values.
type ParticipantRepository interface {
	CreateParticipant(ctx context.Context, participant *Participant) error
	GetParticipant(ctx context.Context, participantID ParticipantID) (*Participant, error)
}

// ParticipantVersionRepository is the port for immutable participant versions.
// Versions are append-only; once created they are never updated or deleted.
type ParticipantVersionRepository interface {
	CreateParticipantVersion(ctx context.Context, version *ParticipantVersion) error
	GetParticipantVersion(
		ctx context.Context,
		participantID ParticipantID,
		versionID ParticipantVersionID,
	) (*ParticipantVersion, error)
}
