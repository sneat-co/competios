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
	if err := validateCreate(caller, c); err != nil {
		return Outcome{}, err
	}
	if err := s.spaces.VerifyTournamentSeriesSpace(ctx, c.SpaceID); err != nil {
		return Outcome{}, err
	}
	if err := s.authority.Authorize(ctx, c.SpaceID, caller.SubjectID, CapabilityManageSeries); err != nil {
		return Outcome{}, err
	}
	f, err := commandFingerprint("create-series", c)
	if err != nil {
		return Outcome{}, err
	}
	if existing, getErr := s.repository.Get(ctx, c.SpaceID); getErr == nil {
		return replay(existing, c.CommandID, "create-series", f)
	} else if !errors.Is(getErr, ErrSeriesNotFound) {
		return Outcome{}, getErr
	}
	v := &Series{SpaceID: c.SpaceID, Slug: c.Slug, Name: c.Name, Visibility: c.Visibility, EditorialRank: c.EditorialRank, ConfirmedCapacity: c.ConfirmedCapacity, Version: 1, Applications: map[CreatorID]CreatorApplication{}, Commands: map[CommandID]CommandReceipt{}}
	o := Outcome{SeriesVersion: 1}
	v.Commands[c.CommandID] = CommandReceipt{Action: "create-series", Fingerprint: f, Outcome: o}
	if err := s.repository.Create(ctx, v); err != nil {
		if !errors.Is(err, ErrSeriesAlreadyExists) {
			return Outcome{}, err
		}
		existing, getErr := s.repository.Get(ctx, c.SpaceID)
		if getErr != nil {
			return Outcome{}, getErr
		}
		return replay(existing, c.CommandID, "create-series", f)
	}
	return o, nil
}

