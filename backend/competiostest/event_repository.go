package competiostest

import (
	"context"
	"errors"
	"fmt"

	"github.com/sneat-co/competios/backend/competios"
)

// EventRepositoryHarness is one store that owns both Event/Tournament
// persistence and protected Competition genesis. Event creation is atomic
// across the two, so a conformance run cannot substitute a separate
// Competition store without weakening the very invariant under test.
type EventRepositoryHarness interface {
	competios.EventRepository
	competios.CompetitionCreationRepository
}

type EventRepositoryFactory func() EventRepositoryHarness

// CheckEventRepository runs every Event/Tournament persistence invariant
// against one implementation and reports each violation. Memory and Firestore
// run the identical suite, so a rule enforced by only one of them is a
// reported failure rather than a difference nobody notices.
func CheckEventRepository(factory EventRepositoryFactory) []error {
	if factory == nil {
		return []error{fmt.Errorf("event repository factory is nil")}
	}
	var violations []error
	for _, check := range []func(EventRepositoryHarness) []error{
		checkEventCreationClosure,
		checkEventCreationIdempotency,
		checkEventMappingCollisions,
		checkEventDraftRedaction,
		checkTournamentAddition,
		checkEventPublication,
		checkLegacyCompetitionWrapper,
		checkEventTypedKeySeparation,
		checkEventCoercionLeavesNoTrace,
		checkEventLookupMisses,
	} {
		violations = append(violations, check(factory())...)
	}
	return violations
}

// checkEventCreationClosure proves one command commits the Event, its primary
// Tournament, the bidirectional Competition mapping and the genesis
// Competition, and that every read path agrees about the result.
func checkEventCreationClosure(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := eventIdentities{EventID: "evt-closure", TournamentID: "trn-closure", CompetitionID: "cmp-closure",
		TournamentSlug: "main", PayloadSeed: "a1"}
	creation, competition, receipt, err := fixture.creation("create-closure", "closure-games", ids, 2500)
	if err != nil {
		return []error{fmt.Errorf("closure fixture: %w", err)}
	}
	event, tournament, stored, created, err := repository.CreateEvent(ctx, creation, competition, receipt)
	if err != nil || !created {
		return []error{fmt.Errorf("create = (created=%v, %v)", created, err)}
	}
	if event.Event == nil || event.Event.ID != ids.EventID || event.Event.Version != 1 ||
		event.Event.PrimaryTournamentID != ids.TournamentID || len(event.Event.TournamentIDs) != 1 {
		return []error{fmt.Errorf("created Event = %+v", event.Event)}
	}
	if tournament.Tournament == nil || tournament.Tournament.ID != ids.TournamentID ||
		tournament.Tournament.CompetitionID != ids.CompetitionID || tournament.Tournament.EventID != ids.EventID {
		return []error{fmt.Errorf("created Tournament = %+v", tournament.Tournament)}
	}
	if stored == nil || stored.ID != ids.CompetitionID || stored.Version != 1 {
		return []error{fmt.Errorf("genesis Competition = %+v", stored)}
	}
	var violations []error
	// A returned record may not alias storage: a caller mutating what it was
	// handed must not be able to edit the Event nobody re-validated.
	event.Event.Name = "caller-mutation"
	tournament.Tournament.Price.AmountMinor = 1
	byID, err := repository.GetEvent(ctx, ids.EventID)
	if err != nil || byID.Event.Name == "caller-mutation" {
		violations = append(violations, fmt.Errorf("read after caller mutation = (%+v, %v)", byID.Event, err))
	}
	bySlug, err := repository.GetEventBySlug(ctx, "closure-games")
	if err != nil || bySlug.Event == nil || bySlug.Event.ID != ids.EventID {
		violations = append(violations, fmt.Errorf("slug lookup = (%+v, %v)", bySlug.Event, err))
	}
	mapped, err := repository.GetTournamentByCompetition(ctx, ids.CompetitionID)
	if err != nil || mapped.Tournament == nil || mapped.Tournament.ID != ids.TournamentID {
		violations = append(violations, fmt.Errorf("Competition to Tournament mapping = (%+v, %v)", mapped.Tournament, err))
	}
	direct, err := repository.GetTournament(ctx, ids.TournamentID)
	if err != nil || direct.Tournament == nil || direct.Tournament.Price.AmountMinor != 2500 ||
		direct.Tournament.FulfilmentMode != "book-online" {
		violations = append(violations, fmt.Errorf("Tournament offer = (%+v, %v)", direct.Tournament, err))
	}
	members, err := repository.ListEventTournaments(ctx, ids.EventID)
	if err != nil || len(members) != 1 || members[0].Tournament.ID != ids.TournamentID {
		violations = append(violations, fmt.Errorf("Event members = (%d, %v)", len(members), err))
	}
	return violations
}

