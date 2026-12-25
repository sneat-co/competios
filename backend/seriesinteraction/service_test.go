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

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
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
func (a tracedResolveAuthority) AuthorizeInteraction(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction) error {
	a.trace.add("authority")
	if !a.allow {
		return errors.New("denied")
	}
	return nil
}

type tracedResolveRegistry struct{ trace *resolveTrace }

func (r tracedResolveRegistry) ValidateBinding(context.Context, Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error {
	r.trace.add("binding")
	return nil
}
func (r tracedResolveRegistry) ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, contract4competios.TournamentNavigationTarget) error {
	return nil
}

func (b *orderedIssueBoundary) AuthorizeInteractionIssue(context.Context, Subject, StoredInteraction) error {
	b.steps = append(b.steps, "authority")
	return nil
}
func (b *orderedIssueBoundary) AuthorizeInteraction(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction) error {
	return nil
}
func (b *orderedIssueBoundary) ValidateBinding(context.Context, Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error {
	b.steps = append(b.steps, "binding")
	return nil
}
func (b *orderedIssueBoundary) ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, contract4competios.TournamentNavigationTarget) error {
	return nil
}

type editionBindingRegistry struct {
	expectedPrincipal contract4competios.AuthenticatedPrincipalRef
	edition           string
	binding           contract4competios.BindingRef
	purpose           contract4competios.InteractionPurpose
}

func (b editionBindingRegistry) ValidateBinding(context.Context, Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error {
	return nil
}
func (b editionBindingRegistry) ValidatePersonalNavigation(_ context.Context, subject Subject, stored StoredInteraction, target contract4competios.TournamentNavigationTarget) error {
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

func (a *fixtureAuthority) ValidateBinding(context.Context, Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error {
	if !a.allowed {
		return errors.New("denied")
	}
	return nil
}

func (a *fixtureAuthority) ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, contract4competios.TournamentNavigationTarget) error {
	if !a.allowed {
		return errors.New("denied")
	}
	return nil
}

func fixtureTelegramSubject() contract4competios.InteractionSubject {
	return contract4competios.InteractionSubject{PrincipalRef: "account-a", TelegramUserRef: "telegram-user-a"}
}

func testOperationRef() contract4competios.OperationRef { return "op1.MDEyMzQ1Njc4OWFiY2RlZg" }
func testBindingRef() contract4competios.BindingRef     { return "br1.MDEyMzQ1Njc4OWFiY2RlZg" }

func (a *fixtureAuthority) AuthorizeInteraction(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction) error {
	if !a.allowed {
		return errors.New("denied")
	}
	return nil
}

type fixtureSource struct {
	mu           sync.Mutex
	projection   contract4competios.PersonalTournamentStatusProjection
	executeCalls int
	findCalls    int
	failExecute  bool
	receipts     map[string]contract4competios.PersonalTournamentStatusProjection
}

type seriesSourceFixture struct {
	repository *seriesmemory.Repository
	binding    SeriesCommandBinding
}

func (f *seriesSourceFixture) DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	return nil, nil
}
func (f *seriesSourceFixture) PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error) {
	return contract4competios.PublicTournamentEditionProjection{}, nil
}
func (f *seriesSourceFixture) CurrentInteractionProjection(ctx context.Context, subject Subject, interaction StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	aggregate, err := f.repository.Get(ctx, f.binding.SpaceID)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	return f.BuildPersonalSeriesProjection(ctx, subject, interaction, aggregate)
}
func (f *seriesSourceFixture) ResolveSeriesCommandBinding(context.Context, Subject, StoredInteraction) (SeriesCommandBinding, error) {
	return f.binding, nil
}
func (f *seriesSourceFixture) BuildPersonalSeriesProjection(_ context.Context, _ Subject, _ StoredInteraction, aggregate *series.Series) (contract4competios.PersonalTournamentStatusProjection, error) {
	commitment := aggregate.Applications[f.binding.CreatorID].Commitments[f.binding.EditionID]
	return contract4competios.PersonalTournamentStatusProjection{ApplicationState: string(aggregate.Applications[f.binding.CreatorID].State), CommitmentState: string(commitment.State), ProjectionVersion: fmt.Sprintf("v%d", aggregate.Version)}, nil
}

