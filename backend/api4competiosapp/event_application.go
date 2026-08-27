package api4competiosapp

import (
	"context"
	"sort"
	"strings"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var _ api4competios.EventApplication = (*Application)(nil)

func (a *Application) SportDescriptors(ctx context.Context) ([]api4competios.SportDescriptorDTO, error) {
	if a.events == nil {
		return nil, api4competios.ErrInvalid
	}
	values, err := a.events.SportDescriptors(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.SportDescriptorDTO, len(values))
	for index, value := range values {
		result[index] = api4competios.SportDescriptorDTO{Key: value.Key, LabelKey: value.LabelKey, AllowsOther: value.AllowsOther}
	}
	return result, nil
}

func (a *Application) TournamentActivityDescriptors(ctx context.Context) ([]api4competios.TournamentActivityDescriptorDTO, error) {
	if a.events == nil {
		return nil, api4competios.ErrInvalid
	}
	values, err := a.events.TournamentActivityDescriptors(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.TournamentActivityDescriptorDTO, len(values))
	for index, value := range values {
		entryKinds := make([]string, len(value.SupportedEntryKinds))
		for kindIndex, kind := range value.SupportedEntryKinds {
			entryKinds[kindIndex] = string(kind)
		}
		result[index] = api4competios.TournamentActivityDescriptorDTO{Key: value.Key, Label: value.Label,
			Description: value.Description, SupportedEntryKinds: entryKinds,
			SupportedFormats: append([]string(nil), value.SupportedFormats...)}
	}
	return result, nil
}

func (a *Application) PublicEvents(ctx context.Context) ([]api4competios.EventDTO, error) {
	if a.events == nil {
		return nil, api4competios.ErrInvalid
	}
	values, err := a.events.PublicEvents(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.EventDTO, len(values))
	for index, value := range values {
		result[index], err = mapPublicEvent(value)
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CanonicalPath < result[j].CanonicalPath })
	return result, nil
}

func (a *Application) PublicEventRoute(ctx context.Context, path string) (api4competios.EventRouteDTO, error) {
	if a.events == nil {
		return api4competios.EventRouteDTO{}, api4competios.ErrInvalid
	}
	value, err := a.events.PublicEventRouteFor(ctx, path)
	if err != nil {
		return api4competios.EventRouteDTO{}, mapError(err)
	}
	return api4competios.EventRouteDTO{CanonicalPath: value.CanonicalPath, Alias: value.Alias}, nil
}

func (a *Application) PublicEvent(ctx context.Context, path string) (api4competios.EventDTO, error) {
	if a.events == nil {
		return api4competios.EventDTO{}, api4competios.ErrInvalid
	}
	value, err := a.events.PublicEvent(ctx, path)
	if err != nil {
		return api4competios.EventDTO{}, mapError(err)
	}
	return mapPublicEvent(value)
}

func (a *Application) PublicTournament(ctx context.Context, path string) (api4competios.TournamentDetailDTO, error) {
	if a.events == nil {
		return api4competios.TournamentDetailDTO{}, api4competios.ErrInvalid
	}
	value, eventCanonicalPath, err := a.events.PublicTournament(ctx, path)
	if err != nil {
		return api4competios.TournamentDetailDTO{}, mapError(err)
	}
	mapped, err := mapPublicTournament(value, eventCanonicalPath)
	if err != nil {
		return api4competios.TournamentDetailDTO{}, err
	}
	matches, standings, champion, err := mapPublicTournamentProgression(value.Competition)
	if err != nil {
		return api4competios.TournamentDetailDTO{}, err
	}
	return api4competios.TournamentDetailDTO{EventCanonicalPath: eventCanonicalPath, Tournament: mapped,
		Matches: matches, Standings: standings, Champion: champion}, nil
}

