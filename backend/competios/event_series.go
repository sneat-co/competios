package competios

import (
	"sort"
	"strings"
	"time"
)

// SeriesSpaceID is the validated trusted Space reference that is also the
// stable key of a Competios Series record. Competios never allocates a separate
// Series identity, so there is nothing to keep in step with the Space.
type SeriesSpaceID string

// EventSeason is the immutable seasonal route vocabulary of one attached Event.
// Absence of a season is the sole non-seasonal representation: there is no
// hasSeason flag and no empty Season object, so an Event with no season stores
// EditionPathSegments instead.
type EventSeason struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	PathSegments []string `json:"pathSegments"`
}

// SeriesTotalsDisposition records, once and forever, what one attached Event
// contributes to its Series totals. A first edition seeds exact totals; every
// later historical attachment is excluded for its whole contribution, not only
// for the results visible at attachment time.
type SeriesTotalsDisposition string

const (
	SeriesTotalsSeededFirstEdition SeriesTotalsDisposition = "seeded-first-edition"
	SeriesTotalsExcludedHistorical SeriesTotalsDisposition = "excluded-historical"
)

// SeriesScoringPolicyID names one immutable Competios-owned scoring definition.
// Even a Series that does not score binds `none` version 1 rather than relying
// on an absent reference.
type SeriesScoringPolicyID string

const (
	SeriesScoringPolicyNone         SeriesScoringPolicyID = "none"
	SeriesScoringPolicyPlacement31  SeriesScoringPolicyID = "placement-3-1"
	maxSeriesEditionPathSegments                          = 4
	maxSeriesTotalParticipants                            = 4096
	maxSeriesContributionSources                          = 4096
	maxSeriesScoringPointsPerResult int64                 = 1_000_000
)

// SeriesScoringPolicy is an immutable, versioned points definition. Rank one is
// PlacementPoints[0]; a rank past the table scores nothing. Only a `finished`
// placement scores: a forfeit, disqualification or did-not-finish keeps its
// rank in the ordered result but earns no points.
type SeriesScoringPolicy struct {
	PolicyID        SeriesScoringPolicyID `json:"policyID"`
	Version         uint32                `json:"version"`
	PlacementPoints []int64               `json:"placementPoints,omitempty"`
}

// SeriesScoringPolicyRef is the write-once binding a Series stores. The
// checksum is over the canonical definition, so a Series cannot silently follow
// a redefinition of the policy it was created under.
type SeriesScoringPolicyRef struct {
	PolicyID SeriesScoringPolicyID `json:"policyID"`
	Version  uint32                `json:"version"`
	Checksum string                `json:"checksum"`
}

// seriesScoringPolicies is the whole published catalogue. Adding a definition
// means adding an entry here; changing one means publishing a new version,
// because every bound Series carries the old checksum.
var seriesScoringPolicies = []SeriesScoringPolicy{
	{PolicyID: SeriesScoringPolicyNone, Version: 1},
	{PolicyID: SeriesScoringPolicyPlacement31, Version: 1, PlacementPoints: []int64{3, 1}},
}

// SeriesScoringPolicies lists the catalogue the attachment form may offer.
func SeriesScoringPolicies() []SeriesScoringPolicy {
	result := make([]SeriesScoringPolicy, len(seriesScoringPolicies))
	for index, policy := range seriesScoringPolicies {
		result[index] = policy.clone()
	}
	return result
}

// ResolveSeriesScoringPolicy returns the exact immutable definition a command
// selected. An unknown ID or version fails rather than falling back.
func ResolveSeriesScoringPolicy(id SeriesScoringPolicyID, version uint32) (SeriesScoringPolicy, error) {
	for _, policy := range seriesScoringPolicies {
		if policy.PolicyID == id && policy.Version == version {
			return policy.clone(), nil
		}
	}
	return SeriesScoringPolicy{}, ErrInvalidSeriesScoringPolicy
}

func (p SeriesScoringPolicy) clone() SeriesScoringPolicy {
	p.PlacementPoints = append([]int64(nil), p.PlacementPoints...)
	return p
}

