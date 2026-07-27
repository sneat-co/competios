package matchups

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
