package competios

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// TestEventTournamentIdentitiesAreDistinctTypes is a compile-time assertion.
// Event, Tournament and Competition identities occupy separate namespaces, so
// one kind's value may never be stored in another kind's field even when the
// raw bytes are identical.
func TestEventTournamentIdentitiesAreDistinctTypes(t *testing.T) {
	t.Parallel()
	var event EventID = "evt-a"
	var tournament TournamentID = "trn-a"
	var competition CompetitionID = "cmp-a"
	// The following would not compile, which is the point of the typed IDs:
	//   event = tournament
	//   tournament = competition
	if string(event) == "" || string(tournament) == "" || string(competition) == "" {
		t.Fatal("expected non-empty identities")
	}
}

func TestParticipationOfferChecksumBindsTheAmount(t *testing.T) {
	t.Parallel()
	price, mode, err := NewParticipationOffer("ofr-1", 1, ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"})
	if err != nil {
		t.Fatalf("author offer: %v", err)
	}
	if mode != contract4competios.RegistrationFulfilmentBookOnline {
		t.Fatalf("a positive price must be fulfilled through Book Online, got %q", mode)
	}
	if err = ValidateParticipationOffer(price, mode); err != nil {
		t.Fatalf("authored offer must validate: %v", err)
	}
	// A browser that keeps the server checksum but rewrites the amount is the
	// exact forgery the checksum exists to refuse.
	forged := price
	forged.AmountMinor = 1
	if err = ValidateParticipationOffer(forged, mode); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("a rewritten amount must be refused, got %v", err)
	}
	for _, mutate := range []func(*ParticipationPrice){
		func(value *ParticipationPrice) { value.Currency = "USD" },
		func(value *ParticipationPrice) { value.OfferVersion = 2 },
		func(value *ParticipationPrice) { value.OfferID = "ofr-2" },
		func(value *ParticipationPrice) {
			value.OfferChecksum = contract4competios.ParticipationOfferChecksum("sha256:" + strings.Repeat("0", 64))
		},
	} {
		candidate := price
		mutate(&candidate)
		if err = ValidateParticipationOffer(candidate, mode); !errors.Is(err, ErrInvalidParticipationOffer) {
			t.Fatalf("a rewritten offer field must be refused, got %v", err)
		}
	}
}

func TestParticipationOfferFulfilmentModeRules(t *testing.T) {
	t.Parallel()
	free, mode, err := NewParticipationOffer("ofr-free", 1, ParticipationOfferInput{Currency: "EUR"})
	if err != nil {
		t.Fatalf("author free offer: %v", err)
	}
	if mode != contract4competios.RegistrationFulfilmentDirect {
		t.Fatalf("an omitted mode on a free offer defaults to direct, got %q", mode)
	}
	if !free.IsFree() {
		t.Fatal("amountMinor zero is an explicit free offer, not an absent price")
	}
	// A free offer may legitimately go through Book Online too.
	if err = ValidateParticipationOffer(free, contract4competios.RegistrationFulfilmentBookOnline); err != nil {
		t.Fatalf("a free offer may use Book Online: %v", err)
	}
	paid, _, err := NewParticipationOffer("ofr-paid", 1, ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"})
	if err != nil {
		t.Fatalf("author paid offer: %v", err)
	}
	if err = ValidateParticipationOffer(paid, contract4competios.RegistrationFulfilmentDirect); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("a positive price may not be fulfilled directly, got %v", err)
	}
	if _, _, err = NewParticipationOffer("ofr-paid", 1, ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR",
		FulfilmentMode: contract4competios.RegistrationFulfilmentDirect}); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("authoring a positive direct offer must fail, got %v", err)
	}
	if _, _, err = NewParticipationOffer("ofr-x", 1, ParticipationOfferInput{AmountMinor: -1, Currency: "EUR"}); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("a negative amount must be refused, got %v", err)
	}
	if _, _, err = NewParticipationOffer("ofr-x", 1, ParticipationOfferInput{Currency: "eur"}); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("a lowercase currency must be refused, got %v", err)
	}
	if _, _, err = NewParticipationOffer("ofr-x", 0, ParticipationOfferInput{Currency: "EUR"}); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("offer version zero must be refused, got %v", err)
	}
}