// checkEventCreationIdempotency proves a replayed command converges on the one
// committed result, and that reusing a command ID for a different payload is a
// conflict rather than a second Event.
func checkEventCreationIdempotency(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := eventIdentities{EventID: "evt-replay", TournamentID: "trn-replay", CompetitionID: "cmp-replay",
		TournamentSlug: "main", PayloadSeed: "b2"}
	creation, competition, receipt, err := fixture.creation("create-replay", "replay-games", ids, 0)
	if err != nil {
		return []error{fmt.Errorf("replay fixture: %w", err)}
	}
	if _, _, _, created, createErr := repository.CreateEvent(ctx, creation, competition, receipt); createErr != nil || !created {
		return []error{fmt.Errorf("first create = (created=%v, %v)", created, createErr)}
	}
	var violations []error
	event, tournament, stored, created, err := repository.CreateEvent(ctx, creation, competition, receipt)
	if err != nil || created || event.Event == nil || event.Event.Version != 1 ||
		tournament.Tournament == nil || stored == nil || stored.Version != 1 {
		violations = append(violations, fmt.Errorf("replay = (created=%v, version=%+v, %v)", created, event.Event, err))
	}
	// A different payload under the same command ID is a different mutation
	// wearing a resumed command's name.
	diverged := creation
	diverged.Event, err = competios.CloneEvent(creation.Event)
	if err != nil {
		return append(violations, fmt.Errorf("clone for divergence: %w", err))
	}
	diverged.Event.Name = "Diverged"
	diverged.EventReceipt, err = competios.NewEventReceipt(competios.EventCommandCreateEvent,
		creation.EventReceipt.CommandID, fixture.payloadHash("ff"), diverged.Event, fixture.now)
	if err != nil {
		return append(violations, fmt.Errorf("divergent receipt: %w", err))
	}
	diverged.TournamentReceipt, err = competios.NewTournamentReceipt(competios.EventCommandCreateEvent,
		creation.EventReceipt.CommandID, fixture.payloadHash("ff"), creation.PrimaryTournament, competition, fixture.now)
	if err != nil {
		return append(violations, fmt.Errorf("divergent Tournament receipt: %w", err))
	}
	if _, _, _, _, err = repository.CreateEvent(ctx, diverged, competition, receipt); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("reused command ID with a different payload = %v", err))
	}
	return violations
}

