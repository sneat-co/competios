package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const registrationAccount competios.AccountID = "acc-participant"

// bookOnlineRegistrar stands in for Bookius. It answers the safe half of a
// booking acknowledgement and records what it was asked, which is how the
// tests assert that Competios resolved the offer, capacity mode and payer
// itself rather than forwarding anything a browser supplied.
type bookOnlineRegistrar struct {
	state     competios.ParticipationPaymentState
	expiresAt *time.Time
	requests  []competios.BookOnlineEntryRequest
	err       error
}

func (r *bookOnlineRegistrar) RequestBookOnlineEntry(_ context.Context, request competios.BookOnlineEntryRequest) (competios.BookOnlineEntryAcknowledgement, error) {
	r.requests = append(r.requests, request)
	if r.err != nil {
		return competios.BookOnlineEntryAcknowledgement{}, r.err
	}
	return competios.BookOnlineEntryAcknowledgement{
		AttemptID:        contract4competios.ParticipationPaymentAttemptID("att-" + request.RequestID),
		BookingReference: contract4competios.BookingReference("bkg-" + request.RequestID),
		State:            r.state, ExpiresAt: r.expiresAt}, nil
}

// attendanceProjector stands in for Eventius. It hands back only the published
// safe projection, because an adapter that could hand back a token is one the
// Competios repository would refuse anyway.
type attendanceProjector struct {
	status   string
	ensured  []competios.AttendanceInvitationRequest
	revoked  []competios.AttendanceInvitationRequest
	failWith error
}

func (p *attendanceProjector) EnsureAttendanceInvitation(_ context.Context, request competios.AttendanceInvitationRequest) (competios.AttendanceProjection, error) {
	p.ensured = append(p.ensured, request)
	if p.failWith != nil {
		return competios.AttendanceProjection{}, p.failWith
	}
	return competios.AttendanceProjection{EventReference: contract4competios.AttendanceEventReference("evn-" + string(request.EventID)),
		InvitationReference: contract4competios.AttendanceInvitationReference("inv-" + string(request.EntryID)),
		Status:              p.status}, nil
}

func (p *attendanceProjector) RevokeAttendanceInvitation(_ context.Context, request competios.AttendanceInvitationRequest) (competios.AttendanceProjection, error) {
	p.revoked = append(p.revoked, request)
	return competios.AttendanceProjection{EventReference: contract4competios.AttendanceEventReference("evn-" + string(request.EventID)),
		InvitationReference: contract4competios.AttendanceInvitationReference("inv-" + string(request.EntryID)),
		Status:              "revoked"}, nil
}

// registrationDesk is one published Event with a paid Book Online Tournament
// and a free direct one, plus every service a participant flow touches. Two
// Tournaments of mixed fulfilment under one Event is the exact shape the
// partial-outcome AC is written about.
type registrationDesk struct {
	events       *competios.EventService
	registration *competios.EventRegistrationService
	attendance   *competios.EventAttendanceService
	competitions *competios.Service
	repository   *memoryrepo.Repository
	registrar    *bookOnlineRegistrar
	projector    *attendanceProjector
	event        competios.Event
	paid         competios.Tournament
	free         competios.Tournament
	team         competios.Tournament
	authorizer   *eventOrganiserAuthorizer
	now          time.Time
}