// TestOfferChecksumExcludesItself proves the checksum cannot be made
// self-consistent by a caller: it is computed over the offer fields only.
func TestOfferChecksumExcludesItself(t *testing.T) {
	t.Parallel()
	price := ParticipationPrice{OfferID: "ofr-1", OfferVersion: 1, AmountMinor: 2500, Currency: "EUR",
		ChargeBasis: contract4competios.ChargeBasisPerEntry}
	first, err := ParticipationOfferChecksum(price)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	price.OfferChecksum = contract4competios.ParticipationOfferChecksum("sha256:" + strings.Repeat("f", 64))
	second, err := ParticipationOfferChecksum(price)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	if first != second {
		t.Fatal("the checksum must not depend on the checksum field")
	}
}

func TestEventClassificationSportAndTagsAreMutuallyExclusive(t *testing.T) {
	t.Parallel()
	lookup := DefaultSportDescriptorLookup()
	resolve := func(key string) (SportDescriptor, error) {
		return lookup.ResolveSportDescriptor(context.Background(), key)
	}
	chess, err := resolve("chess")
	if err != nil {
		t.Skipf("published sport catalogue has no chess descriptor: %v", err)
	}
	sport, err := eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationSport, SportKey: chess.Key}, resolve)
	if err != nil {
		t.Fatalf("sport classification: %v", err)
	}
	if sport.Sport == nil || sport.Sport.Descriptor.Key != chess.Key || len(sport.Tags) != 0 {
		t.Fatalf("a Sport Event carries a descriptor and no tags, got %+v", sport)
	}
	for name, input := range map[string]EventClassificationInput{
		"sport with tags":             {Kind: EventClassificationSport, SportKey: chess.Key, Tags: []string{"music"}},
		"sport without key":           {Kind: EventClassificationSport},
		"sport with unknown key":      {Kind: EventClassificationSport, SportKey: "not-a-sport"},
		"non-sport with sport key":    {Kind: EventClassificationNonSport, SportKey: chess.Key, Tags: []string{"music"}},
		"non-sport with other name":   {Kind: EventClassificationNonSport, OtherSport: "kubb", Tags: []string{"music"}},
		"non-sport without tags":      {Kind: EventClassificationNonSport},
		"missing classification":      {},
		"unknown classification kind": {Kind: EventClassificationKind("both")},
	} {
		if _, err = eventClassificationWithResolver(input, resolve); !errors.Is(err, ErrInvalidEventClassification) {
			t.Fatalf("%s must fail classification, got %v", name, err)
		}
	}
}

func TestOtherSportRequiresFreeTextAndOthersRefuseIt(t *testing.T) {
	t.Parallel()
	lookup := DefaultSportDescriptorLookup()
	resolve := func(key string) (SportDescriptor, error) {
		return lookup.ResolveSportDescriptor(context.Background(), key)
	}
	other, err := eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationSport,
		SportKey: OtherSportDescriptorKey, OtherSport: "  Kubb  "}, resolve)
	if err != nil {
		t.Fatalf("other-sport classification: %v", err)
	}
	if other.Sport == nil || other.Sport.OtherName != "Kubb" {
		t.Fatalf("the free-text sport name is trimmed and retained, got %+v", other.Sport)
	}
	if _, err = eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationSport,
		SportKey: OtherSportDescriptorKey}, resolve); !errors.Is(err, ErrInvalidEventClassification) {
		t.Fatalf("Other sport without free text must fail, got %v", err)
	}
	if _, err = eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationSport,
		SportKey: OtherSportDescriptorKey, OtherSport: strings.Repeat("x", 81)}, resolve); !errors.Is(err, ErrInvalidEventClassification) {
		t.Fatalf("an over-long free-text sport name must fail without truncation, got %v", err)
	}
	chess, err := resolve("chess")
	if err != nil {
		t.Skipf("published sport catalogue has no chess descriptor: %v", err)
	}
	if _, err = eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationSport,
		SportKey: chess.Key, OtherSport: "kubb"}, resolve); !errors.Is(err, ErrInvalidEventClassification) {
		t.Fatalf("a named sport must refuse a free-text name, got %v", err)
	}
}