// checkEventMappingCollisions proves the identity, slug and 1:1 Competition
// mapping reservations. The Competition reservation is what makes the mapping
// immutable: a remap can only be expressed as a second wrapper, and that is
// refused.
func checkEventMappingCollisions(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	first := eventIdentities{EventID: "evt-first", TournamentID: "trn-first", CompetitionID: "cmp-first",
		TournamentSlug: "main", PayloadSeed: "c3"}
	creation, competition, receipt, err := fixture.creation("create-first", "collision-games", first, 0)
	if err != nil {
		return []error{fmt.Errorf("collision fixture: %w", err)}
	}
	if _, _, _, _, err = repository.CreateEvent(ctx, creation, competition, receipt); err != nil {
		return []error{fmt.Errorf("seed create: %w", err)}
	}
	var violations []error
	// A second Event may not take a public slug another Event already owns.
	sameSlug := eventIdentities{EventID: "evt-second", TournamentID: "trn-second", CompetitionID: "cmp-second",
		TournamentSlug: "main", PayloadSeed: "c4"}
	collision, collisionCompetition, collisionReceipt, err := fixture.creation("create-same-slug", "collision-games", sameSlug, 0)
	if err != nil {
		return append(violations, fmt.Errorf("slug collision fixture: %w", err))
	}
	if _, _, _, _, err = repository.CreateEvent(ctx, collision, collisionCompetition, collisionReceipt); !errors.Is(err, competios.ErrEventMappingConflict) {
		violations = append(violations, fmt.Errorf("duplicate Event slug = %v", err))
	}
	// A second Tournament may not wrap an already-mapped Competition.
	remap := eventIdentities{EventID: "evt-remap", TournamentID: "trn-remap", CompetitionID: first.CompetitionID,
		TournamentSlug: "main", PayloadSeed: "c5"}
	remapCreation, remapCompetition, remapReceipt, err := fixture.creation("create-remap", "remap-games", remap, 0)
	if err != nil {
		return append(violations, fmt.Errorf("remap fixture: %w", err))
	}
	if _, _, _, _, err = repository.CreateEvent(ctx, remapCreation, remapCompetition, remapReceipt); !errors.Is(err, competios.ErrEventMappingConflict) {
		violations = append(violations, fmt.Errorf("second wrapper over a mapped Competition = %v", err))
	}
	// An Event identity is single-use even when everything else is fresh.
	sameEvent := eventIdentities{EventID: first.EventID, TournamentID: "trn-duplicate", CompetitionID: "cmp-duplicate",
		TournamentSlug: "main", PayloadSeed: "c6"}
	duplicate, duplicateCompetition, duplicateReceipt, err := fixture.creation("create-duplicate-event", "duplicate-games", sameEvent, 0)
	if err != nil {
		return append(violations, fmt.Errorf("duplicate identity fixture: %w", err))
	}
	if _, _, _, _, err = repository.CreateEvent(ctx, duplicate, duplicateCompetition, duplicateReceipt); !errors.Is(err, competios.ErrEventMappingConflict) {
		violations = append(violations, fmt.Errorf("duplicate Event identity = %v", err))
	}
	return violations
}

// checkEventDraftRedaction proves the public projection omits a draft Event
// rather than redacting it, so an anonymous caller cannot learn it exists.
func checkEventDraftRedaction(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := eventIdentities{EventID: "evt-draft", TournamentID: "trn-draft", CompetitionID: "cmp-draft",
		TournamentSlug: "main", PayloadSeed: "d7"}
	creation, competition, receipt, err := fixture.creation("create-draft", "draft-games", ids, 0)
	if err != nil {
		return []error{fmt.Errorf("draft fixture: %w", err)}
	}
	if _, _, _, _, err = repository.CreateEvent(ctx, creation, competition, receipt); err != nil {
		return []error{fmt.Errorf("draft create: %w", err)}
	}
	var violations []error
	published, err := repository.ListPublishedEvents(ctx)
	if err != nil || len(published) != 0 {
		violations = append(violations, fmt.Errorf("public list exposes a draft = (%d, %v)", len(published), err))
	}
	owned, err := repository.ListEventsByOwner(ctx, eventConformanceSpace)
	if err != nil || len(owned) != 1 || owned[0].Event.ID != ids.EventID {
		violations = append(violations, fmt.Errorf("owner list = (%d, %v)", len(owned), err))
	}
	foreign, err := repository.ListEventsByOwner(ctx, "some-other-space")
	if err != nil || len(foreign) != 0 {
		violations = append(violations, fmt.Errorf("foreign owner list = (%d, %v)", len(foreign), err))
	}
	return violations
}

