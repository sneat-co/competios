package series

import "time"

type SpaceID string
type CreatorID string
type CommandID string
type EditionID string

type Visibility string

const (
	VisibilityPublic   Visibility = "public"
	VisibilityUnlisted Visibility = "unlisted"
)

type ApplicationState string

const (
	ApplicationDraft       ApplicationState = "draft"
	ApplicationSubmitted   ApplicationState = "submitted"
	ApplicationUnderReview ApplicationState = "under-review"
	ApplicationShortlisted ApplicationState = "shortlisted"
	ApplicationApproved    ApplicationState = "approved"
	ApplicationDeclined    ApplicationState = "declined"
	ApplicationWithdrawn   ApplicationState = "withdrawn"
)

type CommitmentState string

const (
	CommitmentNone      CommitmentState = "none"
	CommitmentInvited   CommitmentState = "invited"
	CommitmentAccepted  CommitmentState = "accepted"
	CommitmentConfirmed CommitmentState = "confirmed"
	CommitmentDeclined  CommitmentState = "declined"
	CommitmentWithdrawn CommitmentState = "withdrawn"
	CommitmentRevoked   CommitmentState = "revoked"
	CommitmentCorrected CommitmentState = "corrected"
)

type Capability string

const (
	CapabilityManageSeries  Capability = "manage-series"
	CapabilityReview        Capability = "review-creator-programme"
	CapabilityModerate      Capability = "moderate-creator-programme"
	CapabilityIngestMetrics Capability = "ingest-creator-metrics"
	CapabilityRedactPrivate Capability = "redact-creator-private-data"
)

// TerminalPrivateRetention is the maximum time private application data may
// remain after an application is declined or withdrawn.
const TerminalPrivateRetention = 90 * 24 * time.Hour

// PrivateDataRedactionDue is the canonical repository-query predicate for an
// application whose terminal private data has reached its retention deadline.
// Legacy terminal records without TerminalAt are deliberately not sweepable:
// their storage needs an explicit migration, while projections fail closed.
func PrivateDataRedactionDue(application CreatorApplication, before time.Time) bool {
	return (application.State == ApplicationDeclined || application.State == ApplicationWithdrawn) &&
		!application.TerminalAt.IsZero() && application.PrivateRedactedAt.IsZero() &&
		!application.TerminalAt.Add(TerminalPrivateRetention).After(before)
}

// CallerContext is constructed by the host after authenticating the request.
// Commands deliberately never carry a caller-controlled actor identity.
type CallerContext struct {
	SubjectID string
}

type MetricType string

const (
	MetricSubscribers  MetricType = "subscribers"
	MetricFollowers    MetricType = "followers"
	MetricMonthlyViews MetricType = "monthly-views"
)

// MaxMetricExactValue is the largest integer that remains exact in every
// supported JSON/JavaScript client. Metric APIs use JSON numbers, so accepting
// a larger int64 would silently change the creator's reported value in transit.
const MaxMetricExactValue int64 = 1<<53 - 1

type MetricSource string

const (
	MetricSourceCreatorReported  MetricSource = "creator-reported"
	MetricSourceOrganiserEntered MetricSource = "organiser-entered"
	MetricSourcePublicRetrieved  MetricSource = "publicly-retrieved"
	MetricSourcePlatformAPI      MetricSource = "platform-api"
	MetricSourceManuallyVerified MetricSource = "manually-verified"
)

type VerificationStatus string

const (
	VerificationUnverified VerificationStatus = "unverified"
	VerificationVerified   VerificationStatus = "verified"
	VerificationRejected   VerificationStatus = "rejected"
)