// Ref binds this exact definition, checksum included.
func (p SeriesScoringPolicy) Ref() (SeriesScoringPolicyRef, error) {
	checksum, err := canonicalSHA256(p.clone())
	if err != nil {
		return SeriesScoringPolicyRef{}, err
	}
	return SeriesScoringPolicyRef{PolicyID: p.PolicyID, Version: p.Version, Checksum: checksum}, nil
}

// PointsFor answers the points one placement earns. A non-finished placement
// earns nothing whatever rank it holds.
func (p SeriesScoringPolicy) PointsFor(placement Placement) int64 {
	if placement.Status != PlacementStatusFinished || placement.Rank < 1 || placement.Rank > len(p.PlacementPoints) {
		return 0
	}
	return p.PlacementPoints[placement.Rank-1]
}

// ResolveSeriesScoringPolicyRef re-resolves a stored reference and proves the
// published definition still checksums to what the Series bound.
func ResolveSeriesScoringPolicyRef(ref SeriesScoringPolicyRef) (SeriesScoringPolicy, error) {
	policy, err := ResolveSeriesScoringPolicy(ref.PolicyID, ref.Version)
	if err != nil {
		return SeriesScoringPolicy{}, err
	}
	current, err := policy.Ref()
	if err != nil || current != ref {
		return SeriesScoringPolicy{}, ErrInvalidSeriesScoringPolicy
	}
	return policy, nil
}

// SeriesParticipantTotal is one exact integer total. Totals are keyed by the
// durable participant identity, never by a display name: a name is a redacted
// projection concern and may not decide who a total belongs to.
type SeriesParticipantTotal struct {
	ParticipantID ParticipantID `json:"participantID"`
	Points        int64         `json:"points"`
}

// SeriesResultSource binds one scored result revision into a contribution
// receipt, so the exact delta can be re-derived and audited later.
type SeriesResultSource struct {
	TournamentID       TournamentID  `json:"tournamentId"`
	CompetitionID      CompetitionID `json:"competitionId"`
	CompetitionVersion int64         `json:"competitionVersion"`
	ContestID          ContestID     `json:"contestId"`
	ContestRevision    int64         `json:"contestRevision"`
	ResultID           ResultID      `json:"resultId"`
}

// SeriesContribution is the durable totals receipt for one (Series, Event)
// pair. It records the exact delta and the result revisions it was derived
// from even when the disposition excludes that delta from Series totals, so an
// excluded historical edition stays auditable without ever being applied.
type SeriesContribution struct {
	EventID      EventID                  `json:"eventId"`
	EventVersion int64                    `json:"eventVersion"`
	Policy       SeriesScoringPolicyRef   `json:"policy"`
	Disposition  SeriesTotalsDisposition  `json:"disposition"`
	Delta        []SeriesParticipantTotal `json:"delta,omitempty"`
	Sources      []SeriesResultSource     `json:"sources,omitempty"`
	Checksum     string                   `json:"checksum"`
}

// EventSeries is the Competios-owned recurring identity. It is keyed only by
// its validated Series Space reference; the slug is presentation.
type EventSeries struct {
	SeriesSpaceID   SeriesSpaceID            `json:"seriesSpaceID"`
	OwnerSpaceID    SpaceID                  `json:"ownerSpaceID"`
	Slug            string                   `json:"slug"`
	Name            string                   `json:"name"`
	Visibility      Visibility               `json:"visibility"`
	ScoringPolicy   SeriesScoringPolicyRef   `json:"scoringPolicy"`
	Totals          []SeriesParticipantTotal `json:"totals,omitempty"`
	EditionEventIDs []EventID                `json:"editionEventIds"`
	Version         int64                    `json:"version"`
	CreatedAt       time.Time                `json:"createdAt"`
	UpdatedAt       time.Time                `json:"updatedAt"`
}

// CanonicalPath is the Series landing page, and it lives in the same /events/
// namespace its editions hang off: /events/summer-cup beside
// /events/summer-cup/2026. That is exactly why an Event slug and a Series slug
// cannot both be claimed — one address, one resource.
func (value *EventSeries) CanonicalPath() string {
	if value == nil {
		return ""
	}
	return SeriesCanonicalPath(value.Slug)
}

