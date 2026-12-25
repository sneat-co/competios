package api4competiosapp

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func mapPublicTournamentPage(value competios.TournamentWorkspace, eventCanonicalPath string) (api4competios.TournamentDetailDTO, error) {
	mapped, err := mapPublicTournament(value, eventCanonicalPath)
	if err != nil {
		return api4competios.TournamentDetailDTO{}, err
	}
	matches, standings, champion, err := mapPublicTournamentProgression(value.Competition)
	return api4competios.TournamentDetailDTO{EventCanonicalPath: eventCanonicalPath, Tournament: mapped,
		Matches: matches, Standings: standings, Champion: champion}, err
}

func mapPublicTournamentProgression(competition *competios.Competition) ([]api4competios.TournamentMatchDTO, []api4competios.TournamentStandingDTO, string, error) {
	if competition == nil {
		return nil, nil, "", api4competios.ErrInvalid
	}
	known := true
	labels := make(map[competios.EntryID]string, len(competition.Entries))
	for index, entry := range competition.Entries {
		label := fmt.Sprintf("Contestant %d", index+1)
		if entry.PublicDisplayName && strings.TrimSpace(entry.DisplayName) != "" {
			label = strings.TrimSpace(entry.DisplayName)
		}
		labels[entry.ID] = label
	}
	// Every contest, standing and champion must name an Entry of this
	// Competition. One that does not makes the whole page invalid.
	labelOf := func(id competios.EntryID) string {
		label, exists := labels[id]
		known = known && exists
		return label
	}
	matches := make([]api4competios.TournamentMatchDTO, 0)
	for _, stage := range competition.Stages {
		roundName := strings.TrimSpace(stage.Name)
		if roundName == "" {
			roundName = fmt.Sprintf("Round %d", stage.Index+1)
		}
		for _, contest := range stage.Contests {
			placements, exists := publicEffectivePlacements(contest)
			known = known && exists
			byEntry := make(map[competios.EntryID]competios.Placement, len(placements))
			advanced := make(map[competios.EntryID]bool, len(placements))
			for index, placement := range placements {
				labelOf(placement.EntryID)
				byEntry[placement.EntryID] = placement
				advanced[placement.EntryID] = index < contest.AdvanceCount
			}
			participants := make([]api4competios.TournamentMatchParticipantDTO, len(contest.Slots))
			for index, slot := range contest.Slots {
				if slot.EntryID == "" {
					participants[index] = api4competios.TournamentMatchParticipantDTO{DisplayName: "TBD"}
					continue
				}
				participant := api4competios.TournamentMatchParticipantDTO{DisplayName: labelOf(slot.EntryID)}
				if placement, decided := byEntry[slot.EntryID]; decided {
					participant.Rank = placement.Rank
					participant.Result = string(placement.Status)
					decision := advanced[slot.EntryID]
					participant.Advanced = &decision
				}
				participants[index] = participant
			}
			matches = append(matches, api4competios.TournamentMatchDTO{Round: stage.Index + 1, RoundName: roundName, Position: contest.Index + 1, Status: string(contest.Status), SchedulingStatus: string(contest.Scheduling.Status), ScheduledAt: formatTime(contest.Scheduling.ConfirmedStartAt), Participants: participants})
		}
	}

	standings := []api4competios.TournamentStandingDTO(nil)
	if competition.Format.Kind == competios.FormatKindRoundRobin {
		computed, err := competition.ComputeRoundRobinStandings()
		known = known && err == nil
		standings = make([]api4competios.TournamentStandingDTO, len(computed.Rows))
		for index, row := range computed.Rows {
			standings[index] = api4competios.TournamentStandingDTO{Rank: row.Rank, DisplayName: labelOf(row.EntryID), Played: row.Played, Wins: row.Wins, Draws: row.Draws, Losses: row.Losses, Points: row.Points}
		}
	}
	champion := ""
	if championID := championOf(competition); championID != "" {
		champion = labelOf(championID)
	}
	if !known {
		return nil, nil, "", api4competios.ErrInvalid
	}
	return matches, standings, champion, nil
}

// championOf names the one Entry that won a completed Competition. A shared
// first place in a round robin is not a champion.
func championOf(competition *competios.Competition) competios.EntryID {
	if competition.Format.Kind != competios.FormatKindRoundRobin {
		return competition.KnockoutChampion()
	}
	standings, err := competition.ComputeRoundRobinStandings()
	if err != nil || competition.Status != competios.CompetitionStatusCompleted || len(standings.Rows) == 0 ||
		len(standings.Rows) > 1 && standings.Rows[1].Rank == 1 {
		return ""
	}
	return standings.Rows[0].EntryID
}

