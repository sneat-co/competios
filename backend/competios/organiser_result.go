package competios

import (
	"cmp"
	"context"
	"slices"
	"time"
)

// OrganiserResultID uniquely identifies an organiser-recorded result.
type OrganiserResultID string

// OrganiserContestResult is the immutable, organiser-authored result for one
// contest. It bypasses the provider-execution pipeline and is the primary
// result path for offline / participant-scheduled competitions where the
// organiser manually records what happened. Results are immutable once
// recorded; the only correction path is an adjudication (void/replay/forfeit).
type OrganiserContestResult struct {
	ID          OrganiserResultID `json:"id"`
	ContestID   ContestID         `json:"contestID"`
	ActorUserID string            `json:"actorUserID"`
	Placements  []Placement       `json:"placements"`
	RecordedAt  time.Time         `json:"recordedAt"`
}

// OrganiserResultOutcome is returned by recordOrganiserResult.
type OrganiserResultOutcome struct {
	Replayed         bool
	AdvancedEntryIDs []EntryID
	CompetitionEnded bool
}

// organiserResultCommandPayload is the stable hash input for idempotency.
type organiserResultCommandPayload struct {
	ID          OrganiserResultID `json:"id"`
	ContestID   ContestID         `json:"contestID"`
	ActorUserID string            `json:"actorUserID"`
	Placements  []Placement       `json:"placements"`
	RecordedAt  time.Time         `json:"recordedAt"`
}

// recordOrganiserResult records a match result authored directly by the
// organiser (offline / participant-scheduled path). It does NOT require an
// ExecutionBinding — that is the key difference from applyResult.
//
// Immutability: once a result is accepted, the contest transitions to
// ContestStatusCompleted. Any subsequent attempt to record on the same contest
// returns ErrResultAlreadyFinal. Corrections must go through adjudication
// (void/replay/forfeit).
func (c *Competition) recordOrganiserResult(commandID string, result OrganiserContestResult, now time.Time) (OrganiserResultOutcome, error) {
	return c.recordOrganiserResultAtVersion(commandID, result, unfenced, now)
}

func (c *Competition) recordOrganiserResultAtVersion(
	commandID string,
	result OrganiserContestResult,
	expectedVersion int64,
	now time.Time,
) (OrganiserResultOutcome, error) {
	const action = "record-organiser-result"
	payload := organiserResultCommandPayload(result)
	hash, outcome, replayed, err := startCommandAtVersion[OrganiserResultOutcome](c, commandID, action, payload, expectedVersion)
	if err != nil || replayed {
		return outcome, err
	}

	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive && c.Status != CompetitionStatusCompleted {
		return OrganiserResultOutcome{}, ErrCompetitionNotLocked
	}
	if err := requireParticipantScheduled(c.ExecutionPolicy); err != nil {
		return OrganiserResultOutcome{}, err
	}
	if result.ID == "" || result.ActorUserID == "" || result.RecordedAt.IsZero() || result.ContestID == "" {
		return OrganiserResultOutcome{}, ErrInvalidResult
	}

	contest := findContestInStages(c.Stages, result.ContestID)
	if contest == nil {
		return OrganiserResultOutcome{}, ErrContestNotFound
	}
	if contest.Status == ContestStatusCompleted {
		return OrganiserResultOutcome{}, ErrResultAlreadyFinal
	}
	if contest.Status == ContestStatusVoided {
		return OrganiserResultOutcome{}, ErrInvalidResult
	}
	if contest.Status != ContestStatusReady && contest.Status != ContestStatusStarted {
		return OrganiserResultOutcome{}, ErrContestNotStarted
	}
	if !contestSlotsResolved(contest) {
		return OrganiserResultOutcome{}, ErrContestNotReady
	}
	if contest.PendingExecution != nil || contest.PendingScheduling != nil {
		return OrganiserResultOutcome{}, ErrExternalOperationPending
	}

	// There is no ExecutionBinding to validate against: only the contest slots
	// are checked.
	ordered := orderedPlacements(result.Placements)
	if !validPlacementsForContest(contest, ordered) {
		return OrganiserResultOutcome{}, ErrInvalidResult
	}

	// Tie-crossing the cutoff is an error for the organiser path — the organiser
	// must break the tie before recording (or void and replay).
	if tieCrossesCutoff(ordered, contest.AdvanceCount) {
		return OrganiserResultOutcome{}, ErrQualificationTie
	}

	// Synthesise an OrderedResult so resolveContest can reuse existing logic.
	effectiveResultID := ResultID("organiser:" + string(result.ID))
	syncedOutcome, err := c.resolveContest(contest, effectiveResultID, ordered, now)
	if err != nil {
		return OrganiserResultOutcome{}, err
	}

	// Record the organiser result on the contest for auditability.
	contest.Results = append(contest.Results, OrderedResult{
		ID:          effectiveResultID,
		ContestID:   result.ContestID,
		Placements:  append([]Placement(nil), result.Placements...),
		SubmittedAt: result.RecordedAt,
		Outcome: SubmitResultOutcome{
			AdvancedEntryIDs: syncedOutcome.AdvancedEntryIDs,
			CompetitionEnded: syncedOutcome.CompetitionEnded,
		},
	})

	// Mark contest started if it was still in Ready state.
	if contest.StartedAt.IsZero() {
		contest.StartedAt = result.RecordedAt
	}

	outcome = OrganiserResultOutcome{
		AdvancedEntryIDs: syncedOutcome.AdvancedEntryIDs,
		CompetitionEnded: syncedOutcome.CompetitionEnded,
	}
	c.recordCommand(commandID, action, hash, outcome, now)
	return outcome, nil
}