// EnsureCatalogue is the idempotent host-managed creation boundary. Unlike
// Create, an equal immutable Series reached through a different authorised
// root command is a null action; any stable-ID payload difference fails closed.
func (s *Service) EnsureCatalogue(ctx context.Context, caller CallerContext, c CreateSeriesCommand) (Outcome, error) {
	if err := validateCreate(caller, c); err != nil {
		return Outcome{}, err
	}
	if err := s.spaces.VerifyTournamentSeriesSpace(ctx, c.SpaceID); err != nil {
		return Outcome{}, err
	}
	if err := s.authority.Authorize(ctx, c.SpaceID, caller.SubjectID, CapabilityManageSeries); err != nil {
		return Outcome{}, err
	}
	if existing, err := s.repository.Get(ctx, c.SpaceID); err == nil {
		return ensureExistingCatalogue(existing, c)
	} else if !errors.Is(err, ErrSeriesNotFound) {
		return Outcome{}, err
	}
	outcome, err := s.Create(ctx, caller, c)
	if err == nil {
		return outcome, nil
	}
	if !errors.Is(err, ErrInvalidCommand) && !errors.Is(err, ErrSeriesAlreadyExists) {
		return Outcome{}, err
	}
	existing, getErr := s.repository.Get(ctx, c.SpaceID)
	if getErr != nil {
		return Outcome{}, getErr
	}
	return ensureExistingCatalogue(existing, c)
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
	if err := validateCreate(caller, command); err != nil ||
		!ValidSeriesCatalogueBootstrapReceiptAt(SeriesCatalogueBootstrapReceipt{Provenance: request.Provenance, Authority: request.AuthorityReservation}, request.SpaceID, s.now().UTC()) {
		return ErrInvalidSeries
	}
	if err := s.spaces.VerifyTournamentSeriesSpace(ctx, request.SpaceID); err != nil {
		return err
	}
	if err := s.authority.Authorize(ctx, request.SpaceID, caller.SubjectID, CapabilityManageSeries); err != nil {
		return err
	}
	repository, ok := s.repository.(SeriesCatalogueBootstrapRepository)
	if !ok {
		return ErrPortNotConfigured
	}
	fingerprint, err := commandFingerprint("create-series", command)
	if err != nil {
		return err
	}
	outcome := Outcome{SeriesVersion: 1}
	candidate := &Series{
		SpaceID: request.SpaceID, Slug: request.Spec.Slug, Name: request.Spec.Name, Visibility: request.Spec.Visibility,
		EditorialRank: request.Spec.EditorialRank, ConfirmedCapacity: request.Spec.ConfirmedCapacity, Version: 1,
		Applications: map[CreatorID]CreatorApplication{}, Commands: map[CommandID]CommandReceipt{
			command.CommandID: {Action: "create-series", Fingerprint: fingerprint, Outcome: outcome},
		},
	}
	receipt := SeriesCatalogueBootstrapReceipt{Provenance: request.Provenance, Authority: request.AuthorityReservation}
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
	return s.creator(ctx, caller, id, "update-draft", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if a.State != ApplicationDraft {
			return Outcome{}, ErrInvalidTransition
		}
		if e = validateProfile(c.Profile, true); e != nil {
			return Outcome{}, e
		}
		if e = validateApplicationPrivate(c.Private, false); e != nil {
			return Outcome{}, e
		}
		a.Profile, a.Private = c.Profile, c.Private
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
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
		if _, err := s.applicationPrivacyNotice(ctx, id, c.ApplicationNoticeVersion); err != nil {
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
	return s.creator(ctx, caller, id, "submit-application", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if a.State != ApplicationDraft {
			return Outcome{}, ErrInvalidTransition
		}
		a.State = ApplicationSubmitted
		s.audit(&a, caller, c, "submit-application", ApplicationDraft, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) SetPublicProfile(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "set-public-profile", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if terminal(a.State) {
			return Outcome{}, ErrInvalidTransition
		}
		if e = validateProfile(c.Profile, true); e != nil {
			return Outcome{}, e
		}
		a.Profile = c.Profile
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) SetConsents(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "set-consents", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if terminal(a.State) || c.ListingConsent == nil && c.MetricsConsent == nil {
			return Outcome{}, ErrInvalidTransition
		}
		if c.ListingConsent != nil {
			a.PublicListingConsent = *c.ListingConsent
		}
		if c.MetricsConsent != nil {
			a.PublicMetricsConsent = *c.MetricsConsent
		}
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) Review(ctx context.Context, caller CallerContext, id SpaceID, c Command, target ApplicationState) (Outcome, error) {
	if target != ApplicationUnderReview && target != ApplicationShortlisted && target != ApplicationApproved && target != ApplicationDeclined {
		return Outcome{}, ErrInvalidCommand
	}
	return s.staff(ctx, caller, id, "review-application", c, CapabilityReview, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if !canReview(a.State, target) || (target == ApplicationDeclined && strings.TrimSpace(c.Reason) == "") {
			return Outcome{}, ErrInvalidTransition
		}
		from := a.State
		a.State = target
		if c.Private.ReviewerNotes != "" {
			if !validBoundedText(c.Private.ReviewerNotes, MaxCreatorReviewerNoteBytes, false) {
				return Outcome{}, ErrInvalidCommand
			}
			a.Private.ReviewerNotes = c.Private.ReviewerNotes
		}
		if target == ApplicationDeclined {
			if !validBoundedText(c.Reason, MaxCreatorReasonBytes, true) {
				return Outcome{}, ErrInvalidCommand
			}
			a.Private.DeclineReason = c.Reason
			a.TerminalAt = s.now().UTC()
			s.terminalCommitments(&a, caller, c, CommitmentRevoked)
		}
		s.audit(&a, caller, c, "review-application", from, target)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) Withdraw(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "withdraw-application", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if a.State == ApplicationDraft || terminal(a.State) {
			return Outcome{}, ErrInvalidTransition
		}
		from := a.State
		a.State = ApplicationWithdrawn
		a.TerminalAt = s.now().UTC()
		s.terminalCommitments(&a, caller, c, CommitmentWithdrawn)
		s.audit(&a, caller, c, "withdraw-application", from, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

// RedactExpiredPrivateData removes private free text and contact details at the
// terminal retention deadline. Audit facts, command receipts, public profile,
// observations, and commitment history remain intact.
func (s *Service) RedactExpiredPrivateData(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.staff(ctx, caller, id, "redact-expired-private-data", c, CapabilityRedactPrivate, func(v *Series) (Outcome, error) {
		a, err := getApp(v, c.CreatorID)
		if err != nil {
			return Outcome{}, err
		}
		if !terminal(a.State) || a.TerminalAt.IsZero() || !a.PrivateRedactedAt.IsZero() {
			return Outcome{}, ErrInvalidTransition
		}
		redactedAt := s.now().UTC()
		if redactedAt.Before(a.TerminalAt.Add(TerminalPrivateRetention)) {
			return Outcome{}, ErrPrivateRetentionNotDue
		}
		a.Private = PrivateData{}
		a.PrivateRedactedAt = redactedAt
		s.audit(&a, caller, c, "redact-expired-private-data", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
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
	return s.staff(ctx, caller, id, "moderate-public-listing", c, CapabilityModerate, func(v *Series) (Outcome, error) {
		if c.PublicListingHidden == nil {
			return Outcome{}, ErrInvalidCommand
		}
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		a.PubliclyHidden = *c.PublicListingHidden
		s.audit(&a, caller, c, "moderate-public-listing", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

func (s *Service) Invite(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	if e := validateCommand(c); e != nil {
		return Outcome{}, e
	}
	if caller.SubjectID == "" {
		return Outcome{}, ErrUnauthorized
	}
	if e := s.authority.Authorize(ctx, id, caller.SubjectID, CapabilityManageSeries); e != nil {
		return Outcome{}, e
	}
	if c.EditionID == "" || !validBoundedText(c.TermsVersion, MaxCreatorTermsVersionBytes, true) {
		return Outcome{}, ErrInvalidTransition
	}
	return s.apply(ctx, id, "invite-creator", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		x := a.commitment(c.EditionID)
		if a.State != ApplicationApproved || x.State != CommitmentNone {
			return Outcome{}, ErrInvalidTransition
		}
		// This sits after durable replay and expected-version checks, but before
		// any mutation, preserving both outage-tolerant retries and fail-closed
		// first invitations.
		if _, e = s.participationRequirements(ctx, id, c.EditionID, c.TermsVersion); e != nil {
			return Outcome{}, e
		}
		x.RecipientID, x.TermsVersion = c.CreatorID, c.TermsVersion
		s.commit(&a, c.EditionID, x, CommitmentInvited, caller, c)
		s.audit(&a, caller, c, "invite-creator", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) DeclineInvite(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "decline-invitation", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		x := a.commitment(c.EditionID)
		if c.EditionID == "" || x.State != CommitmentInvited {
			return Outcome{}, ErrInvalidTransition
		}
		s.commit(&a, c.EditionID, x, CommitmentDeclined, caller, c)
		s.audit(&a, caller, c, "decline-invitation", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) Accept(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "accept-invitation", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		x := a.commitment(c.EditionID)
		if c.EditionID == "" || a.State != ApplicationApproved || x.State != CommitmentInvited || x.RecipientID != c.CreatorID {
			return Outcome{}, ErrInvalidTransition
		}
		if _, e = s.participationRequirements(ctx, id, c.EditionID, x.TermsVersion); e != nil {
			return Outcome{}, e
		}
		s.commit(&a, c.EditionID, x, CommitmentAccepted, caller, c)
		s.audit(&a, caller, c, "accept-invitation", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

// ApplicationPrivacyNotice exposes only a public, immutable document after
// the caller has separately established that the series is public.
func (s *Service) ApplicationPrivacyNotice(ctx context.Context, id SpaceID, version string) (PublicDocument, error) {
	return s.applicationPrivacyNotice(ctx, id, version)
}

func (s *Service) CurrentApplicationPrivacyNotice(ctx context.Context, id SpaceID) (PublicDocument, error) {
	document, err := s.editions.CurrentApplicationPrivacyNotice(ctx, id)
	if err != nil {
		return PublicDocument{}, err
	}
	return s.validateCurrentApplicationPrivacyNotice(document)
}

// ParticipationRequirements exposes only a public, immutable edition document
// after the caller has separately established that its series is public.
func (s *Service) ParticipationRequirements(ctx context.Context, id SpaceID, editionID EditionID, version string) (PublicDocument, error) {
	return s.participationRequirements(ctx, id, editionID, version)
}

func (s *Service) applicationPrivacyNotice(ctx context.Context, id SpaceID, version string) (PublicDocument, error) {
	document, err := s.editions.ApplicationPrivacyNotice(ctx, id, version)
	if err != nil {
		return PublicDocument{}, err
	}
	if err := validatePublicDocument(document, version); err != nil {
		return PublicDocument{}, err
	}
	return document, nil
}

func (s *Service) validateCurrentApplicationPrivacyNotice(document PublicDocument) (PublicDocument, error) {
	if err := validatePublicDocument(document, document.Version); err != nil {
		return PublicDocument{}, err
	}
	return document, nil
}

func (s *Service) participationRequirements(ctx context.Context, id SpaceID, editionID EditionID, version string) (PublicDocument, error) {
	document, err := s.editions.ParticipationRequirements(ctx, id, editionID, version)
	if err != nil {
		return PublicDocument{}, err
	}
	if err := validatePublicDocument(document, version); err != nil {
		return PublicDocument{}, err
	}
	return document, nil
}

func validatePublicDocument(document PublicDocument, version string) error {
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

// ValidatePublicDocument validates the bounded public projection shared by an
// application privacy notice and edition participation requirements. Production
// configuration adapters use it at construction time so malformed configured
// copy cannot leave a route mounted only to fail when a creator first reads it.
func ValidatePublicDocument(document PublicDocument, version string) error {
	return validatePublicDocument(document, version)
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
	return s.creator(ctx, caller, id, "confirm-commitment", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		x := a.commitment(c.EditionID)
		if a.State != ApplicationApproved || x.State != CommitmentAccepted {
			return Outcome{}, ErrInvalidTransition
		}
		if cap < 1 {
			return Outcome{}, ErrInvalidCommand
		}
		if v.confirmedCountForEdition(c.EditionID) >= cap {
			return Outcome{}, ErrCapacityReached
		}
		s.commit(&a, c.EditionID, x, CommitmentConfirmed, caller, c)
		s.audit(&a, caller, c, "confirm-commitment", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}
func (s *Service) RevokeOrCorrect(ctx context.Context, caller CallerContext, id SpaceID, c Command, corrected bool) (Outcome, error) {
	if c.EditionID == "" || strings.TrimSpace(c.Reason) == "" {
		return Outcome{}, ErrInvalidCommand
	}
	return s.staff(ctx, caller, id, "revoke-or-correct-commitment", c, CapabilityManageSeries, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		x := a.commitment(c.EditionID)
		if x.State == CommitmentNone || x.State == CommitmentRevoked || x.State == CommitmentCorrected {
			return Outcome{}, ErrInvalidTransition
		}
		to := CommitmentRevoked
		if corrected {
			to = CommitmentCorrected
		}
		s.commit(&a, c.EditionID, x, to, caller, c)
		s.audit(&a, caller, c, "revoke-or-correct-commitment", a.State, a.State)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

// ReportMetric accepts only an unverified creator assertion; it derives the recorder.
func (s *Service) ReportMetric(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.creator(ctx, caller, id, "report-creator-metric", c, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if terminal(a.State) || !validCreatorReport(c.Observation, a.Profile.Primary) {
			return Outcome{}, ErrInvalidCommand
		}
		o := c.Observation
		o.Provenance = MetricProvenance{RecordedBy: caller.SubjectID}
		a.Observations = append(a.Observations, o)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

// IngestMetric requires a trusted host principal and opaque source evidence.
func (s *Service) IngestMetric(ctx context.Context, caller CallerContext, id SpaceID, c Command) (Outcome, error) {
	return s.staff(ctx, caller, id, "ingest-creator-metric", c, CapabilityIngestMetrics, func(v *Series) (Outcome, error) {
		a, e := getApp(v, c.CreatorID)
		if e != nil {
			return Outcome{}, e
		}
		if terminal(a.State) || !validTrusted(c.Observation, a.Profile.Primary) {
			return Outcome{}, ErrInvalidCommand
		}
		o := c.Observation
		o.Provenance.RecordedBy = caller.SubjectID
		a.Observations = append(a.Observations, o)
		v.Applications[c.CreatorID] = a
		return outcome(a, c.EditionID), nil
	})
}

func (s *Service) creator(ctx context.Context, caller CallerContext, id SpaceID, action string, c Command, fn func(*Series) (Outcome, error)) (Outcome, error) {
	if e := s.creatorCaller(caller, c); e != nil {
		return Outcome{}, e
	}
	return s.apply(ctx, id, action, c, fn)
}
func (s *Service) staff(ctx context.Context, caller CallerContext, id SpaceID, action string, c Command, cap Capability, fn func(*Series) (Outcome, error)) (Outcome, error) {
	if e := validateCommand(c); e != nil {
		return Outcome{}, e
	}
	if caller.SubjectID == "" {
		return Outcome{}, ErrUnauthorized
	}
	if e := s.authority.Authorize(ctx, id, caller.SubjectID, cap); e != nil {
		return Outcome{}, e
	}
	return s.apply(ctx, id, action, c, fn)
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
func (s *Service) apply(ctx context.Context, id SpaceID, action string, c Command, fn func(*Series) (Outcome, error)) (Outcome, error) {
	f, e := commandFingerprint(action, c)
	if e != nil {
		return Outcome{}, e
	}
	var o Outcome
	_, e = s.repository.Update(ctx, id, func(v *Series) error {
		if r, re := replay(v, c.CommandID, action, f); re == nil {
			o = r
			return nil
		} else if !errors.Is(re, ErrInvalidCommand) {
			return re
		}
		if c.ExpectedVersion != v.Version {
			return ErrStaleVersion
		}
		o, e = fn(v)
		if e != nil {
			return e
		}
		v.Version++
		o.SeriesVersion = v.Version
		v.Commands[c.CommandID] = CommandReceipt{Action: action, Fingerprint: f, Outcome: o}
		return nil
	})
	return o, e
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
	_, err = s.repository.Update(ctx, id, func(value *Series) error {
		if replayed, replayErr := replay(value, c.CommandID, action, fingerprint); replayErr == nil {
			result = replayed
			return nil
		} else if !errors.Is(replayErr, ErrInvalidCommand) {
			return replayErr
		}
		result, err = fn(value)
		if err != nil {
			return err
		}
		value.Version++
		result.SeriesVersion = value.Version
		value.Commands[c.CommandID] = CommandReceipt{Action: action, Fingerprint: fingerprint, Outcome: result}
		return nil
	})
	return result, err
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
func getApp(v *Series, id CreatorID) (CreatorApplication, error) {
	a, ok := v.Applications[id]
	if !ok {
		return CreatorApplication{}, ErrApplicationNotFound
	}
	return a, nil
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
