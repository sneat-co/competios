package competios

import "encoding/json"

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
	if c == nil || entryID == "" || c.Validate() != nil {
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
	copy, err := cloneBracketPositionContest(*highest)
	if err != nil {
		return nil, err
	}
	switch highest.Status {
	case ContestStatusCompleted:
		qualifiers, ok := highest.qualifiers()
		if !ok {
			return nil, ErrInvalidCompetition
		}
		for _, qualifier := range qualifiers {
			if qualifier == entryID {
				if len(highest.Destinations) == 0 {
					return &EntryBracketPosition{Kind: EntryBracketPositionChampion, Contest: copy}, nil
				}
				// A validated completed non-final contest must already have
				// placed its qualifier in a higher-stage destination.
				return nil, ErrInvalidCompetition
			}
		}
		return &EntryBracketPosition{Kind: EntryBracketPositionEliminated, Contest: copy}, nil
	case ContestStatusVoided:
		return &EntryBracketPosition{Kind: EntryBracketPositionVoided, Contest: copy}, nil
	case ContestStatusPending:
		if c.unresolvedByeAt(entryID, highest.ID) {
			return &EntryBracketPosition{Kind: EntryBracketPositionBye, Contest: copy}, nil
		}
	}
	return &EntryBracketPosition{Kind: EntryBracketPositionPairing, Contest: copy}, nil
}

func (c *Competition) unresolvedByeAt(entryID EntryID, contestID ContestID) bool {
	for _, bye := range c.ByeAdvances() {
		if bye.EntryID == entryID && bye.DestinationContestID == contestID {
			return true
		}
	}
	return false
}

func cloneBracketPositionContest(value Contest) (Contest, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return Contest{}, err
	}
	var clone Contest
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return Contest{}, err
	}
	return clone, nil
}