// SeriesCanonicalPath spells one Series slug as its landing page. Callers that
// hold only a slug ask here rather than concatenating a prefix of their own,
// so the namespace stays a single fact.
func SeriesCanonicalPath(slug string) string {
	if !validSeriesSlug(slug) {
		return ""
	}
	return seriesPathPrefix + slug
}

func (value *EventSeries) HasEdition(id EventID) bool {
	if value == nil {
		return false
	}
	for _, candidate := range value.EditionEventIDs {
		if candidate == id {
			return true
		}
	}
	return false
}

// RouteSegments answers the immutable route vocabulary of one attached Event.
// A seasonal Event routes on its season's segments; a non-seasonal one on its
// own. Every caller reads this rather than choosing between them itself.
func (value *Event) RouteSegments() []string {
	if value == nil || value.SeriesSpaceID == "" {
		return nil
	}
	if value.Season != nil {
		return append([]string(nil), value.Season.PathSegments...)
	}
	return append([]string(nil), value.EditionPathSegments...)
}

// AttachedToSeries reports whether the one write-once Series assignment has
// been made. It is the only question any caller should ask before treating an
// Event as a recurring edition.
func (value *Event) AttachedToSeries() bool {
	return value != nil && value.SeriesSpaceID != ""
}

func validSeriesSpaceID(value SeriesSpaceID) bool {
	return validProviderSpaceID(string(value))
}

func validSeriesSlug(value string) bool {
	return profileSlugPattern.MatchString(value) && !reservedEventPathSegment(value)
}

func validSeasonKey(value string) bool {
	return len(value) <= 64 && profileSlugPattern.MatchString(value)
}

// validEditionPathSegments enforces the finite recurring-route grammar: 1..4
// lowercase slug segments, none of them the reserved collection marker.
func validEditionPathSegments(values []string) bool {
	if len(values) < 1 || len(values) > maxSeriesEditionPathSegments {
		return false
	}
	for _, segment := range values {
		if !profileSlugPattern.MatchString(segment) || reservedEventPathSegment(segment) || segment == "new" {
			return false
		}
	}
	return true
}

func validateEventSeason(value *EventSeason) error {
	if value == nil || !validSeasonKey(value.Key) || !validEventText(value.Label, 1, 120) ||
		!validEditionPathSegments(value.PathSegments) {
		return ErrInvalidSeriesRecord
	}
	return nil
}

func validSeriesTotalsDisposition(value SeriesTotalsDisposition) bool {
	return value == SeriesTotalsSeededFirstEdition || value == SeriesTotalsExcludedHistorical
}

// validateEventSeriesAssignment is the whole write-once assignment rule in one
// place. Both repositories and the service consult it, so no caller gets to
// decide for itself that a half-filled attachment is acceptable.
func validateEventSeriesAssignment(value *Event) error {
	if value == nil {
		return ErrInvalidEventRecord
	}
	if !value.AttachedToSeries() {
		// An unattached one-off Event carries none of the vocabulary at all.
		if value.Season != nil || len(value.EditionPathSegments) != 0 || value.SeriesSlug != "" ||
			value.SeriesTotalsDisposition != "" || !value.SeriesAttachedAt.IsZero() {
			return ErrInvalidEventRecord
		}
		return nil
	}
	if !validSeriesSpaceID(value.SeriesSpaceID) || !validSeriesSlug(value.SeriesSlug) ||
		!validSeriesTotalsDisposition(value.SeriesTotalsDisposition) || value.SeriesAttachedAt.IsZero() {
		return ErrInvalidEventRecord
	}
	// Season and non-seasonal segments are mutually exclusive, and exactly one
	// of them must be present.
	switch {
	case value.Season != nil:
		if len(value.EditionPathSegments) != 0 || validateEventSeason(value.Season) != nil {
			return ErrInvalidEventRecord
		}
	default:
		if !validEditionPathSegments(value.EditionPathSegments) {
			return ErrInvalidEventRecord
		}
	}
	if !validCanonicalEventPath(value.CanonicalPath()) {
		return ErrInvalidEventRecord
	}
	return nil
}

