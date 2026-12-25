package series

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxCreatorDisplayNameBytes   = 80
	MaxCreatorAvatarURLBytes     = 500
	MaxCreatorRegionBytes        = 80
	MaxCreatorCategoryBytes      = 80
	MaxCreatorChannelIDBytes     = 128
	MaxCreatorPlatformBytes      = 40
	MaxCreatorChannelURLBytes    = 500
	MaxCreatorContactBytes       = 320
	MaxCreatorApplicationBytes   = 2000
	MaxCreatorReviewerNoteBytes  = 4000
	MaxCreatorReasonBytes        = 2000
	MaxCreatorTermsVersionBytes  = 128
	MaxCreatorDocumentTitleBytes = 160
	MaxCreatorDocumentBlocks     = 16
	MaxCreatorDocumentBlockBytes = 2000
)

type Service struct {
	repository   Repository
	spaces       SpacePort
	authority    AuthorityPort
	associations AssociationPort
	editions     EditionPort
	now          func() time.Time
}

// MaxPrivateDataRedactionSweepTargets keeps one operational invocation bounded
// even when an installation has a large backlog. Hosts schedule repeated runs.
const MaxPrivateDataRedactionSweepTargets = MaxPrivateDataRedactionTargets

// PrivateDataRedactionSweepOutcome reports only operational counts. It never
// reveals target identifiers or any private application data.
type PrivateDataRedactionSweepOutcome struct {
	Scanned           int
	ScannedAggregates int
	Redacted          int
	Replayed          int
	Stale             int
	NextCursor        PrivateDataRedactionCursor
}

func NewService(r Repository, spaces SpacePort, authority AuthorityPort, associations AssociationPort, editions EditionPort, now func() time.Time) (*Service, error) {
	if r == nil || spaces == nil || authority == nil || associations == nil || editions == nil {
		return nil, ErrPortNotConfigured
	}
	if now == nil {
		now = time.Now
	}
	return &Service{r, spaces, authority, associations, editions, now}, nil
}

func (s *Service) Create(ctx context.Context, caller CallerContext, c CreateSeriesCommand) (Outcome, error) {
	existing, created, err := s.insertCatalogue(ctx, caller, c)
	if err != nil || existing == nil {
		return created, err
	}
	return replay(existing, c.CommandID, createSeriesAction, createSeriesFingerprint(c))
}

// EnsureCatalogue is the idempotent host-managed creation boundary. Unlike
// Create, an equal immutable Series reached through a different authorised
// root command is a null action; any stable-ID payload difference fails closed.
func (s *Service) EnsureCatalogue(ctx context.Context, caller CallerContext, c CreateSeriesCommand) (Outcome, error) {
	existing, created, err := s.insertCatalogue(ctx, caller, c)
	if err != nil || existing == nil {
		return created, err
	}
	return ensureExistingCatalogue(existing, c)
}

// insertCatalogue authorises the caller and creates the Series unless its
// Space already has one, in which case it returns the stored aggregate and
// leaves the caller to decide whether that is a replay, a null action or a
// conflict. A concurrent creation is resolved the same way.
func (s *Service) insertCatalogue(ctx context.Context, caller CallerContext, c CreateSeriesCommand) (existing *Series, created Outcome, err error) {
	if err = validateCreate(caller, c); err != nil {
		return nil, Outcome{}, err
	}
	if err = s.authorizeCatalogue(ctx, caller, c.SpaceID); err != nil {
		return nil, Outcome{}, err
	}
	if existing, err = s.repository.Get(ctx, c.SpaceID); !errors.Is(err, ErrSeriesNotFound) {
		return existing, Outcome{}, err
	}
	candidate := newCatalogueSeries(c)
	if err = s.repository.Create(ctx, candidate); errors.Is(err, ErrSeriesAlreadyExists) {
		existing, err = s.repository.Get(ctx, c.SpaceID)
		return existing, Outcome{}, err
	}
	if err != nil {
		return nil, Outcome{}, err
	}
	return nil, Outcome{SeriesVersion: candidate.Version}, nil
}

func (s *Service) authorizeCatalogue(ctx context.Context, caller CallerContext, spaceID SpaceID) error {
	if err := s.spaces.VerifyTournamentSeriesSpace(ctx, spaceID); err != nil {
		return err
	}
	return s.authority.Authorize(ctx, spaceID, caller.SubjectID, CapabilityManageSeries)
}

const createSeriesAction = "create-series"

// newCatalogueSeries is the genesis aggregate of one creation command,
// carrying that command's receipt.
func newCatalogueSeries(c CreateSeriesCommand) *Series {
	return &Series{SpaceID: c.SpaceID, Slug: c.Slug, Name: c.Name, Visibility: c.Visibility, EditorialRank: c.EditorialRank,
		ConfirmedCapacity: c.ConfirmedCapacity, Version: 1, Applications: map[CreatorID]CreatorApplication{},
		Commands: map[CommandID]CommandReceipt{c.CommandID: createSeriesReceipt(c)}}
}

