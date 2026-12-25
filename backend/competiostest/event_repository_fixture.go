package competiostest

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// eventConformanceSpace owns every aggregate the suite writes. The Competition
// creation authority fences on this Space, so a fixture that drifts from it is
// rejected before any Event mapping is examined.
const eventConformanceSpace competios.SpaceID = "event-conformance-space"

// eventFixture authors the exact cross-record closure each repository command
// requires. Receipts are built through the service's own constructors, so the
// suite cannot certify a receipt shape production would refuse to write.
type eventFixture struct {
	now time.Time
}

func newEventFixture() eventFixture {
	// Competition creation validates its authority reservation against the
	// wall clock, so the window has to straddle real now rather than a frozen
	// date. Truncating keeps the aggregate timestamps stable to the second.
	return eventFixture{now: time.Now().UTC().Truncate(time.Second)}
}

// payloadHash is the command payload fingerprint. Its exact derivation belongs
// to the service; a repository only requires a well-formed, stable digest, so
// the suite derives distinguishable ones from a seed.
func (f eventFixture) payloadHash(seed string) string {
	sum := sha256.Sum256([]byte("event-conformance:" + seed))
	return hex.EncodeToString(sum[:])
}

func (f eventFixture) competition(id competios.CompetitionID, name, commandID string) (*competios.Competition, competios.CompetitionCreationReceipt) {
	competition := must(competios.NewCompetitionGenesisCandidate(competios.NewCompetitionInput{
		ID: id, Name: name, OwnerSpaceID: eventConformanceSpace, GameID: "competios-offline",
		RulesetVersion: "organiser-scored-v1", ParticipantKind: competios.ParticipantKindPerson,
		Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:    competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2},
		CreatedAt: f.now,
	}, commandID))
	request := competios.CompetitionCreationAuthorityRequest{CommandID: commandID, CompetitionID: id,
		OwnerSpaceID: eventConformanceSpace, ActorID: "organiser"}
	receipt := competios.CompetitionCreationReceipt{Request: request,
		Authority: competios.EnrollmentAuthorityReservation{ProviderID: "spaces", ReservationID: "creation-" + commandID,
			CommandID: commandID, SubjectUserID: "organiser", ActorRole: "organiser", ScopeID: string(eventConformanceSpace),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "revision", EvidenceID: "evidence",
			ReservedAt: f.now.Add(-time.Second), ExpiresAt: f.now.Add(time.Minute)}}
	return competition, receipt
}

func (f eventFixture) tournament(
	eventID competios.EventID,
	tournamentID competios.TournamentID,
	competitionID competios.CompetitionID,
	slug, name string,
	amountMinor int64,
) *competios.Tournament {
	price, mode := newOffer(slug, amountMinor)
	return &competios.Tournament{ID: tournamentID, EventID: eventID, CompetitionID: competitionID,
		OwnerSpaceID: eventConformanceSpace, Slug: slug, Name: name, ActivityKey: competios.OrganiserScoredActivityKey,
		ParticipantKind: contract4competios.ParticipantIndividual, Price: price, FulfilmentMode: mode,
		Lifecycle: competios.EventLifecycleDraft, Visibility: competios.VisibilityUnlisted, Version: 1,
		CreatedAt: f.now, UpdatedAt: f.now}
}

func newOffer(seed string, amountMinor int64) (competios.ParticipationPrice, competios.RegistrationFulfilmentMode) {
	price, mode, err := competios.NewParticipationOffer(contract4competios.ParticipationPriceOfferID("ofr-"+seed), 1,
		competios.ParticipationOfferInput{AmountMinor: amountMinor, Currency: "EUR"})
	return must(price, err), mode
}

func (f eventFixture) event(id competios.EventID, slug, name string, primary competios.TournamentID) *competios.Event {
	return &competios.Event{ID: id, OwnerSpaceID: eventConformanceSpace, Slug: slug, Name: name,
		Classification: competios.EventClassification{Kind: competios.EventClassificationSport,
			Sport: &competios.SportSelection{Descriptor: competios.SportDescriptor{Key: "tennis", LabelKey: "sportius.sport.tennis"}}},
		Lifecycle: competios.EventLifecycleDraft, Visibility: competios.VisibilityUnlisted,
		PrimaryTournamentID: primary, TournamentIDs: []competios.TournamentID{primary},
		Version: 1, CreatedAt: f.now, UpdatedAt: f.now}
}

// creation assembles one complete CreateEvent argument set: the Event, its
// separately allocated primary Tournament, the genesis Competition and the two
// receipts that bind them to the same command.
func (f eventFixture) creation(commandID, slug string, ids eventIdentities, amountMinor int64) (
	competios.EventCreation, *competios.Competition, competios.CompetitionCreationReceipt,
) {
	competition, receipt := f.competition(ids.CompetitionID, slug+" primary", commandID+":competition")
	tournament := f.tournament(ids.EventID, ids.TournamentID, ids.CompetitionID, ids.TournamentSlug, "Primary", amountMinor)
	event := f.event(ids.EventID, slug, strings.ToUpper(slug[:1])+slug[1:], ids.TournamentID)
	payloadHash := f.payloadHash(ids.PayloadSeed)
	eventReceipt := must(competios.NewEventReceipt(competios.EventCommandCreateEvent, commandID, payloadHash, event, f.now))
	tournamentReceipt := must(competios.NewTournamentReceipt(competios.EventCommandCreateEvent, commandID, payloadHash, tournament, competition, f.now))
	return competios.EventCreation{Event: event, EventReceipt: eventReceipt, PrimaryTournament: tournament,
		TournamentReceipt: tournamentReceipt}, competition, receipt
}