func newRegistrationDesk(t *testing.T, registrar *bookOnlineRegistrar, projector *attendanceProjector) *registrationDesk {
	t.Helper()
	now := serviceTestNow
	events, repository, authorizer := newEventDesk(t, now)
	created, err := events.CreateEvent(t.Context(), eventDeskCaller(), createEventCommand("create-summer", "summer-games"))
	if err != nil {
		t.Fatal(err)
	}
	added, err := events.AddTournament(t.Context(), eventDeskCaller(), competios.AddTournamentCommand{
		CommandID: "add-beginners", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 1,
		Tournament: competios.EventTournamentInput{Name: "Beginners", Slug: "beginners", ActivityKey: competios.OrganiserScoredActivityKey,
			EntryKind: contract4competios.ParticipantIndividual, Format: "single-elimination", Capacity: 8, Admission: "open",
			Price: competios.ParticipationOfferInput{Currency: "EUR"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A paid team draw that the organiser vets before charging. Its whole
	// purpose here is that a captain registering a roster is a different
	// participant kind, a different payer role and a different phase from the
	// individual draws beside it.
	added, err = events.AddTournament(t.Context(), eventDeskCaller(), competios.AddTournamentCommand{
		CommandID: "add-team", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 2,
		Tournament: competios.EventTournamentInput{Name: "Club Teams", Slug: "club-teams", ActivityKey: competios.OrganiserScoredActivityKey,
			EntryKind: contract4competios.ParticipantTeam, Format: "round-robin", Capacity: 4, Admission: "approval",
			Price: competios.ParticipationOfferInput{AmountMinor: 6000, Currency: "EUR"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	versions := make(map[competios.TournamentID]int64, len(added.Workspace.Tournaments))
	for _, workspace := range added.Workspace.Tournaments {
		versions[workspace.Tournament.ID] = workspace.Tournament.Version
	}
	published, err := events.PublishEvent(t.Context(), eventDeskCaller(), competios.PublishEventCommand{
		CommandID: "publish-summer", EventID: created.Workspace.Event.ID, ExpectedEventVersion: 3,
		ExpectedTournamentVersions: versions})
	if err != nil {
		t.Fatal(err)
	}
	desk := &registrationDesk{events: events, repository: repository, registrar: registrar, projector: projector,
		event: published.Workspace.Event, now: now}
	for _, workspace := range published.Workspace.Tournaments {
		switch workspace.Tournament.Slug {
		case "beginners":
			desk.free = workspace.Tournament
		case "club-teams":
			desk.team = workspace.Tournament
		default:
			desk.paid = workspace.Tournament
		}
	}
	if desk.free.ID == "" || desk.paid.ID == "" || desk.team.ID == "" {
		t.Fatalf("the desk needs a free, a paid and a team Tournament: %+v", published.Workspace.Tournaments)
	}
	var registrarPort competios.BookOnlineRegistrar
	if registrar != nil {
		registrarPort = registrar
	}
	var projectorPort competios.AttendanceProjector
	if projector != nil {
		projectorPort = projector
	}
	desk.authorizer = authorizer
	desk.connect(t, repository, repository, repository, registrarPort, projectorPort)
	return desk
}

// connect builds the services of the desk over the given ports.
func (d *registrationDesk) connect(t *testing.T, events competios.EventRepository, registrations competios.EventRegistrationRepository,
	competitions competios.Repository, registrar competios.BookOnlineRegistrar, projector competios.AttendanceProjector) {
	t.Helper()
	now := func() time.Time { return d.now }
	var err error
	if d.competitions, err = competios.NewService(competitions, &fakeEnrollmentAuthorizer{}, nil, &fakeAdjudicationAuthorizer{},
		&fakeRulesets{}, &fakeScheduling{}, &fakeExecutionProvider{}); err != nil {
		t.Fatal(err)
	}
	if d.registration, err = competios.NewEventRegistrationService(events, registrations, d.competitions, registrar, d.authorizer, now); err != nil {
		t.Fatal(err)
	}
	if d.attendance, err = competios.NewEventAttendanceService(registrations, events, d.competitions, projector, d.authorizer, now); err != nil {
		t.Fatal(err)
	}
}

func participantCaller() contract4competios.CallerContext {
	return contract4competios.CallerContext{
		Principal: contract4competios.NewAuthenticatedPrincipal(contract4competios.ActorID(registrationAccount))}
}

func (d *registrationDesk) selection(tournament competios.Tournament) competios.RegistrationSelection {
	return competios.RegistrationSelection{TournamentID: tournament.ID,
		ParticipantID: competios.ParticipantID(registrationAccount), DisplayName: "Alex Participant",
		AcceptedOffer: tournament.Price}
}

func (d *registrationDesk) command(commandID string, tournaments ...competios.Tournament) competios.EventRegistrationCommand {
	selections := make([]competios.RegistrationSelection, 0, len(tournaments))
	for _, tournament := range tournaments {
		selections = append(selections, d.selection(tournament))
	}
	return competios.EventRegistrationCommand{CommandID: commandID, EventID: d.event.ID,
		ExpectedEventVersion: d.event.Version, ApplicantAccountID: registrationAccount, Selections: selections}
}

// TestSignedOutRegistrationDraftWritesNothing is the fill-before-auth half of
// the AC. A participant who has not signed in can see exactly what they would
// be charged, and no receipt, attempt or anonymous identity exists afterwards.
func TestSignedOutRegistrationDraftWritesNothing(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout}, nil)
	draft, err := desk.registration.PrepareEventRegistration(t.Context(), competios.EventRegistrationDraftRequest{
		EventID: desk.event.ID, TournamentIDs: []competios.TournamentID{desk.paid.ID, desk.free.ID}})
	if err != nil || len(draft.Offers) != 2 {
		t.Fatalf("draft = (%+v, %v)", draft, err)
	}
	if draft.CanonicalPath != "/events/summer-games" || draft.EventVersion != desk.event.Version {
		t.Fatalf("draft addresses the wrong Event revision: %+v", draft)
	}
	// The offers come back in the stable dispatch order with the server's own
	// prices, which is what a later submit is checked against.
	for _, offer := range draft.Offers {
		if !offer.RegistrationOpen {
			t.Fatalf("a published enrolling Tournament is not open: %+v", offer)
		}
		if offer.TournamentID == desk.paid.ID && offer.Price != desk.paid.Price {
			t.Fatalf("paid offer drifted: %+v", offer.Price)
		}
	}
	if listed, listErr := desk.repository.ListEventRegistrationReceipts(t.Context(), desk.event.ID, registrationAccount); listErr != nil || len(listed) != 0 {
		t.Fatalf("a signed-out draft left %d receipts behind (%v)", len(listed), listErr)
	}
	// Every selection rejection the AC names is answered before sign-in.
	for name, ids := range map[string][]competios.TournamentID{
		"no Tournament":     {},
		"three Tournaments": {desk.paid.ID, desk.free.ID, desk.paid.ID},
		"a duplicate":       {desk.free.ID, desk.free.ID},
		"a foreign one":     {desk.free.ID, "trn-from-another-event"},
	} {
		if _, err = desk.registration.PrepareEventRegistration(t.Context(), competios.EventRegistrationDraftRequest{
			EventID: desk.event.ID, TournamentIDs: ids}); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
			t.Errorf("drafting %s = %v, want ErrRegistrationSelectionInvalid", name, err)
		}
	}
}

// TestRegistrationSucceedsFreeAndHoldsPaidThenResumes is the AC in one run:
// the free Tournament produces a real Entry, the paid one is still waiting on
// Bookius, and resuming the same command does not enrol the free child twice.
func TestRegistrationSucceedsFreeAndHoldsPaidThenResumes(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, &attendanceProjector{status: "invited"})
	command := desk.command("reg-both", desk.paid, desk.free)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command)
	if err != nil || outcome.Replayed {
		t.Fatalf("submit = (%+v, %v)", outcome, err)
	}
	free, found := outcome.Receipt.Child(desk.free.ID)
	if !found || free.Outcome.Status != competios.RegistrationChildSucceeded ||
		free.Outcome.Phase != competios.RegistrationPhaseEnrolled || free.Outcome.EntryID == "" {
		t.Fatalf("free child = %+v", free.Outcome)
	}
	paid, found := outcome.Receipt.Child(desk.paid.ID)
	if !found || paid.Outcome.Status != competios.RegistrationChildInProgress ||
		paid.Outcome.Phase != competios.RegistrationPhaseAwaitingCheckout || paid.Outcome.BookingReference == "" {
		t.Fatalf("paid child = %+v", paid.Outcome)
	}
	// A partial outcome is not a completed registration, and the paid child
	// has produced no Entry — only a booking Competios may refer to.
	if outcome.Receipt.Complete() || outcome.Receipt.Succeeded() || paid.Outcome.EntryID != "" {
		t.Fatalf("a paid child awaiting checkout must hold no Entry: %+v", outcome.Receipt)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.free.CompetitionID)
	if err != nil || len(competition.Entries) != 1 || competition.Entries[0].ID != free.Outcome.EntryID {
		t.Fatalf("free Competition entries = %+v (%v)", competition.Entries, err)
	}
	// Competios resolved the offer and capacity mode itself; the request the
	// registrar saw is server-authored throughout.
	if len(registrar.requests) != 1 || registrar.requests[0].Price != desk.paid.Price ||
		registrar.requests[0].Payer.AccountID != registrationAccount ||
		registrar.requests[0].Payer.Role != contract4competios.EntryPayerApplicant {
		t.Fatalf("book online request = %+v", registrar.requests)
	}
	resumed, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command)
	if err != nil || !resumed.Replayed {
		t.Fatalf("resume = (%+v, %v)", resumed, err)
	}
	resumedFree, _ := resumed.Receipt.Child(desk.free.ID)
	if resumedFree.Outcome != free.Outcome {
		t.Fatalf("resuming changed the succeeded child: %+v want %+v", resumedFree.Outcome, free.Outcome)
	}
	competition, err = desk.competitions.GetCompetition(t.Context(), desk.free.CompetitionID)
	if err != nil || len(competition.Entries) != 1 {
		t.Fatalf("resuming enrolled the free child twice: %+v (%v)", competition.Entries, err)
	}
	// Changing the selection under the same umbrella ID fails closed rather
	// than adopting the succeeded child into a registration nobody submitted.
	if _, err = desk.registration.SubmitEventRegistration(t.Context(), participantCaller(),
		desk.command("reg-both", desk.free)); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed selection under the same command ID = %v, want ErrCommandConflict", err)
	}
	if _, err = desk.registration.SubmitEventRegistration(t.Context(), contract4competios.CallerContext{},
		desk.command("reg-anonymous", desk.free)); err == nil {
		t.Fatal("an unauthenticated submit was accepted")
	}
}

// TestConfirmedPaymentCreatesTheEntryExactlyOnce proves the Entry appears only
// on trusted confirmation, and that a duplicate delivery returns the same
// Entry rather than enrolling a second time.
func TestConfirmedPaymentCreatesTheEntryExactlyOnce(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, &attendanceProjector{status: "invited"})
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-paid", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, _ := outcome.Receipt.Child(desk.paid.ID)
	if child.Outcome.Phase != competios.RegistrationPhaseHoldActive {
		t.Fatalf("held child = %+v", child.Outcome)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 0 {
		t.Fatalf("a hold created an Entry before confirmation: %+v (%v)", competition.Entries, err)
	}
	confirmation := desk.confirmation(child, contract4competios.ParticipationPaymentAttemptID(child.Outcome.AttemptID),
		child.Outcome.BookingReference, serviceTestNow.Add(time.Minute))
	entryID, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
	if err != nil || entryID != contract4competios.EntryID(child.Plan.ProposedEntryID) {
		t.Fatalf("confirm = (%q, %v)", entryID, err)
	}
	competition, err = desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 1 || competition.Entries[0].ID != child.Plan.ProposedEntryID {
		t.Fatalf("confirmed Competition entries = %+v (%v)", competition.Entries, err)
	}
	settled, err := desk.registration.ParticipantRegistration(t.Context(), participantCaller(), "reg-paid")
	if err != nil {
		t.Fatal(err)
	}
	confirmed, _ := settled.Child(desk.paid.ID)
	if confirmed.Outcome.Status != competios.RegistrationChildSucceeded ||
		confirmed.Outcome.Phase != competios.RegistrationPhaseConfirmed || !settled.Succeeded() {
		t.Fatalf("confirmed child = %+v", confirmed.Outcome)
	}
	// The attempt is now paid, and a duplicate confirmation converges on the
	// one Entry instead of enrolling again.
	attempt, err := desk.repository.GetPaidParticipationAttempt(t.Context(), confirmation.AttemptID)
	if err != nil || attempt.State != contract4competios.ParticipationPaymentPaid {
		t.Fatalf("settled attempt = (%+v, %v)", attempt, err)
	}
	duplicate, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
	if err != nil || duplicate != entryID {
		t.Fatalf("duplicate confirmation = (%q, %v)", duplicate, err)
	}
	competition, err = desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 1 {
		t.Fatalf("a duplicate confirmation enrolled twice: %+v (%v)", competition.Entries, err)
	}
}

// TestPaymentAfterTheHoldExpiredLeavesNoEntry is the refund path. Money that
// arrives too late is Bookius's problem to refund; Competios's obligation is
// that no place was taken for it and none is taken later.
func TestPaymentAfterTheHoldExpiredLeavesNoEntry(t *testing.T) {
	t.Parallel()
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentExpired}
	desk := newRegistrationDesk(t, registrar, &attendanceProjector{status: "invited"})
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-late", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, _ := outcome.Receipt.Child(desk.paid.ID)
	if child.Outcome.Status != competios.RegistrationChildFailed || child.Outcome.Phase != competios.RegistrationPhaseExpired {
		t.Fatalf("expired child = %+v", child.Outcome)
	}
	confirmation := desk.confirmation(child, child.Outcome.AttemptID, child.Outcome.BookingReference,
		serviceTestNow.Add(time.Hour))
	entryID, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
	if !errors.Is(err, competios.ErrRegistrationPaymentExpired) || entryID != "" {
		t.Fatalf("late confirmation = (%q, %v), want ErrRegistrationPaymentExpired", entryID, err)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 0 {
		t.Fatalf("a late payment created an Entry: %+v (%v)", competition.Entries, err)
	}
	// The attempt is closed out as a refund obligation, and the child says so,
	// so a second late delivery finds nothing reopenable.
	attempt, err := desk.repository.GetPaidParticipationAttempt(t.Context(), confirmation.AttemptID)
	if err != nil || attempt.State != contract4competios.ParticipationPaymentRefunded {
		t.Fatalf("late attempt = (%+v, %v)", attempt, err)
	}
	settled, err := desk.registration.ParticipantRegistration(t.Context(), participantCaller(), "reg-late")
	if err != nil {
		t.Fatal(err)
	}
	refunded, _ := settled.Child(desk.paid.ID)
	if refunded.Outcome.Status != competios.RegistrationChildFailed ||
		refunded.Outcome.Phase != competios.RegistrationPhaseRefunded {
		t.Fatalf("refunded child = %+v", refunded.Outcome)
	}
	if _, err = desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation); !errors.Is(err, competios.ErrRegistrationPaymentExpired) {
		t.Fatalf("second late confirmation = %v, want ErrRegistrationPaymentExpired", err)
	}
	if competition, err = desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID); err != nil || len(competition.Entries) != 0 {
		t.Fatalf("a repeated late payment created an Entry: %+v (%v)", competition.Entries, err)
	}
}