func createSeriesReceipt(c CreateSeriesCommand) CommandReceipt {
	return CommandReceipt{Action: createSeriesAction, Fingerprint: createSeriesFingerprint(c), Outcome: Outcome{SeriesVersion: 1}}
}

// createSeriesFingerprint cannot fail: the command holds only strings and
// integers, which JSON always encodes.
func createSeriesFingerprint(c CreateSeriesCommand) string {
	fingerprint, _ := commandFingerprint(createSeriesAction, c)
	return fingerprint
}

func ensureExistingCatalogue(existing *Series, command CreateSeriesCommand) (Outcome, error) {
	if existing == nil || existing.SpaceID != command.SpaceID || existing.Slug != command.Slug || existing.Name != command.Name ||
		existing.Visibility != command.Visibility || existing.EditorialRank != command.EditorialRank || existing.ConfirmedCapacity != command.ConfirmedCapacity {
		return Outcome{}, ErrCommandConflict
	}
	return Outcome{SeriesVersion: existing.Version, Replayed: true}, nil
}

// EnsureBootstrapCatalogue binds the bootstrap authority reservation inside
// the repository's create/null-action transaction.
func (s *Service) EnsureBootstrapCatalogue(ctx context.Context, request EnsureSeriesCatalogueRequest) error {
	command := CreateSeriesCommand{
		CommandID: CommandID(request.Provenance.StageCommandID), SpaceID: request.SpaceID, Slug: request.Spec.Slug,
		Name: request.Spec.Name, Visibility: request.Spec.Visibility, EditorialRank: request.Spec.EditorialRank,
		ConfirmedCapacity: request.Spec.ConfirmedCapacity,
	}
	caller := CallerContext{SubjectID: request.Provenance.ActorID}
	receipt := SeriesCatalogueBootstrapReceipt{Provenance: request.Provenance, Authority: request.AuthorityReservation}
	if validateCreate(caller, command) != nil || !ValidSeriesCatalogueBootstrapReceiptAt(receipt, request.SpaceID, s.now().UTC()) {
		return ErrInvalidSeries
	}
	if err := s.authorizeCatalogue(ctx, caller, request.SpaceID); err != nil {
		return err
	}
	repository, ok := s.repository.(SeriesCatalogueBootstrapRepository)
	if !ok {
		return ErrPortNotConfigured
	}
	candidate := newCatalogueSeries(command)
	if !ValidSeriesCatalogueBootstrapCandidateAt(candidate, receipt, s.now().UTC()) {
		return ErrInvalidSeries
	}
	stored, _, err := repository.EnsureSeriesCatalogueBootstrap(ctx, candidate, receipt)
	if err != nil {
		return err
	}
	_, err = ensureExistingCatalogue(stored, command)
	return err
}

func (s *Service) CreateDraft(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "create-draft", c, func(v *Series) (Outcome, error) {
		if _, ok := v.Applications[c.CreatorID]; ok {
			return Outcome{}, ErrApplicationExists
		}
		if err := validateProfile(c.Profile, true); err != nil {
			return Outcome{}, err
		}
		if err := validateApplicationPrivate(c.Private, false); err != nil {
			return Outcome{}, err
		}
		a := CreatorApplication{CreatorID: c.CreatorID, State: ApplicationDraft, Profile: c.Profile, Private: c.Private, Commitments: map[EditionID]Commitment{}}
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) UpdateDraft(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "update-draft", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if a.State != ApplicationDraft {
			return ErrInvalidTransition
		}
		if e := validateProfile(c.Profile, true); e != nil {
			return e
		}
		if e := validateApplicationPrivate(c.Private, false); e != nil {
			return e
		}
		a.Profile, a.Private = c.Profile, c.Private
		return nil
	}))
}

