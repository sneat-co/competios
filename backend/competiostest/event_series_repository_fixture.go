package competiostest

import (
	"context"
	"sort"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// seriesFixture authors the exact cross-record closure one Series conversion
// commits: the Series revision, the attached Event revision, the attachment and
// its totals contribution. Every part is built through the domain's own
// constructors, so the suite cannot certify a shape production would refuse.
type seriesFixture struct {
	eventFixture
}

func newSeriesFixture() seriesFixture {
	return seriesFixture{eventFixture: newEventFixture()}
}

// seriesEdition names one conversion scenario: the durable command, the Series
// it lands in and the immutable route vocabulary the Event will carry forever.
// Season and Segments are mutually exclusive, exactly as the Event stores them.
type seriesEdition struct {
	CommandID     string
	PayloadSeed   string
	SeriesSpaceID competios.SeriesSpaceID
	SeriesSlug    string
	SeriesName    string
	Season        *competios.EventSeason
	Segments      []string
}

// scoredEvent is one committed Event together with the completed results a
// contribution is derived from. The repository never sees the results — the
// completion gate is the service's — but the delta they produce is what makes
// "seeded exactly once" and "moved no total" observable at this layer.
type scoredEvent struct {
	Record      competios.EventRecord
	Tournaments []competios.TournamentWorkspace
	Winner      competios.ParticipantID
	RunnerUp    competios.ParticipantID
}

// seedScoredEvent commits one Event to the store and returns it with a
// two-contestant finished result: three points to the winner, one to the
// runner-up under placement-3-1.
func (f seriesFixture) seedScoredEvent(
	ctx context.Context,
	repository EventSeriesRepositoryHarness,
	commandID, slug string,
	ids eventIdentities,
	winner competios.ParticipantID,
) (scoredEvent, error) {
	creation, competition, receipt, err := f.creation(commandID, slug, ids, 0)
	if err != nil {
		return scoredEvent{}, err
	}
	record, tournament, stored, _, err := repository.CreateEvent(ctx, creation, competition, receipt)
	if err != nil {
		return scoredEvent{}, err
	}
	runnerUp := competios.ParticipantID("runner-up-" + slug)
	scored := *stored
	scored.Entries = []competios.Entry{
		{ID: competios.EntryID("ent-" + slug + "-1"), ParticipantID: winner, Kind: competios.ParticipantKindPerson},
		{ID: competios.EntryID("ent-" + slug + "-2"), ParticipantID: runnerUp, Kind: competios.ParticipantKindPerson},
	}
	result := competios.OrderedResult{ID: competios.ResultID("res-" + slug), ContestID: competios.ContestID("cnt-" + slug),
		Placements: []competios.Placement{
			{EntryID: scored.Entries[0].ID, Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: scored.Entries[1].ID, Rank: 2, Status: competios.PlacementStatusFinished},
		}}
	scored.Stages = []competios.Stage{{Index: 0, Name: "final", Contests: []competios.Contest{{
		ID: result.ContestID, Status: competios.ContestStatusCompleted, Revision: 1,
		Results: []competios.OrderedResult{result}, EffectiveResultID: result.ID}}}}
	workspace := competios.TournamentWorkspace{Tournament: *tournament.Tournament,
		EventCanonicalPath: record.Event.CanonicalPath(), Competition: &scored}
	return scoredEvent{Record: record, Tournaments: []competios.TournamentWorkspace{workspace},
		Winner: winner, RunnerUp: runnerUp}, nil
}

// attachedRevision writes the one write-once assignment onto an observed Event.
// Everything else is carried through unchanged, which is what preserves the
// converted Event's identity and history.
func (f seriesFixture) attachedRevision(
	observed *competios.Event,
	edition seriesEdition,
	disposition competios.SeriesTotalsDisposition,
) (*competios.Event, error) {
	next, err := competios.CloneEvent(observed)
	if err != nil {
		return nil, err
	}
	next.SeriesSpaceID, next.SeriesSlug = edition.SeriesSpaceID, edition.SeriesSlug
	if edition.Season != nil {
		season := *edition.Season
		season.PathSegments = append([]string(nil), edition.Season.PathSegments...)
		next.Season = &season
	}
	next.EditionPathSegments = append([]string(nil), edition.Segments...)
	next.SeriesTotalsDisposition, next.SeriesAttachedAt = disposition, f.now
	next.Version, next.UpdatedAt = observed.Version+1, f.now
	if err = competios.ValidateEvent(next); err != nil {
		return nil, err
	}
	return next, nil
}

// creationFromEvent assembles one complete CreateSeriesFromEvent argument set:
// a Series at version one whose totals are exactly the seeded delta, the
// attached Event revision, and the three receipts that bind them to one
// command. Validating here means a suite failure names the store's defect
// rather than a malformed fixture.
func (f seriesFixture) creationFromEvent(edition seriesEdition, source scoredEvent) (competios.SeriesCreationFromEvent, error) {
	next, err := f.attachedRevision(source.Record.Event, edition, competios.SeriesTotalsSeededFirstEdition)
	if err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	policy, err := competios.ResolveSeriesScoringPolicy(competios.SeriesScoringPolicyPlacement31, 1)
	if err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	contribution, err := competios.DeriveSeriesContribution(policy, next, source.Tournaments,
		competios.SeriesTotalsSeededFirstEdition)
	if err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	totals, err := competios.ApplySeriesContribution(nil, contribution)
	if err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	reference, err := policy.Ref()
	if err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	series := &competios.EventSeries{SeriesSpaceID: edition.SeriesSpaceID, OwnerSpaceID: eventConformanceSpace,
		Slug: edition.SeriesSlug, Name: edition.SeriesName, Visibility: source.Record.Event.Visibility,
		ScoringPolicy: reference, Totals: totals, EditionEventIDs: []competios.EventID{next.ID}, Version: 1,
		CreatedAt: f.now, UpdatedAt: f.now}
	creation := competios.SeriesCreationFromEvent{Series: series,
		ExpectedEventVersion: source.Record.Event.Version, Event: next}
	if creation.SeriesReceipt, creation.EventReceipt, creation.Attachment, err = f.receipts(
		competios.EventCommandCreateSeriesFromEvent, edition, series, next, contribution); err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	if err = competios.ValidateSeriesCreationFromEvent(creation); err != nil {
		return competios.SeriesCreationFromEvent{}, err
	}
	return creation, nil
}

// additionToSeries assembles one complete AttachEventToSeries argument set
// against an observed Series revision. The next Series revision appends this
// edition and keeps its totals byte-for-byte, which is the non-retroactive rule
// the store then has to hold to.
func (f seriesFixture) additionToSeries(
	edition seriesEdition,
	observed *competios.EventSeries,
	source scoredEvent,
) (competios.SeriesEditionAddition, error) {
	next, err := f.attachedRevision(source.Record.Event, edition, competios.SeriesTotalsExcludedHistorical)
	if err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	policy, err := competios.ResolveSeriesScoringPolicyRef(observed.ScoringPolicy)
	if err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	// The delta is derived and receipted even though it is excluded, so an
	// excluded historical edition stays auditable without being applied.
	contribution, err := competios.DeriveSeriesContribution(policy, next, source.Tournaments,
		competios.SeriesTotalsExcludedHistorical)
	if err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	series, err := competios.CloneEventSeries(observed)
	if err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	series.EditionEventIDs = sortedEventIDs(append(series.EditionEventIDs, next.ID))
	if series.Totals, err = competios.ApplySeriesContribution(observed.Totals, contribution); err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	series.Version, series.UpdatedAt = observed.Version+1, f.now.Add(time.Minute)
	addition := competios.SeriesEditionAddition{ExpectedSeriesVersion: observed.Version, Series: series,
		ExpectedEventVersion: source.Record.Event.Version, Event: next}
	if addition.SeriesReceipt, addition.EventReceipt, addition.Attachment, err = f.receipts(
		competios.EventCommandAddEventToSeries, edition, series, next, contribution); err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	if err = competios.ValidateSeriesEditionAddition(addition); err != nil {
		return competios.SeriesEditionAddition{}, err
	}
	return addition, nil
}

// receipts builds the three records one attachment commits together, so a
// Series receipt, an Event receipt and an attachment can never disagree about
// the command, its payload or the exact revisions.
func (f seriesFixture) receipts(
	kind competios.EventCommandKind,
	edition seriesEdition,
	series *competios.EventSeries,
	event *competios.Event,
	contribution competios.SeriesContribution,
) (competios.EventSeriesReceipt, competios.EventReceipt, competios.SeriesEditionAttachment, error) {
	payloadHash := f.payloadHash(edition.PayloadSeed)
	seriesReceipt, err := competios.NewEventSeriesReceipt(kind, edition.CommandID, payloadHash, series, f.now)
	if err != nil {
		return competios.EventSeriesReceipt{}, competios.EventReceipt{}, competios.SeriesEditionAttachment{}, err
	}
	eventReceipt, err := competios.NewEventReceipt(kind, edition.CommandID, payloadHash, event, f.now)
	if err != nil {
		return competios.EventSeriesReceipt{}, competios.EventReceipt{}, competios.SeriesEditionAttachment{}, err
	}
	attachment, err := competios.NewSeriesEditionAttachment(kind, edition.CommandID, payloadHash, series, event,
		contribution, f.now)
	if err != nil {
		return competios.EventSeriesReceipt{}, competios.EventReceipt{}, competios.SeriesEditionAttachment{}, err
	}
	return seriesReceipt, eventReceipt, attachment, nil
}

// moveEventOn appends one Tournament to an Event, leaving the caller's copy of
// it a revision behind. It stands for an organiser whose conversion form was
// rendered before something else edited the Event, which is the only honest way
// to reach the store's Event version fence.
func (f seriesFixture) moveEventOn(
	ctx context.Context,
	repository EventSeriesRepositoryHarness,
	commandID string,
	source scoredEvent,
	ids eventIdentities,
) error {
	addition, competition, receipt, err := f.addition(commandID, source.Record.Event, ids, 0)
	if err != nil {
		return err
	}
	_, _, _, _, err = repository.AddTournament(ctx, addition, competition, receipt)
	return err
}

// participantPointsByID indexes Series totals for assertions. Named without the
// substring "total" so strongo/cicd's `grep total` coverage gate cannot confuse
// this helper's 0.0% line with the profile summary.
func participantPointsByID(totals []competios.SeriesParticipantTotal) map[competios.ParticipantID]int64 {
	result := make(map[competios.ParticipantID]int64, len(totals))
	for _, row := range totals {
		result[row.ParticipantID] = row.Points
	}
	return result
}

func sortedEventIDs(values []competios.EventID) []competios.EventID {
	result := append([]competios.EventID(nil), values...)
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}