func (a *Application) OrganiserEvents(ctx context.Context, principal api4competios.Principal, spaceID string) ([]api4competios.EventManageDTO, error) {
	if a.events == nil {
		return nil, api4competios.ErrInvalid
	}
	values, err := a.events.OrganiserEvents(ctx, eventCaller(principal), competios.SpaceID(spaceID))
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.EventManageDTO, len(values))
	for index, value := range values {
		result[index], err = mapManageEvent(value)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (a *Application) OrganiserEvent(ctx context.Context, principal api4competios.Principal, eventID string) (api4competios.EventManageDTO, error) {
	if a.events == nil {
		return api4competios.EventManageDTO{}, api4competios.ErrInvalid
	}
	value, err := a.events.OrganiserEvent(ctx, eventCaller(principal), competios.EventID(eventID))
	if err != nil {
		return api4competios.EventManageDTO{}, mapError(err)
	}
	return mapManageEvent(value)
}

func (a *Application) OrganiserEventAtPath(ctx context.Context, principal api4competios.Principal, path string) (api4competios.EventManageDTO, error) {
	if a.events == nil {
		return api4competios.EventManageDTO{}, api4competios.ErrInvalid
	}
	value, err := a.events.OrganiserEventAtPath(ctx, eventCaller(principal), path)
	if err != nil {
		return api4competios.EventManageDTO{}, mapError(err)
	}
	return mapManageEvent(value)
}

func (a *Application) EventOwnerSpaces(ctx context.Context, principal api4competios.Principal) ([]api4competios.EventOwnerSpaceDTO, error) {
	if a.eventOwnerSpaces == nil {
		return nil, api4competios.ErrInvalid
	}
	values, err := a.eventOwnerSpaces.ListEventOwnerSpaces(ctx, principal)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.EventOwnerSpaceDTO, len(values))
	for index, value := range values {
		result[index] = api4competios.EventOwnerSpaceDTO{SpaceID: value.SpaceID, Title: value.Title, SpaceType: value.SpaceType}
	}
	return result, nil
}