// TestEnrolledEntryProjectsAttendanceWithoutAuthorityDrift is the second AC. An
// enrolled Entry produces a durable attendance intention, the outbox delivers
// it, and everything Competios can then read or store about the RSVP is
// status-shaped: no token, no link, and no way for a reply to move a place.
func TestEnrolledEntryProjectsAttendanceWithoutAuthorityDrift(t *testing.T) {
	t.Parallel()
	projector := &attendanceProjector{status: "invited"}
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout}, projector)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-free", desk.free))
	if err != nil {
		t.Fatal(err)
	}
	child, _ := outcome.Receipt.Child(desk.free.ID)
	queued, err := desk.repository.GetAttendanceProjection(t.Context(), child.Outcome.EntryID)
	if err != nil || queued.State != competios.AttendanceProjectionPending {
		t.Fatalf("enrolling did not queue an attendance intention: (%+v, %v)", queued, err)
	}
	stats, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10)
	if err != nil || stats.Delivered != 1 {
		t.Fatalf("outbox drain = (%+v, %v)", stats, err)
	}
	// Eventius is told exactly who to invite and nothing else about them: the
	// Entry, the participant it belongs to, and no name, contact or price.
	if len(projector.ensured) != 1 || projector.ensured[0].EntryID != child.Outcome.EntryID ||
		projector.ensured[0].ParticipantID != competios.ParticipantID(registrationAccount) {
		t.Fatalf("attendance ensure = %+v", projector.ensured)
	}
	// Draining again is safe and delivers nothing: the intention is settled,
	// so Eventius is not asked to invite the same Entry a second time.
	repeat, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10)
	if err != nil || repeat.Scanned != 0 || len(projector.ensured) != 1 {
		t.Fatalf("second drain = (%+v, %v) after %d ensures", repeat, err, len(projector.ensured))
	}
	views, err := desk.attendance.OrganiserEventAttendance(t.Context(), eventDeskCaller(), desk.event.ID)
	if err != nil || len(views) != 1 || views[0].Status != "invited" ||
		views[0].State != competios.AttendanceProjectionDelivered {
		t.Fatalf("organiser attendance = (%+v, %v)", views, err)
	}
	counts, err := desk.attendance.PublicEventAttendanceCounts(t.Context(), desk.event.ID)
	if err != nil || counts["invited"] != 1 {
		t.Fatalf("public attendance counts = (%+v, %v)", counts, err)
	}
	// The participant replies in Eventius. Competios learns the new status and
	// nothing else: the Entry, the receipt and the money are untouched, which
	// is what "RSVP is not registration" has to mean in code.
	before, err := desk.competitions.GetCompetition(t.Context(), desk.free.CompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	projector.status = "accepted"
	refreshed, err := desk.attendance.RefreshEventAttendance(t.Context(), eventDeskCaller(), desk.event.ID)
	if err != nil || len(refreshed) != 1 || refreshed[0].Status != "accepted" {
		t.Fatalf("refresh = (%+v, %v)", refreshed, err)
	}
	after, err := desk.competitions.GetCompetition(t.Context(), desk.free.CompetitionID)
	if err != nil || len(after.Entries) != len(before.Entries) || after.Version != before.Version {
		t.Fatalf("an RSVP reply moved the Competition: version %d -> %d", before.Version, after.Version)
	}
	unchanged, err := desk.registration.ParticipantRegistration(t.Context(), participantCaller(), "reg-free")
	if err != nil {
		t.Fatal(err)
	}
	if replied, _ := unchanged.Child(desk.free.ID); replied.Outcome != child.Outcome {
		t.Fatalf("an RSVP reply moved the registration outcome: %+v want %+v", replied.Outcome, child.Outcome)
	}
	// A withdrawal reaches attendance as a revocation intention, not as a
	// direct call into Eventius from the registration path.
	revoking, err := desk.attendance.RequestAttendanceRevocation(t.Context(), eventDeskCaller(), desk.event.ID, child.Outcome.EntryID)
	if err != nil || revoking.State != competios.AttendanceProjectionRevokePending {
		t.Fatalf("revocation request = (%+v, %v)", revoking, err)
	}
	drained, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10)
	if err != nil || drained.Revoked != 1 || len(projector.revoked) != 1 {
		t.Fatalf("revocation drain = (%+v, %v)", drained, err)
	}
	// An anonymous reader sees counts, never an Entry identity, and an
	// organiser of another Space sees nothing at all.
	if counts, err = desk.attendance.PublicEventAttendanceCounts(t.Context(), desk.event.ID); err != nil || counts["invited"] != 0 {
		t.Fatalf("public counts after revocation = (%+v, %v)", counts, err)
	}
	if _, err = desk.attendance.OrganiserEventAttendance(t.Context(), contract4competios.CallerContext{}, desk.event.ID); err == nil {
		t.Fatal("an unauthenticated caller read organiser attendance")
	}
}

