package seriesinteraction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competioscontract"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

type fixtureAuthority struct {
	allowed   bool
	denyIssue bool
}

type orderedIssueBoundary struct{ steps []string }

type resolveTrace struct {
	mu    sync.Mutex
	steps []string
}

func (t *resolveTrace) add(step string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.steps = append(t.steps, step)
}
func (t *resolveTrace) snapshot() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.steps...)
}
func (t *resolveTrace) reset() { t.mu.Lock(); defer t.mu.Unlock(); t.steps = nil }

type tracedResolveAuthority struct {
	trace *resolveTrace
	allow bool
}

func (a tracedResolveAuthority) AuthorizeInteractionIssue(context.Context, Subject, StoredInteraction) error {
	return nil
}
func (a tracedResolveAuthority) AuthorizeInteraction(context.Context, Subject, StoredInteraction, competioscontract.InteractionAction) error {
	a.trace.add("authority")
	if !a.allow {
		return errors.New("denied")
	}
	return nil
}

type tracedResolveRegistry struct{ trace *resolveTrace }

func (r tracedResolveRegistry) ValidateBinding(context.Context, Subject, competioscontract.OperationRef, competioscontract.BindingRef, competioscontract.InteractionPurpose) error {
	r.trace.add("binding")
	return nil
}
func (r tracedResolveRegistry) ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, competioscontract.TournamentNavigationTarget) error {
	return nil
}

func (b *orderedIssueBoundary) AuthorizeInteractionIssue(context.Context, Subject, StoredInteraction) error {
	b.steps = append(b.steps, "authority")
	return nil
}
func (b *orderedIssueBoundary) AuthorizeInteraction(context.Context, Subject, StoredInteraction, competioscontract.InteractionAction) error {
	return nil
}
func (b *orderedIssueBoundary) ValidateBinding(context.Context, Subject, competioscontract.OperationRef, competioscontract.BindingRef, competioscontract.InteractionPurpose) error {
	b.steps = append(b.steps, "binding")
	return nil
}
func (b *orderedIssueBoundary) ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, competioscontract.TournamentNavigationTarget) error {
	return nil
}

type editionBindingRegistry struct {
	expectedPrincipal competioscontract.AuthenticatedPrincipalRef
	edition           string
	binding           competioscontract.BindingRef
	purpose           competioscontract.InteractionPurpose
}

func (b editionBindingRegistry) ValidateBinding(context.Context, Subject, competioscontract.OperationRef, competioscontract.BindingRef, competioscontract.InteractionPurpose) error {
	return nil
}
func (b editionBindingRegistry) ValidatePersonalNavigation(_ context.Context, subject Subject, stored StoredInteraction, target competioscontract.TournamentNavigationTarget) error {
	if subject.PrincipalRef != b.expectedPrincipal || stored.BindingRef != b.binding || stored.Purpose != b.purpose || target.EditionSlug != b.edition || target.SeriesSlug != "crcc" {
		return errors.New("target is not bound to this subject and edition")
	}
	return nil
}

func (a *fixtureAuthority) AuthorizeInteractionIssue(context.Context, Subject, StoredInteraction) error {
	if !a.allowed || a.denyIssue {
		return errors.New("denied")
	}
	return nil
}

func (a *fixtureAuthority) ValidateBinding(context.Context, Subject, competioscontract.OperationRef, competioscontract.BindingRef, competioscontract.InteractionPurpose) error {
	if !a.allowed {
		return errors.New("denied")
	}
	return nil
}

func (a *fixtureAuthority) ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, competioscontract.TournamentNavigationTarget) error {
	if !a.allowed {
		return errors.New("denied")
	}
	return nil
}

func fixtureTelegramSubject() competioscontract.InteractionSubject {
	return competioscontract.InteractionSubject{PrincipalRef: "account-a", TelegramUserRef: "telegram-user-a"}
}

func testOperationRef() competioscontract.OperationRef { return "op1.MDEyMzQ1Njc4OWFiY2RlZg" }
func testBindingRef() competioscontract.BindingRef     { return "br1.MDEyMzQ1Njc4OWFiY2RlZg" }

func (a *fixtureAuthority) AuthorizeInteraction(context.Context, Subject, StoredInteraction, competioscontract.InteractionAction) error {
	if !a.allowed {
		return errors.New("denied")
	}
	return nil
}

type fixtureSource struct {
	mu           sync.Mutex
	projection   competioscontract.PersonalTournamentStatusProjection
	executeCalls int
	findCalls    int
	failExecute  bool
	receipts     map[string]competioscontract.PersonalTournamentStatusProjection
}

type seriesSourceFixture struct {
	repository *seriesmemory.Repository
	binding    SeriesCommandBinding
}

