package competios

import "slices"

type EntryBracketPositionKind string

const (
	EntryBracketPositionBye        EntryBracketPositionKind = "bye"
	EntryBracketPositionPairing    EntryBracketPositionKind = "pairing"
	EntryBracketPositionEliminated EntryBracketPositionKind = "eliminated"
	EntryBracketPositionChampion   EntryBracketPositionKind = "champion"
	EntryBracketPositionVoided     EntryBracketPositionKind = "voided"
)

// EntryBracketPosition is a Competios-internal read of an entrant's highest
// reached bracket position. Contest and game identifiers remain domain data;
// callers must turn them into an opaque navigation reference before projection.
type EntryBracketPosition struct {
	Kind    EntryBracketPositionKind
	Contest Contest
}

// CurrentEntryBracketPosition derives current state from the highest stage in
// which the entry appears. This prevents an unresolved explicit bye from being
// mistaken for its downstream pending pairing and prevents historical bye
// evidence from resurfacing after later play.
func (c *Competition) CurrentEntryBracketPosition(entryID EntryID) (*EntryBracketPosition, error) {
	c, err := CloneCompetition(c)
	if err != nil || entryID == "" || c.Validate() != nil {
		return nil, ErrInvalidCompetition
	}
	var highest *Contest
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := &c.Stages[stageIndex].Contests[contestIndex]
			if !contestHasEntry(contest, entryID) {
				continue
			}
			if highest == nil || contest.StageIndex > highest.StageIndex {
				highest = contest
			}
		}
	}
	if highest == nil {
		return nil, nil
	}
	position := &EntryBracketPosition{Kind: EntryBracketPositionPairing, Contest: *highest}
	switch highest.Status {
	case ContestStatusCompleted:
		// The qualifier of a contest before the final already appears in a
		// higher stage, so only a champion qualifies here.
		position.Kind = EntryBracketPositionEliminated
		if slices.Contains(highest.qualifiers(), entryID) {
			position.Kind = EntryBracketPositionChampion
		}
	case ContestStatusVoided:
		position.Kind = EntryBracketPositionVoided
	case ContestStatusPending:
		if c.unresolvedByeAt(entryID, highest.ID) {
			position.Kind = EntryBracketPositionBye
		}
	}
	return position, nil
}

func (c *Competition) unresolvedByeAt(entryID EntryID, contestID ContestID) bool {
	for _, bye := range c.ByeAdvances() {
		if bye.EntryID == entryID && bye.DestinationContestID == contestID {
			return true
		}
	}
	return false
}
