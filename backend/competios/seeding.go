package competios

import (
	"cmp"
	"math/rand"
	"slices"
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

// seedEntries places the entries of a format without byes. A ranked field is
// spread over the bracket so that the best seeds meet last.
func seedEntries(entries []Entry, input SeedInput) ([]EntryID, error) {
	ordered, err := seedOrder(entries, input)
	if err != nil || input.Policy != SeedPolicyRanked {
		return ordered, err
	}
	positions := standardBracketSeedPositions(len(ordered))
	if len(positions) != len(ordered) {
		return nil, ErrInvalidSeeding
	}
	placements := make([]EntryID, len(ordered))
	for slot, seedNumber := range positions {
		placements[slot] = ordered[seedNumber-1]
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
		slices.SortFunc(ranked, func(left, right Entry) int { return cmp.Compare(left.SeedRank, right.SeedRank) })
		for i, entry := range ranked {
			if entry.SeedRank < 1 || i > 0 && ranked[i-1].SeedRank == entry.SeedRank {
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

// seedFormatEntries preserves the released exact-format seed placement while
// placing an explicitly bye-capable field into its configured full bracket.
// Empty positions are structural capacity only; they never become entries.
func seedFormatEntries(format Format, entries []Entry, input SeedInput) ([]EntryID, error) {
	if format.Kind == FormatKindRoundRobin && len(standardBracketSeedPositions(len(entries))) != len(entries) {
		// A field that fits no bracket plays in the order of its seeds. Other
		// fields keep the bracket order that is stored with released locks.
		return seedOrder(entries, input)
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
		placements[slices.Index(positions, seedIndex+1)] = entryID
	}
	return placements, nil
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
