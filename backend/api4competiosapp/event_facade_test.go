package api4competiosapp

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var eventOrganiser = api4competios.Principal{Subject: "organiser"}

type failingEventOwnerSpaces struct{ err error }

func (f failingEventOwnerSpaces) ListEventOwnerSpaces(context.Context, api4competios.Principal) ([]EventOwnerSpace, error) {
	return nil, f.err
}

// publishedEvent creates and publishes one public Event on the host.
func publishedEvent(t *testing.T, app *Application, command api4competios.CreateEventCommand) api4competios.EventMutationDTO {
	t.Helper()
	created, err := app.CreateEvent(t.Context(), eventOrganiser, command)
	if err != nil {
		t.Fatal(err)
	}
	published, err := app.PublishEvent(t.Context(), eventOrganiser, api4competios.PublishEventCommand{
		IdempotencyKey: "publish-" + command.IdempotencyKey, EventID: created.EventID, ExpectedEventVersion: created.Version,
		ExpectedTournamentVersions: map[string]int64{created.Tournaments[0].TournamentID: created.Tournaments[0].Version}})
	if err != nil {
		t.Fatal(err)
	}
	return published
}

// A host without the Event capability answers every Event route the same way.
func TestEveryEventOperationNeedsItsCapability(t *testing.T) {
	t.Parallel()
	ctx, app, who := t.Context(), &Application{}, eventOrganiser
	for name, call := range map[string]func() error{
		"organiser event":   func() error { _, err := app.OrganiserEvent(ctx, who, "evt"); return err },
		"organiser at path": func() error { _, err := app.OrganiserEventAtPath(ctx, who, "/events/x"); return err },
		"owner spaces":      func() error { _, err := app.EventOwnerSpaces(ctx, who); return err },
		"create": func() error {
			_, err := app.CreateEvent(ctx, who, newCreateEventCommand("c", "s", "x", "X"))
			return err
		},
		"add tournament": func() error {
			_, err := app.AddTournament(ctx, who, api4competios.AddTournamentCommand{})
			return err
		},
		"publish": func() error { _, err := app.PublishEvent(ctx, who, api4competios.PublishEventCommand{}); return err },
		"enrol": func() error {
			_, err := app.EnrollTournament(ctx, who, api4competios.EnrollTournamentCommand{})
			return err
		},
		"lock": func() error {
			_, err := app.LockTournamentEnrollment(ctx, who, api4competios.LockTournamentEnrollmentCommand{})
			return err
		},
		"schedule": func() error {
			_, err := app.ScheduleTournamentContest(ctx, who, api4competios.ScheduleTournamentContestCommand{})
			return err
		},
		"confirm": func() error {
			_, err := app.ConfirmTournamentSchedule(ctx, who, api4competios.ConfirmTournamentScheduleCommand{})
			return err
		},
		"result": func() error {
			_, err := app.RecordTournamentResult(ctx, who, api4competios.RecordTournamentResultCommand{})
			return err
		},
		"directory": func() error { _, err := NewManagedEventOwnerSpaceDirectory(nil); return err },
	} {
		if err := call(); err != api4competios.ErrInvalid {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestEventCommandsAreRefusedAtTheBoundary(t *testing.T) {
	t.Parallel()
	ctx, app := t.Context(), newApplicationEventHost(t)
	unknownKind := newCreateEventCommand("create-bad", "owner-space", "bad", "Bad")
	unknownKind.PrimaryTournament.EntryKind = "squad"
	if _, err := app.CreateEvent(ctx, eventOrganiser, unknownKind); err != api4competios.ErrInvalid {
		t.Errorf("create with an unknown entry kind = %v", err)
	}
	if _, err := app.AddTournament(ctx, eventOrganiser, api4competios.AddTournamentCommand{Tournament: unknownKind.PrimaryTournament}); err != api4competios.ErrInvalid {
		t.Errorf("add with an unknown entry kind = %v", err)
	}
	if _, err := app.CreateSeriesFromEvent(ctx, eventOrganiser, api4competios.CreateSeriesFromEventCommand{}); !errors.Is(err, competios.ErrInvalidSeriesCommand) {
		t.Errorf("empty conversion = %v", err)
	}
	if _, err := app.AddEventToSeries(ctx, eventOrganiser, api4competios.AddEventToSeriesCommand{}); !errors.Is(err, competios.ErrInvalidSeriesCommand) {
		t.Errorf("empty attachment = %v", err)
	}
	outage := errors.New("spaces unavailable")
	app.eventOwnerSpaces = failingEventOwnerSpaces{outage}
	if _, err := app.CreateEvent(ctx, eventOrganiser, newCreateEventCommand("create", "owner-space", "games", "Games")); err != outage {
		t.Errorf("create while spaces are unavailable = %v", err)
	}
}

func TestOwnerSpacesWithOneTitleAreListedByID(t *testing.T) {
	t.Parallel()
	directory, err := NewManagedEventOwnerSpaceDirectory(&managedEventSpaceDirectoryFake{values: []contract4spaceus.ManagedSpace{
		{SpaceID: "space-b", Title: "Club", SpaceType: "team"}, {SpaceID: "space-a", Title: "Club", SpaceType: "team"}}})
	if err != nil {
		t.Fatal(err)
	}
	values, err := directory.ListEventOwnerSpaces(t.Context(), eventOrganiser)
	if err != nil || len(values) != 2 || values[0].SpaceID != "space-a" {
		t.Errorf("spaces = (%+v, %v)", values, err)
	}
}

func TestPublicEventAndTournamentPages(t *testing.T) {
	t.Parallel()
	ctx, app := t.Context(), newApplicationEventHost(t)
	pairs := newCreateEventCommand("create-pairs", "owner-space", "winter-games", "Winter Games")
	pairs.PrimaryTournament.EntryKind, pairs.PrimaryTournament.Slug = string(contract4competios.ParticipantPair), "doubles"
	winter := publishedEvent(t, app, pairs)
	summer := publishedEvent(t, app, newCreateEventCommand("create-singles", "owner-space", "summer-games", "Summer Games"))
	events, err := app.PublicEvents(ctx)
	if err != nil || len(events) != 2 || events[0].Slug != "summer-games" || events[1].Slug != "winter-games" {
		t.Fatalf("events are not listed by address: (%+v, %v)", events, err)
	}
	enrolled, err := app.EnrollTournament(ctx, eventOrganiser, api4competios.EnrollTournamentCommand{
		TournamentDeskRef:          api4competios.TournamentDeskRef{IdempotencyKey: "enrol", EventID: winter.EventID, TournamentID: winter.Tournaments[0].TournamentID},
		ExpectedCompetitionVersion: winter.Tournaments[0].CompetitionVersion, EntryID: "entry-pair", ParticipantID: "pair", DisplayName: "Ada and Bea",
		RosterUserIDs: []string{"ada", "bea"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(enrolled.Entries) != 1 || enrolled.Entries[0].DisplayName != "Ada and Bea" {
		t.Errorf("entries = %+v", enrolled.Entries)
	}
	page, err := app.PublicTournament(ctx, winter.Tournaments[0].CanonicalPath)
	if err != nil || page.EventCanonicalPath != "/events/winter-games" || page.Tournament.EnrolledCount != 1 || page.Tournament.EntryKind != "pair" || page.Champion != "" {
		t.Errorf("tournament page = (%+v, %v)", page, err)
	}
	if _, err = app.PublicTournament(ctx, summer.CanonicalPath+"/tournaments/unknown"); !errors.Is(err, api4competios.ErrNotFound) {
		t.Errorf("unknown tournament = %v", err)
	}
}

func TestParticipantRegistersAndTheOrganiserSeesAttendance(t *testing.T) {
	t.Parallel()
	ctx, app := t.Context(), newApplicationEventHost(t)
	event := publishedEvent(t, app, newCreateEventCommand("create", "owner-space", "summer-games", "Summer Games"))
	draft, err := app.PublicRegistrationDraft(ctx, event.CanonicalPath, []string{"singles"})
	if err != nil || draft.EventID != event.EventID || len(draft.Offers) != 1 {
		t.Fatalf("draft = (%+v, %v)", draft, err)
	}
	offer := draft.Offers[0]
	if offer.Slug != "singles" || offer.Name != "Singles" || offer.ParticipantKind != "individual" || offer.FulfilmentMode != "direct" || !offer.RegistrationOpen || offer.OfferChecksum == "" {
		t.Errorf("offer = %+v", offer)
	}
	participant := api4competios.Principal{Subject: "acc-alex"}
	command := api4competios.SubmitRegistrationCommand{IdempotencyKey: "registration-1", EventID: draft.EventID, ExpectedEventVersion: draft.EventVersion,
		Selections: []api4competios.RegistrationSelectionInput{{TournamentID: offer.TournamentID, ParticipantID: "acc-alex", DisplayName: "Alex",
			OfferID: offer.OfferID, OfferVersion: offer.OfferVersion, OfferChecksum: offer.OfferChecksum,
			AmountMinor: offer.AmountMinor, Currency: offer.Currency, ChargeBasis: offer.ChargeBasis}}}
	registered, err := app.SubmitEventRegistration(ctx, participant, command)
	if err != nil || !registered.Complete || !registered.Succeeded || len(registered.Children) != 1 || registered.Children[0].EntryID == "" {
		t.Fatalf("registration = (%+v, %v)", registered, err)
	}
	if again, err := app.SubmitEventRegistration(ctx, participant, command); err != nil || !reflect.DeepEqual(again, registered) {
		t.Errorf("resubmission = (%+v, %v)", again, err)
	}
	if read, err := app.ParticipantRegistration(ctx, participant, "registration-1"); err != nil || !reflect.DeepEqual(read, registered) {
		t.Errorf("registration read = (%+v, %v)", read, err)
	}
	if listed, err := app.ParticipantRegistrations(ctx, participant, event.EventID); err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0], registered) {
		t.Errorf("registrations = (%+v, %v)", listed, err)
	}
	attendance, err := app.OrganiserEventAttendance(ctx, eventOrganiser, event.EventID)
	if err != nil || len(attendance) != 1 || attendance[0].EntryID != registered.Children[0].EntryID || attendance[0].TournamentID != offer.TournamentID || attendance[0].State != "pending" {
		t.Errorf("attendance = (%+v, %v)", attendance, err)
	}
	if _, err = app.PublicRegistrationDraft(ctx, event.CanonicalPath, []string{"unknown"}); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
		t.Errorf("draft of an unknown tournament = %v", err)
	}
	command.IdempotencyKey, command.Selections[0].RosterUserIDs = "registration-2", []string{"acc-bea"}
	if _, err = app.SubmitEventRegistration(ctx, participant, command); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
		t.Errorf("individual entry with a roster = %v", err)
	}
}

// Every projection must refuse a stored aggregate that contradicts itself
// instead of publishing part of it.
func TestEventProjectionsRefuseContradictions(t *testing.T) {
	t.Parallel()
	for name, corrupt := range map[string]func(*competios.EventWorkspace){
		"event":               func(v *competios.EventWorkspace) { v.Event.Name = "" },
		"no competition":      func(v *competios.EventWorkspace) { v.Tournaments[0].Competition = nil },
		"another competition": func(v *competios.EventWorkspace) { v.Tournaments[0].Competition.ID = "other" },
		"another owner":       func(v *competios.EventWorkspace) { v.Tournaments[0].Competition.OwnerSpaceID = "other" },
		"unknown entry kind":  func(v *competios.EventWorkspace) { v.Tournaments[0].Competition.ParticipantKind = "squad" },
		"another kind": func(v *competios.EventWorkspace) {
			v.Tournaments[0].Competition.ParticipantKind = competios.ParticipantKindTeam
		},
		"unknown format":        func(v *competios.EventWorkspace) { v.Tournaments[0].Competition.Format.Kind = "ladder" },
		"unaddressed on a desk": func(v *competios.EventWorkspace) { v.Tournaments[0].EventCanonicalPath = "" },
	} {
		workspace := eventApplicationWorkspace(t)
		corrupt(&workspace)
		if _, err := mapPublicEvent(workspace); err != api4competios.ErrInvalid && name != "unaddressed on a desk" {
			t.Errorf("%s: public event = %v", name, err)
		}
		if _, err := mapManageEvent(workspace); err != api4competios.ErrInvalid {
			t.Errorf("%s: organiser event = %v", name, err)
		}
	}
	workspace := eventApplicationWorkspace(t)
	if _, err := mapPublicTournamentPage(workspace.Tournaments[0], ""); err != api4competios.ErrInvalid {
		t.Errorf("tournament without an Event address = %v", err)
	}
	for name, corrupt := range map[string]func(*competios.SeriesWorkspace){
		"series":               func(v *competios.SeriesWorkspace) { v.Series.Name = "" },
		"edition with no path": func(v *competios.SeriesWorkspace) { v.Editions[0].CanonicalPath = "" },
	} {
		workspace := seriesApplicationWorkspace(t)
		corrupt(&workspace)
		if _, err := mapPublicEventSeries(workspace); err != api4competios.ErrInvalid {
			t.Errorf("%s: public series = %v", name, err)
		}
		if _, err := mapSeriesMutation(workspace, competios.SeriesMutationOutcome{Event: eventApplicationWorkspace(t)}); err != api4competios.ErrInvalid {
			t.Errorf("%s: mutation = %v", name, err)
		}
	}
}

// progression is a decided first round and a final that waits for an opponent.
func progression(t *testing.T) *competios.Competition {
	t.Helper()
	competition := eventApplicationWorkspace(t).Tournaments[0].Competition
	competition.Entries = []competios.Entry{{ID: "a", DisplayName: "Ada", PublicDisplayName: true}, {ID: "b", DisplayName: "Bea", PublicDisplayName: true}}
	competition.Stages = []competios.Stage{
		{Index: 0, Contests: []competios.Contest{{ID: "semi", Slots: []competios.Slot{{EntryID: "a"}, {EntryID: "b"}}, AdvanceCount: 1,
			Status: competios.ContestStatusCompleted, EffectiveResultID: "ruled",
			Adjudications: []competios.Adjudication{{EffectiveResultID: "ruled", Placements: []competios.Placement{{EntryID: "b", Rank: 1}, {EntryID: "a", Rank: 1}}}}}}},
		{Index: 1, Name: "Final", Contests: []competios.Contest{{ID: "final", StageIndex: 1, Slots: []competios.Slot{{EntryID: "a"}, {}}}}},
	}
	return competition
}

func TestProgressionShowsAdjudicationsAndOpenSlots(t *testing.T) {
	t.Parallel()
	matches, _, champion, err := mapPublicTournamentProgression(progression(t))
	if err != nil || champion != "" || len(matches) != 2 {
		t.Fatalf("progression = (%+v, %q, %v)", matches, champion, err)
	}
	semi, final := matches[0], matches[1]
	if semi.RoundName != "Round 1" || semi.Participants[0].Advanced == nil || !*semi.Participants[0].Advanced || *semi.Participants[1].Advanced {
		t.Errorf("tied adjudication must advance by entry ID: %+v", semi)
	}
	if final.Participants[0].DisplayName != "Ada" || final.Participants[1].DisplayName != "TBD" {
		t.Errorf("final = %+v", final)
	}
	for name, corrupt := range map[string]func(*competios.Competition){
		"unknown entry":  func(v *competios.Competition) { v.Stages[1].Contests[0].Slots[0].EntryID = "ghost" },
		"unknown result": func(v *competios.Competition) { v.Stages[0].Contests[0].EffectiveResultID = "lost" },
		"unknown winner": func(v *competios.Competition) {
			v.Stages[0].Contests[0].Adjudications[0].Placements[0].EntryID = "ghost"
		},
	} {
		competition := progression(t)
		corrupt(competition)
		if matches, _, _, err := mapPublicTournamentProgression(competition); err != api4competios.ErrInvalid || matches != nil {
			t.Errorf("%s = (%+v, %v)", name, matches, err)
		}
	}
	if _, _, _, err := mapPublicTournamentProgression(nil); err != api4competios.ErrInvalid {
		t.Errorf("no competition = %v", err)
	}
}

func TestRoundRobinWithSharedFirstPlaceHasNoChampion(t *testing.T) {
	t.Parallel()
	competition := progression(t)
	competition.Format = competios.Format{Kind: competios.FormatKindRoundRobin}
	competition.Status = competios.CompetitionStatusCompleted
	contest := competition.Stages[0].Contests[0]
	contest.AdvanceCount, contest.EffectiveResultID, contest.Adjudications = 2, "drawn", nil
	contest.Results = []competios.OrderedResult{{ID: "drawn", Placements: []competios.Placement{
		{EntryID: "a", Rank: 1, Status: competios.PlacementStatusFinished}, {EntryID: "b", Rank: 1, Status: competios.PlacementStatusFinished}}}}
	competition.Stages = []competios.Stage{{Contests: []competios.Contest{contest}}}
	_, standings, champion, err := mapPublicTournamentProgression(competition)
	if err != nil || len(standings) != 2 || standings[1].Rank != 1 || champion != "" {
		t.Errorf("standings = (%+v, %q, %v)", standings, champion, err)
	}
	if name := organiserChampion(competition); name != "" {
		t.Errorf("organiser sees champion %q", name)
	}
}
