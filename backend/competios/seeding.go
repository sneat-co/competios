package competios

import (
	"math/rand"
	"sort"
)

type SeedPolicy string

const (
	SeedPolicyRandom SeedPolicy = "random"
	SeedPolicyRanked SeedPolicy = "ranked"
	SeedPolicyAdmin  SeedPolicy = "admin"
)

type SeedInput struct {
	Policy            SeedPolicy `json:"policy"`
	RandomSeed        int64      `json:"randomSeed,omitempty"`
	AdminOrder        []EntryID  `json:"adminOrder,omitempty"`
	RankingSnapshotID string     `json:"rankingSnapshotID,omitempty"`
	ActorUserID       string     `json:"actorUserID"`
	// ExpectedCompetitionVersion is set only by protected organiser commands.
	// Ordinary domain callers retain the released unfenced form by leaving it
	// zero.
	ExpectedCompetitionVersion int64 `json:"expectedCompetitionVersion,omitempty"`
}

func seedEntries(entries []Entry, input SeedInput) ([]EntryID, error) {
	if input.ActorUserID == "" {
		return nil, ErrInvalidSeeding
	}
	switch input.Policy {
	case SeedPolicyRandom:
		placements := entryIDs(entries)
		random := rand.New(rand.NewSource(input.RandomSeed))
		random.Shuffle(len(placements), func(i, j int) {
			placements[i], placements[j] = placements[j], placements[i]
		})
		return placements, nil
	case SeedPolicyRanked:
		if input.RankingSnapshotID == "" {
			return nil, ErrInvalidSeeding
		}
		ranked := append([]Entry(nil), entries...)
		for _, entry := range ranked {
			if entry.SeedRank < 1 {
				return nil, ErrInvalidSeeding
			}
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].SeedRank == ranked[j].SeedRank {
				return ranked[i].ID < ranked[j].ID
			}
			return ranked[i].SeedRank < ranked[j].SeedRank
		})
		for i := 1; i < len(ranked); i++ {
			if ranked[i-1].SeedRank == ranked[i].SeedRank {
				return nil, ErrInvalidSeeding
			}
		}
		seedPositions := standardBracketSeedPositions(len(ranked))
		placements := make([]EntryID, len(ranked))
		for slot, seedNumber := range seedPositions {
			placements[slot] = ranked[seedNumber-1].ID
		}
		return placements, nil
	case SeedPolicyAdmin:
		if !sameEntrySet(entries, input.AdminOrder) {
			return nil, ErrInvalidSeeding
		}
		return append([]EntryID(nil), input.AdminOrder...), nil
	default:
		return nil, ErrInvalidSeeding
	}
}

// seedFormatEntries preserves the released exact-format seed placement while
// placing an explicitly bye-capable field into its configured full bracket.
// Empty positions are structural capacity only; they never become entries.
func seedFormatEntries(format Format, entries []Entry, input SeedInput) ([]EntryID, error) {
	if format.Kind == FormatKindRoundRobin {
		// Round-robin scheduling order is determined solely by the seed policy.
		// The organiser's enrollment order (admin policy) or a random draw are
		// both supported; ranked seeding is also valid when ranks are set.
		// No bracket-position mapping is required.
		return seedEntries(entries, input)
	}
	if format.Kind != FormatKindByeCapableKnockoutV1 {
		return seedEntries(entries, input)
	}
	capacity, err := format.RequiredEntries()
	if err != nil || len(entries) < 2 || len(entries) > capacity {
		return nil, ErrInvalidSeeding
	}
	ordered, err := seedOrder(entries, input)
	if err != nil {
		return nil, err
	}
	positions := standardBracketSeedPositions(capacity)
	placements := make([]EntryID, capacity)
	for seedIndex, entryID := range ordered {
		placementsIndex := indexOfSeed(positions, seedIndex+1)
		if placementsIndex < 0 {
			return nil, ErrInvalidSeeding
		}
		placements[placementsIndex] = entryID
	}
	return placements, nil
}

func seedOrder(entries []Entry, input SeedInput) ([]EntryID, error) {
	if input.ActorUserID == "" {
		return nil, ErrInvalidSeeding
	}
	switch input.Policy {
	case SeedPolicyRandom:
		ordered := entryIDs(entries)
		random := rand.New(rand.NewSource(input.RandomSeed))
		random.Shuffle(len(ordered), func(i, j int) { ordered[i], ordered[j] = ordered[j], ordered[i] })
		return ordered, nil
	case SeedPolicyRanked:
		if input.RankingSnapshotID == "" {
			return nil, ErrInvalidSeeding
		}
		ranked := append([]Entry(nil), entries...)
		for _, entry := range ranked {
			if entry.SeedRank < 1 {
				return nil, ErrInvalidSeeding
			}
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].SeedRank == ranked[j].SeedRank {
				return ranked[i].ID < ranked[j].ID
			}
			return ranked[i].SeedRank < ranked[j].SeedRank
		})
		for i := 1; i < len(ranked); i++ {
			if ranked[i-1].SeedRank == ranked[i].SeedRank {
				return nil, ErrInvalidSeeding
			}
		}
		return entryIDs(ranked), nil
	case SeedPolicyAdmin:
		if !sameEntrySet(entries, input.AdminOrder) {
			return nil, ErrInvalidSeeding
		}
		return append([]EntryID(nil), input.AdminOrder...), nil
	default:
		return nil, ErrInvalidSeeding
	}
}

func indexOfSeed(positions []int, seed int) int {
	for index, position := range positions {
		if position == seed {
			return index
		}
	}
	return -1
}

func standardBracketSeedPositions(size int) []int {
	positions := []int{1, 2}
	for len(positions) < size {
		nextSize := len(positions) * 2
		next := make([]int, 0, nextSize)
		for _, position := range positions {
			next = append(next, position, nextSize+1-position)
		}
		positions = next
	}
	return positions
}

func entryIDs(entries []Entry) []EntryID {
	ids := make([]EntryID, len(entries))
	for i := range entries {
		ids[i] = entries[i].ID
	}
	return ids
}

func sameEntrySet(entries []Entry, ids []EntryID) bool {
	if len(entries) != len(ids) {
		return false
	}
	expected := make(map[EntryID]struct{}, len(entries))
	for _, entry := range entries {
		expected[entry.ID] = struct{}{}
	}
	for _, id := range ids {
		if id == "" {
			return false
		}
		if _, exists := expected[id]; !exists {
			return false
		}
		delete(expected, id)
	}
	return len(expected) == 0
}