// Apply submits one browser-prepared application atomically. The draft stays
// client-side until this authenticated command, so a network failure can
// safely replay one durable command without leaving a server-side half-state.
// Application notice acknowledgement is distinct from later edition terms.
func (s *Service) Apply(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	if c.CommandID == "" || c.CreatorID == "" || c.ExpectedVersion != 0 {
		return Outcome{}, ErrInvalidCommand
	}
	if caller.SubjectID == "" || caller.SubjectID != string(c.CreatorID) {
		return Outcome{}, ErrUnauthorized
	}
	if c.ApplicationNoticeVersion == "" || !validBoundedText(c.ApplicationNoticeVersion, MaxCreatorTermsVersionBytes, true) {
		return Outcome{}, ErrInvalidCommand
	}
	return s.applyUnversioned(ctx, id, "apply-to-creator-programme", c, func(v *Series) (Outcome, error) {
		if _, exists := v.Applications[c.CreatorID]; exists {
			return Outcome{}, ErrApplicationExists
		}
		if c.EditionID == "" || !c.ApplicationNoticeAccepted || c.ListingConsent == nil || c.MetricsConsent == nil {
			return Outcome{}, ErrInvalidCommand
		}
		// Resolve only on the first execution. The durable command receipt must
		// remain replayable if the trusted document resolver is temporarily down.
		if _, err := s.ApplicationPrivacyNotice(ctx, id, c.ApplicationNoticeVersion); err != nil {
			return Outcome{}, err
		}
		if err := validateProfile(c.Profile, true); err != nil {
			return Outcome{}, err
		}
		if err := validateApplicationPrivate(c.Private, true); err != nil {
			return Outcome{}, err
		}
		if !validInitialMetrics(c.InitialMetrics) {
			return Outcome{}, ErrInvalidCommand
		}
		observedAt := s.now().UTC()
		a := CreatorApplication{
			CreatorID:                 c.CreatorID,
			State:                     ApplicationSubmitted,
			SubmittedForEdition:       c.EditionID,
			ApplicationNoticeAccepted: c.ApplicationNoticeAccepted,
			ApplicationNoticeVersion:  c.ApplicationNoticeVersion,
			PublicListingConsent:      *c.ListingConsent,
			PublicMetricsConsent:      *c.MetricsConsent,
			Profile:                   c.Profile,
			Private:                   c.Private,
			Commitments:               map[EditionID]Commitment{},
			Observations:              initialObservations(c.InitialMetrics, c.Profile.Primary, caller.SubjectID, observedAt),
		}
		s.audit(&a, caller, c, "apply-to-creator-programme", "", ApplicationSubmitted)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

func (s *Service) Submit(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "submit-application", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if a.State != ApplicationDraft {
			return ErrInvalidTransition
		}
		a.State = ApplicationSubmitted
		s.audit(a, caller, c, "submit-application", ApplicationDraft, a.State)
		return nil
	}))
}
func (s *Service) SetPublicProfile(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "set-public-profile", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if terminal(a.State) {
			return ErrInvalidTransition
		}
		if e := validateProfile(c.Profile, true); e != nil {
			return e
		}
		a.Profile = c.Profile
		return nil
	}))
}
func (s *Service) SetConsents(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "set-consents", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if terminal(a.State) || c.ListingConsent == nil && c.MetricsConsent == nil {
			return ErrInvalidTransition
		}
		if c.ListingConsent != nil {
			a.PublicListingConsent = *c.ListingConsent
		}
		if c.MetricsConsent != nil {
			a.PublicMetricsConsent = *c.MetricsConsent
		}
		return nil
	}))
}
func (s *Service) Review(ctx context.Context, caller CallerContext, id SpaceID, c Command, target ApplicationState) (Outcome, error) {
	if target != ApplicationUnderReview && target != ApplicationShortlisted && target != ApplicationApproved && target != ApplicationDeclined {
		return Outcome{}, ErrInvalidCommand
	}
	return s.staff(ctx, caller, id, "review-application", c, CapabilityReview, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if !canReview(a.State, target) || (target == ApplicationDeclined && strings.TrimSpace(c.Reason) == "") {
			return ErrInvalidTransition
		}
		from := a.State
		a.State = target
		if c.Private.ReviewerNotes != "" {
			if !validBoundedText(c.Private.ReviewerNotes, MaxCreatorReviewerNoteBytes, false) {
				return ErrInvalidCommand
			}
			a.Private.ReviewerNotes = c.Private.ReviewerNotes
		}
		if target == ApplicationDeclined {
			if !validBoundedText(c.Reason, MaxCreatorReasonBytes, true) {
				return ErrInvalidCommand
			}
			a.Private.DeclineReason = c.Reason
			a.TerminalAt = s.now().UTC()
			s.terminalCommitments(a, caller, c, CommitmentRevoked)
		}
		s.audit(a, caller, c, "review-application", from, target)
		return nil
	}))
}
func (s *Service) Withdraw(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "withdraw-application", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if a.State == ApplicationDraft || terminal(a.State) {
			return ErrInvalidTransition
		}
		from := a.State
		a.State = ApplicationWithdrawn
		a.TerminalAt = s.now().UTC()
		s.terminalCommitments(a, caller, c, CommitmentWithdrawn)
		s.audit(a, caller, c, "withdraw-application", from, a.State)
		return nil
	}))
}