func (s *fixtureSource) DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	return []contract4competios.PublicTournamentSeriesProjection{{Slug: "crcc", Name: "CRCC", Official: true, MinimumParties: 8, TargetParties: 16, MaximumParties: 16, Navigation: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationSeries, SeriesSlug: "crcc"}, ProjectionVersion: "catalogue-v1"}}, nil
}
func (s *fixtureSource) PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error) {
	return contract4competios.PublicTournamentEditionProjection{Slug: "season-1", Name: "CRCC Season 1", State: "enrolling", ConfirmedParties: 8, MaximumParties: 16, Bracket: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEdition, SeriesSlug: "crcc", EditionSlug: "season-1"}, ProjectionVersion: "edition-v1"}, nil
}
func (s *fixtureSource) CurrentInteractionProjection(context.Context, Subject, StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneProjection(s.projection), nil
}
func (s *fixtureSource) ExecuteInteractionAction(_ context.Context, _ Subject, _ StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.executeCalls++
	if s.receipts == nil {
		s.receipts = map[string]contract4competios.PersonalTournamentStatusProjection{}
	}
	completed := s.projection
	completed.CommitmentState = string(action) + "ed"
	completed.ProjectionVersion = "v2"
	s.receipts[commandID] = completed
	s.projection = completed
	if s.failExecute {
		return contract4competios.PersonalTournamentStatusProjection{}, errors.New("timeout after commit")
	}
	return completed, nil
}
func (s *fixtureSource) FindInteractionCommand(_ context.Context, _ Subject, _ StoredInteraction, _ contract4competios.InteractionAction, commandID, _ string) (contract4competios.PersonalTournamentStatusProjection, bool, error) {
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
	source := &fixtureSource{projection: contract4competios.PersonalTournamentStatusProjection{ApplicationState: "approved", CommitmentState: "invited", Qualifier: &contract4competios.PersonalQualifierProjection{State: "not-started", Registration: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationQualifier, SeriesSlug: "crcc", EditionSlug: "season-1"}}, EntryRoster: &contract4competios.PersonalEntryRosterProjection{Members: []contract4competios.PersonalEventRosterMemberProjection{{Role: contract4competios.EventRosterRoleCreator}, {Role: contract4competios.EventRosterRoleCommunityChampion}}}, ProjectionVersion: "v1"}}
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

func issue(t *testing.T, service *Service, now time.Time, actions ...contract4competios.InteractionAction) contract4competios.InteractionHandle {
	t.Helper()
	handle, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: actions, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return handle
}
func callback(t *testing.T, service *Service, handle contract4competios.InteractionHandle, action contract4competios.InteractionAction, version string) contract4competios.InteractionCallback {
	t.Helper()
	value, err := service.EncodeCallback(handle, action, version)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func execute(t *testing.T, service *Service, value contract4competios.InteractionCallback) contract4competios.InteractionOutcome {
	t.Helper()
	outcome, err := service.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: value})
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestInteractionContractSeparatesPublicAndPrivateData(t *testing.T) {
	service, _, _, _, now := newFixture(t)
	public, err := service.DiscoverTournamentSeries(context.Background(), contract4competios.TournamentSeriesDiscoveryRequest{BotProfileID: "chess-raiders-bot"})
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
	edition, err := service.GetPublicTournamentEdition(context.Background(), contract4competios.TournamentEditionRequest{BotProfileID: "chess-raiders-bot", SeriesSlug: "crcc", EditionSlug: "season-1"})
	if err != nil || edition.Slug != "season-1" || edition.ProjectionVersion == "" {
		t.Fatalf("public edition=%+v err=%v", edition, err)
	}
	handle := issue(t, service, *now, contract4competios.InteractionActionRefresh)
	resolved, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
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
	if resolved.Projection.Qualifier.Registration.Kind != contract4competios.TournamentNavigationQualifier || resolved.Projection.EntryRoster.Members[1].Role != contract4competios.EventRosterRoleCommunityChampion {
		t.Fatalf("safe qualifier/roster display projection was lost: %+v", resolved.Projection)
	}
}

