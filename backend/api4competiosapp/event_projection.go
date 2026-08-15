package api4competiosapp

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

func mapPublicTournamentProgression(competition *competios.Competition) ([]api4competios.TournamentMatchDTO, []api4competios.TournamentStandingDTO, string, error) {
	if competition == nil {
		return nil, nil, "", api4competios.ErrInvalid
	}
	labels := make(map[competios.EntryID]string, len(competition.Entries))
	for index, entry := range competition.Entries {
		label := fmt.Sprintf("Contestant %d", index+1)
		if entry.PublicDisplayName && strings.TrimSpace(entry.DisplayName) != "" {
			label = strings.TrimSpace(entry.DisplayName)
		}
		labels[entry.ID] = label
	}
	matches := make([]api4competios.TournamentMatchDTO, 0)
	for _, stage := range competition.Stages {
		roundName := strings.TrimSpace(stage.Name)
		if roundName == "" {
			roundName = fmt.Sprintf("Round %d", stage.Index+1)
		}
		for _, contest := range stage.Contests {
			placements, err := publicEffectivePlacements(contest)
			if err != nil {
				return nil, nil, "", err
			}
			byEntry := make(map[competios.EntryID]competios.Placement, len(placements))
			advanced := make(map[competios.EntryID]bool, len(placements))
			for index, placement := range placements {
				if _, ok := labels[placement.EntryID]; !ok {
					return nil, nil, "", api4competios.ErrInvalid
				}
				byEntry[placement.EntryID] = placement
				advanced[placement.EntryID] = index < contest.AdvanceCount
			}
			participants := make([]api4competios.TournamentMatchParticipantDTO, len(contest.Slots))
			for index, slot := range contest.Slots {
				if slot.EntryID == "" {
					participants[index] = api4competios.TournamentMatchParticipantDTO{DisplayName: "TBD"}
					continue
				}
				label, ok := labels[slot.EntryID]
				if !ok {
					return nil, nil, "", api4competios.ErrInvalid
				}
				participant := api4competios.TournamentMatchParticipantDTO{DisplayName: label}
				if placement, decided := byEntry[slot.EntryID]; decided {
					participant.Rank = placement.Rank
					participant.Result = string(placement.Status)
					decision := advanced[slot.EntryID]
					participant.Advanced = &decision
				}
				participants[index] = participant
			}
			scheduledAt := ""
			if !contest.Scheduling.ConfirmedStartAt.IsZero() {
				scheduledAt = contest.Scheduling.ConfirmedStartAt.UTC().Format("2006-01-02T15:04:05Z07:00")
			}
			matches = append(matches, api4competios.TournamentMatchDTO{Round: stage.Index + 1, RoundName: roundName, Position: contest.Index + 1, Status: string(contest.Status), SchedulingStatus: string(contest.Scheduling.Status), ScheduledAt: scheduledAt, Participants: participants})
		}
	}

	standings := []api4competios.TournamentStandingDTO(nil)
	champion := ""
	if competition.Format.Kind == competios.FormatKindRoundRobin {
		computed, err := competition.ComputeRoundRobinStandings()
		if err != nil {
			return nil, nil, "", api4competios.ErrInvalid
		}
		standings = make([]api4competios.TournamentStandingDTO, len(computed.Rows))
		for index, row := range computed.Rows {
			label, ok := labels[row.EntryID]
			if !ok {
				return nil, nil, "", api4competios.ErrInvalid
			}
			standings[index] = api4competios.TournamentStandingDTO{Rank: row.Rank, DisplayName: label, Played: row.Played, Wins: row.Wins, Draws: row.Draws, Losses: row.Losses, Points: row.Points}
		}
		if competition.Status == competios.CompetitionStatusCompleted && len(standings) > 0 && (len(standings) == 1 || standings[1].Rank != 1) {
			champion = standings[0].DisplayName
		}
	} else if championID := competition.KnockoutChampion(); championID != "" {
		var ok bool
		champion, ok = labels[championID]
		if !ok {
			return nil, nil, "", api4competios.ErrInvalid
		}
	}
	return matches, standings, champion, nil
}