func (f *seriesSourceFixture) DiscoverTournamentSeries(context.Context, competioscontract.BotProfileID) ([]competioscontract.PublicTournamentSeriesProjection, error) {
	return nil, nil
}
func (f *seriesSourceFixture) PublicTournamentEdition(context.Context, competioscontract.BotProfileID, string, string) (competioscontract.PublicTournamentEditionProjection, error) {
	return competioscontract.PublicTournamentEditionProjection{}, nil
}
func (f *seriesSourceFixture) CurrentInteractionProjection(ctx context.Context, subject Subject, interaction StoredInteraction) (competioscontract.PersonalTournamentStatusProjection, error) {
	aggregate, err := f.repository.Get(ctx, f.binding.SpaceID)
	if err != nil {
		return competioscontract.PersonalTournamentStatusProjection{}, err
	}
	return f.BuildPersonalSeriesProjection(ctx, subject, interaction, aggregate)
}
func (f *seriesSourceFixture) ResolveSeriesCommandBinding(context.Context, Subject, StoredInteraction) (SeriesCommandBinding, error) {
	return f.binding, nil
}
func (f *seriesSourceFixture) BuildPersonalSeriesProjection(_ context.Context, _ Subject, _ StoredInteraction, aggregate *series.Series) (competioscontract.PersonalTournamentStatusProjection, error) {
	commitment := aggregate.Applications[f.binding.CreatorID].Commitments[f.binding.EditionID]
	return competioscontract.PersonalTournamentStatusProjection{ApplicationState: string(aggregate.Applications[f.binding.CreatorID].State), CommitmentState: string(commitment.State), ProjectionVersion: fmt.Sprintf("v%d", aggregate.Version)}, nil
}

func (s *fixtureSource) DiscoverTournamentSeries(context.Context, competioscontract.BotProfileID) ([]competioscontract.PublicTournamentSeriesProjection, error) {
	return []competioscontract.PublicTournamentSeriesProjection{{Slug: "crcc", Name: "CRCC", Official: true, MinimumParties: 8, TargetParties: 16, MaximumParties: 16, Navigation: competioscontract.TournamentNavigationTarget{Kind: competioscontract.TournamentNavigationSeries, SeriesSlug: "crcc"}, ProjectionVersion: "catalogue-v1"}}, nil
}
func (s *fixtureSource) PublicTournamentEdition(context.Context, competioscontract.BotProfileID, string, string) (competioscontract.PublicTournamentEditionProjection, error) {
	return competioscontract.PublicTournamentEditionProjection{Slug: "season-1", Name: "CRCC Season 1", State: "enrolling", ConfirmedParties: 8, MaximumParties: 16, Bracket: competioscontract.TournamentNavigationTarget{Kind: competioscontract.TournamentNavigationEdition, SeriesSlug: "crcc", EditionSlug: "season-1"}, ProjectionVersion: "edition-v1"}, nil
}
func (s *fixtureSource) CurrentInteractionProjection(context.Context, Subject, StoredInteraction) (competioscontract.PersonalTournamentStatusProjection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneProjection(s.projection), nil
}
func (s *fixtureSource) ExecuteInteractionAction(_ context.Context, _ Subject, _ StoredInteraction, action competioscontract.InteractionAction, commandID, version string) (competioscontract.PersonalTournamentStatusProjection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.executeCalls++
	if s.receipts == nil {
		s.receipts = map[string]competioscontract.PersonalTournamentStatusProjection{}
	}
	completed := s.projection
	completed.CommitmentState = string(action) + "ed"
	completed.ProjectionVersion = "v2"
	s.receipts[commandID] = completed
	s.projection = completed
	if s.failExecute {
		return competioscontract.PersonalTournamentStatusProjection{}, errors.New("timeout after commit")
	}
	return completed, nil
}
func (s *fixtureSource) FindInteractionCommand(_ context.Context, _ Subject, _ StoredInteraction, _ competioscontract.InteractionAction, commandID, _ string) (competioscontract.PersonalTournamentStatusProjection, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.findCalls++
	value, ok := s.receipts[commandID]
	return value, ok, nil
}

func (s *fixtureSource) calls() (execute, find int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.executeCalls, s.findCalls
}