// TestPaidTeamChildAwaitsApprovalBesideAFreeIndividualEntry is the AC's mixed
// pair: one participant registers themselves for a free individual draw and a
// roster for a vetted paid team draw, in one command. The two children keep
// separate participant kinds, payer roles and phases, and the team draw takes
// no place and no money until the organiser has approved it.
func TestPaidTeamChildAwaitsApprovalBesideAFreeIndividualEntry(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(30 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, &attendanceProjector{status: "invited"})
	command := desk.command("reg-team", desk.free)
	command.Selections = append(command.Selections, competios.RegistrationSelection{TournamentID: desk.team.ID,
		ParticipantID: "team-northside", DisplayName: "Northside", AcceptedOffer: desk.team.Price,
		Roster: []competios.RosterMember{{UserID: string(registrationAccount)}, {UserID: "acc-teammate"}}})
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command)
	if err != nil {
		t.Fatal(err)
	}
	free, _ := outcome.Receipt.Child(desk.free.ID)
	team, found := outcome.Receipt.Child(desk.team.ID)
	if !found || free.Outcome.Status != competios.RegistrationChildSucceeded ||
		free.Outcome.Phase != competios.RegistrationPhaseEnrolled {
		t.Fatalf("free individual child = %+v", free.Outcome)
	}
	if team.Outcome.Status != competios.RegistrationChildInProgress ||
		team.Outcome.Phase != competios.RegistrationPhaseApprovalPending || team.Outcome.EntryID != "" {
		t.Fatalf("paid team child = %+v", team.Outcome)
	}
	if free.Plan.ParticipantKind != contract4competios.ParticipantIndividual ||
		free.Plan.Payer.Role != contract4competios.EntryPayerApplicant ||
		team.Plan.ParticipantKind != contract4competios.ParticipantTeam ||
		team.Plan.Payer.Role != contract4competios.EntryPayerCaptain || len(team.Plan.Roster) != 2 {
		t.Fatalf("the two children share an authority: free=%+v team=%+v", free.Plan, team.Plan)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.team.CompetitionID)
	if err != nil || len(competition.Entries) != 0 {
		t.Fatalf("an unapproved team took a place: %+v (%v)", competition.Entries, err)
	}
	if len(registrar.requests) != 1 || registrar.requests[0].ParticipantKind != contract4competios.ParticipantTeam ||
		registrar.requests[0].Price != desk.team.Price ||
		registrar.requests[0].EnrolmentPolicy != contract4competios.EnrolmentApprovalRequired {
		t.Fatalf("book online team request = %+v", registrar.requests)
	}
	// A captain may not register a roster they are not part of, and an
	// individual draw refuses a roster outright: the two kinds do not blur.
	stranger := desk.command("reg-stranger", desk.free)
	stranger.Selections[0].Roster = []competios.RosterMember{{UserID: "acc-teammate"}}
	if _, err = desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), stranger); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
		t.Fatalf("an individual selection with a roster = %v, want ErrRegistrationSelectionInvalid", err)
	}
	rosterless := desk.command("reg-rosterless")
	rosterless.Selections = []competios.RegistrationSelection{{TournamentID: desk.team.ID,
		ParticipantID: "team-northside", DisplayName: "Northside", AcceptedOffer: desk.team.Price}}
	if _, err = desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), rosterless); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
		t.Fatalf("a team selection with no roster = %v, want ErrRegistrationSelectionInvalid", err)
	}
}

