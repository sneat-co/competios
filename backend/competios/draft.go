package competios

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	draftExpiry              = 30 * 24 * time.Hour
	chessRaidersGameID       = "chess-raiders"
	draftCompetitionIDPrefix = "competition-draft-"
	defaultChessRaidersTitle = "Chess Raiders Cup"
	maxDraftIDLength         = 128
	maxDraftCommandIDLength  = 128
)

var (
	ErrInvalidDraft            = errors.New("competios: invalid draft")
	ErrInvalidDraftCommand     = errors.New("competios: invalid draft command")
	ErrDraftNotFound           = errors.New("competios: draft not found")
	ErrDraftUnauthorized       = errors.New("competios: draft not found")
	ErrDraftExpired            = errors.New("competios: draft has expired")
	ErrDraftClosed             = errors.New("competios: draft is closed")
	ErrDraftStaleVersion       = errors.New("competios: draft version is stale")
	ErrDraftMigrationRequired  = errors.New("competios: draft owner requires offline namespace migration")
	ErrEconomicModeUnavailable = errors.New("competios: economic mode is unavailable")
)

type DraftID string

type DraftState string

const (
	DraftStateActive    DraftState = "active"
	DraftStateSubmitted DraftState = "submitted"
	DraftStateAbandoned DraftState = "abandoned"
	DraftStateExpired   DraftState = "expired"
)

type EconomicMode string

const (
	EconomicModeFree EconomicMode = "free"
)

type DraftSeedingPolicy string

const (
	DraftSeedingPolicyRandom DraftSeedingPolicy = "random"
)

type DraftSchedulingPolicy string

const (
	DraftSchedulingPolicyAfterDraw DraftSchedulingPolicy = "after-draw"
)

type DraftOwnerKind string

const (
	DraftOwnerAuthenticated DraftOwnerKind = "authenticated"
	DraftOwnerProvisional   DraftOwnerKind = "provisional-telegram"
)

// DraftOwner is trusted owner context supplied by an application
// authority. The zero Kind is the persisted M1/M2 authenticated form. A
// provisional principal uses either an intended SpaceID or an opaque
// ContextRef, never both.
type DraftOwner struct {
	Kind       DraftOwnerKind `json:"kind,omitempty"`
	Subject    string         `json:"subject"`
	SpaceID    SpaceID        `json:"spaceID,omitempty"`
	ContextRef string         `json:"contextRef,omitempty"`
}

// DraftPrincipal is the released M1/M2 authenticated principal shape. Keep
// this exact two-field layout source-compatible for external positional
// literals. M3 provisional ownership uses the additive DraftOwner type.
type DraftPrincipal struct {
	Subject string  `json:"subject"`
	SpaceID SpaceID `json:"spaceID"`
}

type DraftContent struct {
	Title            string                `json:"title"`
	ParticipantKind  ParticipantKind       `json:"participantKind"`
	Visibility       Visibility            `json:"visibility"`
	EnrollmentPolicy EnrollmentPolicy      `json:"enrollmentPolicy"`
	Format           Format                `json:"format"`
	RosterPolicy     RosterPolicy          `json:"rosterPolicy"`
	SeedingPolicy    DraftSeedingPolicy    `json:"seedingPolicy"`
	SchedulingPolicy DraftSchedulingPolicy `json:"schedulingPolicy"`
	EconomicMode     EconomicMode          `json:"economicMode"`
}

type NewDraftInput struct {
	ID             DraftID
	OwnerSubject   string
	OwnerSpaceID   SpaceID
	GameID         string
	RulesetVersion string
	CreatedAt      time.Time
}

// NewProvisionalDraftInput is the additive M3 creation shape. The owner must
// contain exactly one intended Space or opaque context reference.
type NewProvisionalDraftInput struct {
	ID             DraftID
	Owner          DraftOwner
	GameID         string
	RulesetVersion string
	CreatedAt      time.Time
}