func newFixture(t *testing.T) (*Service, *MemoryRepository, *fixtureAuthority, *fixtureSource, *time.Time) {
	t.Helper()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repo := &MemoryRepository{Now: func() time.Time { return now }}
	authority := &fixtureAuthority{allowed: true}
	source := &fixtureSource{projection: competioscontract.PersonalTournamentStatusProjection{ApplicationState: "approved", CommitmentState: "invited", Qualifier: &competioscontract.PersonalQualifierProjection{State: "not-started", Registration: competioscontract.TournamentNavigationTarget{Kind: competioscontract.TournamentNavigationQualifier, SeriesSlug: "crcc", EditionSlug: "season-1"}}, EntryRoster: &competioscontract.PersonalEntryRosterProjection{Members: []competioscontract.PersonalEventRosterMemberProjection{{Role: competioscontract.EventRosterRoleCreator}, {Role: competioscontract.EventRosterRoleCommunityChampion}}}, ProjectionVersion: "v1"}}
	binder, err := NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(repo, authority, source, binder, authority, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return service, repo, authority, source, &now
}

func issue(t *testing.T, service *Service, now time.Time, actions ...competioscontract.InteractionAction) competioscontract.InteractionHandle {
	t.Helper()
	handle, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: actions, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return handle
}
func callback(t *testing.T, service *Service, handle competioscontract.InteractionHandle, action competioscontract.InteractionAction, version string) competioscontract.InteractionCallback {
	t.Helper()
	value, err := service.EncodeCallback(handle, action, version)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func execute(t *testing.T, service *Service, value competioscontract.InteractionCallback) competioscontract.InteractionOutcome {
	t.Helper()
	outcome, err := service.ExecuteInteraction(context.Background(), competioscontract.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: competioscontract.InteractionSurfaceTelegram, Callback: value})
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestInteractionContractSeparatesPublicAndPrivateData(t *testing.T) {
	service, _, _, _, now := newFixture(t)
	public, err := service.DiscoverTournamentSeries(context.Background(), competioscontract.TournamentSeriesDiscoveryRequest{BotProfileID: "chess-raiders-bot"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"contact", "reviewerNotes", "declineReason", "internal-series"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("public discovery leaked %q: %s", private, encoded)
		}
	}
	edition, err := service.GetPublicTournamentEdition(context.Background(), competioscontract.TournamentEditionRequest{BotProfileID: "chess-raiders-bot", SeriesSlug: "crcc", EditionSlug: "season-1"})
	if err != nil || edition.Slug != "season-1" || edition.ProjectionVersion == "" {
		t.Fatalf("public edition=%+v err=%v", edition, err)
	}
	handle := issue(t, service, *now, competioscontract.InteractionActionRefresh)
	resolved, err := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(resolved)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"contact", "reviewerNotes", "declineReason", "internal-series"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("personal projection leaked %q: %s", private, encoded)
		}
	}
	if resolved.Projection.Qualifier.Registration.Kind != competioscontract.TournamentNavigationQualifier || resolved.Projection.EntryRoster.Members[1].Role != competioscontract.EventRosterRoleCommunityChampion {
		t.Fatalf("safe qualifier/roster display projection was lost: %+v", resolved.Projection)
	}
}

func TestInteractionRejectsForwardingWrongBotExpiryRevocationAndStaleWithoutEffects(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	handle := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite)
	data := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	for _, request := range []competioscontract.ExecuteInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: competioscontract.InteractionSubject{PrincipalRef: "account-b", TelegramUserRef: "telegram-user-b"}, Surface: competioscontract.InteractionSurfaceTelegram, Callback: data},
		{BotProfileID: "other-bot", Subject: fixtureTelegramSubject(), Surface: competioscontract.InteractionSurfaceTelegram, Callback: data},
	} {
		outcome, err := service.ExecuteInteraction(context.Background(), request)
		if err != nil || outcome.Status != competioscontract.InteractionOutcomeForbidden {
			t.Fatalf("forwarding outcome=%+v err=%v", outcome, err)
		}
	}
	if source.executeCalls != 0 {
		t.Fatalf("forwarded token executed %d calls", source.executeCalls)
	}
	stale := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "wrong")
	if outcome := execute(t, service, stale); outcome.Status != competioscontract.InteractionOutcomeStale {
		t.Fatalf("stale=%+v", outcome)
	}
	if source.executeCalls != 0 {
		t.Fatalf("stale callback executed %d calls", source.executeCalls)
	}
	if err := service.RevokeInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram}); err != nil {
		t.Fatal(err)
	}
	if outcome := execute(t, service, data); outcome.Status != competioscontract.InteractionOutcomeExpired {
		t.Fatalf("revoked=%+v", outcome)
	}
	expired, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceTelegram, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	if outcome := execute(t, service, callback(t, service, expired, competioscontract.InteractionActionAcceptInvite, "v1")); outcome.Status != competioscontract.InteractionOutcomeExpired {
		t.Fatalf("expired=%+v", outcome)
	}
}