// RedactExpiredPrivateData removes private free text and contact details at the
// terminal retention deadline. Audit facts, command receipts, public profile,
// observations, and commitment history remain intact.
func (s *Service) RedactExpiredPrivateData(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.staff(ctx, caller, id, "redact-expired-private-data", c, CapabilityRedactPrivate, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if !terminal(a.State) || a.TerminalAt.IsZero() || !a.PrivateRedactedAt.IsZero() {
			return ErrInvalidTransition
		}
		redactedAt := s.now().UTC()
		if redactedAt.Before(a.TerminalAt.Add(TerminalPrivateRetention)) {
			return ErrPrivateRetentionNotDue
		}
		a.Private = PrivateData{}
		a.PrivateRedactedAt = redactedAt
		s.audit(a, caller, c, "redact-expired-private-data", a.State, a.State)
		return nil
	}))
}

// SweepExpiredPrivateData performs a bounded, retry-safe retention pass. Each
// target is still authorised and mutated through RedactExpiredPrivateData, so a
// worker's authority is checked immediately before both a replay and a write.
// A concurrent aggregate update is harmless: it is counted as stale and will
// be retried after the repository returns the target on a later pass.
func (s *Service) SweepExpiredPrivateData(ctx context.Context, caller CallerContext, cursor PrivateDataRedactionCursor, limit int) (PrivateDataRedactionSweepOutcome, error) {
	if limit < 1 || limit > MaxPrivateDataRedactionSweepTargets {
		return PrivateDataRedactionSweepOutcome{}, ErrInvalidCommand
	}
	if caller.SubjectID == "" {
		return PrivateDataRedactionSweepOutcome{}, ErrUnauthorized
	}
	sweepAt := s.now().UTC()
	scan, err := s.repository.ScanPrivateDataRedactionDue(ctx, sweepAt, cursor, limit)
	if err != nil {
		return PrivateDataRedactionSweepOutcome{}, err
	}
	result := PrivateDataRedactionSweepOutcome{Scanned: len(scan.Targets), ScannedAggregates: scan.ScannedAggregates}
	for _, target := range scan.Targets {
		if target.SpaceID == "" || target.CreatorID == "" || target.ExpectedVersion < 1 {
			return result, ErrInvalidSeries
		}
		// A single Series aggregate can have several overdue applications. Refresh
		// its version for every target so the first successful redaction does not
		// turn all later targets in the same bounded pass into stale writes.
		current, err := s.repository.Get(ctx, target.SpaceID)
		if err != nil {
			if errors.Is(err, ErrSeriesNotFound) {
				result.Stale++
				continue
			}
			return result, err
		}
		application, exists := current.Applications[target.CreatorID]
		if !exists || !PrivateDataRedactionDue(application, sweepAt) {
			result.Stale++
			continue
		}
		outcome, err := s.RedactExpiredPrivateData(ctx, caller, target.SpaceID, Command{
			CommandID:       privateDataRedactionCommandID(target),
			ExpectedVersion: current.Version,
			CreatorID:       target.CreatorID,
		})
		if err != nil {
			if errors.Is(err, ErrStaleVersion) {
				result.Stale++
				continue
			}
			// The repository query is intentionally not an authority lookup. Do
			// not disclose its count if a target's current authority check fails.
			return PrivateDataRedactionSweepOutcome{}, err
		}
		if outcome.Replayed {
			result.Replayed++
		} else {
			result.Redacted++
		}
	}
	result.NextCursor = scan.NextCursor
	return result, nil
}

func (s *Service) HidePublicListing(ctx context.Context, caller CallerContext, id SpaceID, c Command, hidden bool) (Outcome, error) {
	// The requested state is part of the idempotency fingerprint. Without this,
	// a reused command ID could replay "hide" for a later "restore" request.
	c.PublicListingHidden = &hidden
	return s.staff(ctx, caller, id, "moderate-public-listing", c, CapabilityModerate, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		a.PubliclyHidden = hidden
		s.audit(a, caller, c, "moderate-public-listing", a.State, a.State)
		return nil
	}))
}