func TestInteractionRejectsForwardingWrongBotExpiryRevocationAndStaleWithoutEffects(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	data := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	for _, request := range []contract4competios.ExecuteInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: contract4competios.InteractionSubject{PrincipalRef: "account-b", TelegramUserRef: "telegram-user-b"}, Surface: contract4competios.InteractionSurfaceTelegram, Callback: data},
		{BotProfileID: "other-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: data},
	} {
		outcome, err := service.ExecuteInteraction(context.Background(), request)
		if err != nil || outcome.Status != contract4competios.InteractionOutcomeForbidden {
			t.Fatalf("forwarding outcome=%+v err=%v", outcome, err)
		}
	}
	if source.executeCalls != 0 {
		t.Fatalf("forwarded token executed %d calls", source.executeCalls)
	}
	stale := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "wrong")
	if outcome := execute(t, service, stale); outcome.Status != contract4competios.InteractionOutcomeStale {
		t.Fatalf("stale=%+v", outcome)
	}
	if source.executeCalls != 0 {
		t.Fatalf("stale callback executed %d calls", source.executeCalls)
	}
	if err := service.RevokeInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram}); err != nil {
		t.Fatal(err)
	}
	if outcome := execute(t, service, data); outcome.Status != contract4competios.InteractionOutcomeExpired {
		t.Fatalf("revoked=%+v", outcome)
	}
	expired, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	if outcome := execute(t, service, callback(t, service, expired, contract4competios.InteractionActionAcceptInvite, "v1")); outcome.Status != contract4competios.InteractionOutcomeExpired {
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
	handle := issue(t, service, *now, contract4competios.InteractionActionRefresh)
	requests := []contract4competios.ResolveInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: contract4competios.InteractionSubject{PrincipalRef: "wrong", TelegramUserRef: "wrong"}, Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram},
		{BotProfileID: "wrong-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram},
	}
	for _, request := range requests {
		trace.reset()
		outcome, resolveErr := service.ResolveInteraction(context.Background(), request)
		if resolveErr != nil || outcome.Status != contract4competios.InteractionOutcomeForbidden || len(trace.snapshot()) != 0 {
			t.Fatalf("request=%+v outcome=%+v err=%v steps=%v", request, outcome, resolveErr, trace.snapshot())
		}
	}
	trace.reset()
	authority.allow = false
	outcome, resolveErr := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
	if resolveErr != nil || outcome.Status != contract4competios.InteractionOutcomeForbidden || !reflect.DeepEqual(trace.snapshot(), []string{"authority"}) {
		t.Fatalf("denied outcome=%+v err=%v steps=%v", outcome, resolveErr, trace.snapshot())
	}
	trace.reset()
	authority.allow = true
	if _, resolveErr = service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram}); resolveErr != nil || !reflect.DeepEqual(trace.snapshot(), []string{"authority", "binding"}) {
		t.Fatalf("allowed err=%v steps=%v", resolveErr, trace.snapshot())
	}
}