// publicEffectivePlacements returns the placements that count for a contest. It
// reports false when the contest names an effective result that it does not
// hold.
func publicEffectivePlacements(contest competios.Contest) ([]competios.Placement, bool) {
	if contest.EffectiveResultID == "" {
		return nil, true
	}
	for _, result := range contest.Results {
		if result.ID == contest.EffectiveResultID {
			return orderedPublicPlacements(result.Placements), true
		}
	}
	for _, adjudication := range contest.Adjudications {
		if adjudication.EffectiveResultID == contest.EffectiveResultID {
			return orderedPublicPlacements(adjudication.Placements), true
		}
	}
	return nil, false
}

func orderedPublicPlacements(values []competios.Placement) []competios.Placement {
	result := append([]competios.Placement(nil), values...)
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Rank != result[j].Rank {
			return result[i].Rank < result[j].Rank
		}
		return result[i].EntryID < result[j].EntryID
	})
	return result
}

// mapPublicEvent projects the anonymous Event page. It exposes the Event slug
// and canonical path but no opaque Event, Tournament or Competition identity,
// and the Event carries no aggregate price.
func mapPublicEvent(value competios.EventWorkspace) (api4competios.EventDTO, error) {
	event := value.Event
	if competios.ValidateEvent(&event) != nil {
		return api4competios.EventDTO{}, api4competios.ErrInvalid
	}
	tournaments, err := mapEach(value.Tournaments, func(tournament competios.TournamentWorkspace) (api4competios.TournamentDTO, error) {
		return mapPublicTournament(tournament, event.CanonicalPath())
	})
	if err != nil {
		return api4competios.EventDTO{}, err
	}
	result := api4competios.EventDTO{Slug: event.Slug, CanonicalPath: event.CanonicalPath(), Name: event.Name,
		Description: event.Description, Kind: string(event.Classification.Kind),
		Tags: append([]string(nil), event.Classification.Tags...), Status: string(event.Lifecycle),
		Version: event.Version, Tournaments: tournaments}
	if event.Classification.Sport != nil {
		result.Sport = event.Classification.Sport.Descriptor.Key
		result.OtherSport = event.Classification.Sport.OtherName
	}
	return result, nil
}

func mapPublicTournament(value competios.TournamentWorkspace, eventCanonicalPath string) (api4competios.TournamentDTO, error) {
	tournament, competition := value.Tournament, value.Competition
	if competios.ValidateTournament(&tournament) != nil || competition == nil ||
		competition.ID != tournament.CompetitionID || competition.OwnerSpaceID != tournament.OwnerSpaceID {
		return api4competios.TournamentDTO{}, api4competios.ErrInvalid
	}
	canonicalPath := tournament.CanonicalPathUnder(eventCanonicalPath)
	if canonicalPath == "" {
		return api4competios.TournamentDTO{}, api4competios.ErrInvalid
	}
	// The Tournament's own participant kind and its Competition's must agree;
	// the wrapper is not a second authority for the Entry kind.
	if competitionKind, err := mapContractParticipantKind(competition.ParticipantKind); err != nil || competitionKind != tournament.ParticipantKind {
		return api4competios.TournamentDTO{}, api4competios.ErrInvalid
	}
	format, err := mapPublicFormat(competition.Format.Kind)
	if err != nil {
		return api4competios.TournamentDTO{}, err
	}
	capacity := 0
	if competition.Format.Kind != competios.FormatKindRoundRobin {
		capacity, _ = competition.Format.RequiredEntries()
	}
	return api4competios.TournamentDTO{Slug: tournament.Slug,
		CanonicalPath: canonicalPath, Name: tournament.Name,
		Description: tournament.Description, ActivityKey: tournament.ActivityKey,
		EntryKind: string(tournament.ParticipantKind), Format: format, Capacity: capacity,
		Admission: string(competition.EnrollmentPolicy), Lifecycle: string(tournament.Lifecycle),
		Status: string(competition.Status), Version: tournament.Version, CompetitionVersion: competition.Version,
		EnrolledCount: len(competition.Entries), WaitlistedCount: len(competition.Waitlist),
		Price: mapParticipationPrice(tournament)}, nil
}

// mapParticipationPrice carries the exact server-authored offer, including its
// checksum, so a later attempt can be matched against the offer the participant
// saw. Nothing here is recomputed from a submitted value.
func mapParticipationPrice(tournament competios.Tournament) api4competios.ParticipationPriceDTO {
	return api4competios.ParticipationPriceDTO{OfferID: string(tournament.Price.OfferID),
		OfferVersion: tournament.Price.OfferVersion, AmountMinor: tournament.Price.AmountMinor,
		Currency: tournament.Price.Currency, ChargeBasis: string(tournament.Price.ChargeBasis),
		OfferChecksum: string(tournament.Price.OfferChecksum), FulfilmentMode: string(tournament.FulfilmentMode)}
}