func publicEffectivePlacements(contest competios.Contest) ([]competios.Placement, error) {
	if contest.EffectiveResultID == "" {
		return nil, nil
	}
	for _, result := range contest.Results {
		if result.ID == contest.EffectiveResultID {
			return orderedPublicPlacements(result.Placements), nil
		}
	}
	for _, adjudication := range contest.Adjudications {
		if adjudication.EffectiveResultID == contest.EffectiveResultID {
			return orderedPublicPlacements(adjudication.Placements), nil
		}
	}
	return nil, api4competios.ErrInvalid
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
	result := api4competios.EventDTO{Slug: event.Slug, CanonicalPath: event.CanonicalPath(), Name: event.Name,
		Description: event.Description, Kind: string(event.Classification.Kind),
		Tags: append([]string(nil), event.Classification.Tags...), Status: string(event.Lifecycle),
		Version: event.Version, Tournaments: make([]api4competios.TournamentDTO, len(value.Tournaments))}
	if event.Classification.Sport != nil {
		result.Sport = event.Classification.Sport.Descriptor.Key
		result.OtherSport = event.Classification.Sport.OtherName
	}
	for index, tournament := range value.Tournaments {
		mapped, err := mapPublicTournament(tournament, result.CanonicalPath)
		if err != nil {
			return api4competios.EventDTO{}, err
		}
		result.Tournaments[index] = mapped
	}
	return result, nil
}

func mapPublicTournament(value competios.TournamentWorkspace, eventCanonicalPath string) (api4competios.TournamentDTO, error) {
	tournament, competition := value.Tournament, value.Competition
	if competios.ValidateTournament(&tournament) != nil || competition == nil ||
		competition.ID != tournament.CompetitionID || competition.OwnerSpaceID != tournament.OwnerSpaceID {
		return api4competios.TournamentDTO{}, api4competios.ErrInvalid
	}
	if !strings.HasPrefix(eventCanonicalPath, "/events/") {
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
		CanonicalPath: eventCanonicalPath + "/tournaments/" + tournament.Slug, Name: tournament.Name,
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
	result := api4competios.EventManageDTO{Slug: public.Slug, CanonicalPath: public.CanonicalPath, Name: public.Name,
		Description: public.Description, Kind: public.Kind, Sport: public.Sport, OtherSport: public.OtherSport,
		Tags: append([]string(nil), public.Tags...), Status: public.Status, Version: public.Version,
		SpaceID: string(value.Event.OwnerSpaceID), EventID: string(value.Event.ID),
		PrimaryTournamentID: string(value.Event.PrimaryTournamentID),
		Tournaments:         make([]api4competios.TournamentManageDTO, len(value.Tournaments))}
	for index, tournament := range value.Tournaments {
		manage, mapErr := mapManageTournament(tournament)
		if mapErr != nil {
			return api4competios.EventManageDTO{}, mapErr
		}
		result.Tournaments[index] = manage
	}
	return result, nil
}

func mapManageTournament(value competios.TournamentWorkspace) (api4competios.TournamentManageDTO, error) {
	eventCanonicalPath := "/events/" + value.EventSlug
	mapped, err := mapPublicTournament(value, eventCanonicalPath)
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
			scheduledAt := ""
			if !contest.Scheduling.ConfirmedStartAt.IsZero() {
				scheduledAt = contest.Scheduling.ConfirmedStartAt.UTC().Format("2006-01-02T15:04:05Z07:00")
			}
			manage.Contests = append(manage.Contests, api4competios.ContestDeskDTO{ContestID: string(contest.ID),
				Revision: contest.Revision, Round: contest.StageIndex + 1, Position: contest.Index + 1,
				Status: string(contest.Status), SchedulingStatus: string(contest.Scheduling.Status),
				EntryIDs: entryIDs, ScheduledAt: scheduledAt})
		}
	}
	return manage, nil
}

func organiserChampion(competition *competios.Competition) string {
	if competition == nil {
		return ""
	}
	championID := competition.KnockoutChampion()
	if championID == "" && competition.Format.Kind == competios.FormatKindRoundRobin && competition.Status == competios.CompetitionStatusCompleted {
		if standings, err := competition.ComputeRoundRobinStandings(); err == nil && len(standings.Rows) > 0 && (len(standings.Rows) == 1 || standings.Rows[1].Rank != 1) {
			championID = standings.Rows[0].EntryID
		}
	}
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