func (s *Service) Invite(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	if e := s.staffCaller(ctx, caller, id, c, CapabilityManageSeries); e != nil {
		return Outcome{}, e
	}
	if c.EditionID == "" || !validBoundedText(c.TermsVersion, MaxCreatorTermsVersionBytes, true) {
		return Outcome{}, ErrInvalidTransition
	}
	return s.apply(ctx, id, "invite-creator", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		x := a.commitment(c.EditionID)
		if a.State != ApplicationApproved || x.State != CommitmentNone {
			return ErrInvalidTransition
		}
		// This sits after durable replay and expected-version checks, but before
		// any mutation, preserving both outage-tolerant retries and fail-closed
		// first invitations.
		if _, e := s.ParticipationRequirements(ctx, id, c.EditionID, c.TermsVersion); e != nil {
			return e
		}
		x.RecipientID, x.TermsVersion = c.CreatorID, c.TermsVersion
		s.commit(a, c.EditionID, x, CommitmentInvited, caller, c)
		s.audit(a, caller, c, "invite-creator", a.State, a.State)
		return nil
	}))
}
func (s *Service) DeclineInvite(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "decline-invitation", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		x := a.commitment(c.EditionID)
		if c.EditionID == "" || x.State != CommitmentInvited {
			return ErrInvalidTransition
		}
		s.commit(a, c.EditionID, x, CommitmentDeclined, caller, c)
		s.audit(a, caller, c, "decline-invitation", a.State, a.State)
		return nil
	}))
}
func (s *Service) Accept(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "accept-invitation", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		x := a.commitment(c.EditionID)
		if c.EditionID == "" || a.State != ApplicationApproved || x.State != CommitmentInvited || x.RecipientID != c.CreatorID {
			return ErrInvalidTransition
		}
		if _, e := s.ParticipationRequirements(ctx, id, c.EditionID, x.TermsVersion); e != nil {
			return e
		}
		s.commit(a, c.EditionID, x, CommitmentAccepted, caller, c)
		s.audit(a, caller, c, "accept-invitation", a.State, a.State)
		return nil
	}))
}

// ApplicationPrivacyNotice exposes only a public, immutable document after
// the caller has separately established that the series is public.
func (s *Service) ApplicationPrivacyNotice(ctx context.Context, id SpaceID, version string) (PublicDocument, error) {
	document, err := s.editions.ApplicationPrivacyNotice(ctx, id, version)
	return publishableDocument(document, version, err)
}

func (s *Service) CurrentApplicationPrivacyNotice(ctx context.Context, id SpaceID) (PublicDocument, error) {
	document, err := s.editions.CurrentApplicationPrivacyNotice(ctx, id)
	return publishableDocument(document, document.Version, err)
}

// ParticipationRequirements exposes only a public, immutable edition document
// after the caller has separately established that its series is public.
func (s *Service) ParticipationRequirements(ctx context.Context, id SpaceID, editionID EditionID, version string) (PublicDocument, error) {
	document, err := s.editions.ParticipationRequirements(ctx, id, editionID, version)
	return publishableDocument(document, version, err)
}

// publishableDocument withholds a document that its port failed to resolve or
// that is not safe to render.
func publishableDocument(document PublicDocument, version string, err error) (PublicDocument, error) {
	if err == nil {
		err = ValidatePublicDocument(document, version)
	}
	if err != nil {
		return PublicDocument{}, err
	}
	return document, nil
}

// ValidatePublicDocument validates the bounded public projection shared by an
// application privacy notice and edition participation requirements. Production
// configuration adapters use it at construction time so malformed configured
// copy cannot leave a route mounted only to fail when a creator first reads it.
func ValidatePublicDocument(document PublicDocument, version string) error {
	if document.Version != version || !validBoundedText(document.Version, MaxCreatorTermsVersionBytes, true) ||
		!validBoundedText(document.Title, MaxCreatorDocumentTitleBytes, true) || len(document.Blocks) == 0 || len(document.Blocks) > MaxCreatorDocumentBlocks {
		return ErrInvalidCommand
	}
	for _, block := range document.Blocks {
		if !validBoundedText(block, MaxCreatorDocumentBlockBytes, true) {
			return ErrInvalidCommand
		}
	}
	return nil
}
func (s *Service) Confirm(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	if e := s.creatorCaller(caller, c); e != nil {
		return Outcome{}, e
	}
	if c.EditionID == "" {
		return Outcome{}, ErrInvalidCommand
	}
	if e := s.editions.Eligibility(ctx, id, c.EditionID, c.CreatorID); e != nil {
		return Outcome{}, e
	}
	cap, e := s.editions.ConfirmedCapacity(ctx, id, c.EditionID)
	if e != nil {
		return Outcome{}, e
	}
	return s.creator(ctx, caller, id, "confirm-commitment", c, onApplication(c, func(v *Series, a *CreatorApplication) error {
		x := a.commitment(c.EditionID)
		if a.State != ApplicationApproved || x.State != CommitmentAccepted {
			return ErrInvalidTransition
		}
		if cap < 1 {
			return ErrInvalidCommand
		}
		if v.confirmedCountForEdition(c.EditionID) >= cap {
			return ErrCapacityReached
		}
		s.commit(a, c.EditionID, x, CommitmentConfirmed, caller, c)
		s.audit(a, caller, c, "confirm-commitment", a.State, a.State)
		return nil
	}))
}
func (s *Service) RevokeOrCorrect(ctx context.Context, caller CallerContext, id SpaceID, c Command, corrected bool) (Outcome, error) {
	if c.EditionID == "" || strings.TrimSpace(c.Reason) == "" {
		return Outcome{}, ErrInvalidCommand
	}
	return s.staff(ctx, caller, id, "revoke-or-correct-commitment", c, CapabilityManageSeries, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		x := a.commitment(c.EditionID)
		if x.State == CommitmentNone || x.State == CommitmentRevoked || x.State == CommitmentCorrected {
			return ErrInvalidTransition
		}
		to := CommitmentRevoked
		if corrected {
			to = CommitmentCorrected
		}
		s.commit(a, c.EditionID, x, to, caller, c)
		s.audit(a, caller, c, "revoke-or-correct-commitment", a.State, a.State)
		return nil
	}))
}