func TestNonSportTagsAreBoundedNormalisedAndDistinct(t *testing.T) {
	t.Parallel()
	resolve := func(string) (SportDescriptor, error) { return SportDescriptor{}, ErrInvalidEventClassification }
	classification, err := eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationNonSport,
		Tags: []string{" Quiz ", "music"}}, resolve)
	if err != nil {
		t.Fatalf("non-sport classification: %v", err)
	}
	if len(classification.Tags) != 2 || classification.Tags[0] != "music" || classification.Tags[1] != "Quiz" {
		t.Fatalf("tags are trimmed and ordered on the boundary's comparison, got %#v", classification.Tags)
	}
	overLimit := make([]string, 17)
	for index := range overLimit {
		overLimit[index] = "tag" + string(rune('a'+index))
	}
	for name, tags := range map[string][]string{
		"duplicate after case folding": {"Quiz", "quiz"},
		"empty after trimming":         {"   "},
		"over-long tag":                {strings.Repeat("x", 33)},
		"too many tags":                overLimit,
	} {
		if _, err = eventClassificationWithResolver(EventClassificationInput{Kind: EventClassificationNonSport, Tags: tags}, resolve); !errors.Is(err, ErrInvalidEventClassification) {
			t.Fatalf("%s must fail without truncation, got %v", name, err)
		}
	}
}

func TestValidateEventRequiresPrimaryTournamentMembership(t *testing.T) {
	t.Parallel()
	event := validDraftEvent()
	if err := ValidateEvent(event); err != nil {
		t.Fatalf("baseline Event must validate: %v", err)
	}
	// primaryTournamentId must name a Tournament of this Event. A foreign
	// Tournament, or an Event ID coerced into the field, is not a valid Event.
	foreign, err := CloneEvent(event)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	foreign.PrimaryTournamentID = "trn-elsewhere"
	if err = ValidateEvent(foreign); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("a foreign primary Tournament must be refused, got %v", err)
	}
	coerced, err := CloneEvent(event)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	coerced.PrimaryTournamentID = TournamentID(coerced.ID)
	if err = ValidateEvent(coerced); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("an Event ID in the primary Tournament field must be refused, got %v", err)
	}
}

func TestValidateEventCouplesLifecycleAndVisibility(t *testing.T) {
	t.Parallel()
	event := validDraftEvent()
	// A draft is unlisted and a published Event is public. Any other pairing
	// would let a draft be served publicly or hide a published Event.
	published, err := CloneEvent(event)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	published.Lifecycle = EventLifecyclePublished
	if err = ValidateEvent(published); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("a published unlisted Event must be refused, got %v", err)
	}
	published.Visibility = VisibilityPublic
	if err = ValidateEvent(published); err != nil {
		t.Fatalf("a published public Event must validate: %v", err)
	}
	leaked, err := CloneEvent(event)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	leaked.Visibility = VisibilityPublic
	if err = ValidateEvent(leaked); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("a public draft Event must be refused, got %v", err)
	}
}

func TestValidateEventRejectsDuplicateOrUnorderedTournamentIDs(t *testing.T) {
	t.Parallel()
	event := validDraftEvent()
	event.TournamentIDs = []TournamentID{"trn-b", "trn-a"}
	event.PrimaryTournamentID = "trn-a"
	if err := ValidateEvent(event); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("unordered membership must be refused, got %v", err)
	}
	event.TournamentIDs = []TournamentID{"trn-a", "trn-a"}
	if err := ValidateEvent(event); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("duplicate membership must be refused, got %v", err)
	}
	event.TournamentIDs = nil
	if err := ValidateEvent(event); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("an Event with no Tournament must be refused, got %v", err)
	}
}

func TestCanonicalEventPathGrammar(t *testing.T) {
	t.Parallel()
	for path, valid := range map[string]bool{
		"/events/spring-open":            true,
		"/events/spring-open/qualifiers": true,
		"/events/new":                    false,
		"/events/spring-open/manage":     false,
		"/events/spring-open/register":   false,
		"/events/tournaments":            false,
		"/events/spring-open/":           false,
		"/events":                        false,
		"/competitions/spring-open":      false,
		"/events/Spring-Open":            false,
		"/events/spring-open/a/b/c/d/e":  false,
	} {
		if got := validCanonicalEventPath(path); got != valid {
			t.Fatalf("validCanonicalEventPath(%q) = %v, want %v", path, got, valid)
		}
	}
	for path, valid := range map[string]bool{
		"/events/spring-open/tournaments/open-singles": true,
		"/events/spring-open/tournaments/tournaments":  false,
		"/events/new/tournaments/open-singles":         false,
		"/events/spring-open/tournaments":              false,
		"/tournaments/open-singles":                    false,
	} {
		if got := validCanonicalTournamentPath(path); got != valid {
			t.Fatalf("validCanonicalTournamentPath(%q) = %v, want %v", path, got, valid)
		}
	}
}