type Channel struct {
	ID       string `json:"id"`
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

type MetricObservation struct {
	ChannelID          string             `json:"channelID"`
	Platform           string             `json:"platform"`
	Type               MetricType         `json:"type"`
	ExactValue         int64              `json:"exactValue"`
	PeriodStartsAt     time.Time          `json:"periodStartsAt,omitempty"`
	PeriodEndsAt       time.Time          `json:"periodEndsAt,omitempty"`
	Source             MetricSource       `json:"source"`
	ReportedAt         time.Time          `json:"reportedAt"`
	VerifiedAt         time.Time          `json:"verifiedAt,omitempty"`
	VerificationStatus VerificationStatus `json:"verificationStatus"`
	Provenance         MetricProvenance   `json:"provenance"`
}

// InitialMetric is the small, semantic assertion a creator may make with
// their first application. The application facade turns it into a full
// observation using the canonical primary channel and the server clock; a
// browser must never supply observation provenance or timestamps.
type InitialMetric struct {
	Type       MetricType `json:"type"`
	ExactValue int64      `json:"exactValue"`
}

// MetricProvenance binds a stored observation to the path that was allowed to
// create it. Evidence is intentionally opaque: it is useful for audit and
// trusted review, but is never a public identifier.
type MetricProvenance struct {
	RecordedBy string `json:"recordedBy"`
	EvidenceID string `json:"evidenceID,omitempty"`
}

type PublicProfile struct {
	DisplayName  string  `json:"displayName"`
	AvatarURL    string  `json:"avatarURL,omitempty"`
	CoarseRegion string  `json:"coarseRegion,omitempty"`
	Category     string  `json:"category,omitempty"`
	Primary      Channel `json:"primary"`
}

type PrivateData struct {
	Contact       string `json:"contact,omitempty"`
	Motivation    string `json:"motivation,omitempty"`
	QualifierPlan string `json:"qualifierPlan,omitempty"`
	ReviewerNotes string `json:"reviewerNotes,omitempty"`
	DeclineReason string `json:"declineReason,omitempty"`
}

type Commitment struct {
	State        CommitmentState  `json:"state"`
	EditionID    EditionID        `json:"editionID,omitempty"`
	RecipientID  CreatorID        `json:"recipientID,omitempty"`
	TermsVersion string           `json:"termsVersion,omitempty"`
	Reason       string           `json:"reason,omitempty"`
	History      []CommitmentFact `json:"history,omitempty"`
}

// CommitmentFact is append-only history for one edition. It preserves the
// lifecycle facts after a correction, revocation, or private-data redaction.
type CommitmentFact struct {
	CommandID    CommandID       `json:"commandID"`
	ActorID      string          `json:"actorID"`
	From         CommitmentState `json:"from"`
	To           CommitmentState `json:"to"`
	At           time.Time       `json:"at"`
	ReasonDigest string          `json:"reasonDigest,omitempty"`
}

type AuditFact struct {
	CommandID    CommandID        `json:"commandID"`
	ActorID      string           `json:"actorID"`
	Action       string           `json:"action"`
	From         ApplicationState `json:"from,omitempty"`
	To           ApplicationState `json:"to,omitempty"`
	At           time.Time        `json:"at"`
	ReasonDigest string           `json:"reasonDigest,omitempty"`
}

type CreatorApplication struct {
	CreatorID           CreatorID        `json:"creatorID"`
	State               ApplicationState `json:"state"`
	SubmittedForEdition EditionID        `json:"submittedForEdition,omitempty"`
	// ApplicationNoticeAccepted records the creator's acknowledgement of the
	// application accuracy/privacy notice. It is deliberately distinct from an
	// edition commitment's later TermsVersion.
	ApplicationNoticeAccepted bool `json:"applicationNoticeAccepted"`
	// ApplicationNoticeVersion binds that acknowledgement to the exact immutable
	// public notice the creator could inspect at submission time.
	ApplicationNoticeVersion string                   `json:"applicationNoticeVersion,omitempty"`
	PublicListingConsent     bool                     `json:"publicListingConsent"`
	PublicMetricsConsent     bool                     `json:"publicMetricsConsent"`
	PubliclyHidden           bool                     `json:"publiclyHidden"`
	Profile                  PublicProfile            `json:"profile"`
	Private                  PrivateData              `json:"private"`
	Commitments              map[EditionID]Commitment `json:"commitments,omitempty"`
	Observations             []MetricObservation      `json:"observations,omitempty"`
	Audit                    []AuditFact              `json:"audit,omitempty"`
	TerminalAt               time.Time                `json:"terminalAt,omitempty"`
	PrivateRedactedAt        time.Time                `json:"privateRedactedAt,omitempty"`
}

type CommandReceipt struct {
	Action      string  `json:"action"`
	Fingerprint string  `json:"fingerprint"`
	Outcome     Outcome `json:"outcome"`
}

type Series struct {
	SpaceID           SpaceID                          `json:"spaceID"`
	Slug              string                           `json:"slug"`
	Name              string                           `json:"name"`
	Visibility        Visibility                       `json:"visibility"`
	EditorialRank     int                              `json:"editorialRank"`
	ConfirmedCapacity int                              `json:"confirmedCapacity"`
	Version           int64                            `json:"version"`
	Applications      map[CreatorID]CreatorApplication `json:"applications"`
	Commands          map[CommandID]CommandReceipt     `json:"commands"`
}

type Outcome struct {
	SeriesVersion int64            `json:"seriesVersion"`
	CreatorID     CreatorID        `json:"creatorID,omitempty"`
	State         ApplicationState `json:"state,omitempty"`
	Commitment    CommitmentState  `json:"commitment,omitempty"`
	Replayed      bool             `json:"replayed,omitempty"`
}

type CreateSeriesCommand struct {
	CommandID         CommandID
	SpaceID           SpaceID
	Slug              string
	Name              string
	Visibility        Visibility
	EditorialRank     int
	ConfirmedCapacity int
}

type Command struct {
	CommandID       CommandID
	ExpectedVersion int64
	CreatorID       CreatorID
	Profile         PublicProfile
	Private         PrivateData
	ListingConsent  *bool
	MetricsConsent  *bool
	// PublicListingHidden binds the moderator's requested visibility state into
	// the durable command fingerprint. It is set only by HidePublicListing.
	// Omitting it preserves all pre-moderation command fingerprints.
	PublicListingHidden *bool `json:"publicListingHidden,omitempty"`
	// ApplicationNoticeAccepted acknowledges only the application accuracy and
	// privacy notice. Edition participation terms are accepted later through
	// the invited commitment and its TermsVersion.
	ApplicationNoticeAccepted bool
	ApplicationNoticeVersion  string
	Reason                    string
	EditionID                 EditionID
	TermsVersion              string
	Observation               MetricObservation
	InitialMetrics            []InitialMetric
}

func (s Series) confirmedCountForEdition(editionID EditionID) int {
	count := 0
	for _, application := range s.Applications {
		if commitment, exists := application.Commitments[editionID]; exists && commitment.State == CommitmentConfirmed {
			count++
		}
	}
	return count
}

func (a CreatorApplication) commitment(editionID EditionID) Commitment {
	if a.Commitments == nil {
		return Commitment{State: CommitmentNone, EditionID: editionID}
	}
	commitment, exists := a.Commitments[editionID]
	if !exists {
		return Commitment{State: CommitmentNone, EditionID: editionID}
	}
	return commitment
}

func (a CreatorApplication) isPubliclyListable() bool {
	return a.PublicListingConsent && !a.PubliclyHidden &&
		a.State != ApplicationDraft && a.State != ApplicationDeclined && a.State != ApplicationWithdrawn
}