// ReportMetric accepts only an unverified creator assertion; it derives the recorder.
func (s *Service) ReportMetric(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "report-creator-metric", c, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if terminal(a.State) || !validCreatorReport(c.Observation, a.Profile.Primary) {
			return ErrInvalidCommand
		}
		o := c.Observation
		o.Provenance = MetricProvenance{RecordedBy: caller.SubjectID}
		a.Observations = append(a.Observations, o)
		return nil
	}))
}

// IngestMetric requires a trusted host principal and opaque source evidence.
func (s *Service) IngestMetric(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.staff(ctx, caller, id, "ingest-creator-metric", c, CapabilityIngestMetrics, onApplication(c, func(_ *Series, a *CreatorApplication) error {
		if terminal(a.State) || !validTrusted(c.Observation, a.Profile.Primary) {
			return ErrInvalidCommand
		}
		o := c.Observation
		o.Provenance.RecordedBy = caller.SubjectID
		a.Observations = append(a.Observations, o)
		return nil
	}))
}

func (s *Service) creator(ctx context.Context, caller CallerContext, id SpaceID, action string, c Command, fn func(*Series) (Outcome, error)) (Outcome, error) {
	if e := s.creatorCaller(caller, c); e != nil {
		return Outcome{}, e
	}
	return s.apply(ctx, id, action, c, fn)
}
func (s *Service) staff(ctx context.Context, caller CallerContext, id SpaceID, action string, c Command, cap Capability, fn func(*Series) (Outcome, error)) (Outcome, error) {
	if e := s.staffCaller(ctx, caller, id, c, cap); e != nil {
		return Outcome{}, e
	}
	return s.apply(ctx, id, action, c, fn)
}
func (s *Service) staffCaller(ctx context.Context, caller CallerContext, id SpaceID, c Command, cap Capability) error {
	if e := validateCommand(c); e != nil {
		return e
	}
	if caller.SubjectID == "" {
		return ErrUnauthorized
	}
	return s.authority.Authorize(ctx, id, caller.SubjectID, cap)
}
func (s *Service) creatorCaller(caller CallerContext, c Command) error {
	if e := validateCommand(c); e != nil {
		return e
	}
	if caller.SubjectID == "" || caller.SubjectID != string(c.CreatorID) {
		return ErrUnauthorized
	}
	return nil
}

// onApplication lifts a change of the command's own application to a change of
// the aggregate that holds it. A refused change stores nothing.
func onApplication(c Command, change func(*Series, *CreatorApplication) error) func(*Series) (Outcome, error) {
	return func(v *Series) (Outcome, error) {
		a, ok := v.Applications[c.CreatorID]
		if !ok {
			return Outcome{}, ErrApplicationNotFound
		}
		if e := change(v, &a); e != nil {
			return Outcome{}, e
		}
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	}
}

func (s *Service) apply(ctx context.Context, id SpaceID, action string, c Command, fn func(*Series) (Outcome, error)) (Outcome, error) {
	return s.applyUnversioned(ctx, id, action, c, func(v *Series) (Outcome, error) {
		if c.ExpectedVersion != v.Version {
			return Outcome{}, ErrStaleVersion
		}
		return fn(v)
	})
}

// applyUnversioned is reserved for commands whose only precondition is a
// durable uniqueness key. A first application must not expose or contend on
// an internal Series-wide version: unrelated creators may submit concurrently.
func (s *Service) applyUnversioned(ctx context.Context, id SpaceID, action string, c Command, fn func(*Series) (Outcome, error)) (Outcome, error) {
	fingerprint, err := commandFingerprint(action, c)
	if err != nil {
		return Outcome{}, err
	}
	var result Outcome
	_, err = s.repository.Update(ctx, id, func(value *Series) (err error) {
		if result, err = replay(value, c.CommandID, action, fingerprint); !errors.Is(err, ErrInvalidCommand) {
			return err // already executed, or its ID is taken by another command
		}
		if result, err = fn(value); err != nil {
			return err
		}
		value.Version++
		result.SeriesVersion = value.Version
		value.Commands[c.CommandID] = CommandReceipt{Action: action, Fingerprint: fingerprint, Outcome: result}
		return nil
	})
	if err != nil {
		return Outcome{}, err // the change may have run and still not be stored
	}
	return result, nil
}