func TestInteractionResolveChecksIdentityThenAuthorityBeforeBinding(t *testing.T) {
	_, repo, _, source, now := newFixture(t)
	trace := &resolveTrace{}
	authority := &tracedResolveAuthority{trace: trace, allow: true}
	registry := tracedResolveRegistry{trace: trace}
	binder, err := NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(repo, authority, source, binder, registry, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	handle := issue(t, service, *now, competioscontract.InteractionActionRefresh)
	requests := []competioscontract.ResolveInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: competioscontract.InteractionSubject{PrincipalRef: "wrong", TelegramUserRef: "wrong"}, Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram},
		{BotProfileID: "wrong-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram},
	}
	for _, request := range requests {
		trace.reset()
		outcome, resolveErr := service.ResolveInteraction(context.Background(), request)
		if resolveErr != nil || outcome.Status != competioscontract.InteractionOutcomeForbidden || len(trace.snapshot()) != 0 {
			t.Fatalf("request=%+v outcome=%+v err=%v steps=%v", request, outcome, resolveErr, trace.snapshot())
		}
	}
	trace.reset()
	authority.allow = false
	outcome, resolveErr := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if resolveErr != nil || outcome.Status != competioscontract.InteractionOutcomeForbidden || !reflect.DeepEqual(trace.snapshot(), []string{"authority"}) {
		t.Fatalf("denied outcome=%+v err=%v steps=%v", outcome, resolveErr, trace.snapshot())
	}
	trace.reset()
	authority.allow = true
	if _, resolveErr = service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram}); resolveErr != nil || !reflect.DeepEqual(trace.snapshot(), []string{"authority", "binding"}) {
		t.Fatalf("allowed err=%v steps=%v", resolveErr, trace.snapshot())
	}
}

func TestInteractionRetriesConflictAuthorityAndCrashRefresh(t *testing.T) {
	service, _, authority, source, now := newFixture(t)
	handle := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite, competioscontract.InteractionActionDeclineInvite)
	accept := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeCompleted {
		t.Fatalf("first=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("calls=%d", source.executeCalls)
	}
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeCompleted {
		t.Fatalf("retry=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("retry duplicated domain call: %d", source.executeCalls)
	}
	if outcome := execute(t, service, callback(t, service, handle, competioscontract.InteractionActionDeclineInvite, "v1")); outcome.Status != competioscontract.InteractionOutcomeStale {
		t.Fatalf("conflicting action=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("conflict mutated %d", source.executeCalls)
	}
	authority.allowed = false
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeForbidden {
		t.Fatalf("authority before replay=%+v", outcome)
	}

	service, _, _, source, now = newFixture(t)
	source.failExecute = true
	handle = issue(t, service, *now, competioscontract.InteractionActionAcceptInvite)
	accept = callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeInFlight {
		t.Fatalf("timeout=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("timeout calls=%d", source.executeCalls)
	}
	refresh, err := service.RefreshInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	if refresh.Status != competioscontract.InteractionOutcomeCompleted || source.findCalls != 1 || source.executeCalls != 1 {
		t.Fatalf("refresh=%+v find=%d calls=%d", refresh, source.findCalls, source.executeCalls)
	}
}

func TestCallbackIsCompactOpaqueAndFailuresHaveNoEffects(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite)
	data := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	if len(data.Data) > 64 || strings.Contains(data.Data, "internal-series") || strings.Contains(data.Data, "telegram-user-a") {
		t.Fatalf("unsafe callback %q", data.Data)
	}
	if outcome := execute(t, service, competioscontract.InteractionCallback{Data: strings.Repeat("x", 65)}); outcome.Status != competioscontract.InteractionOutcomeValidation {
		t.Fatalf("long callback=%+v", outcome)
	}
	if source.executeCalls != 0 {
		t.Fatalf("invalid callback mutated")
	}
	stored, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil {
		t.Fatal(err)
	}
	if stored.Hash == string(handle) || strings.Contains(stored.Hash, string(handle)) {
		t.Fatalf("repository stored raw handle: %+v", stored)
	}
}

func TestInteractionClosedMatrixAndProductPrincipalBinding(t *testing.T) {
	service, _, _, _, now := newFixture(t)
	for _, request := range []competioscontract.IssueInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeQualifier, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)},
		{BotProfileID: "chess-raiders-bot", Subject: competioscontract.InteractionSubject{TelegramUserRef: "telegram-user-a"}, Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)},
	} {
		if _, err := service.IssueInteraction(context.Background(), request); !errors.Is(err, ErrInvalidInteraction) {
			t.Fatalf("issue=%+v err=%v", request, err)
		}
	}
	web := competioscontract.InteractionSubject{PrincipalRef: "account-a"}
	handle, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: web, Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceWeb, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	callback := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	outcome, err := service.ExecuteInteraction(context.Background(), competioscontract.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: web, Surface: competioscontract.InteractionSurfaceWeb, Callback: callback})
	if err != nil || outcome.Status != competioscontract.InteractionOutcomeCompleted {
		t.Fatalf("web outcome=%+v err=%v", outcome, err)
	}
}