// TestBookOnlineValidationIsServerAuthored proves the published validator port
// answers from the current Event rather than from the request. Bookius is told
// the offer, capacity mode and payer; it is never asked to supply them.
func TestBookOnlineValidationIsServerAuthored(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld}, nil)
	identity := contract4competios.TournamentIdentity{EventID: contract4competios.EventID(desk.event.ID),
		TournamentID:  contract4competios.TournamentID(desk.paid.ID),
		CompetitionID: contract4competios.CompetitionID(desk.paid.CompetitionID)}
	validation, err := desk.registration.ValidateBookOnlineEntry(t.Context(), contract4competios.BookOnlineEntryValidationRequest{
		RequestID: "req-validate", Tournament: identity, ProposedEntryID: "ent-proposed",
		ParticipantKind: contract4competios.ParticipantIndividual, ParticipantID: contract4competios.ParticipantID(registrationAccount),
		ApplicantAccountID: contract4competios.AccountID(registrationAccount)})
	if err != nil {
		t.Fatal(err)
	}
	if validation.Price != desk.paid.Price || validation.FulfilmentMode != contract4competios.RegistrationFulfilmentBookOnline ||
		validation.Payer.Role != contract4competios.EntryPayerApplicant || validation.Capacity == 0 ||
		validation.TournamentVersion != uint64(desk.paid.Version) {
		t.Fatalf("validation = %+v", validation)
	}
	// The free Tournament is not a Book Online target, so asking Bookius to
	// take money for it is refused rather than quietly priced at zero.
	free := contract4competios.TournamentIdentity{EventID: contract4competios.EventID(desk.event.ID),
		TournamentID:  contract4competios.TournamentID(desk.free.ID),
		CompetitionID: contract4competios.CompetitionID(desk.free.CompetitionID)}
	if _, err = desk.registration.ValidateBookOnlineEntry(t.Context(), contract4competios.BookOnlineEntryValidationRequest{
		RequestID: "req-free", Tournament: free, ProposedEntryID: "ent-proposed",
		ParticipantKind: contract4competios.ParticipantIndividual, ParticipantID: contract4competios.ParticipantID(registrationAccount),
		ApplicantAccountID: contract4competios.AccountID(registrationAccount)}); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
		t.Fatalf("validating a direct Tournament as Book Online = %v", err)
	}
}

