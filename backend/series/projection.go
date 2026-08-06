package series

import (
	"context"
	"sort"
	"time"
)

const CountingRuleVersion = "consented-primary-channel-v1"

type PublicCreatorProjection struct {
	DisplayName  string                   `json:"displayName"`
	AvatarURL    string                   `json:"avatarURL,omitempty"`
	CoarseRegion string                   `json:"coarseRegion,omitempty"`
	Category     string                   `json:"category,omitempty"`
	Primary      Channel                  `json:"primary"`
	Status       ApplicationState         `json:"status"`
	Commitment   CommitmentState          `json:"commitment"`
	Metrics      []PublicMetricProjection `json:"metrics,omitempty"`
}

// PublicMetricProjection deliberately excludes opaque evidence and recorder
// identities while exposing the source, verification label, and measurement
// timestamps required to interpret a public number honestly.
type PublicMetricProjection struct {
	Type               MetricType         `json:"type"`
	ExactValue         int64              `json:"exactValue"`
	Source             MetricSource       `json:"source"`
	VerificationStatus VerificationStatus `json:"verificationStatus"`
	ReportedAt         time.Time          `json:"reportedAt"`
	VerifiedAt         time.Time          `json:"verifiedAt,omitempty"`
	Freshness          time.Duration      `json:"freshness"`
}

type PublicSeriesProjection struct {
	SpaceID       SpaceID                   `json:"spaceID"`
	Slug          string                    `json:"slug"`
	Name          string                    `json:"name"`
	EditorialRank int                       `json:"editorialRank"`
	Official      bool                      `json:"official"`
	Creators      []PublicCreatorProjection `json:"creators,omitempty"`
	Momentum      PublicMomentum            `json:"momentum"`
}

type PublicMomentum struct {
	UniqueCreators       int              `json:"uniqueCreators"`
	ConfirmedCreators    int              `json:"confirmedCreators"`
	SubscribersFollowers int64            `json:"subscribersFollowers"`
	MonthlyViews         int64            `json:"monthlyViews"`
	ByRegion             map[string]int   `json:"byRegion,omitempty"`
	ByPlatform           map[string]int   `json:"byPlatform,omitempty"`
	Receipt              AggregateReceipt `json:"receipt"`
}

type AggregateReceipt struct {
	SeriesSpaceID       SpaceID `json:"seriesSpaceID"`
	SourceVersion       int64   `json:"sourceVersion"`
	CountingRuleVersion string  `json:"countingRuleVersion"`
}

type ApplicantProjection struct {
	CreatorID            CreatorID                `json:"creatorID"`
	State                ApplicationState         `json:"state"`
	SubmittedForEdition  EditionID                `json:"submittedForEdition"`
	Commitments          map[EditionID]Commitment `json:"commitments,omitempty"`
	PublicListingConsent bool                     `json:"publicListingConsent"`
	PublicMetricsConsent bool                     `json:"publicMetricsConsent"`
	PubliclyHidden       bool                     `json:"publiclyHidden"`
	Profile              PublicProfile            `json:"profile"`
	Contact              string                   `json:"contact,omitempty"`
}

type ReviewerApplicationProjection struct {
	CreatorID            CreatorID                `json:"creatorID"`
	State                ApplicationState         `json:"state"`
	SubmittedForEdition  EditionID                `json:"submittedForEdition"`
	Commitments          map[EditionID]Commitment `json:"commitments,omitempty"`
	PublicListingConsent bool                     `json:"publicListingConsent"`
	PublicMetricsConsent bool                     `json:"publicMetricsConsent"`
	PubliclyHidden       bool                     `json:"publiclyHidden"`
	Profile              PublicProfile            `json:"profile"`
	Private              PrivateData              `json:"private"`
	Observations         []MetricObservation      `json:"observations,omitempty"`
	Audit                []AuditFact              `json:"audit,omitempty"`
}

func (s *Service) PublicCatalogue(ctx context.Context) ([]PublicSeriesProjection, error) {
	seriesList, err := s.repository.List(ctx)
	if err != nil {
		return nil, err
	}
	projections := make([]PublicSeriesProjection, 0, len(seriesList))
	for _, series := range seriesList {
		if series.Visibility != VisibilityPublic {
			continue
		}
		visible, err := s.spaces.IsPublicSpace(ctx, series.SpaceID)
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		association, err := s.associations.OfficialAssociation(ctx, series.SpaceID)
		if err != nil {
			return nil, err
		}
		projections = append(projections, s.publicProjection(*series, association.Official))
	}
	sort.Slice(projections, func(i, j int) bool {
		if projections[i].EditorialRank != projections[j].EditorialRank {
			return projections[i].EditorialRank < projections[j].EditorialRank
		}
		return projections[i].Name < projections[j].Name
	})
	return projections, nil
}