func TestInteractionAtomicReserveLinkAndRefreshCurrentProjection(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite, competioscontract.InteractionActionDeclineInvite)
	accept := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	decline := callback(t, service, handle, competioscontract.InteractionActionDeclineInvite, "v1")
	var wg sync.WaitGroup
	results := make(chan competioscontract.InteractionOutcome, 2)
	for _, callback := range []competioscontract.InteractionCallback{accept, decline} {
		wg.Add(1)
		go func(callback competioscontract.InteractionCallback) {
			defer wg.Done()
			outcome, err := service.ExecuteInteraction(context.Background(), competioscontract.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: competioscontract.InteractionSurfaceTelegram, Callback: callback})
			if err != nil {
				t.Errorf("execute: %v", err)
			}
			results <- outcome
		}(callback)
	}
	wg.Wait()
	close(results)
	completed, stale := 0, 0
	for result := range results {
		if result.Status == competioscontract.InteractionOutcomeCompleted {
			completed++
		}
		if result.Status == competioscontract.InteractionOutcomeStale {
			stale++
		}
	}
	if completed != 1 || stale != 1 {
		t.Fatalf("completed=%d stale=%d", completed, stale)
	}
	if executeCalls, _ := source.calls(); executeCalls != 1 {
		t.Fatalf("domain calls=%d", executeCalls)
	}
	stored, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil || stored.LastCommandID == "" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	// A completed receipt may be stale by the time refresh runs. Refresh must
	// return the current projection, not the old receipt projection.
	source.mu.Lock()
	source.projection.ProjectionVersion = "v3"
	source.mu.Unlock()
	refreshed, err := service.RefreshInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if err != nil || refreshed.ProjectionVersion != "v3" || refreshed.Action != competioscontract.InteractionActionRefresh {
		t.Fatalf("refresh=%+v err=%v", refreshed, err)
	}
}

func TestInteractionDeepCopiesRepositoryAndProjectionBoundaries(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, competioscontract.InteractionActionRefresh)
	stored, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil {
		t.Fatal(err)
	}
	stored.AllowedActions[0] = competioscontract.InteractionActionAcceptInvite
	again, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil || again.AllowedActions[0] != competioscontract.InteractionActionRefresh {
		t.Fatalf("repository leaked nested mutation: %+v err=%v", again, err)
	}
	if _, err := repo.Update(context.Background(), hashHandle(handle), func(value *StoredInteraction) error {
		value.AllowedActions[0] = competioscontract.InteractionActionAcceptInvite
		return errors.New("abort")
	}); err == nil {
		t.Fatal("expected aborted update")
	}
	again, err = repo.Get(context.Background(), hashHandle(handle))
	if err != nil || again.AllowedActions[0] != competioscontract.InteractionActionRefresh {
		t.Fatalf("aborted update leaked nested mutation: %+v err=%v", again, err)
	}
	resolved, err := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	resolved.Projection.EntryRoster.Members[0].DisplayName = "mutated"
	resolved.Projection.Qualifier.State = "mutated"
	second, err := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if err != nil || second.Projection.EntryRoster.Members[0].DisplayName != "" || second.Projection.Qualifier.State != "not-started" {
		t.Fatalf("projection leaked nested mutation: %+v err=%v", second, err)
	}
	// Ensure the fixture source itself did not retain caller-owned projection data.
	source.mu.Lock()
	defer source.mu.Unlock()
	if source.projection.Qualifier.State != "not-started" {
		t.Fatalf("source projection was mutated: %+v", source.projection)
	}
}

func TestInteractionResolveFailsClosedForCorruptMatrixAndDTOsHaveNoRawDomainIDs(t *testing.T) {
	service, repo, _, _, now := newFixture(t)
	handle, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeQualifier, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionOpenQualifier}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Update(context.Background(), hashHandle(handle), func(value *StoredInteraction) error {
		value.AllowedActions = []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}
		return nil
	}); err == nil {
		t.Fatal("repository accepted corrupt purpose/action matrix")
	}
	for _, projection := range []any{
		competioscontract.PersonalQualifierProjection{},
		competioscontract.PersonalEntryRosterProjection{},
		competioscontract.PersonalPairingProjection{},
	} {
		typeOf := reflect.TypeOf(projection)
		for index := 0; index < typeOf.NumField(); index++ {
			name := strings.ToLower(typeOf.Field(index).Name)
			for _, forbidden := range []string{"competitionid", "resultid", "rosterid", "participantid", "contestid", "relationid", "recordid"} {
				if name == forbidden {
					t.Fatalf("%s exposes raw %s", typeOf.Name(), typeOf.Field(index).Name)
				}
			}
		}
	}
	notification := reflect.TypeOf(competioscontract.TournamentNotificationProjection{})
	for index := 0; index < notification.NumField(); index++ {
		if notification.Field(index).Name == "Body" || notification.Field(index).Name == "Title" {
			t.Fatalf("notification exposes arbitrary text: %s", notification.Field(index).Name)
		}
	}
}

func TestInteractionIssueAuthorizesBeforeHandlePersistence(t *testing.T) {
	service, repo, authority, _, now := newFixture(t)
	authority.denyIssue = true
	service.random = func(value []byte) error {
		clear(value)
		return nil
	}
	_, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("issue err=%v", err)
	}
	handle := competioscontract.InteractionHandle("AAAAAAAAAAAAAAAAAAAAAAAA")
	if _, err := repo.Get(context.Background(), hashHandle(handle)); !errors.Is(err, ErrInteractionNotFound) {
		t.Fatalf("unauthorised issue persisted handle: %v", err)
	}
}

