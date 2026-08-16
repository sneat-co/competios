package competios

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"sort"
	"strings"

	sportius "github.com/sneat-co/ext-sportius/backend"
)

// EventIdentityIssuer allocates the opaque aggregate and offer identities used
// by Event creation. Event, Tournament and Competition identities are issued
// separately: none is derived from another aggregate's identity, and the caller
// may never substitute one kind for another.
//
// Allocation must be idempotent for one durable command ID so a retried
// creation converges on the same three records instead of a second Event.
type EventIdentityIssuer interface {
	IssueEventID(context.Context, string) (EventID, error)
	IssueTournamentID(context.Context, string) (TournamentID, error)
	IssueCompetitionID(context.Context, string) (CompetitionID, error)
	IssueParticipationOfferID(context.Context, string) (ParticipationPriceOfferID, error)
}

// CommandDerivedIdentityIssuer is the default production allocator. Each kind
// is a domain-separated digest of the durable command ID, so the same command
// replays to the same identities without a round trip to an external allocator
// and without any host capability being configured. The command ID is not an
// aggregate identity, so no aggregate is derived from another.
type CommandDerivedIdentityIssuer struct{}

const (
	eventIdentityDomain       = "competios:event-id:v1"
	tournamentIdentityDomain  = "competios:tournament-id:v1"
	competitionIdentityDomain = "competios:competition-id:v1"
	offerIdentityDomain       = "competios:participation-offer-id:v1"
)

func (CommandDerivedIdentityIssuer) IssueEventID(_ context.Context, commandID string) (EventID, error) {
	value, err := derivedIdentity(eventIdentityDomain, "evt", commandID)
	return EventID(value), err
}

func (CommandDerivedIdentityIssuer) IssueTournamentID(_ context.Context, commandID string) (TournamentID, error) {
	value, err := derivedIdentity(tournamentIdentityDomain, "trn", commandID)
	return TournamentID(value), err
}

func (CommandDerivedIdentityIssuer) IssueCompetitionID(_ context.Context, commandID string) (CompetitionID, error) {
	value, err := derivedIdentity(competitionIdentityDomain, "cmp", commandID)
	return CompetitionID(value), err
}

func (CommandDerivedIdentityIssuer) IssueParticipationOfferID(_ context.Context, commandID string) (ParticipationPriceOfferID, error) {
	value, err := derivedIdentity(offerIdentityDomain, "ofr", commandID)
	return ParticipationPriceOfferID(value), err
}

// derivedIdentity digests a domain separator and one or more durable command
// parts. Several parts are used where one command allocates more than one
// identity — a registration child, for example, is keyed by its umbrella
// command and its exact Tournament — and a single part keeps producing exactly
// the digests the released allocators already produce.
func derivedIdentity(domain, prefix string, parts ...string) (string, error) {
	if len(parts) == 0 {
		return "", ErrInvalidCommand
	}
	hash := sha256.New()
	_, _ = hash.Write([]byte(domain))
	_, _ = hash.Write([]byte{0})
	for _, part := range parts {
		if !validCommandID(part) {
			return "", ErrInvalidCommand
		}
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	sum := hash.Sum(nil)
	encoded := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:20]))
	return prefix + "-" + encoded, nil
}

var _ EventIdentityIssuer = CommandDerivedIdentityIssuer{}

// SportDescriptorLookup is the server-owned descriptor boundary. A browser may
// render or cache choices but never decides what is a sport, whether Other
// sport is acceptable, or how a persisted value is normalised.
type SportDescriptorLookup interface {
	ListSportDescriptors(context.Context) ([]SportDescriptor, error)
	ResolveSportDescriptor(context.Context, string) (SportDescriptor, error)
}

type StaticSportDescriptorLookup struct{ descriptors map[string]SportDescriptor }

func NewStaticSportDescriptorLookup(values []SportDescriptor) (*StaticSportDescriptorLookup, error) {
	if len(values) == 0 || len(values) > 512 {
		return nil, ErrInvalidEventClassification
	}
	result := &StaticSportDescriptorLookup{descriptors: make(map[string]SportDescriptor, len(values))}
	for _, value := range values {
		if !sportDescriptorKeyRunes.MatchString(value.Key) || !validTrimmedUTF8(value.LabelKey, 1, 128) ||
			result.descriptors[value.Key].Key != "" || (value.Key == OtherSportDescriptorKey) != value.AllowsOther {
			return nil, ErrInvalidEventClassification
		}
		result.descriptors[value.Key] = value
	}
	if result.descriptors[OtherSportDescriptorKey].Key == "" {
		return nil, ErrInvalidEventClassification
	}
	return result, nil
}

func (s *StaticSportDescriptorLookup) ListSportDescriptors(_ context.Context) ([]SportDescriptor, error) {
	if s == nil {
		return nil, ErrPortNotConfigured
	}
	result := make([]SportDescriptor, 0, len(s.descriptors))
	for _, value := range s.descriptors {
		result = append(result, value)
	}
	sortSportDescriptors(result)
	return result, nil
}

func (s *StaticSportDescriptorLookup) ResolveSportDescriptor(_ context.Context, key string) (SportDescriptor, error) {
	if s == nil {
		return SportDescriptor{}, ErrPortNotConfigured
	}
	value, ok := s.descriptors[key]
	if !ok {
		return SportDescriptor{}, ErrInvalidEventClassification
	}
	return value, nil
}

// DefaultSportDescriptorLookup exposes the published Sportius catalogue,
// including its Other sport entry, so no host wiring is required for the
// classification boundary to be truthful.
func DefaultSportDescriptorLookup() *StaticSportDescriptorLookup {
	values := make([]SportDescriptor, len(sportius.SportCatalog))
	for index, value := range sportius.SportCatalog {
		values[index] = SportDescriptor{Key: string(value.ID), LabelKey: value.LabelKey, AllowsOther: value.ID == sportius.SportOther}
	}
	result, _ := NewStaticSportDescriptorLookup(values)
	return result
}

func sortSportDescriptors(values []SportDescriptor) {
	sort.Slice(values, func(i, j int) bool { return values[i].Key < values[j].Key })
}

var _ SportDescriptorLookup = (*StaticSportDescriptorLookup)(nil)