// PublicBySlug resolves a public Series through the authoritative aggregate
// repository and Space visibility port. Callers receive a projection rather
// than the aggregate, so public transports cannot accidentally expose Space
// IDs, command receipts, or private application data.
func (s *Service) PublicBySlug(ctx context.Context, slug string) (PublicSeriesProjection, error) {
	if slug == "" {
		return PublicSeriesProjection{}, ErrSeriesNotFound
	}
	value, err := s.repository.GetBySlug(ctx, slug)
	if err != nil {
		return PublicSeriesProjection{}, err
	}
	if value.Visibility != VisibilityPublic {
		return PublicSeriesProjection{}, ErrSeriesNotFound
	}
	visible, err := s.spaces.IsPublicSpace(ctx, value.SpaceID)
	if err != nil {
		return PublicSeriesProjection{}, err
	}
	if !visible {
		return PublicSeriesProjection{}, ErrSeriesNotFound
	}
	association, err := s.associations.OfficialAssociation(ctx, value.SpaceID)
	if err != nil {
		return PublicSeriesProjection{}, err
	}
	return s.publicProjection(*value, association.Official), nil
}

func (s *Service) Applicant(ctx context.Context, caller CallerContext, spaceID SpaceID, creatorID CreatorID) (ApplicantProjection, error) {
	if caller.SubjectID == "" || caller.SubjectID != string(creatorID) {
		return ApplicantProjection{}, ErrUnauthorized
	}
	series, err := s.repository.Get(ctx, spaceID)
	if err != nil {
		return ApplicantProjection{}, err
	}
	application, ok := series.Applications[creatorID]
	if !ok {
		return ApplicantProjection{}, ErrApplicationNotFound
	}
	return ApplicantProjection{CreatorID: creatorID, State: application.State, SubmittedForEdition: application.SubmittedForEdition, Commitments: cloneCommitments(application.Commitments), PublicListingConsent: application.PublicListingConsent, PublicMetricsConsent: application.PublicMetricsConsent, PubliclyHidden: application.PubliclyHidden, Profile: application.Profile, Contact: s.visiblePrivate(application).Contact}, nil
}

func (s *Service) Reviewer(ctx context.Context, caller CallerContext, spaceID SpaceID, creatorID CreatorID) (ReviewerApplicationProjection, error) {
	if caller.SubjectID == "" {
		return ReviewerApplicationProjection{}, ErrUnauthorized
	}
	if err := s.authority.Authorize(ctx, spaceID, caller.SubjectID, CapabilityReview); err != nil {
		return ReviewerApplicationProjection{}, err
	}
	series, err := s.repository.Get(ctx, spaceID)
	if err != nil {
		return ReviewerApplicationProjection{}, err
	}
	application, ok := series.Applications[creatorID]
	if !ok {
		return ReviewerApplicationProjection{}, ErrApplicationNotFound
	}
	return reviewerProjection(application, s.visiblePrivate(application)), nil
}

// ReviewerQueue returns a bounded, stable page of reviewer projections. It
// deliberately authorizes before reading the aggregate: a caller who lost
// review authority must not be able to learn whether a Series or application
// still exists through paging behaviour.
//
// The afterCreatorID boundary is intentionally an internal application value;
// transports must protect it with an opaque cursor codec before exposing it.
func (s *Service) ReviewerQueue(ctx context.Context, caller CallerContext, spaceID SpaceID, afterCreatorID string, limit int) ([]ReviewerApplicationProjection, string, int64, error) {
	if caller.SubjectID == "" {
		return nil, "", 0, ErrUnauthorized
	}
	if err := s.authority.Authorize(ctx, spaceID, caller.SubjectID, CapabilityReview); err != nil {
		return nil, "", 0, err
	}
	if limit < 1 || limit > 100 {
		return nil, "", 0, ErrInvalidCommand
	}
	if len(afterCreatorID) > 128 {
		return nil, "", 0, ErrInvalidCommand
	}
	value, err := s.repository.Get(ctx, spaceID)
	if err != nil {
		return nil, "", 0, err
	}
	ids := make([]string, 0, len(value.Applications))
	for creatorID := range value.Applications {
		if string(creatorID) > afterCreatorID {
			ids = append(ids, string(creatorID))
		}
	}
	sort.Strings(ids)
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	applications := make([]ReviewerApplicationProjection, 0, len(ids))
	for _, rawID := range ids {
		application := value.Applications[CreatorID(rawID)]
		applications = append(applications, reviewerProjection(application, s.visiblePrivate(application)))
	}
	next := ""
	if more && len(ids) > 0 {
		next = ids[len(ids)-1]
	}
	return applications, next, value.Version, nil
}

func reviewerProjection(application CreatorApplication, private PrivateData) ReviewerApplicationProjection {
	return ReviewerApplicationProjection{CreatorID: application.CreatorID, State: application.State, SubmittedForEdition: application.SubmittedForEdition, Commitments: cloneCommitments(application.Commitments), PublicListingConsent: application.PublicListingConsent, PublicMetricsConsent: application.PublicMetricsConsent, PubliclyHidden: application.PubliclyHidden, Profile: application.Profile, Private: private, Observations: append([]MetricObservation(nil), application.Observations...), Audit: append([]AuditFact(nil), application.Audit...)}
}