func TestInteractionIssueAuthorizesBeforeBindingLookup(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	binder, err := NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	boundary := &orderedIssueBoundary{}
	service, err := New(&MemoryRepository{Now: func() time.Time { return now }}, boundary, &fixtureSource{projection: competioscontract.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}}, binder, boundary, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)})
	if err != nil || !reflect.DeepEqual(boundary.steps, []string{"authority", "binding"}) {
		t.Fatalf("err=%v steps=%v", err, boundary.steps)
	}
}

func TestInteractionSharedOperationExecutesOnceAcrossSurfaces(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	issueFor := func(surface competioscontract.InteractionSurface, subject competioscontract.InteractionSubject) competioscontract.InteractionHandle {
		handle, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: subject, Purpose: competioscontract.InteractionPurposeCommitment, Surface: surface, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	telegram := issueFor(competioscontract.InteractionSurfaceTelegram, fixtureTelegramSubject())
	webSubject := competioscontract.InteractionSubject{PrincipalRef: fixtureTelegramSubject().PrincipalRef}
	web := issueFor(competioscontract.InteractionSurfaceWeb, webSubject)
	requests := []competioscontract.ExecuteInteractionRequest{{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: competioscontract.InteractionSurfaceTelegram, Callback: callback(t, service, telegram, competioscontract.InteractionActionAcceptInvite, "v1")}, {BotProfileID: "chess-raiders-bot", Subject: webSubject, Surface: competioscontract.InteractionSurfaceWeb, Callback: callback(t, service, web, competioscontract.InteractionActionAcceptInvite, "v1")}}
	var wg sync.WaitGroup
	for _, request := range requests {
		wg.Add(1)
		go func(request competioscontract.ExecuteInteractionRequest) {
			defer wg.Done()
			outcome, err := service.ExecuteInteraction(context.Background(), request)
			if err != nil || outcome.Status != competioscontract.InteractionOutcomeCompleted && outcome.Status != competioscontract.InteractionOutcomeInFlight {
				t.Errorf("outcome=%+v err=%v", outcome, err)
			}
		}(request)
	}
	wg.Wait()
	if calls, _ := source.calls(); calls != 1 {
		t.Fatalf("cross-surface domain calls=%d", calls)
	}
}

func TestInteractionSharedOperationRejectsCompetingAcceptAndDeclineAcrossSurfaces(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	issueFor := func(surface competioscontract.InteractionSurface, subject competioscontract.InteractionSubject, action competioscontract.InteractionAction) competioscontract.InteractionHandle {
		handle, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: subject, Purpose: competioscontract.InteractionPurposeCommitment, Surface: surface, AllowedActions: []competioscontract.InteractionAction{action}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	telegramSubject := fixtureTelegramSubject()
	webSubject := competioscontract.InteractionSubject{PrincipalRef: telegramSubject.PrincipalRef}
	telegram := issueFor(competioscontract.InteractionSurfaceTelegram, telegramSubject, competioscontract.InteractionActionAcceptInvite)
	web := issueFor(competioscontract.InteractionSurfaceWeb, webSubject, competioscontract.InteractionActionDeclineInvite)
	requests := []competioscontract.ExecuteInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: telegramSubject, Surface: competioscontract.InteractionSurfaceTelegram, Callback: callback(t, service, telegram, competioscontract.InteractionActionAcceptInvite, "v1")},
		{BotProfileID: "chess-raiders-bot", Subject: webSubject, Surface: competioscontract.InteractionSurfaceWeb, Callback: callback(t, service, web, competioscontract.InteractionActionDeclineInvite, "v1")},
	}
	results := make(chan competioscontract.InteractionOutcome, 2)
	var wg sync.WaitGroup
	for _, request := range requests {
		wg.Add(1)
		go func(request competioscontract.ExecuteInteractionRequest) {
			defer wg.Done()
			outcome, err := service.ExecuteInteraction(context.Background(), request)
			if err != nil {
				t.Errorf("execute: %v", err)
			}
			results <- outcome
		}(request)
	}
	wg.Wait()
	close(results)
	completed, stale := 0, 0
	for outcome := range results {
		if outcome.Status == competioscontract.InteractionOutcomeCompleted {
			completed++
		}
		if outcome.Status == competioscontract.InteractionOutcomeStale {
			stale++
		}
	}
	if completed != 1 || stale != 1 {
		t.Fatalf("completed=%d stale=%d", completed, stale)
	}
	if calls, _ := source.calls(); calls != 1 {
		t.Fatalf("accept/decline executed %d domain effects", calls)
	}
}