// RecordOrganiserResult is the service-level method for the organiser result
// path. It validates the execution policy (participant-scheduled only) and
// delegates to the aggregate.
func (s *Service) RecordOrganiserResult(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	result OrganiserContestResult,
	now time.Time,
) (OrganiserResultOutcome, error) {
	return change(ctx, s.repository, competitionID, func(competition *Competition) (OrganiserResultOutcome, error) {
		return competition.recordOrganiserResult(commandID, result, now)
	})
}

// RecordOrganiserResultAtVersion fences an organiser-authored result against
// the exact desk snapshot used to construct its placements.
func (s *Service) RecordOrganiserResultAtVersion(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	expectedVersion int64,
	result OrganiserContestResult,
	now time.Time,
) (OrganiserResultOutcome, error) {
	return change(ctx, s.repository, competitionID, func(competition *Competition) (OrganiserResultOutcome, error) {
		return competition.recordOrganiserResultAtVersion(commandID, result, max(expectedVersion, 0), now)
	})
}

// KnockoutStandings represents the final knockout bracket results after the
// champion is determined.
type KnockoutStandings struct {
	// ChampionEntryID is the winner of the final contest.
	ChampionEntryID EntryID
	// Finalist is the runner-up (loser of the final, if known).
	FinalistEntryID EntryID
}

// RoundRobinRow is one entry's standing in a round-robin points table.
//
// Tie-break ladder (explicit, in order):
//  1. Head-to-head points among tied entries (most points in direct matches)
//  2. Total wins (most wins in all matches)
//  3. EntryID lexicographic order (deterministic, never shared)
type RoundRobinRow struct {
	EntryID EntryID
	// Rank is 1-indexed. Shared ranks are possible when head-to-head and wins
	// are identical across a group; the lexicographic tiebreak then resolves.
	Rank   int
	Points int // win=3, draw=1, loss=0
	Wins   int
	Draws  int
	Losses int
	Played int
}

// RoundRobinStandings holds an ordered points table.
type RoundRobinStandings struct {
	Rows []RoundRobinRow
}

// RoundRobinPoints defines the points awarded per result for the round-robin
// standing calculation.
//
// The schedule is: win = 3, draw = 1, loss = 0.
const (
	RoundRobinPointsWin  = 3
	RoundRobinPointsDraw = 1
	RoundRobinPointsLoss = 0
)

