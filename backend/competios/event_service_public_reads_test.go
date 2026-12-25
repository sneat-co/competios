package competios_test

import (
	"testing"
)

// TestEventServicePublicAndOrganiserReads covers the cold public catalogue and
// organiser list/path loaders that registration and manage screens share.
func TestEventServicePublicAndOrganiserReads(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, nil, nil)
	sports, err := desk.events.SportDescriptors(t.Context())
	if err != nil || len(sports) == 0 {
		t.Fatalf("sports = (%d, %v)", len(sports), err)
	}
	activities, err := desk.events.TournamentActivityDescriptors(t.Context())
	if err != nil || len(activities) == 0 {
		t.Fatalf("activities = (%d, %v)", len(activities), err)
	}
	public, err := desk.events.PublicEvents(t.Context())
	if err != nil || len(public) != 1 || public[0].Event.ID != desk.event.ID {
		t.Fatalf("public = (%+v, %v)", public, err)
	}
	route, err := desk.events.PublicEventRouteFor(t.Context(), desk.event.CanonicalPath())
	if err != nil || route.CanonicalPath != desk.event.CanonicalPath() {
		t.Fatalf("route = (%+v, %v)", route, err)
	}
	byPath, err := desk.events.PublicEvent(t.Context(), desk.event.CanonicalPath())
	if err != nil || byPath.Event.ID != desk.event.ID {
		t.Fatalf("public event = (%+v, %v)", byPath, err)
	}
	tournamentPath := desk.paid.CanonicalPathUnder(desk.event.CanonicalPath())
	tournament, eventPath, err := desk.events.PublicTournament(t.Context(), tournamentPath)
	if err != nil || eventPath != desk.event.CanonicalPath() || tournament.Tournament.ID != desk.paid.ID {
		t.Fatalf("public tournament = (%+v, %q, %v)", tournament, eventPath, err)
	}
	organiser, err := desk.events.OrganiserEvents(t.Context(), eventDeskCaller(), "owner-space")
	if err != nil || len(organiser) != 1 || organiser[0].Event.ID != desk.event.ID {
		t.Fatalf("organiser list = (%+v, %v)", organiser, err)
	}
	atPath, err := desk.events.OrganiserEventAtPath(t.Context(), eventDeskCaller(), desk.event.CanonicalPath())
	if err != nil || atPath.Event.ID != desk.event.ID {
		t.Fatalf("organiser at path = (%+v, %v)", atPath, err)
	}
	byID, err := desk.events.OrganiserEvent(t.Context(), eventDeskCaller(), desk.event.ID)
	if err != nil || byID.Event.ID != desk.event.ID {
		t.Fatalf("organiser by id = (%+v, %v)", byID, err)
	}
}