func TestCompletedReceiptCannotReplayAcrossBindingOrBotForSameOperation(t *testing.T) {
	service, repo, _, _, now := newFixture(t)
	first := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite)
	accept := callback(t, service, first, competioscontract.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeCompleted {
		t.Fatalf("first=%+v", outcome)
	}
	firstStored, err := repo.Get(context.Background(), hashHandle(first))
	if err != nil {
		t.Fatal(err)
	}
	command, err := repo.GetCommand(context.Background(), hashString(firstStored.LastCommandID))
	if err != nil {
		t.Fatal(err)
	}
	secondBinding := competioscontract.BindingRef("br1.YWJjZGVmZ2hpamtsbW5vcHFycw")
	second, err := service.IssueInteraction(context.Background(), competioscontract.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceTelegram, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: secondBinding, ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	secondStored, err := repo.Get(context.Background(), hashHandle(second))
	if err != nil {
		t.Fatal(err)
	}
	if OperationKey(firstStored) == OperationKey(secondStored) {
		t.Fatal("different bindings shared an operation key")
	}
	if _, err := service.completedOutcome(context.Background(), subject("chess-raiders-bot", fixtureTelegramSubject()), secondStored, command, second); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("cross-binding replay err=%v", err)
	}
	crossBot := secondStored
	crossBot.BotProfileID = "other-bot"
	if OperationKey(secondStored) == OperationKey(crossBot) {
		t.Fatal("different bots shared an operation key")
	}
	if _, err := service.completedOutcome(context.Background(), subject("other-bot", fixtureTelegramSubject()), crossBot, command, second); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("cross-bot replay err=%v", err)
	}
}

func TestStoredCompletedCommandRejectsIrrelevantEnvelopeData(t *testing.T) {
	projection := competioscontract.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
	base := StoredCommand{Hash: hashString("command"), CommandID: "command", OperationKey: hashString("operation"), State: CommandCompleted, Action: competioscontract.InteractionActionAcceptInvite, Version: "v1", CreatedAt: time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC), CompletedAt: time.Date(2026, 8, 5, 12, 0, 1, 0, time.UTC), Outcome: competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeCompleted, Action: competioscontract.InteractionActionAcceptInvite, Projection: &projection, ProjectionVersion: "v1"}}
	if !ValidateStoredCommand(base) {
		t.Fatal("valid completed command rejected")
	}
	mutations := []func(*StoredCommand){
		func(value *StoredCommand) { value.Outcome.Handle = "unexpected" },
		func(value *StoredCommand) {
			value.Outcome.Public = &competioscontract.PublicTournamentSeriesProjection{}
		},
		func(value *StoredCommand) {
			value.Outcome.Notification = &competioscontract.TournamentNotificationProjection{}
		},
		func(value *StoredCommand) { value.Outcome.RetryAfter = base.CompletedAt.Add(time.Second) },
		func(value *StoredCommand) { value.Outcome.ProjectionVersion = "other" },
		func(value *StoredCommand) { value.Outcome.Action = competioscontract.InteractionActionDeclineInvite },
	}
	for index, mutate := range mutations {
		candidate := cloneCommand(base)
		mutate(&candidate)
		if ValidateStoredCommand(candidate) {
			t.Fatalf("mutation %d accepted", index)
		}
	}
}

func TestInteractionRejectsNonCanonicalNavigationAtServiceBoundary(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	source.mu.Lock()
	source.projection.Pairing = &competioscontract.PersonalPairingProjection{State: "ready", Battle: competioscontract.TournamentNavigationTarget{Kind: competioscontract.TournamentNavigationBattle, SeriesSlug: "crcc", EditionSlug: "season-1", OpaqueRef: "https://evil.example/battle"}}
	source.mu.Unlock()
	handle := issue(t, service, *now, competioscontract.InteractionActionRefresh)
	if _, err := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("off-origin navigation err=%v", err)
	}
}

func TestInteractionRejectsPersonalNavigationForWrongSubjectOrEdition(t *testing.T) {
	_, repo, authority, source, now := newFixture(t)
	registry := editionBindingRegistry{expectedPrincipal: fixtureTelegramSubject().PrincipalRef, edition: "season-1", binding: testBindingRef(), purpose: competioscontract.InteractionPurposeCommitment}
	binder, err := NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(repo, authority, source, binder, registry, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	handle := issue(t, service, *now, competioscontract.InteractionActionRefresh)
	source.mu.Lock()
	source.projection.Qualifier.Registration.EditionSlug = "other-edition"
	source.mu.Unlock()
	if _, err := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("cross-edition err=%v", err)
	}
	if outcome, err := service.ResolveInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: competioscontract.InteractionSubject{PrincipalRef: "account-b", TelegramUserRef: "telegram-b"}, Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram}); err != nil || outcome.Status != competioscontract.InteractionOutcomeForbidden {
		t.Fatalf("cross-subject outcome=%+v err=%v", outcome, err)
	}
}

