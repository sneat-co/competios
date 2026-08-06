package series

import "context"

// SpacePort is implemented by the host's authoritative Space module. It must
// reject non-ordinary Spaces and Spaces where the Competios module is disabled.
type SpacePort interface {
	VerifyTournamentSeriesSpace(context.Context, SpaceID) error
	IsPublicSpace(context.Context, SpaceID) (bool, error)
}

// AuthorityPort maps current Space roles/permissions to narrow capabilities.
// It is called before a replay receipt is read so an authority change cannot
// reveal a prior protected outcome.
type AuthorityPort interface {
	Authorize(context.Context, SpaceID, string, Capability) error
}

// EditionPort is the host boundary for edition-specific eligibility and
// capacity policy. The aggregate performs the final per-edition reservation
// atomically with its own durable commitment history.
type EditionPort interface {
	Eligibility(context.Context, SpaceID, EditionID, CreatorID) error
	ConfirmedCapacity(context.Context, SpaceID, EditionID) (int, error)
	// ApplicationPrivacyNotice resolves an immutable, publicly readable
	// programme privacy notice. It deliberately returns presentation-safe copy
	// so acknowledgement validation and the public page cannot drift.
	ApplicationPrivacyNotice(context.Context, SpaceID, string) (PublicDocument, error)
	CurrentApplicationPrivacyNotice(context.Context, SpaceID) (PublicDocument, error)
	// ParticipationRequirements resolves the immutable, publicly readable
	// requirements document for one exact edition/version. Organisers may not
	// invite a creator with a label that cannot be rendered before acceptance.
	ParticipationRequirements(context.Context, SpaceID, EditionID, string) (PublicDocument, error)
}

// PublicDocument is the small, safe projection supplied by trusted edition or
// programme configuration. It intentionally has no origin, owner, contacts,
// authority evidence, or unbounded rich content.
type PublicDocument struct {
	Version string
	Title   string
	Blocks  []string
}

// AssociationPort supplies trusted, configured official evidence. A slug,
// name, rank, or client-provided flag can never establish this association.
type AssociationPort interface {
	OfficialAssociation(context.Context, SpaceID) (Association, error)
}

type Association struct {
	ID       string `json:"id,omitempty"`
	Official bool   `json:"official"`
}