func privateDataRedactionCommandID(target PrivateDataRedactionTarget) CommandID {
	// A terminal application cannot become active again, so one deterministic
	// business ID per Series/application is sufficient for durable idempotency.
	// The hash avoids putting operational identifiers in receipts unnecessarily.
	h := sha256.Sum256([]byte("private-data-redaction-v1\x00" + string(target.SpaceID) + "\x00" + string(target.CreatorID)))
	return CommandID("private-data-redaction-v1-" + hex.EncodeToString(h[:]))
}
func (s *Service) terminalCommitments(a *CreatorApplication, caller CallerContext, c Command, to CommitmentState) {
	for id, x := range a.Commitments {
		if x.State == CommitmentInvited || x.State == CommitmentAccepted || x.State == CommitmentConfirmed {
			s.commit(a, id, x, to, caller, c)
		}
	}
}
func (s *Service) commit(a *CreatorApplication, id EditionID, x Commitment, to CommitmentState, caller CallerContext, c Command) {
	if a.Commitments == nil {
		a.Commitments = map[EditionID]Commitment{}
	}
	from := x.State
	x.State, x.EditionID, x.Reason = to, id, ""
	x.History = append(x.History, CommitmentFact{CommandID: c.CommandID, ActorID: caller.SubjectID, From: from, To: to, At: s.now().UTC(), ReasonDigest: digest(c.Reason)})
	a.Commitments[id] = x
}
func (s *Service) audit(a *CreatorApplication, caller CallerContext, c Command, action string, from, to ApplicationState) {
	a.Audit = append(a.Audit, AuditFact{CommandID: c.CommandID, ActorID: caller.SubjectID, Action: action, From: from, To: to, At: s.now().UTC(), ReasonDigest: digest(c.Reason)})
}
func replay(v *Series, id CommandID, action, f string) (Outcome, error) {
	r, ok := v.Commands[id]
	if !ok {
		return Outcome{}, ErrInvalidCommand
	}
	if r.Action != action || r.Fingerprint != f {
		return Outcome{}, ErrCommandConflict
	}
	o := r.Outcome
	o.Replayed = true
	return o, nil
}
func outcome(a CreatorApplication, id EditionID) Outcome {
	return Outcome{CreatorID: a.CreatorID, State: a.State, Commitment: a.commitment(id).State}
}
func terminal(s ApplicationState) bool { return s == ApplicationDeclined || s == ApplicationWithdrawn }
func canReview(f, t ApplicationState) bool {
	switch f {
	case ApplicationSubmitted:
		return t == ApplicationUnderReview || t == ApplicationDeclined
	case ApplicationUnderReview:
		return t == ApplicationShortlisted || t == ApplicationApproved || t == ApplicationDeclined
	case ApplicationShortlisted:
		return t == ApplicationApproved || t == ApplicationDeclined
	}
	return false
}
func validateCreate(caller CallerContext, c CreateSeriesCommand) error {
	if caller.SubjectID == "" || c.CommandID == "" || c.SpaceID == "" || !validSlug(c.Slug) ||
		!validBoundedBootstrapValue(c.Name, MaxReferenceBootstrapDisplayLength) ||
		(c.Visibility != VisibilityPublic && c.Visibility != VisibilityUnlisted) || c.ConfirmedCapacity < 1 || c.ConfirmedCapacity > 65535 {
		return ErrInvalidSeries
	}
	return nil
}
func validateCommand(c Command) error {
	if c.CommandID == "" || c.CreatorID == "" || c.ExpectedVersion < 1 {
		return ErrInvalidCommand
	}
	return nil
}
func validateProfile(p PublicProfile, required bool) error {
	if !validBoundedText(p.DisplayName, MaxCreatorDisplayNameBytes, required) ||
		!validBoundedText(p.CoarseRegion, MaxCreatorRegionBytes, false) ||
		!validBoundedText(p.Category, MaxCreatorCategoryBytes, false) {
		return ErrInvalidCommand
	}
	if p.AvatarURL != "" && !validHTTPSURL(p.AvatarURL, MaxCreatorAvatarURLBytes) {
		return ErrInvalidCommand
	}
	if !validBoundedText(p.Primary.ID, MaxCreatorChannelIDBytes, true) ||
		!validBoundedText(p.Primary.Platform, MaxCreatorPlatformBytes, true) ||
		!validHTTPSURL(p.Primary.URL, MaxCreatorChannelURLBytes) {
		return ErrInvalidCommand
	}
	return nil
}