// DraftGenesis is the immutable creation snapshot. It makes accidental
// persistence rewrites of identity, ownership, pinned ruleset or the approved
// defaults detectable even when a later aggregate state is otherwise valid.
type DraftGenesis struct {
	ID              DraftID        `json:"id"`
	OwnerKind       DraftOwnerKind `json:"ownerKind,omitempty"`
	OwnerSubject    string         `json:"ownerSubject"`
	OwnerSpaceID    SpaceID        `json:"ownerSpaceID,omitempty"`
	OwnerContextRef string         `json:"ownerContextRef,omitempty"`
	GameID          string         `json:"gameID"`
	RulesetVersion  string         `json:"rulesetVersion"`
	CreatedAt       time.Time      `json:"createdAt"`
	DefaultContent  DraftContent   `json:"defaultContent"`
}

// DraftOwnershipClaim is the append-only, terminal ownership binding created
// while a provisional draft is claimed and submitted. Genesis remains the
// immutable provisional source so its pre-claim command fingerprints stay
// verifiable. Transient Telegram proof is deliberately absent.
type DraftOwnershipClaim struct {
	CommandID                string               `json:"commandID"`
	Source                   DraftOwner           `json:"source"`
	Target                   DraftOwner           `json:"target"`
	Fingerprint              string               `json:"fingerprint"`
	ExpectedAggregateVersion int64                `json:"expectedAggregateVersion"`
	CanonicalPayload         json.RawMessage      `json:"canonicalPayload"`
	Outcome                  DraftMutationOutcome `json:"outcome"`
	ClaimedAt                time.Time            `json:"claimedAt"`
}

// Draft is the authoritative, surface-neutral aggregate for a resumable
// competition. CommandReceipts are durable domain state and are not a public
// projection.
type Draft struct {
	Genesis          DraftGenesis                   `json:"genesis"`
	ID               DraftID                        `json:"id"`
	OwnerKind        DraftOwnerKind                 `json:"ownerKind,omitempty"`
	OwnerSubject     string                         `json:"ownerSubject"`
	OwnerSpaceID     SpaceID                        `json:"ownerSpaceID,omitempty"`
	OwnerContextRef  string                         `json:"ownerContextRef,omitempty"`
	OwnershipClaim   *DraftOwnershipClaim           `json:"ownershipClaim,omitempty"`
	GameID           string                         `json:"gameID"`
	RulesetVersion   string                         `json:"rulesetVersion"`
	Content          DraftContent                   `json:"content"`
	State            DraftState                     `json:"state"`
	CompetitionID    CompetitionID                  `json:"competitionID,omitempty"`
	AggregateVersion int64                          `json:"aggregateVersion"`
	ContentRevision  int64                          `json:"contentRevision"`
	CreatedAt        time.Time                      `json:"createdAt"`
	LastMutation     time.Time                      `json:"lastMutation"`
	ExpiresAt        time.Time                      `json:"expiresAt"`
	ExpiredAt        time.Time                      `json:"expiredAt,omitempty"`
	CommandReceipts  map[string]DraftCommandReceipt `json:"commandReceipts,omitempty"`
}

type DraftPatch struct {
	Title            *string                `json:"title,omitempty"`
	ParticipantKind  *ParticipantKind       `json:"participantKind,omitempty"`
	Visibility       *Visibility            `json:"visibility,omitempty"`
	EnrollmentPolicy *EnrollmentPolicy      `json:"enrollmentPolicy,omitempty"`
	Format           *Format                `json:"format,omitempty"`
	RosterPolicy     *RosterPolicy          `json:"rosterPolicy,omitempty"`
	SeedingPolicy    *DraftSeedingPolicy    `json:"seedingPolicy,omitempty"`
	SchedulingPolicy *DraftSchedulingPolicy `json:"schedulingPolicy,omitempty"`
	EconomicMode     *EconomicMode          `json:"economicMode,omitempty"`
}