// checkTournamentAddition proves an addition is fenced on the observed Event
// version and may change nothing but membership.
func checkTournamentAddition(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := eventIdentities{EventID: "evt-add", TournamentID: "trn-add-alpha", CompetitionID: "cmp-add-alpha",
		TournamentSlug: "alpha", PayloadSeed: "e8"}
	creation, competition, receipt, err := fixture.creation("create-add", "addition-games", ids, 0)
	if err != nil {
		return []error{fmt.Errorf("addition fixture: %w", err)}
	}
	observed, _, _, _, err := repository.CreateEvent(ctx, creation, competition, receipt)
	if err != nil {
		return []error{fmt.Errorf("addition seed: %w", err)}
	}
	second := eventIdentities{EventID: ids.EventID, TournamentID: "trn-add-beta", CompetitionID: "cmp-add-beta",
		TournamentSlug: "beta", PayloadSeed: "e9"}
	addition, addedCompetition, addedReceipt, err := fixture.addition("add-beta", observed.Event, second, 5000)
	if err != nil {
		return []error{fmt.Errorf("addition value: %w", err)}
	}
	var violations []error
	stale := addition
	stale.ExpectedEventVersion = observed.Event.Version + 7
	if _, _, _, _, err = repository.AddTournament(ctx, stale, addedCompetition, addedReceipt); err == nil {
		violations = append(violations, errors.New("addition accepted an impossible expected version"))
	}
	// An addition may not smuggle a rename past the version fence.
	renamed := addition
	if renamed.Event, err = competios.CloneEvent(addition.Event); err != nil {
		return append(violations, fmt.Errorf("clone for rename: %w", err))
	}
	renamed.Event.Name = "Renamed While Appending"
	if renamed.EventReceipt, err = competios.NewEventReceipt(competios.EventCommandAddTournament,
		addition.EventReceipt.CommandID, addition.EventReceipt.PayloadHash, renamed.Event, fixture.now); err != nil {
		return append(violations, fmt.Errorf("rename receipt: %w", err))
	}
	if _, _, _, _, err = repository.AddTournament(ctx, renamed, addedCompetition, addedReceipt); !errors.Is(err, competios.ErrEventMappingConflict) {
		violations = append(violations, fmt.Errorf("addition carrying a rename = %v", err))
	}
	event, tournament, _, created, err := repository.AddTournament(ctx, addition, addedCompetition, addedReceipt)
	if err != nil || !created || event.Event == nil || event.Event.Version != 2 || len(event.Event.TournamentIDs) != 2 ||
		event.Event.PrimaryTournamentID != ids.TournamentID || tournament.Tournament.Price.AmountMinor != 5000 {
		return append(violations, fmt.Errorf("addition = (created=%v, %+v, %v)", created, event.Event, err))
	}
	if _, _, _, replayCreated, replayErr := repository.AddTournament(ctx, addition, addedCompetition, addedReceipt); replayErr != nil || replayCreated {
		violations = append(violations, fmt.Errorf("addition replay = (created=%v, %v)", replayCreated, replayErr))
	}
	members, err := repository.ListEventTournaments(ctx, ids.EventID)
	if err != nil || len(members) != 2 {
		violations = append(violations, fmt.Errorf("members after addition = (%d, %v)", len(members), err))
	}
	// A Tournament slug is unique inside its parent Event.
	third := eventIdentities{EventID: ids.EventID, TournamentID: "trn-add-gamma", CompetitionID: "cmp-add-gamma",
		TournamentSlug: "beta", PayloadSeed: "ea"}
	reloaded, err := repository.GetEvent(ctx, ids.EventID)
	if err != nil {
		return append(violations, fmt.Errorf("reload before slug collision: %w", err))
	}
	slugCollision, slugCompetition, slugReceipt, err := fixture.addition("add-duplicate-slug", reloaded.Event, third, 0)
	if err != nil {
		return append(violations, fmt.Errorf("slug collision addition: %w", err))
	}
	if _, _, _, _, err = repository.AddTournament(ctx, slugCollision, slugCompetition, slugReceipt); !errors.Is(err, competios.ErrEventMappingConflict) {
		violations = append(violations, fmt.Errorf("duplicate Tournament slug inside one Event = %v", err))
	}
	return violations
}