// ValidateEventSeriesAttachmentAppliesOnce proves the next Event revision
// differs from the observed one only by its first Series assignment, its
// version and its timestamp. Comparing the candidate with those forced back to
// the observed values is what makes a rename, a reclassification or a second
// assignment riding along on the attachment detectable.
func ValidateEventSeriesAttachmentAppliesOnce(current, next *Event) error {
	if current == nil || next == nil {
		return ErrInvalidEventRecord
	}
	if current.AttachedToSeries() {
		return ErrSeriesAssignmentFinal
	}
	if !next.AttachedToSeries() || validateEventSeriesAssignment(next) != nil {
		return ErrInvalidEventRecord
	}
	rebuilt, err := CloneEvent(next)
	if err != nil {
		return err
	}
	rebuilt.SeriesSpaceID, rebuilt.SeriesSlug, rebuilt.Season, rebuilt.EditionPathSegments = "", "", nil, nil
	rebuilt.SeriesTotalsDisposition, rebuilt.SeriesAttachedAt = "", time.Time{}
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !EventsEqual(current, rebuilt) {
		return ErrEventMappingConflict
	}
	return nil
}

// ValidateEventIsTerminallyCompleted is the first-release attachment gate: only
// a completed one-off Event may become an edition. Every mapped Competition
// must be completed with no contest still awaiting a result, a tiebreak, an
// adjudication or an external operation, so no result can arrive after the
// totals were seeded.
func ValidateEventIsTerminallyCompleted(event *Event, tournaments []TournamentWorkspace) error {
	if event == nil || len(tournaments) == 0 || len(tournaments) != len(event.TournamentIDs) {
		return ErrSeriesEventNotTerminal
	}
	for _, workspace := range tournaments {
		competition := workspace.Competition
		if competition == nil || competition.ID != workspace.Tournament.CompetitionID ||
			workspace.Tournament.EventID != event.ID || !event.HasTournament(workspace.Tournament.ID) {
			return ErrEventMappingConflict
		}
		if competition.Status != CompetitionStatusCompleted || competition.CompletedAt.IsZero() ||
			!competition.CancelledAt.IsZero() {
			return ErrSeriesEventNotTerminal
		}
		for _, stage := range competition.Stages {
			for index := range stage.Contests {
				if contestIsTerminal(&stage.Contests[index]) != nil {
					return ErrSeriesEventNotTerminal
				}
			}
		}
	}
	return nil
}

func contestIsTerminal(contest *Contest) error {
	if contest.PendingExecution != nil || contest.PendingScheduling != nil {
		return ErrExternalOperationPending
	}
	switch contest.Status {
	case ContestStatusCompleted, ContestStatusVoided:
		return nil
	default:
		return ErrSeriesEventNotTerminal
	}
}