type DraftCommandReceipt struct {
	CommandID                string               `json:"commandID"`
	Fingerprint              string               `json:"fingerprint"`
	Action                   string               `json:"action"`
	Target                   DraftID              `json:"target"`
	ExpectedAggregateVersion int64                `json:"expectedAggregateVersion"`
	CanonicalPayload         json.RawMessage      `json:"canonicalPayload"`
	Outcome                  DraftMutationOutcome `json:"outcome"`
	ProcessedAt              time.Time            `json:"processedAt"`
}

type DraftMutationOutcome struct {
	Replayed         bool          `json:"replayed"`
	DraftID          DraftID       `json:"draftID"`
	State            DraftState    `json:"state"`
	CompetitionID    CompetitionID `json:"competitionID,omitempty"`
	AggregateVersion int64         `json:"aggregateVersion"`
	ContentRevision  int64         `json:"contentRevision"`
	ExpiresAt        time.Time     `json:"expiresAt"`
}

// CompetitionOutcomeSnapshot is the owner-visible semantic result of the
// competition created by a draft submission. It prevents an idempotent submit
// replay from being projected as a later competition lifecycle state.
type CompetitionOutcomeSnapshot struct {
	CompetitionID    CompetitionID     `json:"competitionID"`
	OwnerSpaceID     SpaceID           `json:"ownerSpaceID"`
	AggregateVersion int64             `json:"aggregateVersion"`
	State            CompetitionStatus `json:"state"`
	Title            string            `json:"title"`
	GameID           string            `json:"gameID"`
	RulesetVersion   string            `json:"rulesetVersion"`
	ParticipantKind  ParticipantKind   `json:"participantKind"`
	Visibility       Visibility        `json:"visibility"`
	EnrollmentPolicy EnrollmentPolicy  `json:"enrollmentPolicy"`
	Format           Format            `json:"format"`
	EnrolledCount    int               `json:"enrolledCount"`
	WaitlistedCount  int               `json:"waitlistedCount"`
}

// DraftOutcomeSnapshot is the immutable semantic result captured with a
// mutation receipt. It deliberately contains only owner-visible draft data,
// not command history or authority evidence. Replaying a receipt must return
// this historical outcome instead of loading a later aggregate version.
type DraftOutcomeSnapshot struct {
	DraftID          DraftID        `json:"draftID"`
	OwnerKind        DraftOwnerKind `json:"ownerKind,omitempty"`
	OwnerSpaceID     SpaceID        `json:"ownerSpaceID,omitempty"`
	OwnerContextRef  string         `json:"ownerContextRef,omitempty"`
	GameID           string         `json:"gameID"`
	RulesetVersion   string         `json:"rulesetVersion"`
	Content          DraftContent   `json:"content"`
	State            DraftState     `json:"state"`
	CompetitionID    CompetitionID  `json:"competitionID,omitempty"`
	AggregateVersion int64          `json:"aggregateVersion"`
	ContentRevision  int64          `json:"contentRevision"`
	CreatedAt        time.Time      `json:"createdAt"`
	LastMutation     time.Time      `json:"lastMutation"`
	ExpiresAt        time.Time      `json:"expiresAt"`
}

type DraftUpdateCommand struct {
	CommandID                string         `json:"commandID"`
	Principal                DraftPrincipal `json:"principal"`
	Target                   DraftID        `json:"target"`
	ExpectedAggregateVersion int64          `json:"expectedAggregateVersion"`
	Patch                    DraftPatch     `json:"patch"`
}

type DraftAbandonCommand struct {
	CommandID                string         `json:"commandID"`
	Principal                DraftPrincipal `json:"principal"`
	Target                   DraftID        `json:"target"`
	ExpectedAggregateVersion int64          `json:"expectedAggregateVersion"`
}

type DraftSubmitCommand struct {
	CommandID                string         `json:"commandID"`
	Principal                DraftPrincipal `json:"principal"`
	Target                   DraftID        `json:"target"`
	ExpectedAggregateVersion int64          `json:"expectedAggregateVersion"`
}