// KnockoutChampion derives the champion from the final contest of a knockout
// competition. Returns an empty EntryID when the competition is not yet
// complete or has no stages.
func (c *Competition) KnockoutChampion() EntryID {
	if c == nil || len(c.Stages) == 0 ||
		(c.Format.Kind != FormatKindFixedKnockout && c.Format.Kind != FormatKindByeCapableKnockoutV1) {
		return ""
	}
	finals := c.Stages[len(c.Stages)-1].Contests // the final stage has exactly 1 contest
	if len(finals) == 0 || finals[0].Status != ContestStatusCompleted {
		return ""
	}
	qualifiers := finals[0].qualifiers()
	if len(qualifiers) == 0 {
		return ""
	}
	return qualifiers[0]
}

// ComputeRoundRobinStandings computes the round-robin points table from the
// recorded contest results in the competition. Only completed contests
// contribute; contested/voided/pending contests are ignored.
//
// Tie-break ladder (explicit, documented, applied in order):
//  1. Head-to-head points among tied entries (only among the tied group)
//  2. Total wins in all matches
//  3. EntryID lexicographic order (deterministic, never shared)
func (c *Competition) ComputeRoundRobinStandings() (RoundRobinStandings, error) {
	if c == nil || c.Format.Kind != FormatKindRoundRobin {
		return RoundRobinStandings{}, ErrInvalidFormat
	}
	if len(c.Stages) == 0 {
		return RoundRobinStandings{Rows: []RoundRobinRow{}}, nil
	}

	byEntry := make(map[EntryID]*RoundRobinRow, len(c.Entries))
	rowOf := func(id EntryID) *RoundRobinRow {
		if byEntry[id] == nil {
			byEntry[id] = &RoundRobinRow{EntryID: id}
		}
		return byEntry[id]
	}
	// Entries that have not played yet have a row too.
	for _, entry := range c.Entries {
		rowOf(entry.ID)
	}

	type pair struct{ entryID, opponentID EntryID }
	direct := make(map[pair]int)
	for _, stage := range c.Stages {
		for _, contest := range stage.Contests {
			result := resultWithID(contest.Results, contest.EffectiveResultID)
			if contest.Status != ContestStatusCompleted || result == nil || len(result.Placements) != 2 {
				continue
			}
			ordered := orderedPlacements(result.Placements)
			first, second := rowOf(ordered[0].EntryID), rowOf(ordered[1].EntryID)
			firstPoints, secondPoints := RoundRobinPointsWin, RoundRobinPointsLoss
			if ordered[0].Rank == ordered[1].Rank {
				firstPoints, secondPoints = RoundRobinPointsDraw, RoundRobinPointsDraw
				first.Draws++
				second.Draws++
			} else {
				first.Wins++
				second.Losses++
			}
			first.Played++
			second.Played++
			first.Points += firstPoints
			second.Points += secondPoints
			direct[pair{first.EntryID, second.EntryID}] += firstPoints
			direct[pair{second.EntryID, first.EntryID}] += secondPoints
		}
	}

	// headToHead counts only the matches among the entries tied on points. A
	// comparison of pairs alone has no order when three entries beat each other
	// in a circle.
	headToHead := make(map[EntryID]int, len(byEntry))
	for match, points := range direct {
		if byEntry[match.entryID].Points == byEntry[match.opponentID].Points {
			headToHead[match.entryID] += points
		}
	}
	compare := func(left, right RoundRobinRow) int {
		return cmp.Or(
			cmp.Compare(right.Points, left.Points),
			cmp.Compare(headToHead[right.EntryID], headToHead[left.EntryID]),
			cmp.Compare(right.Wins, left.Wins),
		)
	}

	rows := make([]RoundRobinRow, 0, len(byEntry))
	for _, row := range byEntry {
		rows = append(rows, *row)
	}
	slices.SortFunc(rows, func(left, right RoundRobinRow) int {
		return cmp.Or(compare(left, right), cmp.Compare(left.EntryID, right.EntryID))
	})

	// Entries that only the EntryID tells apart share a rank.
	for i := range rows {
		rows[i].Rank = i + 1
		if i > 0 && compare(rows[i-1], rows[i]) == 0 {
			rows[i].Rank = rows[i-1].Rank
		}
	}
	return RoundRobinStandings{Rows: rows}, nil
}