func validateApplicationPrivate(value PrivateData, submitted bool) error {
	if !validBoundedText(value.Contact, MaxCreatorContactBytes, submitted) ||
		!validBoundedText(value.Motivation, MaxCreatorApplicationBytes, submitted) ||
		!validBoundedText(value.QualifierPlan, MaxCreatorApplicationBytes, submitted) ||
		!validBoundedText(value.ReviewerNotes, MaxCreatorReviewerNoteBytes, false) ||
		!validBoundedText(value.DeclineReason, MaxCreatorReasonBytes, false) {
		return ErrInvalidCommand
	}
	return nil
}

func validBoundedText(value string, maximum int, required bool) bool {
	if maximum < 1 || !utf8.ValidString(value) || len(value) > maximum || strings.ContainsRune(value, '\x00') {
		return false
	}
	trimmed := strings.TrimSpace(value)
	return (!required || trimmed != "") && (value == "" || trimmed == value)
}

func validHTTPSURL(value string, maximum int) bool {
	if !validBoundedText(value, maximum, true) {
		return false
	}
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil && parsed.Fragment == ""
}
func validShape(o MetricObservation, p Channel) bool {
	if o.ChannelID != p.ID || o.Platform != p.Platform || o.ExactValue < 0 || o.ExactValue > MaxMetricExactValue || o.ReportedAt.IsZero() {
		return false
	}
	switch o.Type {
	case MetricSubscribers, MetricFollowers, MetricMonthlyViews:
	default:
		return false
	}
	switch o.VerificationStatus {
	case VerificationUnverified, VerificationVerified, VerificationRejected:
	default:
		return false
	}
	return true
}
func validCreatorReport(o MetricObservation, p Channel) bool {
	return validShape(o, p) && o.Source == MetricSourceCreatorReported && o.VerificationStatus == VerificationUnverified && o.VerifiedAt.IsZero() && o.Provenance.EvidenceID == "" && o.Provenance.RecordedBy == ""
}
func validTrusted(o MetricObservation, p Channel) bool {
	if !validShape(o, p) || o.Source == MetricSourceCreatorReported || o.Provenance.EvidenceID == "" {
		return false
	}
	return o.VerificationStatus != VerificationVerified || !o.VerifiedAt.IsZero()
}

// validInitialMetrics accepts the two headline measurements collected by the
// application form: exactly one primary-channel audience count (subscriber or
// follower) and one monthly-view count. Values are int64s at the domain
// boundary, so JSON fractions and overflow are rejected by the transport
// before they reach this check.
func validInitialMetrics(values []InitialMetric) bool {
	if len(values) != 2 {
		return false
	}
	seen := make(map[MetricType]bool, len(values))
	audience, monthlyViews := false, false
	for _, value := range values {
		if value.ExactValue < 0 || value.ExactValue > MaxMetricExactValue || seen[value.Type] {
			return false
		}
		seen[value.Type] = true
		switch value.Type {
		case MetricSubscribers, MetricFollowers:
			if audience {
				return false
			}
			audience = true
		case MetricMonthlyViews:
			monthlyViews = true
		default:
			return false
		}
	}
	return audience && monthlyViews
}

func initialObservations(values []InitialMetric, primary Channel, recorder string, observedAt time.Time) []MetricObservation {
	result := make([]MetricObservation, 0, len(values))
	for _, value := range values {
		result = append(result, MetricObservation{
			ChannelID: primary.ID, Platform: primary.Platform, Type: value.Type, ExactValue: value.ExactValue,
			Source: MetricSourceCreatorReported, ReportedAt: observedAt, VerificationStatus: VerificationUnverified,
			Provenance: MetricProvenance{RecordedBy: recorder},
		})
	}
	return result
}
func validSlug(v string) bool {
	if v == "" || len(v) > 80 || strings.HasPrefix(v, "-") || strings.HasSuffix(v, "-") {
		return false
	}
	for _, c := range v {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}
func commandFingerprint(a string, c any) (string, error) {
	p, e := json.Marshal(struct {
		Action  string `json:"action"`
		Command any    `json:"command"`
	}{a, c})
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(p)
	return hex.EncodeToString(h[:]), nil
}
func digest(v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	h := sha256.Sum256([]byte(v))
	return hex.EncodeToString(h[:])
}
func sortedApplications(m map[CreatorID]CreatorApplication) []CreatorApplication {
	r := make([]CreatorApplication, 0, len(m))
	for _, a := range m {
		r = append(r, a)
	}
	sort.Slice(r, func(i, j int) bool { return r[i].Profile.DisplayName < r[j].Profile.DisplayName })
	return r
}