// DraftOwnerUpdateCommand is the additive M3 owner-aware update shape.
type DraftOwnerUpdateCommand struct {
	CommandID                string
	Principal                DraftOwner
	Target                   DraftID
	ExpectedAggregateVersion int64
	Patch                    DraftPatch
}

type ProvisionalDraftUpdateCommand = DraftOwnerUpdateCommand

// DraftOwnerAbandonCommand is the additive M3 owner-aware abandon shape.
// Provisional drafts cannot use the authenticated submit command.
type DraftOwnerAbandonCommand struct {
	CommandID                string
	Principal                DraftOwner
	Target                   DraftID
	ExpectedAggregateVersion int64
}

type ProvisionalDraftAbandonCommand = DraftOwnerAbandonCommand

type DraftSubmission struct {
	Outcome          DraftMutationOutcome
	CompetitionInput NewCompetitionInput
}

type DraftStaleVersionError struct {
	CurrentAggregateVersion int64
}

func (e *DraftStaleVersionError) Error() string {
	return ErrDraftStaleVersion.Error()
}

func (e *DraftStaleVersionError) Unwrap() error { return ErrDraftStaleVersion }

func (e *DraftStaleVersionError) CurrentVersion() int64 {
	return e.CurrentAggregateVersion
}

func NewDraft(input NewDraftInput) (*Draft, error) {
	return newDraft(
		input.ID,
		AuthenticatedDraftOwner(DraftPrincipal{
			Subject: input.OwnerSubject,
			SpaceID: input.OwnerSpaceID,
		}),
		input.GameID,
		input.RulesetVersion,
		input.CreatedAt,
	)
}

func NewProvisionalDraft(input NewProvisionalDraftInput) (*Draft, error) {
	owner := canonicalDraftPrincipal(input.Owner)
	if !owner.IsProvisional() {
		return nil, ErrInvalidDraft
	}
	return newDraft(input.ID, owner, input.GameID, input.RulesetVersion, input.CreatedAt)
}

// NewDraftForOwner is the additive M3 constructor used by owner-aware
// repositories after their command surface has validated the owner kind.
func NewDraftForOwner(
	id DraftID,
	owner DraftOwner,
	gameID string,
	rulesetVersion string,
	createdAt time.Time,
) (*Draft, error) {
	return newDraft(id, owner, gameID, rulesetVersion, createdAt)
}

func newDraft(
	id DraftID,
	owner DraftOwner,
	gameID string,
	rulesetVersion string,
	createdAt time.Time,
) (*Draft, error) {
	owner = canonicalDraftPrincipal(owner)
	if gameID != chessRaidersGameID ||
		ValidateDraftOwner(owner) != nil ||
		validateDraftRulesetVersion(rulesetVersion) != nil {
		return nil, ErrInvalidDraft
	}
	if createdAt.IsZero() {
		return nil, ErrInvalidDraft
	}
	draft := &Draft{
		Genesis: DraftGenesis{
			ID:              id,
			OwnerKind:       owner.Kind,
			OwnerSubject:    owner.Subject,
			OwnerSpaceID:    owner.SpaceID,
			OwnerContextRef: owner.ContextRef,
			GameID:          gameID,
			RulesetVersion:  rulesetVersion,
			CreatedAt:       createdAt.UTC(),
			DefaultContent:  defaultChessRaidersDraftContent(),
		},
		ID:               id,
		OwnerKind:        owner.Kind,
		OwnerSubject:     owner.Subject,
		OwnerSpaceID:     owner.SpaceID,
		OwnerContextRef:  owner.ContextRef,
		GameID:           gameID,
		RulesetVersion:   rulesetVersion,
		Content:          defaultChessRaidersDraftContent(),
		State:            DraftStateActive,
		AggregateVersion: 1,
		ContentRevision:  1,
		CreatedAt:        createdAt.UTC(),
		LastMutation:     createdAt.UTC(),
		ExpiresAt:        createdAt.UTC().Add(draftExpiry),
		CommandReceipts:  make(map[string]DraftCommandReceipt),
	}
	if err := draft.Validate(); err != nil {
		return nil, err
	}
	return draft, nil
}