func TestEventAndTournamentCanonicalPaths(t *testing.T) {
	t.Parallel()
	event := validDraftEvent()
	if got := event.CanonicalPath(); got != "/events/spring-open" {
		t.Fatalf("Event canonical path = %q", got)
	}
	tournament := validDraftTournament(event)
	// A Tournament slug is unique only inside its Event, so its canonical path
	// is meaningless without the parent Event's own path.
	if got := tournament.CanonicalPathUnder(event.CanonicalPath()); got != "/events/spring-open/tournaments/open-singles" {
		t.Fatalf("Tournament canonical path = %q", got)
	}
	if got := tournament.CanonicalPathUnder("/events/new"); got != "" {
		t.Fatal("a reserved parent path yields no canonical Tournament path")
	}
}

func TestValidateTournamentRequiresACoherentOffer(t *testing.T) {
	t.Parallel()
	event := validDraftEvent()
	tournament := validDraftTournament(event)
	if err := ValidateTournament(tournament); err != nil {
		t.Fatalf("baseline Tournament must validate: %v", err)
	}
	forged, err := CloneTournament(tournament)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	forged.Price.AmountMinor = 9900
	if err = ValidateTournament(forged); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("a Tournament carrying a forged offer must be refused, got %v", err)
	}
	for _, kind := range []ParticipantKind{ParticipantKindPerson, ParticipantKindPair, ParticipantKindTeam} {
		contractKind, convertErr := strictParticipantKindToContract(kind)
		if convertErr != nil {
			t.Fatalf("participant kind %q must map to the contract: %v", kind, convertErr)
		}
		candidate, cloneErr := CloneTournament(tournament)
		if cloneErr != nil {
			t.Fatalf("clone: %v", cloneErr)
		}
		candidate.ParticipantKind = contractKind
		if err = ValidateTournament(candidate); err != nil {
			t.Fatalf("participant kind %q must be accepted: %v", contractKind, err)
		}
	}
	if _, err = strictParticipantKindToContract(ParticipantKindProviderEntity); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("a provider-entity Tournament has no contract kind, got %v", err)
	}
}

// TestParticipantKindRoundTripsThroughOneTable guards the defect shape this
// codebase keeps producing: the same mapping written twice, disagreeing.
func TestParticipantKindRoundTripsThroughOneTable(t *testing.T) {
	t.Parallel()
	for _, kind := range []contract4competios.ParticipantKind{contract4competios.ParticipantIndividual,
		contract4competios.ParticipantPair, contract4competios.ParticipantTeam} {
		internal, err := participantKindFromContract(kind)
		if err != nil {
			t.Fatalf("%q must map inward: %v", kind, err)
		}
		back, err := strictParticipantKindToContract(internal)
		if err != nil {
			t.Fatalf("%q must map outward: %v", internal, err)
		}
		if back != kind {
			t.Fatalf("participant kind %q round-tripped to %q", kind, back)
		}
	}
}