func TestInteractionRetriesConflictAuthorityAndCrashRefresh(t *testing.T) {
	service, _, authority, source, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite)
	accept := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeCompleted {
		t.Fatalf("first=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("calls=%d", source.executeCalls)
	}
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeCompleted {
		t.Fatalf("retry=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("retry duplicated domain call: %d", source.executeCalls)
	}
	if outcome := execute(t, service, callback(t, service, handle, contract4competios.InteractionActionDeclineInvite, "v1")); outcome.Status != contract4competios.InteractionOutcomeStale {
		t.Fatalf("conflicting action=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("conflict mutated %d", source.executeCalls)
	}
	authority.allowed = false
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeForbidden {
		t.Fatalf("authority before replay=%+v", outcome)
	}

	service, _, _, source, now = newFixture(t)
	source.failExecute = true
	handle = issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	accept = callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeInFlight {
		t.Fatalf("timeout=%+v", outcome)
	}
	if source.executeCalls != 1 {
		t.Fatalf("timeout calls=%d", source.executeCalls)
	}
	refresh, err := service.RefreshInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	if refresh.Status != contract4competios.InteractionOutcomeCompleted || source.findCalls != 1 || source.executeCalls != 1 {
		t.Fatalf("refresh=%+v find=%d calls=%d", refresh, source.findCalls, source.executeCalls)
	}
}

func TestCallbackIsCompactOpaqueAndFailuresHaveNoEffects(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	data := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	if len(data.Data) > 64 || strings.Contains(data.Data, "internal-series") || strings.Contains(data.Data, "telegram-user-a") {
		t.Fatalf("unsafe callback %q", data.Data)
	}
	if outcome := execute(t, service, contract4competios.InteractionCallback{Data: strings.Repeat("x", 65)}); outcome.Status != contract4competios.InteractionOutcomeValidation {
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
	for _, request := range []contract4competios.IssueInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeQualifier, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)},
		{BotProfileID: "chess-raiders-bot", Subject: contract4competios.InteractionSubject{TelegramUserRef: "telegram-user-a"}, Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)},
	} {
		if _, err := service.IssueInteraction(context.Background(), request); !errors.Is(err, ErrInvalidInteraction) {
			t.Fatalf("issue=%+v err=%v", request, err)
		}
	}
	web := contract4competios.InteractionSubject{PrincipalRef: "account-a"}
	handle, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: web, Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceWeb, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	callback := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	outcome, err := service.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: web, Surface: contract4competios.InteractionSurfaceWeb, Callback: callback})
	if err != nil || outcome.Status != contract4competios.InteractionOutcomeCompleted {
		t.Fatalf("web outcome=%+v err=%v", outcome, err)
	}
}

func TestInteractionAtomicReserveLinkAndRefreshCurrentProjection(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite)
	accept := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	decline := callback(t, service, handle, contract4competios.InteractionActionDeclineInvite, "v1")
	var wg sync.WaitGroup
	results := make(chan contract4competios.InteractionOutcome, 2)
	for _, callback := range []contract4competios.InteractionCallback{accept, decline} {
		wg.Add(1)
		go func(callback contract4competios.InteractionCallback) {
			defer wg.Done()
			outcome, err := service.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback})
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
		if result.Status == contract4competios.InteractionOutcomeCompleted {
			completed++
		}
		if result.Status == contract4competios.InteractionOutcomeStale {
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
	refreshed, err := service.RefreshInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
	if err != nil || refreshed.ProjectionVersion != "v3" || refreshed.Action != contract4competios.InteractionActionRefresh {
		t.Fatalf("refresh=%+v err=%v", refreshed, err)
	}
}

func TestInteractionDeepCopiesRepositoryAndProjectionBoundaries(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionRefresh)
	stored, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil {
		t.Fatal(err)
	}
	stored.AllowedActions[0] = contract4competios.InteractionActionAcceptInvite
	again, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil || again.AllowedActions[0] != contract4competios.InteractionActionRefresh {
		t.Fatalf("repository leaked nested mutation: %+v err=%v", again, err)
	}
	if _, err := repo.Update(context.Background(), hashHandle(handle), func(value *StoredInteraction) error {
		value.AllowedActions[0] = contract4competios.InteractionActionAcceptInvite
		return errors.New("abort")
	}); err == nil {
		t.Fatal("expected aborted update")
	}
	again, err = repo.Get(context.Background(), hashHandle(handle))
	if err != nil || again.AllowedActions[0] != contract4competios.InteractionActionRefresh {
		t.Fatalf("aborted update leaked nested mutation: %+v err=%v", again, err)
	}
	resolved, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	resolved.Projection.EntryRoster.Members[0].DisplayName = "mutated"
	resolved.Projection.Qualifier.State = "mutated"
	second, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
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
	handle, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeQualifier, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionOpenQualifier}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Update(context.Background(), hashHandle(handle), func(value *StoredInteraction) error {
		value.AllowedActions = []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}
		return nil
	}); err == nil {
		t.Fatal("repository accepted corrupt purpose/action matrix")
	}
	for _, projection := range []any{
		contract4competios.PersonalQualifierProjection{},
		contract4competios.PersonalEntryRosterProjection{},
		contract4competios.PersonalPairingProjection{},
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
	notification := reflect.TypeOf(contract4competios.TournamentNotificationProjection{})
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
	_, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
	if !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("issue err=%v", err)
	}
	handle := contract4competios.InteractionHandle("AAAAAAAAAAAAAAAAAAAAAAAA")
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
	service, err := New(&MemoryRepository{Now: func() time.Time { return now }}, boundary, &fixtureSource{projection: contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}}, binder, boundary, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)})
	if err != nil || !reflect.DeepEqual(boundary.steps, []string{"authority", "binding"}) {
		t.Fatalf("err=%v steps=%v", err, boundary.steps)
	}
}