func TestInteractionRefreshRecoversReservationBeforeDomainExecute(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite)
	stored, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil {
		t.Fatal(err)
	}
	id := commandID(stored, competioscontract.InteractionActionAcceptInvite, "v1")
	command := StoredCommand{Hash: hashString(id), CommandID: id, OperationKey: OperationKey(stored), State: CommandInFlight, Action: competioscontract.InteractionActionAcceptInvite, Version: "v1", CreatedAt: now.UTC(), LeaseExpiresAt: now.UTC().Add(30 * time.Second)}
	if _, _, err := repo.ReserveAndLinkCommand(context.Background(), stored.Hash, command); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(31 * time.Second)
	refreshed, err := service.RefreshInteraction(context.Background(), competioscontract.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: competioscontract.InteractionSurfaceTelegram})
	if err != nil || refreshed.Status != competioscontract.InteractionOutcomeCompleted {
		t.Fatalf("refresh=%+v err=%v", refreshed, err)
	}
	if calls, _ := source.calls(); calls != 1 {
		t.Fatalf("recovery domain calls=%d", calls)
	}
	receipt, err := repo.GetCommand(context.Background(), command.Hash)
	if err != nil || receipt.State != CommandCompleted || receipt.Outcome.Action != competioscontract.InteractionActionAcceptInvite {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
}

func TestInteractionExecuteSettlesCrashAfterEffectBeforeLeaseRetry(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	source.failExecute = true // fixture commits the source receipt, then loses its reply.
	handle := issue(t, service, *now, competioscontract.InteractionActionAcceptInvite)
	accept := callback(t, service, handle, competioscontract.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeInFlight {
		t.Fatalf("first=%+v", outcome)
	}
	*now = now.Add(31 * time.Second)
	if outcome := execute(t, service, accept); outcome.Status != competioscontract.InteractionOutcomeCompleted {
		t.Fatalf("recovery=%+v", outcome)
	}
	if calls, finds := source.calls(); calls != 1 || finds == 0 {
		t.Fatalf("effects=%d receiptLookups=%d", calls, finds)
	}
}

func TestSeriesProjectionSourceUsesAggregateTransactionReceiptConformance(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := seriesmemory.NewRepository()
	creator, edition := series.CreatorID("creator-a"), series.EditionID("season-1")
	aggregate := &series.Series{SpaceID: "series-space", Slug: "crcc", Name: "CRCC", Visibility: series.VisibilityPublic, ConfirmedCapacity: 16, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{creator: {CreatorID: creator, State: series.ApplicationApproved, Commitments: map[series.EditionID]series.Commitment{edition: {State: series.CommitmentInvited, EditionID: edition, RecipientID: creator, TermsVersion: "terms-v1"}}}}, Commands: map[series.CommandID]series.CommandReceipt{}}
	if err := repository.Create(context.Background(), aggregate); err != nil {
		t.Fatal(err)
	}
	domainService, err := series.NewService(repository, &seriestest.Spaces{}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{}, &seriestest.Editions{Capacity: 16, TermsVersion: "terms-v1"}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	fixture := &seriesSourceFixture{repository: repository, binding: SeriesCommandBinding{SpaceID: aggregate.SpaceID, CreatorID: creator, EditionID: edition, CallerSubjectID: string(creator), ExpectedVersion: 1}}
	source := &SeriesProjectionSource{Reader: fixture, Service: domainService, Repository: repository, Bindings: fixture, Projector: fixture}
	interaction := StoredInteraction{Hash: hashString("source-conformance"), BotProfileID: "bot", PrincipalRef: IdentityDigest(hashString("principal")), Purpose: competioscontract.InteractionPurposeCommitment, Surface: competioscontract.InteractionSurfaceWeb, AllowedActions: []competioscontract.InteractionAction{competioscontract.InteractionActionAcceptInvite, competioscontract.InteractionActionDeclineInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)}
	proof := ProjectionSourceCommandFixture{Subject: Subject{BotProfileID: "bot", PrincipalRef: competioscontract.AuthenticatedPrincipalRef(creator)}, Interaction: interaction, Action: competioscontract.InteractionActionAcceptInvite, Conflict: competioscontract.InteractionActionDeclineInvite, CommandID: "source-command", Version: "v1"}
	if err := CheckProjectionSourceCommandConformance(context.Background(), source, proof); err != nil {
		t.Fatalf("real Series source: %v", err)
	}
	stored, err := repository.Get(context.Background(), aggregate.SpaceID)
	if err != nil || len(stored.Commands) != 1 || stored.Applications[creator].Commitments[edition].State != series.CommitmentAccepted {
		t.Fatalf("aggregate=%+v err=%v", stored, err)
	}

	broken := &fixtureSource{projection: competioscontract.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}}
	if err := CheckProjectionSourceCommandConformance(context.Background(), broken, proof); err == nil {
		t.Fatal("conformance accepted deliberately non-idempotent source")
	}
}