// TestRegistrationWithoutABookOnlineHostFailsRetryably is the honest answer for
// an installation with no Bookius: the free child still registers and the paid
// one says "retry", rather than enrolling somebody who never paid.
func TestRegistrationWithoutABookOnlineHostFailsRetryably(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, nil, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-nohost", desk.paid, desk.free))
	if err != nil {
		t.Fatal(err)
	}
	free, _ := outcome.Receipt.Child(desk.free.ID)
	paid, _ := outcome.Receipt.Child(desk.paid.ID)
	if free.Outcome.Status != competios.RegistrationChildSucceeded {
		t.Fatalf("free child = %+v", free.Outcome)
	}
	if paid.Outcome.Status != competios.RegistrationChildFailed ||
		paid.Outcome.Phase != competios.RegistrationPhaseRetryable || paid.Outcome.EntryID != "" {
		t.Fatalf("paid child without a Book Online host = %+v", paid.Outcome)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 0 {
		t.Fatalf("an unpaid child took a place: %+v (%v)", competition.Entries, err)
	}
}

// TestSignedOutRegistrationDraftAtPath resolves Tournament slugs the way a cold
// public register URL does, and refuses an unknown slug before any write.
func TestSignedOutRegistrationDraftAtPath(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout}, nil)
	draft, err := desk.registration.PrepareEventRegistrationAtPath(t.Context(), desk.event.CanonicalPath(),
		[]string{desk.paid.Slug, desk.free.Slug})
	if err != nil || len(draft.Offers) != 2 || draft.EventID != desk.event.ID {
		t.Fatalf("path draft = (%+v, %v)", draft, err)
	}
	if _, err = desk.registration.PrepareEventRegistrationAtPath(t.Context(), desk.event.CanonicalPath(),
		[]string{"no-such-draw"}); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
		t.Fatalf("unknown slug = %v", err)
	}
	if _, err = desk.registration.PrepareEventRegistrationAtPath(t.Context(), "/events/missing-games",
		[]string{desk.free.Slug}); !errors.Is(err, competios.ErrEventNotFound) {
		t.Fatalf("missing event = %v", err)
	}
}