// checkEventPublication proves publication is the one transition that makes an
// Event public, that it fences every Tournament version, and that it may not
// rewrite the participation offer on the way through.
func checkEventPublication(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := eventIdentities{EventID: "evt-publish", TournamentID: "trn-publish", CompetitionID: "cmp-publish",
		TournamentSlug: "main", PayloadSeed: "f1"}
	creation, competition, receipt, err := fixture.creation("create-publish", "publish-games", ids, 2500)
	if err != nil {
		return []error{fmt.Errorf("publication fixture: %w", err)}
	}
	observed, _, stored, _, err := repository.CreateEvent(ctx, creation, competition, receipt)
	if err != nil {
		return []error{fmt.Errorf("publication seed: %w", err)}
	}
	members, err := repository.ListEventTournaments(ctx, ids.EventID)
	if err != nil {
		return []error{fmt.Errorf("publication members: %w", err)}
	}
	competitions := map[competios.CompetitionID]*competios.Competition{stored.ID: stored}
	publication, err := fixture.publication("publish-event", observed.Event, members, competitions)
	if err != nil {
		return []error{fmt.Errorf("publication value: %w", err)}
	}
	var violations []error
	stale := publication
	stale.ExpectedEventVersion = observed.Event.Version + 5
	if _, _, _, err = repository.PublishEvent(ctx, stale); err == nil {
		violations = append(violations, errors.New("publication accepted an impossible expected version"))
	}
	// A published price may not change under a participant who already saw an
	// offer, so a publication that also rewrites the offer is refused.
	repriced := publication
	repriced.Tournaments = append([]competios.TournamentTransition(nil), publication.Tournaments...)
	reprice, err := competios.CloneTournament(publication.Tournaments[0].Tournament)
	if err != nil {
		return append(violations, fmt.Errorf("clone for reprice: %w", err))
	}
	reprice.Price.AmountMinor = 9900
	if reprice.Price.OfferChecksum, err = competios.ParticipationOfferChecksum(reprice.Price); err != nil {
		return append(violations, fmt.Errorf("reprice checksum: %w", err))
	}
	repriced.Tournaments[0].Tournament = reprice
	if repriced.Tournaments[0].Receipt, err = competios.NewTournamentReceipt(competios.EventCommandPublishEvent,
		publication.EventReceipt.CommandID, publication.EventReceipt.PayloadHash, reprice, stored, fixture.now); err != nil {
		return append(violations, fmt.Errorf("reprice receipt: %w", err))
	}
	if _, _, _, err = repository.PublishEvent(ctx, repriced); !errors.Is(err, competios.ErrEventMappingConflict) {
		violations = append(violations, fmt.Errorf("publication rewriting the offer = %v", err))
	}
	event, tournaments, created, err := repository.PublishEvent(ctx, publication)
	if err != nil || !created || event.Event == nil || event.Event.Lifecycle != competios.EventLifecyclePublished ||
		event.Event.Visibility != competios.VisibilityPublic || len(tournaments) != 1 ||
		tournaments[0].Tournament.Lifecycle != competios.EventLifecyclePublished {
		return append(violations, fmt.Errorf("publish = (created=%v, %+v, %v)", created, event.Event, err))
	}
	if _, _, replayCreated, replayErr := repository.PublishEvent(ctx, publication); replayErr != nil || replayCreated {
		violations = append(violations, fmt.Errorf("publish replay = (created=%v, %v)", replayCreated, replayErr))
	}
	listed, err := repository.ListPublishedEvents(ctx)
	if err != nil || len(listed) != 1 || listed[0].Event.ID != ids.EventID {
		violations = append(violations, fmt.Errorf("public list after publication = (%d, %v)", len(listed), err))
	}
	return violations
}

