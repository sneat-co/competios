package competios

import (
	"context"
	"sort"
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
func (c *Competition) recordOrganiserResult(
	commandID string,
	result OrganiserContestResult,
	now time.Time,
) (OrganiserResultOutcome, error) {
	const action = "record-organiser-result"
	payload := organiserResultCommandPayload(result)
	hash, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil {
		return OrganiserResultOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[OrganiserResultOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}

	if c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive && c.Status != CompetitionStatusCompleted {
		return OrganiserResultOutcome{}, ErrCompetitionNotLocked
	}
	if err := requireParticipantScheduled(c.ExecutionPolicy); err != nil {
		return OrganiserResultOutcome{}, err
	}
	if err := validateStageGraph(c.Format, c.Stages); err != nil {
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

	// Validate placements.
	if err := c.validateOrganiserPlacements(contest, result.Placements); err != nil {
		return OrganiserResultOutcome{}, err
	}

	ordered := orderedPlacements(result.Placements)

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

	outcome := OrganiserResultOutcome{
		AdvancedEntryIDs: syncedOutcome.AdvancedEntryIDs,
		CompetitionEnded: syncedOutcome.CompetitionEnded,
	}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return OrganiserResultOutcome{}, err
	}
	return outcome, nil
}

func (c *Competition) recordOrganiserResultAtVersion(
	commandID string,
	result OrganiserContestResult,
	expectedVersion int64,
	now time.Time,
) (OrganiserResultOutcome, error) {
	const action = "record-organiser-result"
	payload := organiserResultCommandPayload(result)
	_, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil {
		return OrganiserResultOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[OrganiserResultOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if expectedVersion < 1 || c.Version != expectedVersion {
		return OrganiserResultOutcome{}, ErrCompetitionStaleVersion
	}
	return c.recordOrganiserResult(commandID, result, now)
}

// validateOrganiserPlacements validates placements for an organiser-recorded
// result. Unlike the provider path, there is no ExecutionBinding to validate
// against — only the contest slots are checked.
func (c *Competition) validateOrganiserPlacements(contest *Contest, placements []Placement) error {
	if len(placements) != len(contest.Slots) || contest.AdvanceCount < 1 || contest.AdvanceCount > len(contest.Slots) {
		return ErrInvalidResult
	}
	expected := make(map[EntryID]struct{}, len(contest.Slots))
	for _, slot := range contest.Slots {
		if slot.EntryID == "" {
			return ErrContestNotReady
		}
		expected[slot.EntryID] = struct{}{}
	}
	for _, placement := range placements {
		if placement.EntryID == "" || placement.Rank < 1 || !validPlacementStatus(placement.Status) {
			return ErrInvalidResult
		}
		if _, exists := expected[placement.EntryID]; !exists {
			return ErrInvalidResult
		}
		delete(expected, placement.EntryID)
	}
	if len(expected) != 0 {
		return ErrInvalidResult
	}
	// Validate ranked status after ordering — winner slots must be PlacementStatusFinished.
	ordered := orderedPlacements(placements)
	for index, placement := range ordered {
		if index < contest.AdvanceCount && placement.Status != PlacementStatusFinished {
			return ErrInvalidResult
		}
	}
	return nil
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
	var outcome OrganiserResultOutcome
	_, err := s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.recordOrganiserResult(commandID, result, now)
		return updateErr
	})
	return outcome, err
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
	var outcome OrganiserResultOutcome
	_, err := s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.recordOrganiserResultAtVersion(commandID, result, expectedVersion, now)
		return updateErr
	})
	return outcome, err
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
	finalStage := c.Stages[len(c.Stages)-1]
	if len(finalStage.Contests) == 0 {
		return ""
	}
	final := finalStage.Contests[0] // final stage has exactly 1 contest
	if final.Status != ContestStatusCompleted {
		return ""
	}
	if final.EffectiveResultID == "" {
		return ""
	}
	qualifiers, ok := final.qualifiers()
	if !ok || len(qualifiers) == 0 {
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

	// Build a per-entry accumulator from completed contests.
	type accumulator struct {
		points int
		wins   int
		draws  int
		losses int
		played int
	}
	// h2h[a][b] = points a earned from direct match(es) vs b.
	byEntry := make(map[EntryID]*accumulator)
	h2h := make(map[EntryID]map[EntryID]int)

	for _, stage := range c.Stages {
		for i := range stage.Contests {
			contest := &stage.Contests[i]
			if contest.Status != ContestStatusCompleted || contest.EffectiveResultID == "" {
				continue
			}
			if len(contest.Slots) != 2 {
				// round-robin always has exactly 2 slots; skip malformed
				continue
			}
			if _, ok := contest.qualifiers(); !ok {
				continue
			}

			// Find the effective result.
			var eff *OrderedResult
			for j := range contest.Results {
				if contest.Results[j].ID == contest.EffectiveResultID {
					eff = &contest.Results[j]
					break
				}
			}
			if eff == nil || len(eff.Placements) != 2 {
				continue
			}

			ordered := orderedPlacements(eff.Placements)
			sideA := ordered[0].EntryID
			sideB := ordered[1].EntryID
			rankA := ordered[0].Rank
			rankB := ordered[1].Rank

			ensureEntry := func(id EntryID) {
				if byEntry[id] == nil {
					byEntry[id] = &accumulator{}
					h2h[id] = make(map[EntryID]int)
				}
			}
			ensureEntry(sideA)
			ensureEntry(sideB)

			accA, accB := byEntry[sideA], byEntry[sideB]
			accA.played++
			accB.played++

			if rankA < rankB {
				// sideA won
				accA.points += RoundRobinPointsWin
				accB.points += RoundRobinPointsLoss
				accA.wins++
				accB.losses++
				h2h[sideA][sideB] += RoundRobinPointsWin
				h2h[sideB][sideA] += RoundRobinPointsLoss
			} else if rankA > rankB {
				// sideB won
				accA.points += RoundRobinPointsLoss
				accB.points += RoundRobinPointsWin
				accA.losses++
				accB.wins++
				h2h[sideA][sideB] += RoundRobinPointsLoss
				h2h[sideB][sideA] += RoundRobinPointsWin
			} else {
				// draw
				accA.points += RoundRobinPointsDraw
				accB.points += RoundRobinPointsDraw
				accA.draws++
				accB.draws++
				h2h[sideA][sideB] += RoundRobinPointsDraw
				h2h[sideB][sideA] += RoundRobinPointsDraw
			}
		}
	}

	// Also register all enrolled entries even if they haven't played yet.
	for _, entry := range c.Entries {
		if byEntry[entry.ID] == nil {
			byEntry[entry.ID] = &accumulator{}
			h2h[entry.ID] = make(map[EntryID]int)
		}
	}

	// Collect entries and sort by (points DESC, then tie-break).
	rows := make([]RoundRobinRow, 0, len(byEntry))
	for entryID, acc := range byEntry {
		rows = append(rows, RoundRobinRow{
			EntryID: entryID,
			Points:  acc.points,
			Wins:    acc.wins,
			Draws:   acc.draws,
			Losses:  acc.losses,
			Played:  acc.played,
		})
	}

	// Sort: primary = points DESC, then tie-break (head-to-head, wins, entryID).
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Points != b.Points {
			return a.Points > b.Points
		}
		// Tie-break 1: head-to-head points between the tied pair.
		h2hA := h2h[a.EntryID][b.EntryID]
		h2hB := h2h[b.EntryID][a.EntryID]
		if h2hA != h2hB {
			return h2hA > h2hB
		}
		// Tie-break 2: total wins.
		if a.Wins != b.Wins {
			return a.Wins > b.Wins
		}
		// Tie-break 3: lexicographic EntryID (deterministic).
		return a.EntryID < b.EntryID
	})

	// Assign ranks. Entries that are equal on points, h2h, and wins share a
	// rank (the EntryID tiebreak produces a deterministic order within the
	// shared-rank group, but all share the same rank number).
	for i := range rows {
		if i == 0 {
			rows[0].Rank = 1
			continue
		}
		prev := rows[i-1]
		cur := rows[i]
		// Two entries share a rank only when points, h2h, AND wins are equal.
		h2hPrevCur := h2h[prev.EntryID][cur.EntryID]
		h2hCurPrev := h2h[cur.EntryID][prev.EntryID]
		sameH2H := h2hPrevCur == h2hCurPrev
		if prev.Points == cur.Points && sameH2H && prev.Wins == cur.Wins {
			rows[i].Rank = prev.Rank
		} else {
			rows[i].Rank = i + 1
		}
	}

	return RoundRobinStandings{Rows: rows}, nil
}
