package competiostest

import (
	"context"
	"fmt"
	"reflect"

	"github.com/sneat-co/competios/backend/competios"
)

// checkEventRefusals proves that every command is refused with the reason the
// caller can act on, and that no refusal changes the stored Event.
func checkEventRefusals(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := func(event competios.EventID, name string) eventIdentities {
		return eventIdentities{EventID: event, TournamentID: competios.TournamentID("trn-" + name),
			CompetitionID: competios.CompetitionID("cmp-" + name), TournamentSlug: name, PayloadSeed: name}
	}
	const eventID competios.EventID = "evt-refusals"
	creation, competition, genesis := fixture.creation("create-refusals", "refusal-games", ids(eventID, "main"), 0)
	first, _, primary, _, err := repository.CreateEvent(ctx, creation, competition, genesis)
	if err != nil {
		return []error{fmt.Errorf("refusal seed: %w", err)}
	}
	joined, joinedCompetition, joinedGenesis := fixture.addition("add-joined", first.Event, ids(eventID, "joined"), 0)
	current, _, secondary, _, err := repository.AddTournament(ctx, joined, joinedCompetition, joinedGenesis)
	if err != nil {
		return []error{fmt.Errorf("refusal addition seed: %w", err)}
	}
	members, err := repository.ListEventTournaments(ctx, eventID)
	if err != nil {
		return []error{fmt.Errorf("refusal members: %w", err)}
	}
	competitions := map[competios.CompetitionID]*competios.Competition{primary.ID: primary, secondary.ID: secondary}
	loose, looseGenesis := fixture.competition("cmp-loose", "Loose", "seed-loose")
	if _, _, err = repository.EnsureCompetitionCreation(ctx, loose, looseGenesis); err != nil {
		return []error{fmt.Errorf("refusal Competition seed: %w", err)}
	}

	create := func(command, slug string, ids eventIdentities, change func(*competios.EventCreation, *competios.Competition)) func() error {
		return func() error {
			creation, competition, genesis := fixture.creation(command, slug, ids, 0)
			change(&creation, competition)
			_, _, _, _, err := repository.CreateEvent(ctx, creation, competition, genesis)
			return err
		}
	}
	add := func(command string, observed *competios.Event, ids eventIdentities, change func(*competios.TournamentAddition, *competios.Competition)) func() error {
		return func() error {
			addition, competition, genesis := fixture.addition(command, observed, ids, 0)
			change(&addition, competition)
			_, _, _, _, err := repository.AddTournament(ctx, addition, competition, genesis)
			return err
		}
	}
	publish := func(command string, observed *competios.Event, change func(event *competios.Event, members []competios.TournamentRecord)) func() error {
		return func() error {
			event := must(competios.CloneEvent(observed))
			records := make([]competios.TournamentRecord, 0, len(members))
			for _, member := range members {
				records = append(records, must(competios.CloneTournamentRecord(member)))
			}
			change(event, records)
			_, _, _, err := repository.PublishEvent(ctx, fixture.publication(command, event, records, competitions))
			return err
		}
	}
	wrap := func(command string, competition *competios.Competition, ids eventIdentities, change func(*competios.LegacyCompetitionWrapper)) func() error {
		return func() error {
			wrapper := fixture.wrapper(command, competition, ids, "/competitions/"+ids.TournamentSlug)
			change(&wrapper)
			_, _, _, _, _, err := repository.EnsureLegacyCompetitionWrapper(ctx, wrapper)
			return err
		}
	}
	unknownEvent := must(competios.CloneEvent(current.Event))
	unknownEvent.ID = "evt-unknown"
	missing, _ := fixture.competition("cmp-missing", "Missing", "seed-missing")

	asBuilt := func(*competios.EventCreation, *competios.Competition) {}
	added := func(*competios.TournamentAddition, *competios.Competition) {}
	wrapped := func(*competios.LegacyCompetitionWrapper) {}
	violations := checkRefusals([]refusal{
		{"creation with the Competition of another Tournament", competios.ErrEventMappingConflict,
			create("create-foreign", "foreign-games", ids("evt-foreign", "foreign"), func(_ *competios.EventCreation, value *competios.Competition) { value.ID = "cmp-other" })},
		{"creation with a Competition that is not a genesis", competios.ErrInvalidCompetition,
			create("create-drifted", "drifted-games", ids("evt-drifted", "drifted"), func(_ *competios.EventCreation, value *competios.Competition) { value.Version = 2 })},
		{"creation over a Tournament identity in use", competios.ErrEventMappingConflict,
			create("create-taken", "taken-games", eventIdentities{EventID: "evt-taken", TournamentID: "trn-main",
				CompetitionID: "cmp-taken", TournamentSlug: "taken", PayloadSeed: "taken"}, asBuilt)},
		{"invalid addition", competios.ErrInvalidEventRecord,
			add("add-invalid", current.Event, ids(eventID, "invalid"), func(value *competios.TournamentAddition, _ *competios.Competition) { value.Event.Name = "changed" })},
		{"addition with the Competition of another Tournament", competios.ErrEventMappingConflict,
			add("add-foreign", current.Event, ids(eventID, "foreign"), func(_ *competios.TournamentAddition, value *competios.Competition) { value.ID = "cmp-other" })},
		{"addition reusing a command for another payload", competios.ErrCommandConflict, add("add-joined", current.Event, ids(eventID, "again"), added)},
		{"addition to an unknown Event", competios.ErrEventNotFound, add("add-unknown", unknownEvent, ids("evt-unknown", "unknown"), added)},
		{"addition to a superseded Event revision", competios.ErrEventStaleVersion, add("add-stale", first.Event, ids(eventID, "stale"), added)},

		{"publication of an unknown Event", competios.ErrEventNotFound, publish("publish-unknown", current.Event, func(event *competios.Event, members []competios.TournamentRecord) {
			event.ID = unknownEvent.ID
			for _, member := range members {
				member.Tournament.EventID = unknownEvent.ID
			}
		})},
		{"publication of a superseded Event revision", competios.ErrEventStaleVersion,
			publish("publish-stale", current.Event, func(event *competios.Event, _ []competios.TournamentRecord) { event.Version-- })},
		{"publication carrying a rename", competios.ErrEventMappingConflict,
			publish("publish-renamed", current.Event, func(event *competios.Event, _ []competios.TournamentRecord) { event.Name = "Renamed" })},
		{"publication of an unobserved Tournament revision", competios.ErrEventStaleVersion,
			publish("publish-tournament", current.Event, func(_ *competios.Event, members []competios.TournamentRecord) { members[1].Tournament.Version++ })},

		{"invalid adoption", competios.ErrInvalidEventRecord,
			wrap("wrap-invalid", loose, ids("evt-wrap-invalid", "wrap-invalid"), func(value *competios.LegacyCompetitionWrapper) { value.Event = nil })},
		{"adoption of a Competition that does not exist", competios.ErrCompetitionNotFound, wrap("wrap-missing", missing, ids("evt-wrap-missing", "wrap-missing"), wrapped)},
		{"adoption into an Event identity in use", competios.ErrEventMappingConflict, wrap("wrap-event", loose, ids(eventID, "wrap-event"), wrapped)},
		{"adoption into a Tournament identity in use", competios.ErrEventMappingConflict, wrap("wrap-tournament", loose,
			eventIdentities{EventID: "evt-wrap-tournament", TournamentID: "trn-main", TournamentSlug: "wrap-tournament", PayloadSeed: "wrap"}, wrapped)},

		{"Event without an identity", competios.ErrInvalidEventRecord, func() error { _, err := repository.GetEvent(ctx, ""); return err }},
		{"Tournament without an identity", competios.ErrInvalidEventRecord, func() error { _, err := repository.GetTournament(ctx, ""); return err }},
		{"members of an Event without an identity", competios.ErrInvalidEventRecord, func() error { _, err := repository.ListEventTournaments(ctx, ""); return err }},
		{"mapping of a Competition without an identity", competios.ErrInvalidCompetition, func() error { _, err := repository.GetTournamentByCompetition(ctx, ""); return err }},
		{"wrapper of a Competition without an identity", competios.ErrInvalidCompetition, func() error { _, err := repository.GetLegacyCompetitionWrapper(ctx, ""); return err }},
		{"Events of no owner", competios.ErrInvalidCommand, func() error { _, err := repository.ListEventsByOwner(ctx, ""); return err }},
	})
	stored, err := repository.GetEvent(ctx, eventID)
	if err != nil || !reflect.DeepEqual(stored, current) {
		violations = append(violations, fmt.Errorf("Event after refused commands = (%+v, %v)", stored.Event, err))
	}
	violations = append(violations, checkRefusals([]refusal{
		{"publication reusing a command for another payload", competios.ErrCommandConflict, func() error {
			publication := fixture.publication("publish-first", current.Event, members, competitions)
			if _, _, _, err := repository.PublishEvent(ctx, publication); err != nil {
				return fmt.Errorf("publish: %w", err)
			}
			changed := publication
			changed.EventReceipt.PayloadHash = fixture.payloadHash("another")
			_, _, _, err := repository.PublishEvent(ctx, changed)
			return err
		}},
		{"adoption reusing a command for another Competition", competios.ErrCommandConflict, func() error {
			if err := wrap("wrap-first", loose, ids("evt-wrap-first", "wrap-first"), wrapped)(); err != nil {
				return fmt.Errorf("adopt: %w", err)
			}
			second, secondGenesis := fixture.competition("cmp-second", "Second", "seed-second")
			if _, _, err := repository.EnsureCompetitionCreation(ctx, second, secondGenesis); err != nil {
				return fmt.Errorf("second Competition: %w", err)
			}
			return wrap("wrap-first", second, ids("evt-wrap-second", "wrap-second"), wrapped)()
		}},
	})...)
	return violations
}