func normalizedDraftOwnerKind(kind DraftOwnerKind) DraftOwnerKind {
	if kind == "" {
		return DraftOwnerAuthenticated
	}
	return kind
}

func AuthenticatedDraftOwner(principal DraftPrincipal) DraftOwner {
	return DraftOwner{Subject: principal.Subject, SpaceID: principal.SpaceID}
}

func (p DraftOwner) AuthenticatedPrincipal() (DraftPrincipal, error) {
	if !p.IsAuthenticated() || ValidateDraftOwner(p) != nil {
		return DraftPrincipal{}, ErrInvalidDraftCommand
	}
	return DraftPrincipal{Subject: p.Subject, SpaceID: p.SpaceID}, nil
}

// persistedDraftOwnerKind keeps the released authenticated JSON and
// fingerprints byte-for-byte stable while giving provisional owners an
// explicit namespace discriminator.
func persistedDraftOwnerKind(principal DraftOwner) DraftOwnerKind {
	if principal.IsProvisional() {
		return DraftOwnerProvisional
	}
	return ""
}

func canonicalDraftPrincipal(principal DraftOwner) DraftOwner {
	if principal.IsProvisional() {
		principal.Kind = DraftOwnerProvisional
	} else {
		principal.Kind = ""
	}
	return principal
}

func (p DraftOwner) IsAuthenticated() bool {
	return normalizedDraftOwnerKind(p.Kind) == DraftOwnerAuthenticated
}

func (p DraftOwner) IsProvisional() bool {
	return normalizedDraftOwnerKind(p.Kind) == DraftOwnerProvisional
}

func (p DraftOwner) Equal(other DraftOwner) bool {
	return normalizedDraftOwnerKind(p.Kind) == normalizedDraftOwnerKind(other.Kind) &&
		p.Subject == other.Subject && p.SpaceID == other.SpaceID &&
		p.ContextRef == other.ContextRef
}

func (d *Draft) SourcePrincipal() DraftOwner {
	if d == nil {
		return DraftOwner{}
	}
	return DraftOwner{
		Kind:       d.OwnerKind,
		Subject:    d.OwnerSubject,
		SpaceID:    d.OwnerSpaceID,
		ContextRef: d.OwnerContextRef,
	}
}

func (d *Draft) EffectivePrincipal() DraftOwner {
	if d != nil && d.OwnershipClaim != nil {
		return d.OwnershipClaim.Target
	}
	return d.SourcePrincipal()
}

func defaultChessRaidersDraftContent() DraftContent {
	return DraftContent{
		Title:            defaultChessRaidersTitle,
		ParticipantKind:  ParticipantKindTeam,
		Visibility:       VisibilityPublic,
		EnrollmentPolicy: EnrollmentPolicyApprovalRequired,
		Format:           Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2},
		RosterPolicy:     RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		SeedingPolicy:    DraftSeedingPolicyRandom,
		SchedulingPolicy: DraftSchedulingPolicyAfterDraw,
		EconomicMode:     EconomicModeFree,
	}
}

func NewChessRaidersDraft(input NewDraftInput) (*Draft, error) {
	if input.GameID == "" {
		input.GameID = chessRaidersGameID
	}
	return NewDraft(input)
}

func NewProvisionalChessRaidersDraft(input NewProvisionalDraftInput) (*Draft, error) {
	if input.GameID == "" {
		input.GameID = chessRaidersGameID
	}
	return NewProvisionalDraft(input)
}

func (d *Draft) Validate() error {
	return validateDraftAggregate(d)
}