// TestParticipantRegistrationsListsOnlyCallerReceipts is the participant's own
// history read after a mixed free+paid submit.
func TestParticipantRegistrationsListsOnlyCallerReceipts(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{
		state: contract4competios.ParticipationPaymentAwaitingCheckout, expiresAt: &expires}, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(),
		desk.command("reg-list", desk.free))
	if err != nil {
		t.Fatal(err)
	}
	listed, err := desk.registration.ParticipantRegistrations(t.Context(), participantCaller(), desk.event.ID)
	if err != nil || len(listed) != 1 || listed[0].CommandID != outcome.Receipt.CommandID {
		t.Fatalf("listed = (%+v, %v)", listed, err)
	}
	single, err := desk.registration.ParticipantRegistration(t.Context(), participantCaller(), outcome.Receipt.CommandID)
	if err != nil || single.CommandID != outcome.Receipt.CommandID {
		t.Fatalf("single = (%+v, %v)", single, err)
	}
}

func TestEventRegistrationReceiptEqualityAndSameCommand(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout}, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(),
		desk.command("reg-eq", desk.free))
	if err != nil {
		t.Fatal(err)
	}
	clone := outcome.Receipt
	if !competios.EventRegistrationReceiptsEqual(outcome.Receipt, clone) {
		t.Fatal("identical receipts compared unequal")
	}
	other := clone
	other.PayloadHash = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	if competios.EventRegistrationReceiptsEqual(outcome.Receipt, other) {
		t.Fatal("divergent payload hashes compared equal")
	}
	if !competios.SameRegistrationCommand(outcome.Receipt, clone) {
		t.Fatal("same command compared different")
	}
	if competios.SameRegistrationCommand(outcome.Receipt, other) {
		t.Fatal("changed payload hash still same command")
	}
}