func TestInteractionSharedOperationExecutesOnceAcrossSurfaces(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	issueFor := func(surface contract4competios.InteractionSurface, subject contract4competios.InteractionSubject) contract4competios.InteractionHandle {
		handle, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: subject, Purpose: contract4competios.InteractionPurposeCommitment, Surface: surface, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	telegram := issueFor(contract4competios.InteractionSurfaceTelegram, fixtureTelegramSubject())
	webSubject := contract4competios.InteractionSubject{PrincipalRef: fixtureTelegramSubject().PrincipalRef}
	web := issueFor(contract4competios.InteractionSurfaceWeb, webSubject)
	requests := []contract4competios.ExecuteInteractionRequest{{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback(t, service, telegram, contract4competios.InteractionActionAcceptInvite, "v1")}, {BotProfileID: "chess-raiders-bot", Subject: webSubject, Surface: contract4competios.InteractionSurfaceWeb, Callback: callback(t, service, web, contract4competios.InteractionActionAcceptInvite, "v1")}}
	var wg sync.WaitGroup
	for _, request := range requests {
		wg.Add(1)
		go func(request contract4competios.ExecuteInteractionRequest) {
			defer wg.Done()
			outcome, err := service.ExecuteInteraction(context.Background(), request)
			if err != nil || outcome.Status != contract4competios.InteractionOutcomeCompleted && outcome.Status != contract4competios.InteractionOutcomeInFlight {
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
	issueFor := func(surface contract4competios.InteractionSurface, subject contract4competios.InteractionSubject, action contract4competios.InteractionAction) contract4competios.InteractionHandle {
		handle, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: subject, Purpose: contract4competios.InteractionPurposeCommitment, Surface: surface, AllowedActions: []contract4competios.InteractionAction{action}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	telegramSubject := fixtureTelegramSubject()
	webSubject := contract4competios.InteractionSubject{PrincipalRef: telegramSubject.PrincipalRef}
	telegram := issueFor(contract4competios.InteractionSurfaceTelegram, telegramSubject, contract4competios.InteractionActionAcceptInvite)
	web := issueFor(contract4competios.InteractionSurfaceWeb, webSubject, contract4competios.InteractionActionDeclineInvite)
	requests := []contract4competios.ExecuteInteractionRequest{
		{BotProfileID: "chess-raiders-bot", Subject: telegramSubject, Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback(t, service, telegram, contract4competios.InteractionActionAcceptInvite, "v1")},
		{BotProfileID: "chess-raiders-bot", Subject: webSubject, Surface: contract4competios.InteractionSurfaceWeb, Callback: callback(t, service, web, contract4competios.InteractionActionDeclineInvite, "v1")},
	}
	results := make(chan contract4competios.InteractionOutcome, 2)
	var wg sync.WaitGroup
	for _, request := range requests {
		wg.Add(1)
		go func(request contract4competios.ExecuteInteractionRequest) {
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
		if outcome.Status == contract4competios.InteractionOutcomeCompleted {
			completed++
		}
		if outcome.Status == contract4competios.InteractionOutcomeStale {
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
	first := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	accept := callback(t, service, first, contract4competios.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeCompleted {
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
	secondBinding := contract4competios.BindingRef("br1.YWJjZGVmZ2hpamtsbW5vcHFycw")
	second, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: secondBinding, ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)})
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
	projection := contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
	base := StoredCommand{Hash: hashString("command"), CommandID: "command", OperationKey: hashString("operation"), State: CommandCompleted, Action: contract4competios.InteractionActionAcceptInvite, Version: "v1", CreatedAt: time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC), CompletedAt: time.Date(2026, 8, 5, 12, 0, 1, 0, time.UTC), Outcome: contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: contract4competios.InteractionActionAcceptInvite, Projection: &projection, ProjectionVersion: "v1"}}
	if !ValidateStoredCommand(base) {
		t.Fatal("valid completed command rejected")
	}
	mutations := []func(*StoredCommand){
		func(value *StoredCommand) { value.Outcome.Handle = "unexpected" },
		func(value *StoredCommand) {
			value.Outcome.Public = &contract4competios.PublicTournamentSeriesProjection{}
		},
		func(value *StoredCommand) {
			value.Outcome.Notification = &contract4competios.TournamentNotificationProjection{}
		},
		func(value *StoredCommand) { value.Outcome.RetryAfter = base.CompletedAt.Add(time.Second) },
		func(value *StoredCommand) { value.Outcome.ProjectionVersion = "other" },
		func(value *StoredCommand) { value.Outcome.Action = contract4competios.InteractionActionDeclineInvite },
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
	source.projection.Pairing = &contract4competios.PersonalPairingProjection{State: "ready", Battle: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: "crcc", EditionSlug: "season-1", OpaqueRef: "https://evil.example/battle"}}
	source.mu.Unlock()
	handle := issue(t, service, *now, contract4competios.InteractionActionRefresh)
	if _, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("off-origin navigation err=%v", err)
	}
}

func TestInteractionRejectsPersonalNavigationForWrongSubjectOrEdition(t *testing.T) {
	_, repo, authority, source, now := newFixture(t)
	registry := editionBindingRegistry{expectedPrincipal: fixtureTelegramSubject().PrincipalRef, edition: "season-1", binding: testBindingRef(), purpose: contract4competios.InteractionPurposeCommitment}
	binder, err := NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(repo, authority, source, binder, registry, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	handle := issue(t, service, *now, contract4competios.InteractionActionRefresh)
	source.mu.Lock()
	source.projection.Qualifier.Registration.EditionSlug = "other-edition"
	source.mu.Unlock()
	if _, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("cross-edition err=%v", err)
	}
	if outcome, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: contract4competios.InteractionSubject{PrincipalRef: "account-b", TelegramUserRef: "telegram-b"}, Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram}); err != nil || outcome.Status != contract4competios.InteractionOutcomeForbidden {
		t.Fatalf("cross-subject outcome=%+v err=%v", outcome, err)
	}
}

func TestInteractionRefreshRecoversReservationBeforeDomainExecute(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	stored, err := repo.Get(context.Background(), hashHandle(handle))
	if err != nil {
		t.Fatal(err)
	}
	id := commandID(stored, contract4competios.InteractionActionAcceptInvite, "v1")
	command := StoredCommand{Hash: hashString(id), CommandID: id, OperationKey: OperationKey(stored), State: CommandInFlight, Action: contract4competios.InteractionActionAcceptInvite, Version: "v1", CreatedAt: now.UTC(), LeaseExpiresAt: now.UTC().Add(30 * time.Second)}
	if _, _, err := repo.ReserveAndLinkCommand(context.Background(), stored.Hash, command); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(31 * time.Second)
	refreshed, err := service.RefreshInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
	if err != nil || refreshed.Status != contract4competios.InteractionOutcomeCompleted {
		t.Fatalf("refresh=%+v err=%v", refreshed, err)
	}
	if calls, _ := source.calls(); calls != 1 {
		t.Fatalf("recovery domain calls=%d", calls)
	}
	receipt, err := repo.GetCommand(context.Background(), command.Hash)
	if err != nil || receipt.State != CommandCompleted || receipt.Outcome.Action != contract4competios.InteractionActionAcceptInvite {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
}

func TestInteractionExecuteSettlesCrashAfterEffectBeforeLeaseRetry(t *testing.T) {
	service, _, _, source, now := newFixture(t)
	source.failExecute = true // fixture commits the source receipt, then loses its reply.
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	accept := callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1")
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeInFlight {
		t.Fatalf("first=%+v", outcome)
	}
	*now = now.Add(31 * time.Second)
	if outcome := execute(t, service, accept); outcome.Status != contract4competios.InteractionOutcomeCompleted {
		t.Fatalf("recovery=%+v", outcome)
	}
	if calls, finds := source.calls(); calls != 1 || finds == 0 {
		t.Fatalf("effects=%d receiptLookups=%d", calls, finds)
	}
}

// seriesSourceProof composes the real Series source over the memory repository.
func seriesSourceProof(t *testing.T) (*SeriesProjectionSource, ProjectionSourceCommandFixture) {
	t.Helper()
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
	interaction := StoredInteraction{Hash: hashString("source-conformance"), BotProfileID: "bot", PrincipalRef: IdentityDigest(hashString("principal")), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceWeb, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpectedVersion: "v1", ExpiresAt: now.Add(time.Hour)}
	proof := ProjectionSourceCommandFixture{Subject: Subject{BotProfileID: "bot", PrincipalRef: contract4competios.AuthenticatedPrincipalRef(creator)}, Interaction: interaction, Action: contract4competios.InteractionActionAcceptInvite, Conflict: contract4competios.InteractionActionDeclineInvite, CommandID: "source-command", Version: "v1"}
	return source, proof
}

func TestSeriesProjectionSourceUsesAggregateTransactionReceiptConformance(t *testing.T) {
	source, proof := seriesSourceProof(t)
	repository, creator, edition := source.Repository, series.CreatorID("creator-a"), series.EditionID("season-1")
	if err := CheckProjectionSourceCommandConformance(context.Background(), source, proof); err != nil {
		t.Fatalf("real Series source: %v", err)
	}
	stored, err := repository.Get(context.Background(), "series-space")
	if err != nil || len(stored.Commands) != 1 || stored.Applications[creator].Commitments[edition].State != series.CommitmentAccepted {
		t.Fatalf("aggregate=%+v err=%v", stored, err)
	}

	broken := &fixtureSource{projection: contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}}
	if err := CheckProjectionSourceCommandConformance(context.Background(), broken, proof); err == nil {
		t.Fatal("conformance accepted deliberately non-idempotent source")
	}
}

// delayMissingCommand fixes the race ordering without relying on scheduling.
type delayMissingCommand struct {
	Repository
	once   sync.Once
	missed chan struct{}
	resume chan struct{}
}

func (r *delayMissingCommand) GetCommand(ctx context.Context, hash string) (StoredCommand, error) {
	command, err := r.Repository.GetCommand(ctx, hash)
	if errors.Is(err, ErrInteractionNotFound) {
		r.once.Do(func() { close(r.missed); <-r.resume })
	}
	return command, err
}
func TestInteractionReplaysCommandCompletedAfterInitialLookup(t *testing.T) {
	service, repo, _, source, now := newFixture(t)
	first := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	second := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	delayed := &delayMissingCommand{Repository: repo, missed: make(chan struct{}), resume: make(chan struct{})}
	service.repository = delayed
	type result struct {
		outcome contract4competios.InteractionOutcome
		err     error
	}
	results := make(chan result, 1)
	cb := callback(t, service, second, contract4competios.InteractionActionAcceptInvite, "v1")
	go func() {
		outcome, err := service.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: cb})
		results <- result{outcome, err}
	}()
	<-delayed.missed
	winner := *service
	winner.repository = repo
	outcome, err := winner.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback(t, &winner, first, contract4competios.InteractionActionAcceptInvite, "v1")})
	close(delayed.resume)
	if err != nil || outcome.Status != contract4competios.InteractionOutcomeCompleted {
		t.Fatalf("winner=%+v err=%v", outcome, err)
	}
	got := <-results
	if got.err != nil || got.outcome.Status != contract4competios.InteractionOutcomeCompleted || got.outcome.Handle != second {
		t.Fatalf("replay=%+v err=%v", got.outcome, got.err)
	}
	if calls, _ := source.calls(); calls != 1 {
		t.Fatalf("domain calls=%d", calls)
	}
}