func mapContractParticipantKind(kind competios.ParticipantKind) (contract4competios.ParticipantKind, error) {
	switch kind {
	case competios.ParticipantKindPerson:
		return contract4competios.ParticipantIndividual, nil
	case competios.ParticipantKindPair:
		return contract4competios.ParticipantPair, nil
	case competios.ParticipantKindTeam:
		return contract4competios.ParticipantTeam, nil
	default:
		return "", api4competios.ErrInvalid
	}
}

func mapPublicFormat(kind competios.FormatKind) (string, error) {
	switch kind {
	case competios.FormatKindFixedKnockout, competios.FormatKindByeCapableKnockoutV1:
		return "single-elimination", nil
	case competios.FormatKindRoundRobin:
		return "round-robin", nil
	default:
		return "", api4competios.ErrInvalid
	}
}

// mapManageEvent adds exactly the identities an organiser command requires:
// the owning Space, the Event ID, its primary Tournament and each Tournament's
// own ID and mapped Competition ID.
func mapManageEvent(value competios.EventWorkspace) (api4competios.EventManageDTO, error) {
	public, err := mapPublicEvent(value)
	if err != nil {
		return api4competios.EventManageDTO{}, err
	}
	tournaments, err := mapEach(value.Tournaments, mapManageTournament)
	return api4competios.EventManageDTO{Slug: public.Slug, CanonicalPath: public.CanonicalPath, Name: public.Name,
		Description: public.Description, Kind: public.Kind, Sport: public.Sport, OtherSport: public.OtherSport,
		Tags: append([]string(nil), public.Tags...), Status: public.Status, Version: public.Version,
		SpaceID: string(value.Event.OwnerSpaceID), EventID: string(value.Event.ID),
		PrimaryTournamentID: string(value.Event.PrimaryTournamentID),
		Tournaments:         tournaments}, err
}

func mapManageTournament(value competios.TournamentWorkspace) (api4competios.TournamentManageDTO, error) {
	mapped, err := mapPublicTournament(value, value.EventCanonicalPath)
	if err != nil {
		return api4competios.TournamentManageDTO{}, err
	}
	competition := value.Competition
	manage := api4competios.TournamentManageDTO{TournamentDTO: mapped, Champion: organiserChampion(competition),
		TournamentID: string(value.Tournament.ID), CompetitionID: string(competition.ID),
		Entries: mapDeskEntries(competition.Entries), Waitlist: mapDeskEntries(competition.Waitlist)}
	for _, stage := range competition.Stages {
		for _, contest := range stage.Contests {
			entryIDs := make([]string, 0, len(contest.Slots))
			for _, slot := range contest.Slots {
				if slot.EntryID != "" {
					entryIDs = append(entryIDs, string(slot.EntryID))
				}
			}
			manage.Contests = append(manage.Contests, api4competios.ContestDeskDTO{ContestID: string(contest.ID),
				Revision: contest.Revision, Round: contest.StageIndex + 1, Position: contest.Index + 1,
				Status: string(contest.Status), SchedulingStatus: string(contest.Scheduling.Status),
				EntryIDs: entryIDs, ScheduledAt: formatTime(contest.Scheduling.ConfirmedStartAt)})
		}
	}
	return manage, nil
}

func organiserChampion(competition *competios.Competition) string {
	championID := championOf(competition)
	for _, entry := range competition.Entries {
		if entry.ID == championID {
			return entry.DisplayName
		}
	}
	return ""
}

func mapDeskEntries(values []competios.Entry) []api4competios.EntryDeskDTO {
	result := make([]api4competios.EntryDeskDTO, len(values))
	for index, value := range values {
		result[index] = api4competios.EntryDeskDTO{EntryID: string(value.ID), DisplayName: value.DisplayName,
			PublicDisplayName: value.PublicDisplayName}
	}
	return result
}

func mapEventMutation(outcome competios.EventMutationOutcome) (api4competios.EventMutationDTO, error) {
	projection, err := mapManageEvent(outcome.Workspace)
	return api4competios.EventMutationDTO{EventManageDTO: projection, Replayed: outcome.Replayed}, err
}

func mapTournamentMutation(outcome competios.TournamentMutationOutcome) (api4competios.TournamentMutationDTO, error) {
	projection, err := mapManageTournament(outcome.Workspace)
	return api4competios.TournamentMutationDTO{TournamentManageDTO: projection, Replayed: outcome.Replayed}, err
}

// mapEach maps every value, or answers with the error of the first that has no
// wire form.
func mapEach[Value, DTO any](values []Value, mapped func(Value) (DTO, error)) ([]DTO, error) {
	result := make([]DTO, len(values))
	for index, value := range values {
		var err error
		if result[index], err = mapped(value); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// formatTime is the wire form of an instant, and empty when it is not known.
func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