// visiblePrivate fails closed at the retention deadline even if the scheduled
// physical redaction sweep has not run yet. Legacy terminal data without a
// terminal timestamp is also withheld because its deadline cannot be proven.
func (s *Service) visiblePrivate(application CreatorApplication) PrivateData {
	if !terminal(application.State) {
		return application.Private
	}
	if application.TerminalAt.IsZero() || !s.now().UTC().Before(application.TerminalAt.Add(TerminalPrivateRetention)) {
		return PrivateData{}
	}
	return application.Private
}

func (s *Service) publicProjection(series Series, official bool) PublicSeriesProjection {
	projection := PublicSeriesProjection{SpaceID: series.SpaceID, Slug: series.Slug, Name: series.Name, EditorialRank: series.EditorialRank, Official: official}
	for _, application := range sortedApplications(series.Applications) {
		if !application.isPubliclyListable() {
			continue
		}
		creator := PublicCreatorProjection{DisplayName: application.Profile.DisplayName, AvatarURL: application.Profile.AvatarURL, CoarseRegion: application.Profile.CoarseRegion, Category: application.Profile.Category, Primary: application.Profile.Primary, Status: application.State}
		if application.PublicMetricsConsent {
			for _, observation := range latestPrimaryObservations(application) {
				if observation.VerificationStatus == VerificationRejected {
					continue
				}
				creator.Metrics = append(creator.Metrics, PublicMetricProjection{Type: observation.Type, ExactValue: observation.ExactValue, Source: observation.Source, VerificationStatus: observation.VerificationStatus, ReportedAt: observation.ReportedAt, VerifiedAt: observation.VerifiedAt, Freshness: Freshness(observation, s.now().UTC())})
			}
		}
		projection.Creators = append(projection.Creators, creator)
	}
	projection.Momentum = aggregate(series)
	return projection
}

func cloneCommitments(value map[EditionID]Commitment) map[EditionID]Commitment {
	result := make(map[EditionID]Commitment, len(value))
	for id, commitment := range value {
		commitment.History = append([]CommitmentFact(nil), commitment.History...)
		result[id] = commitment
	}
	return result
}

func aggregate(series Series) PublicMomentum {
	momentum := PublicMomentum{ByRegion: make(map[string]int), ByPlatform: make(map[string]int), Receipt: AggregateReceipt{SeriesSpaceID: series.SpaceID, SourceVersion: series.Version, CountingRuleVersion: CountingRuleVersion}}
	for _, application := range series.Applications {
		if !application.isPubliclyListable() {
			continue
		}
		momentum.UniqueCreators++
		for _, commitment := range application.Commitments {
			if commitment.State == CommitmentConfirmed {
				momentum.ConfirmedCreators++
				break
			}
		}
		if application.Profile.CoarseRegion != "" {
			momentum.ByRegion[application.Profile.CoarseRegion]++
		}
		if application.Profile.Primary.Platform != "" {
			momentum.ByPlatform[application.Profile.Primary.Platform]++
		}
		if !application.PublicMetricsConsent {
			continue
		}
		for _, observation := range latestPrimaryObservations(application) {
			if observation.VerificationStatus == VerificationRejected {
				continue
			}
			switch observation.Type {
			case MetricSubscribers, MetricFollowers:
				momentum.SubscribersFollowers = addMetricTotal(momentum.SubscribersFollowers, observation.ExactValue)
			case MetricMonthlyViews:
				momentum.MonthlyViews = addMetricTotal(momentum.MonthlyViews, observation.ExactValue)
			}
		}
	}
	return momentum
}

func addMetricTotal(current, value int64) int64 {
	if value <= 0 {
		return current
	}
	if current >= MaxMetricExactValue || value > MaxMetricExactValue-current {
		return MaxMetricExactValue
	}
	return current + value
}

// latestPrimaryObservations chooses one latest observation per metric type for
// the creator-designated primary channel; secondary accounts never contribute.
func latestPrimaryObservations(application CreatorApplication) []MetricObservation {
	byType := make(map[MetricType]MetricObservation)
	for _, observation := range application.Observations {
		if observation.ChannelID != application.Profile.Primary.ID || observation.Platform != application.Profile.Primary.Platform || observation.ExactValue < 0 || observation.ExactValue > MaxMetricExactValue {
			continue
		}
		current, exists := byType[observation.Type]
		if !exists || observation.ReportedAt.After(current.ReportedAt) {
			byType[observation.Type] = observation
		}
	}
	result := make([]MetricObservation, 0, len(byType))
	for _, observation := range byType {
		result = append(result, observation)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Type < result[j].Type })
	return result
}

// Freshness is derived at rendering time; stored observations retain exact
// reported/verified timestamps and are never rounded for a public display.
func Freshness(observation MetricObservation, now time.Time) time.Duration {
	return now.Sub(observation.ReportedAt)
}