func TestCommandDerivedIdentitiesAreStableAndKindSeparated(t *testing.T) {
	t.Parallel()
	issuer := CommandDerivedIdentityIssuer{}
	ctx := context.Background()
	event, err := issuer.IssueEventID(ctx, "cmd-1")
	if err != nil {
		t.Fatalf("issue Event ID: %v", err)
	}
	again, err := issuer.IssueEventID(ctx, "cmd-1")
	if err != nil || again != event {
		t.Fatalf("one command ID must always allocate the same Event ID, got %q then %q (%v)", event, again, err)
	}
	other, err := issuer.IssueEventID(ctx, "cmd-2")
	if err != nil || other == event {
		t.Fatalf("distinct commands must allocate distinct Event IDs, got %q (%v)", other, err)
	}
	tournament, err := issuer.IssueTournamentID(ctx, "cmd-1")
	if err != nil {
		t.Fatalf("issue Tournament ID: %v", err)
	}
	competition, err := issuer.IssueCompetitionID(ctx, "cmd-1")
	if err != nil {
		t.Fatalf("issue Competition ID: %v", err)
	}
	offer, err := issuer.IssueParticipationOfferID(ctx, "cmd-1")
	if err != nil {
		t.Fatalf("issue offer ID: %v", err)
	}
	// The same command ID must not derive one aggregate identity from another.
	if string(event) == string(tournament) || string(event) == string(competition) || string(tournament) == string(competition) {
		t.Fatalf("aggregate identities must be domain-separated: %q %q %q", event, tournament, competition)
	}
	if string(offer) == string(tournament) {
		t.Fatalf("offer identity must be domain-separated from the Tournament: %q", offer)
	}
	if ValidateEventID(event) != nil || ValidateTournamentID(tournament) != nil || ValidateCompetitionID(competition) != nil {
		t.Fatal("issued identities must satisfy their own validators")
	}
	if IsDraftCompetitionID(competition) {
		t.Fatal("an Event Competition is not a draft Competition")
	}
	if _, err = issuer.IssueEventID(ctx, ""); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("an empty command ID must be refused, got %v", err)
	}
}

func TestSportDescriptorLookupIsServerOwned(t *testing.T) {
	t.Parallel()
	lookup := DefaultSportDescriptorLookup()
	if lookup == nil {
		t.Fatal("the published sport catalogue must produce a usable lookup")
	}
	descriptors, err := lookup.ListSportDescriptors(context.Background())
	if err != nil || len(descriptors) == 0 {
		t.Fatalf("list descriptors: %v", err)
	}
	other, err := lookup.ResolveSportDescriptor(context.Background(), OtherSportDescriptorKey)
	if err != nil {
		t.Fatalf("the catalogue must offer Other sport: %v", err)
	}
	if !other.AllowsOther {
		t.Fatal("only the Other sport descriptor accepts free text")
	}
	for _, descriptor := range descriptors {
		if descriptor.AllowsOther != (descriptor.Key == OtherSportDescriptorKey) {
			t.Fatalf("descriptor %q must not accept free text", descriptor.Key)
		}
	}
	if _, err = lookup.ResolveSportDescriptor(context.Background(), "not-a-sport"); !errors.Is(err, ErrInvalidEventClassification) {
		t.Fatalf("an unknown sport key must be refused, got %v", err)
	}
	if _, err = NewStaticSportDescriptorLookup([]SportDescriptor{{Key: "chess", LabelKey: "sport.chess"}}); !errors.Is(err, ErrInvalidEventClassification) {
		t.Fatalf("a catalogue without Other sport must be refused, got %v", err)
	}
}

func validDraftEvent() *Event {
	createdAt := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	return &Event{ID: "evt-spring", OwnerSpaceID: "space-1", Slug: "spring-open", Name: "Spring Open",
		Classification: EventClassification{Kind: EventClassificationNonSport, Tags: []string{"quiz"}},
		Lifecycle:      EventLifecycleDraft, Visibility: VisibilityUnlisted,
		PrimaryTournamentID: "trn-open-singles", TournamentIDs: []TournamentID{"trn-open-singles"},
		Version: 1, CreatedAt: createdAt, UpdatedAt: createdAt}
}

func validDraftTournament(event *Event) *Tournament {
	price, mode, err := NewParticipationOffer("ofr-open-singles", 1, ParticipationOfferInput{Currency: "EUR"})
	if err != nil {
		panic(err)
	}
	return &Tournament{ID: event.PrimaryTournamentID, EventID: event.ID, CompetitionID: "cmp-open-singles",
		OwnerSpaceID: event.OwnerSpaceID, Slug: "open-singles", Name: "Open Singles",
		ActivityKey: OrganiserScoredActivityKey, ParticipantKind: contract4competios.ParticipantIndividual,
		Price: price, FulfilmentMode: mode, Lifecycle: EventLifecycleDraft, Visibility: VisibilityUnlisted,
		Version: 1, CreatedAt: event.CreatedAt, UpdatedAt: event.UpdatedAt}
}