// eventIdentities names the separately allocated identities one scenario uses.
// They are distinct kinds on purpose: reusing one kind's value for another is
// exactly the mistake the mapping invariants exist to catch.
type eventIdentities struct {
	EventID        competios.EventID
	TournamentID   competios.TournamentID
	CompetitionID  competios.CompetitionID
	TournamentSlug string
	PayloadSeed    string
}

// addition appends one Tournament to an observed Event revision, fenced on its
// exact version. The next Event revision differs only by the appended member.
func (f eventFixture) addition(commandID string, observed *competios.Event, ids eventIdentities, amountMinor int64) (
	competios.TournamentAddition, *competios.Competition, competios.CompetitionCreationReceipt,
) {
	competition, receipt := f.competition(ids.CompetitionID, ids.TournamentSlug, commandID+":competition")
	tournament := f.tournament(observed.ID, ids.TournamentID, ids.CompetitionID, ids.TournamentSlug, "Added", amountMinor)
	tournament.Lifecycle, tournament.Visibility = observed.Lifecycle, observed.Visibility
	next := must(competios.CloneEvent(observed))
	next.TournamentIDs = append(next.TournamentIDs, tournament.ID)
	slices.Sort(next.TournamentIDs)
	next.Version, next.UpdatedAt = observed.Version+1, f.now.Add(time.Minute)
	payloadHash := f.payloadHash(ids.PayloadSeed)
	eventReceipt := must(competios.NewEventReceipt(competios.EventCommandAddTournament, commandID, payloadHash, next, f.now))
	tournamentReceipt := must(competios.NewTournamentReceipt(competios.EventCommandAddTournament, commandID, payloadHash, tournament, competition, f.now))
	return competios.TournamentAddition{ExpectedEventVersion: observed.Version, Event: next, EventReceipt: eventReceipt,
		Tournament: tournament, TournamentReceipt: tournamentReceipt}, competition, receipt
}

// publication flips an observed Event and every observed Tournament to the
// published revision. Each transition carries its own version fence.
func (f eventFixture) publication(
	commandID string,
	observed *competios.Event,
	tournaments []competios.TournamentRecord,
	competitions map[competios.CompetitionID]*competios.Competition,
) competios.EventPublication {
	next := must(competios.CloneEvent(observed))
	next.Lifecycle, next.Visibility = competios.EventLifecyclePublished, competios.VisibilityPublic
	next.Version, next.UpdatedAt = observed.Version+1, f.now.Add(2*time.Minute)
	payloadHash := f.payloadHash("publish")
	eventReceipt := must(competios.NewEventReceipt(competios.EventCommandPublishEvent, commandID, payloadHash, next, f.now))
	transitions := make([]competios.TournamentTransition, 0, len(tournaments))
	for _, record := range tournaments {
		published := must(competios.CloneTournament(record.Tournament))
		published.Lifecycle, published.Visibility = competios.EventLifecyclePublished, competios.VisibilityPublic
		published.Version, published.UpdatedAt = record.Tournament.Version+1, f.now.Add(2*time.Minute)
		receipt := must(competios.NewTournamentReceipt(competios.EventCommandPublishEvent, commandID, payloadHash,
			published, competitions[published.CompetitionID], f.now))
		transitions = append(transitions, competios.TournamentTransition{ExpectedVersion: record.Tournament.Version,
			Tournament: published, Receipt: receipt})
	}
	return competios.EventPublication{ExpectedEventVersion: observed.Version, Event: next, EventReceipt: eventReceipt,
		Tournaments: transitions}
}

// wrapper adopts one unchanged Competition into new Event/Tournament records.
// Nothing about the Competition is copied or re-keyed; only the wrappers, the
// mapping and the visibility-preserving legacy alias are written.
func (f eventFixture) wrapper(commandID string, competition *competios.Competition, ids eventIdentities, legacyPath string) competios.LegacyCompetitionWrapper {
	tournament := f.tournament(ids.EventID, ids.TournamentID, competition.ID, ids.TournamentSlug, "Adopted", 0)
	tournament.CreatedAt = competition.CreatedAt
	event := f.event(ids.EventID, "legacy-"+ids.TournamentSlug, "Legacy", ids.TournamentID)
	event.CreatedAt = competition.CreatedAt
	payloadHash := f.payloadHash(ids.PayloadSeed)
	eventReceipt := must(competios.NewEventReceipt(competios.EventCommandLegacyWrapper, commandID, payloadHash, event, f.now))
	tournamentReceipt := must(competios.NewTournamentReceipt(competios.EventCommandLegacyWrapper, commandID, payloadHash, tournament, competition, f.now))
	receipt := competios.LegacyCompetitionWrapperReceipt{CommandID: commandID, PayloadHash: payloadHash,
		CompetitionID: competition.ID, CompetitionVersion: competition.Version,
		CompetitionChecksum: tournamentReceipt.CompetitionChecksum, EventID: event.ID, TournamentID: tournament.ID,
		EventChecksum: eventReceipt.EventChecksum, TournamentChecksum: tournamentReceipt.TournamentChecksum,
		TargetVisibility: competition.Visibility, MigratedAt: f.now,
		LegacyAliases: []competios.LegacyRouteAlias{{Path: legacyPath, CanonicalPath: event.CanonicalPath(),
			Visibility: competition.Visibility}}}
	return competios.LegacyCompetitionWrapper{Event: event, EventReceipt: eventReceipt, Tournament: tournament,
		TournamentReceipt: tournamentReceipt, Competition: competition, Receipt: receipt}
}