// DeriveSeriesContribution computes the exact delta one completed Event
// contributes under one bound policy, plus the result revisions it was derived
// from. It reads only effective results of completed contests: a voided
// contest, a superseded result and a non-finished placement all score nothing.
func DeriveSeriesContribution(
	policy SeriesScoringPolicy,
	event *Event,
	tournaments []TournamentWorkspace,
	disposition SeriesTotalsDisposition,
) (SeriesContribution, error) {
	if event == nil || !validSeriesTotalsDisposition(disposition) {
		return SeriesContribution{}, ErrInvalidSeriesCommand
	}
	ref, err := policy.Ref()
	if err != nil {
		return SeriesContribution{}, err
	}
	points := make(map[ParticipantID]int64)
	sources := make([]SeriesResultSource, 0, len(tournaments))
	for _, workspace := range tournaments {
		competition := workspace.Competition
		if competition == nil || competition.ID != workspace.Tournament.CompetitionID {
			return SeriesContribution{}, ErrEventMappingConflict
		}
		participants := make(map[EntryID]ParticipantID, len(competition.Entries))
		for _, entry := range competition.Entries {
			participants[entry.ID] = entry.ParticipantID
		}
		for _, stage := range competition.Stages {
			for index := range stage.Contests {
				contest := &stage.Contests[index]
				result := effectiveContestResult(contest)
				if result == nil {
					continue
				}
				for _, placement := range result.Placements {
					participantID, known := participants[placement.EntryID]
					if !known {
						// A placement naming an entry the Competition does not
						// hold cannot be scored into a durable total.
						return SeriesContribution{}, ErrInvalidResult
					}
					earned := policy.PointsFor(placement)
					if earned < 0 || earned > maxSeriesScoringPointsPerResult {
						return SeriesContribution{}, ErrInvalidSeriesScoringPolicy
					}
					if earned == 0 {
						continue
					}
					points[participantID] += earned
				}
				sources = append(sources, SeriesResultSource{TournamentID: workspace.Tournament.ID,
					CompetitionID: competition.ID, CompetitionVersion: competition.Version, ContestID: contest.ID,
					ContestRevision: contest.Revision, ResultID: result.ID})
			}
		}
	}
	if len(points) > maxSeriesTotalParticipants || len(sources) > maxSeriesContributionSources {
		return SeriesContribution{}, ErrInvalidSeriesRecord
	}
	contribution := SeriesContribution{EventID: event.ID, EventVersion: event.Version, Policy: ref,
		Disposition: disposition, Delta: sortedParticipantTotals(points), Sources: sortedResultSources(sources)}
	if contribution.Checksum, err = seriesContributionChecksum(contribution); err != nil {
		return SeriesContribution{}, err
	}
	return contribution, nil
}

// effectiveContestResult returns the one result a completed contest stands on.
// A contest that is not completed, or whose effective result is missing,
// contributes nothing rather than contributing a guess.
func effectiveContestResult(contest *Contest) *OrderedResult {
	if contest == nil || contest.Status != ContestStatusCompleted || contest.EffectiveResultID == "" {
		return nil
	}
	for index := range contest.Results {
		if contest.Results[index].ID == contest.EffectiveResultID {
			return &contest.Results[index]
		}
	}
	return nil
}

// ApplySeriesContribution answers the next totals for one attachment. A
// seeded first edition adds its exact delta; an excluded historical edition
// returns the observed totals byte-for-byte, now and on every later replay.
func ApplySeriesContribution(totals []SeriesParticipantTotal, contribution SeriesContribution) ([]SeriesParticipantTotal, error) {
	if !validSeriesTotalsDisposition(contribution.Disposition) {
		return nil, ErrInvalidSeriesRecord
	}
	if contribution.Disposition == SeriesTotalsExcludedHistorical {
		return append([]SeriesParticipantTotal(nil), totals...), nil
	}
	points := make(map[ParticipantID]int64, len(totals)+len(contribution.Delta))
	for _, total := range totals {
		points[total.ParticipantID] += total.Points
	}
	for _, delta := range contribution.Delta {
		points[delta.ParticipantID] += delta.Points
	}
	if len(points) > maxSeriesTotalParticipants {
		return nil, ErrInvalidSeriesRecord
	}
	return sortedParticipantTotals(points), nil
}

func sortedParticipantTotals(points map[ParticipantID]int64) []SeriesParticipantTotal {
	if len(points) == 0 {
		return nil
	}
	result := make([]SeriesParticipantTotal, 0, len(points))
	for participantID, value := range points {
		if value == 0 {
			continue
		}
		result = append(result, SeriesParticipantTotal{ParticipantID: participantID, Points: value})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ParticipantID < result[j].ParticipantID })
	if len(result) == 0 {
		return nil
	}
	return result
}

func sortedResultSources(values []SeriesResultSource) []SeriesResultSource {
	if len(values) == 0 {
		return nil
	}
	result := append([]SeriesResultSource(nil), values...)
	sort.Slice(result, func(i, j int) bool {
		left, right := result[i], result[j]
		if left.TournamentID != right.TournamentID {
			return left.TournamentID < right.TournamentID
		}
		if left.ContestID != right.ContestID {
			return left.ContestID < right.ContestID
		}
		return left.ResultID < right.ResultID
	})
	return result
}