// checkLegacyCompetitionWrapper proves one unchanged Competition can be adopted
// exactly once, that the adoption is replayable, and that a second command may
// not claim the same Competition.
func checkLegacyCompetitionWrapper(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	competition, receipt, err := fixture.competition("cmp-legacy", "Legacy Competition", "seed-legacy")
	if err != nil {
		return []error{fmt.Errorf("legacy fixture: %w", err)}
	}
	stored, created, err := repository.EnsureCompetitionCreation(ctx, competition, receipt)
	if err != nil || !created {
		return []error{fmt.Errorf("legacy Competition seed = (created=%v, %v)", created, err)}
	}
	ids := eventIdentities{EventID: "evt-legacy", TournamentID: "trn-legacy", TournamentSlug: "adopted", PayloadSeed: "aa"}
	wrapper, err := fixture.wrapper("wrap-legacy", stored, ids, "/competitions/legacy")
	if err != nil {
		return []error{fmt.Errorf("legacy wrapper value: %w", err)}
	}
	var violations []error
	event, tournament, adopted, wrapperReceipt, created, err := repository.EnsureLegacyCompetitionWrapper(ctx, wrapper)
	if err != nil || !created || event.Event == nil || tournament.Tournament == nil ||
		tournament.Tournament.CompetitionID != stored.ID || adopted == nil || adopted.Version != stored.Version ||
		wrapperReceipt.EventID != ids.EventID {
		return append(violations, fmt.Errorf("adopt = (created=%v, %+v, %v)", created, wrapperReceipt, err))
	}
	if _, _, _, _, replayCreated, replayErr := repository.EnsureLegacyCompetitionWrapper(ctx, wrapper); replayErr != nil || replayCreated {
		violations = append(violations, fmt.Errorf("adopt replay = (created=%v, %v)", replayCreated, replayErr))
	}
	persisted, err := repository.GetLegacyCompetitionWrapper(ctx, stored.ID)
	if err != nil || persisted.CommandID != "wrap-legacy" || persisted.TournamentID != ids.TournamentID ||
		len(persisted.LegacyAliases) != 1 || persisted.LegacyAliases[0].Path != "/competitions/legacy" {
		violations = append(violations, fmt.Errorf("stored wrapper receipt = (%+v, %v)", persisted, err))
	}
	// A second command may not adopt a Competition already wrapped.
	rival := eventIdentities{EventID: "evt-rival", TournamentID: "trn-rival", TournamentSlug: "rival", PayloadSeed: "ab"}
	second, err := fixture.wrapper("wrap-rival", stored, rival, "/competitions/rival")
	if err != nil {
		return append(violations, fmt.Errorf("rival wrapper value: %w", err))
	}
	if _, _, _, _, _, err = repository.EnsureLegacyCompetitionWrapper(ctx, second); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("second adoption of one Competition = %v", err))
	}
	return violations
}

// checkEventTypedKeySeparation proves the three identity kinds occupy separate
// namespaces. Identical raw bytes across an Event, a Tournament and a
// Competition are harmless, so a store that rejects them, or that answers one
// kind's key with another kind's record, is conflating namespaces it should
// keep apart.
func checkEventTypedKeySeparation(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	const shared = "shared-raw-bytes"
	ids := eventIdentities{EventID: shared, TournamentID: shared, CompetitionID: shared,
		TournamentSlug: "main", PayloadSeed: "1a"}
	creation, competition, receipt, err := fixture.creation("create-shared-bytes", "shared-games", ids, 0)
	if err != nil {
		return []error{fmt.Errorf("shared-bytes fixture: %w", err)}
	}
	if _, _, _, created, createErr := repository.CreateEvent(ctx, creation, competition, receipt); createErr != nil || !created {
		return []error{fmt.Errorf("identical raw bytes across kinds = (created=%v, %v)", created, createErr)}
	}
	var violations []error
	event, err := repository.GetEvent(ctx, shared)
	if err != nil || event.Event == nil || event.Event.Slug != "shared-games" {
		violations = append(violations, fmt.Errorf("Event under a shared token = (%+v, %v)", event.Event, err))
	}
	tournament, err := repository.GetTournament(ctx, shared)
	if err != nil || tournament.Tournament == nil || tournament.Tournament.Slug != "main" {
		violations = append(violations, fmt.Errorf("Tournament under a shared token = (%+v, %v)", tournament.Tournament, err))
	}
	mapped, err := repository.GetTournamentByCompetition(ctx, shared)
	if err != nil || mapped.Tournament == nil || mapped.Tournament.ID != shared {
		violations = append(violations, fmt.Errorf("Competition mapping under a shared token = (%+v, %v)", mapped.Tournament, err))
	}
	return violations
}