// CreateEvent requires no calendar capability. The owning Space is resolved
// from the caller's own authorised list rather than trusted from the body, so a
// submitted Space the caller does not organise is indistinguishable from one
// that does not exist.
func (a *Application) CreateEvent(ctx context.Context, principal api4competios.Principal, command api4competios.CreateEventCommand) (api4competios.EventMutationDTO, error) {
	if a.events == nil || a.eventOwnerSpaces == nil {
		return api4competios.EventMutationDTO{}, api4competios.ErrInvalid
	}
	spaces, err := a.eventOwnerSpaces.ListEventOwnerSpaces(ctx, principal)
	if err != nil {
		return api4competios.EventMutationDTO{}, mapError(err)
	}
	ownerSpaceID := competios.SpaceID("")
	for _, space := range spaces {
		if space.SpaceID == command.OwnerSpaceID {
			ownerSpaceID = competios.SpaceID(space.SpaceID)
			break
		}
	}
	if ownerSpaceID == "" {
		return api4competios.EventMutationDTO{}, api4competios.ErrNotFound
	}
	primary, err := mapEventTournamentInput(command.PrimaryTournament)
	if err != nil {
		return api4competios.EventMutationDTO{}, err
	}
	outcome, err := a.events.CreateEvent(ctx, eventCaller(principal), competios.CreateEventCommand{
		CommandID: command.IdempotencyKey, ExpectedVersion: command.ExpectedVersion, OwnerSpaceID: ownerSpaceID,
		Slug: command.Slug, Name: command.Name, Description: command.Description,
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationKind(command.Kind),
			SportKey: command.SportKey, OtherSport: command.OtherSport, Tags: append([]string(nil), command.Tags...)},
		Primary: primary,
	})
	if err != nil {
		return api4competios.EventMutationDTO{}, mapError(err)
	}
	projection, err := mapManageEvent(outcome.Workspace)
	return api4competios.EventMutationDTO{EventManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) AddTournament(ctx context.Context, principal api4competios.Principal, command api4competios.AddTournamentCommand) (api4competios.EventMutationDTO, error) {
	if a.events == nil {
		return api4competios.EventMutationDTO{}, api4competios.ErrInvalid
	}
	input, err := mapEventTournamentInput(command.Tournament)
	if err != nil {
		return api4competios.EventMutationDTO{}, err
	}
	outcome, err := a.events.AddTournament(ctx, eventCaller(principal), competios.AddTournamentCommand{
		CommandID: command.IdempotencyKey, EventID: competios.EventID(command.EventID),
		ExpectedEventVersion: command.ExpectedEventVersion, Tournament: input})
	if err != nil {
		return api4competios.EventMutationDTO{}, mapError(err)
	}
	projection, err := mapManageEvent(outcome.Workspace)
	return api4competios.EventMutationDTO{EventManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) PublishEvent(ctx context.Context, principal api4competios.Principal, command api4competios.PublishEventCommand) (api4competios.EventMutationDTO, error) {
	if a.events == nil {
		return api4competios.EventMutationDTO{}, api4competios.ErrInvalid
	}
	versions := make(map[competios.TournamentID]int64, len(command.ExpectedTournamentVersions))
	for id, version := range command.ExpectedTournamentVersions {
		versions[competios.TournamentID(id)] = version
	}
	outcome, err := a.events.PublishEvent(ctx, eventCaller(principal), competios.PublishEventCommand{
		CommandID: command.IdempotencyKey, EventID: competios.EventID(command.EventID),
		ExpectedEventVersion: command.ExpectedEventVersion, ExpectedTournamentVersions: versions})
	if err != nil {
		return api4competios.EventMutationDTO{}, mapError(err)
	}
	projection, err := mapManageEvent(outcome.Workspace)
	return api4competios.EventMutationDTO{EventManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) EnrollTournament(ctx context.Context, principal api4competios.Principal, command api4competios.EnrollTournamentCommand) (api4competios.TournamentMutationDTO, error) {
	if a.events == nil {
		return api4competios.TournamentMutationDTO{}, api4competios.ErrInvalid
	}
	roster := make([]competios.RosterMember, len(command.RosterUserIDs))
	for index, userID := range command.RosterUserIDs {
		roster[index] = competios.RosterMember{UserID: userID}
	}
	outcome, err := a.events.EnrollTournament(ctx, eventCaller(principal), competios.EnrollTournamentCommand{
		TournamentDeskRef: deskRef(command.TournamentDeskRef, command.ExpectedCompetitionVersion),
		EntryID:           competios.EntryID(command.EntryID), ParticipantID: competios.ParticipantID(command.ParticipantID),
		DisplayName: command.DisplayName, PublicDisplayName: command.PublicDisplayName, Roster: roster,
	})
	if err != nil {
		return api4competios.TournamentMutationDTO{}, mapError(err)
	}
	projection, err := mapManageTournament(outcome.Workspace)
	return api4competios.TournamentMutationDTO{TournamentManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) LockTournamentEnrollment(ctx context.Context, principal api4competios.Principal, command api4competios.LockTournamentEnrollmentCommand) (api4competios.TournamentMutationDTO, error) {
	if a.events == nil {
		return api4competios.TournamentMutationDTO{}, api4competios.ErrInvalid
	}
	order := make([]competios.EntryID, len(command.AdminOrder))
	for index, entryID := range command.AdminOrder {
		order[index] = competios.EntryID(entryID)
	}
	outcome, err := a.events.LockTournamentEnrollment(ctx, eventCaller(principal), competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: deskRef(command.TournamentDeskRef, command.ExpectedCompetitionVersion),
		Policy:            competios.SeedPolicy(command.Policy), RandomSeed: command.RandomSeed, AdminOrder: order,
		RankingSnapshotID: command.RankingSnapshotID,
	})
	if err != nil {
		return api4competios.TournamentMutationDTO{}, mapError(err)
	}
	projection, err := mapManageTournament(outcome.Workspace)
	return api4competios.TournamentMutationDTO{TournamentManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) ScheduleTournamentContest(ctx context.Context, principal api4competios.Principal, command api4competios.ScheduleTournamentContestCommand) (api4competios.TournamentMutationDTO, error) {
	if a.events == nil {
		return api4competios.TournamentMutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.events.ScheduleTournamentContest(ctx, eventCaller(principal), competios.ScheduleTournamentContestCommand{
		TournamentDeskRef: deskRef(command.TournamentDeskRef, command.ExpectedCompetitionVersion),
		ContestID:         competios.ContestID(command.ContestID), WindowStartsAt: command.WindowStartsAt,
		WindowEndsAt: command.WindowEndsAt, DeadlineAt: command.DeadlineAt,
	})
	if err != nil {
		return api4competios.TournamentMutationDTO{}, mapError(err)
	}
	projection, err := mapManageTournament(outcome.Workspace)
	return api4competios.TournamentMutationDTO{TournamentManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) ConfirmTournamentSchedule(ctx context.Context, principal api4competios.Principal, command api4competios.ConfirmTournamentScheduleCommand) (api4competios.TournamentMutationDTO, error) {
	if a.events == nil {
		return api4competios.TournamentMutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.events.ConfirmTournamentSchedule(ctx, eventCaller(principal), competios.ConfirmTournamentScheduleCommand{
		TournamentDeskRef: deskRef(command.TournamentDeskRef, command.ExpectedCompetitionVersion),
		ContestID:         competios.ContestID(command.ContestID), StartsAt: command.StartsAt,
	})
	if err != nil {
		return api4competios.TournamentMutationDTO{}, mapError(err)
	}
	projection, err := mapManageTournament(outcome.Workspace)
	return api4competios.TournamentMutationDTO{TournamentManageDTO: projection, Replayed: outcome.Replayed}, err
}

func (a *Application) RecordTournamentResult(ctx context.Context, principal api4competios.Principal, command api4competios.RecordTournamentResultCommand) (api4competios.TournamentMutationDTO, error) {
	if a.events == nil {
		return api4competios.TournamentMutationDTO{}, api4competios.ErrInvalid
	}
	placements := make([]competios.Placement, len(command.Placements))
	for index, placement := range command.Placements {
		placements[index] = competios.Placement{EntryID: competios.EntryID(placement.EntryID), Rank: placement.Rank,
			Status: competios.PlacementStatus(placement.Status)}
	}
	outcome, err := a.events.RecordTournamentResult(ctx, eventCaller(principal), competios.RecordTournamentResultCommand{
		TournamentDeskRef: deskRef(command.TournamentDeskRef, command.ExpectedCompetitionVersion),
		ResultID:          competios.OrganiserResultID(command.ResultID), ContestID: competios.ContestID(command.ContestID),
		Placements: placements,
	})
	if err != nil {
		return api4competios.TournamentMutationDTO{}, mapError(err)
	}
	projection, err := mapManageTournament(outcome.Workspace)
	return api4competios.TournamentMutationDTO{TournamentManageDTO: projection, Replayed: outcome.Replayed}, err
}

func eventCaller(principal api4competios.Principal) contract4competios.CallerContext {
	return contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal(contract4competios.ActorID(principal.Subject))}
}

func mapEventTournamentInput(input api4competios.EventTournamentInput) (competios.EventTournamentInput, error) {
	participantKind := contract4competios.ParticipantKind(input.EntryKind)
	if participantKind != contract4competios.ParticipantIndividual && participantKind != contract4competios.ParticipantPair &&
		participantKind != contract4competios.ParticipantTeam {
		return competios.EventTournamentInput{}, api4competios.ErrInvalid
	}
	mode := contract4competios.RegistrationFulfilmentMode(input.Price.FulfilmentMode)
	if mode != "" && mode != contract4competios.RegistrationFulfilmentDirect && mode != contract4competios.RegistrationFulfilmentBookOnline {
		return competios.EventTournamentInput{}, api4competios.ErrInvalid
	}
	return competios.EventTournamentInput{Name: input.Name, Description: input.Description, Slug: input.Slug,
		ActivityKey: input.ActivityKey, EntryKind: participantKind, Format: input.Format, Capacity: input.Capacity,
		Admission: input.Admission,
		// Only the amount, currency and requested mode cross the boundary. The
		// offer ID, version and checksum are authored by the domain.
		Price: competios.ParticipationOfferInput{AmountMinor: input.Price.AmountMinor,
			Currency: strings.ToUpper(strings.TrimSpace(input.Price.Currency)), FulfilmentMode: mode},
	}, nil
}

// deskRef resolves the exact Event and Tournament a desk command names. A
// Competition ID is deliberately absent: the server reads it from the immutable
// mapping so a caller cannot address a Competition directly.
func deskRef(ref api4competios.TournamentDeskRef, expectedCompetitionVersion int64) competios.TournamentDeskRef {
	return competios.NewTournamentDeskRef(ref.IdempotencyKey, competios.EventID(ref.EventID),
		competios.TournamentID(ref.TournamentID), expectedCompetitionVersion)
}