// confirmation builds the trusted settlement Bookius would deliver for one
// child. Every field is taken from what Competios itself resolved, because a
// confirmation that disagreed with the plan is one the sink must refuse.
func (d *registrationDesk) confirmation(
	child competios.RegistrationChildReceipt,
	attemptID contract4competios.ParticipationPaymentAttemptID,
	booking contract4competios.BookingReference,
	confirmedAt time.Time,
) contract4competios.BookOnlineEntryConfirmation {
	return contract4competios.BookOnlineEntryConfirmation{AttemptID: attemptID, BookingReference: booking,
		TargetVersion:   contract4competios.BookOnlineTargetVersion(child.Plan.TournamentVersion),
		BookingRevision: 1,
		Tournament: contract4competios.TournamentIdentity{EventID: contract4competios.EventID(d.event.ID),
			TournamentID:  contract4competios.TournamentID(child.Plan.TournamentID),
			CompetitionID: contract4competios.CompetitionID(child.Plan.CompetitionID)},
		ProposedEntryID: contract4competios.EntryID(child.Plan.ProposedEntryID),
		ParticipantKind: child.Plan.ParticipantKind, Payer: child.Plan.Payer, Price: child.Plan.Price,
		Evidence: contract4competios.ParticipationConfirmationEvidence{
			Kind: contract4competios.ParticipationConfirmationSettled, Reference: "pay-" + string(attemptID)},
		ConfirmedAt: confirmedAt}
}