// seriesContributionChecksum deliberately excludes the checksum field itself,
// so a stored receipt can never be self-consistent about a different delta.
func seriesContributionChecksum(value SeriesContribution) (string, error) {
	value.Checksum = ""
	return canonicalSHA256(value)
}

func ValidateSeriesContribution(value SeriesContribution) error {
	if ValidateEventID(value.EventID) != nil || value.EventVersion < 1 || !validSeriesTotalsDisposition(value.Disposition) ||
		len(value.Delta) > maxSeriesTotalParticipants || len(value.Sources) > maxSeriesContributionSources ||
		!validCanonicalSHA256(value.Checksum) {
		return ErrInvalidSeriesRecord
	}
	if _, err := ResolveSeriesScoringPolicyRef(value.Policy); err != nil {
		return err
	}
	previous := ParticipantID("")
	for index, total := range value.Delta {
		if total.ParticipantID == "" || total.Points == 0 || (index > 0 && total.ParticipantID <= previous) {
			return ErrInvalidSeriesRecord
		}
		previous = total.ParticipantID
	}
	checksum, err := seriesContributionChecksum(value)
	if err != nil || checksum != value.Checksum {
		return ErrInvalidSeriesRecord
	}
	return nil
}

func CloneSeriesContribution(value SeriesContribution) SeriesContribution {
	value.Delta = append([]SeriesParticipantTotal(nil), value.Delta...)
	value.Sources = append([]SeriesResultSource(nil), value.Sources...)
	return value
}

func ValidateEventSeries(value *EventSeries) error {
	if value == nil || !validSeriesSpaceID(value.SeriesSpaceID) || !validProviderSpaceID(string(value.OwnerSpaceID)) ||
		!validSeriesSlug(value.Slug) || !validEventText(value.Name, 1, 120) || !validEventVisibility(value.Visibility) ||
		value.Version < 1 || value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() || value.UpdatedAt.Before(value.CreatedAt) {
		return ErrInvalidSeriesRecord
	}
	if _, err := ResolveSeriesScoringPolicyRef(value.ScoringPolicy); err != nil {
		return err
	}
	if len(value.EditionEventIDs) < 1 || len(value.EditionEventIDs) > 1024 {
		return ErrInvalidSeriesRecord
	}
	seen := make(map[EventID]struct{}, len(value.EditionEventIDs))
	for index, id := range value.EditionEventIDs {
		if ValidateEventID(id) != nil || (index > 0 && value.EditionEventIDs[index-1] >= id) {
			return ErrInvalidSeriesRecord
		}
		if _, duplicate := seen[id]; duplicate {
			return ErrInvalidSeriesRecord
		}
		seen[id] = struct{}{}
	}
	if len(value.Totals) > maxSeriesTotalParticipants {
		return ErrInvalidSeriesRecord
	}
	previous := ParticipantID("")
	for index, total := range value.Totals {
		if total.ParticipantID == "" || (index > 0 && total.ParticipantID <= previous) {
			return ErrInvalidSeriesRecord
		}
		previous = total.ParticipantID
	}
	return nil
}

func CloneEventSeries(value *EventSeries) (*EventSeries, error) {
	if ValidateEventSeries(value) != nil {
		return nil, ErrInvalidSeriesRecord
	}
	clone := *value
	clone.Totals = append([]SeriesParticipantTotal(nil), value.Totals...)
	clone.EditionEventIDs = append([]EventID(nil), value.EditionEventIDs...)
	return &clone, nil
}

func EventSeriesEqual(left, right *EventSeries) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

// SeriesTotalsUnchanged is the non-retroactive rule stated once. Adding an
// existing Event to a Series may append the edition but may not move a single
// total, so both repositories consult this instead of each deciding.
func SeriesTotalsUnchanged(current, next *EventSeries) bool {
	if current == nil || next == nil || len(current.Totals) != len(next.Totals) {
		return false
	}
	for index, total := range current.Totals {
		if next.Totals[index] != total {
			return false
		}
	}
	return true
}

// seriesEditionRouteKey is the uniqueness key for one edition route inside one
// Series. It is the joined immutable path vocabulary, never the Event ID.
func seriesEditionRouteKey(segments []string) string {
	return strings.Join(segments, "/")
}