func validateDraftContent(content DraftContent) error {
	if strings.TrimSpace(content.Title) == "" ||
		content.EconomicMode != EconomicModeFree ||
		content.SeedingPolicy != DraftSeedingPolicyRandom ||
		content.SchedulingPolicy != DraftSchedulingPolicyAfterDraw {
		if content.EconomicMode != EconomicModeFree {
			return ErrEconomicModeUnavailable
		}
		return ErrInvalidDraft
	}
	if content.ParticipantKind != ParticipantKindPerson &&
		content.ParticipantKind != ParticipantKindTeam &&
		content.ParticipantKind != ParticipantKindProviderEntity {
		return ErrInvalidDraft
	}
	if content.Visibility != VisibilityPublic && content.Visibility != VisibilityUnlisted {
		return ErrInvalidDraft
	}
	switch content.EnrollmentPolicy {
	case EnrollmentPolicyOpen, EnrollmentPolicyApprovalRequired, EnrollmentPolicyInviteOnly:
	default:
		return ErrInvalidDraft
	}
	if _, err := content.Format.RequiredEntries(); err != nil {
		return err
	}
	if content.ParticipantKind == ParticipantKindTeam &&
		(content.RosterPolicy.MinTeamMembers < 1 || content.RosterPolicy.MaxTeamMembers < content.RosterPolicy.MinTeamMembers) {
		return ErrInvalidDraft
	}
	return nil
}

// ExpireIfDue is the atomic lifecycle helper used by repository reads and
// mutations. Expiry is effective at the exact boundary and is itself a
// committed aggregate mutation. It does not change LastMutation or ExpiresAt:
// those retain the last successful editable mutation and its deadline.
func (d *Draft) ExpireIfDue(now time.Time) bool {
	if d == nil || d.State != DraftStateActive || now.IsZero() || now.Before(d.ExpiresAt) {
		return false
	}
	d.State = DraftStateExpired
	d.AggregateVersion++
	d.ContentRevision++
	d.ExpiredAt = now.UTC()
	return true
}

func (d *Draft) ReadAt(now time.Time) (*Draft, error) {
	if d == nil {
		return nil, ErrDraftNotFound
	}
	d.ExpireIfDue(now)
	clone, err := CloneDraft(d)
	if err != nil {
		return nil, err
	}
	return clone, nil
}

func (d *Draft) Clone() (*Draft, error) { return CloneDraft(d) }

func CloneDraft(draft *Draft) (*Draft, error) {
	if draft == nil {
		return nil, ErrInvalidDraft
	}
	encoded, err := json.Marshal(draft)
	if err != nil {
		return nil, err
	}
	var clone Draft
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return nil, err
	}
	return &clone, nil
}

func DraftCompetitionID(id DraftID) CompetitionID {
	sum := sha256.Sum256([]byte("competios:competition-from-draft:v1:" + string(id)))
	return CompetitionID(draftCompetitionIDPrefix + hex.EncodeToString(sum[:]))
}

// IsDraftCompetitionID reports whether an ID belongs to the namespace reserved
// for competitions created atomically from submitted drafts. Ordinary
// Repository.Create calls must reject this namespace so they cannot create an
// orphan or squat a future draft submission's deterministic ID.
func IsDraftCompetitionID(id CompetitionID) bool {
	return strings.HasPrefix(string(id), draftCompetitionIDPrefix)
}

func ValidateDraftID(id DraftID) error {
	if !validSafeID(string(id), maxDraftIDLength) {
		return ErrInvalidDraft
	}
	return nil
}

func ValidateDraftCommandID(id string) error {
	if !validSafeID(id, maxDraftCommandIDLength) {
		return ErrInvalidDraftCommand
	}
	return nil
}

func validSafeID(value string, maxLength int) bool {
	if len(value) == 0 || len(value) > maxLength {
		return false
	}
	for i := range len(value) {
		ch := value[i]
		if (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' ||
			ch == '_' {
			continue
		}
		return false
	}
	return true
}