// checkEventCoercionLeavesNoTrace proves a creation naming a primary Tournament
// outside its own Event is refused whole. A partially written Event would be
// worse than the refusal: it would be an Event nobody can publish.
func checkEventCoercionLeavesNoTrace(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	fixture := newEventFixture()
	ids := eventIdentities{EventID: "evt-coerced", TournamentID: "trn-coerced", CompetitionID: "cmp-coerced",
		TournamentSlug: "main", PayloadSeed: "2b"}
	creation, competition, receipt, err := fixture.creation("create-coerced", "coerced-games", ids, 0)
	if err != nil {
		return []error{fmt.Errorf("coercion fixture: %w", err)}
	}
	// An Event ID in the primary-Tournament field names a Tournament that does
	// not exist and is not a member of this Event.
	creation.Event.PrimaryTournamentID = competios.TournamentID(ids.EventID)
	var violations []error
	// The refusal has to name the record as invalid. Any other error would mean
	// the store happened to trip over something else on the way in, and would
	// still pass the no-trace assertions below without checking the rule.
	if _, _, _, _, err = repository.CreateEvent(ctx, creation, competition, receipt); !errors.Is(err, competios.ErrInvalidEventRecord) {
		violations = append(violations, fmt.Errorf("primary Tournament outside its own Event = %v", err))
	}
	if _, err = repository.GetEvent(ctx, ids.EventID); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("refused creation left an Event behind = %v", err))
	}
	if _, err = repository.GetTournament(ctx, ids.TournamentID); !errors.Is(err, competios.ErrTournamentNotFound) {
		violations = append(violations, fmt.Errorf("refused creation left a Tournament behind = %v", err))
	}
	if _, err = repository.GetEventBySlug(ctx, "coerced-games"); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("refused creation left a slug reservation behind = %v", err))
	}
	// The reads above cannot see a reservation written for a record that was
	// then rejected, because a dangling reservation resolves to no record. What
	// exposes it is the organiser correcting the command and sending it again:
	// every name the refused attempt touched has to still be free.
	corrected, competition, receipt, err := fixture.creation("create-corrected", "coerced-games", ids, 0)
	if err != nil {
		return append(violations, fmt.Errorf("corrected fixture: %w", err))
	}
	record, tournament, _, created, err := repository.CreateEvent(ctx, corrected, competition, receipt)
	if err != nil || !created {
		return append(violations, fmt.Errorf("retry after a refused creation = (created=%v, %v)", created, err))
	}
	if record.Event.PrimaryTournamentID != tournament.Tournament.ID {
		violations = append(violations, fmt.Errorf("retried Event primary Tournament = %q", record.Event.PrimaryTournamentID))
	}
	return violations
}

// checkEventLookupMisses proves an absent aggregate answers with the domain's
// own not-found errors rather than a zero value a caller might trust.
func checkEventLookupMisses(repository EventRepositoryHarness) []error {
	ctx := context.Background()
	var violations []error
	if _, err := repository.GetEvent(ctx, "evt-absent"); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("absent Event = %v", err))
	}
	if _, err := repository.GetEventBySlug(ctx, "absent-games"); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("absent Event slug = %v", err))
	}
	if _, err := repository.GetTournament(ctx, "trn-absent"); !errors.Is(err, competios.ErrTournamentNotFound) {
		violations = append(violations, fmt.Errorf("absent Tournament = %v", err))
	}
	if _, err := repository.GetTournamentByCompetition(ctx, "cmp-absent"); !errors.Is(err, competios.ErrTournamentNotFound) {
		violations = append(violations, fmt.Errorf("absent mapping = %v", err))
	}
	if _, err := repository.GetLegacyCompetitionWrapper(ctx, "cmp-absent"); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("absent legacy wrapper = %v", err))
	}
	if _, err := repository.ListEventTournaments(ctx, "evt-absent"); !errors.Is(err, competios.ErrEventNotFound) {
		violations = append(violations, fmt.Errorf("members of an absent Event = %v", err))
	}
	return violations
}
