package seriesinteractiontest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type RecoveryOptions struct {
	DeliberatelyNonIdempotent bool
}

// CheckServiceRecoveryConformance drives the full Service over the supplied
// repository. The first source call remains slow past the lease; the second
// attempt is allowed to recover, but the source's atomic command receipt must
// permit exactly one domain effect and one canonical completed projection.
func CheckServiceRecoveryConformance(ctx context.Context, repository seriesinteraction.Repository, clock *time.Time, options RecoveryOptions) error {
	if repository == nil || clock == nil || clock.IsZero() {
		return errors.New("invalid recovery conformance fixture")
	}
	source := newSlowSource(options.DeliberatelyNonIdempotent)
	boundary := recoveryBoundary{}
	binder, err := seriesinteraction.NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		return err
	}
	service, err := seriesinteraction.New(repository, boundary, source, binder, boundary, func() time.Time { return *clock })
	if err != nil {
		return err
	}
	subject := contract4competios.InteractionSubject{PrincipalRef: "account-a", TelegramUserRef: "telegram-a"}
	handle, err := service.IssueInteraction(ctx, contract4competios.IssueInteractionRequest{BotProfileID: "bot", Subject: subject, Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: "op1.MDEyMzQ1Njc4OWFiY2RlZg", BindingRef: "br1.MDEyMzQ1Njc4OWFiY2RlZg", ExpectedVersion: "v1", ExpiresAt: clock.Add(time.Hour)})
	if err != nil {
		return fmt.Errorf("issue: %w", err)
	}
	callback, err := service.EncodeCallback(handle, contract4competios.InteractionActionAcceptInvite, "v1")
	if err != nil {
		return err
	}
	request := contract4competios.ExecuteInteractionRequest{BotProfileID: "bot", Subject: subject, Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback}
	type result struct {
		outcome contract4competios.InteractionOutcome
		err     error
	}
	firstResult := make(chan result, 1)
	go func() {
		outcome, executeErr := service.ExecuteInteraction(ctx, request)
		firstResult <- result{outcome: outcome, err: executeErr}
	}()
	select {
	case <-source.started:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("slow source did not start")
	}
	*clock = clock.Add(31 * time.Second)
	second, err := service.ExecuteInteraction(ctx, request)
	if err != nil {
		return fmt.Errorf("recovery execute: %w", err)
	}
	close(source.release)
	var first result
	select {
	case first = <-firstResult:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("slow source did not finish")
	}
	if first.err != nil {
		return fmt.Errorf("slow execute: %w", first.err)
	}
	if first.outcome.Status != contract4competios.InteractionOutcomeCompleted || second.Status != contract4competios.InteractionOutcomeCompleted || first.outcome.ProjectionVersion != second.ProjectionVersion {
		return fmt.Errorf("non-canonical outcomes: first=%+v second=%+v", first.outcome, second)
	}
	attempts, effects := source.counts()
	if attempts < 2 {
		return fmt.Errorf("lease recovery was not exercised: attempts=%d", attempts)
	}
	if effects != 1 {
		return fmt.Errorf("command source produced %d domain effects", effects)
	}
	return nil
}

// CheckSeriesReceiptBindingRecoveryConformance proves that crash recovery does
// not adopt an aggregate receipt under a changed edition or expected-version
// binding. It drives the real SeriesProjectionSource through the full Service;
// callers supply memory or Firestore interaction persistence.
func CheckSeriesReceiptBindingRecoveryConformance(ctx context.Context, repository seriesinteraction.Repository, clock *time.Time) error {
	if repository == nil || clock == nil || clock.IsZero() {
		return errors.New("invalid Series receipt recovery fixture")
	}
	for index, mutation := range []func(*seriesinteraction.SeriesCommandBinding){
		func(binding *seriesinteraction.SeriesCommandBinding) { binding.EditionID = "wrong-edition" },
		func(binding *seriesinteraction.SeriesCommandBinding) { binding.ExpectedVersion++ },
	} {
		space := series.SpaceID(fmt.Sprintf("receipt-space-%d", index))
		creator := series.CreatorID(fmt.Sprintf("receipt-creator-%d", index))
		edition := series.EditionID("season-1")
		domainRepository := seriesmemory.NewRepository()
		aggregate := &series.Series{SpaceID: space, Slug: fmt.Sprintf("receipt-series-%d", index), Name: "Receipt Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 16, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{creator: {CreatorID: creator, State: series.ApplicationApproved, Commitments: map[series.EditionID]series.Commitment{edition: {State: series.CommitmentInvited, EditionID: edition, RecipientID: creator, TermsVersion: "terms-v1"}}}}, Commands: map[series.CommandID]series.CommandReceipt{}}
		if err := domainRepository.Create(ctx, aggregate); err != nil {
			return err
		}
		domainService, err := series.NewService(domainRepository, &seriestest.Spaces{}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{}, &seriestest.Editions{Capacity: 16, TermsVersion: "terms-v1"}, func() time.Time { return *clock })
		if err != nil {
			return err
		}
		fixture := &mutableSeriesFixture{repository: domainRepository, binding: seriesinteraction.SeriesCommandBinding{SpaceID: space, CreatorID: creator, EditionID: edition, CallerSubjectID: string(creator), ExpectedVersion: 1}}
		atomicSource := &seriesinteraction.SeriesProjectionSource{Reader: fixture, Service: domainService, Repository: domainRepository, Bindings: fixture, Projector: fixture}
		source := lostReplySource{ProjectionSource: atomicSource}
		boundary := recoveryBoundary{}
		binder, err := seriesinteraction.NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
		if err != nil {
			return err
		}
		service, err := seriesinteraction.New(repository, boundary, source, binder, boundary, func() time.Time { return *clock })
		if err != nil {
			return err
		}
		subject := contract4competios.InteractionSubject{PrincipalRef: contract4competios.AuthenticatedPrincipalRef(creator), TelegramUserRef: contract4competios.ValidatedTelegramUserRef("telegram-" + string(creator))}
		operationRef := contract4competios.OperationRef(fmt.Sprintf("op1.%s", []string{"MDEyMzQ1Njc4OWFiY2RlZg", "YWJjZGVmZ2hpamtsbW5vcA"}[index]))
		bindingRef := contract4competios.BindingRef(fmt.Sprintf("br1.%s", []string{"MDEyMzQ1Njc4OWFiY2RlZg", "YWJjZGVmZ2hpamtsbW5vcA"}[index]))
		handle, err := service.IssueInteraction(ctx, contract4competios.IssueInteractionRequest{BotProfileID: "bot", Subject: subject, Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: operationRef, BindingRef: bindingRef, ExpectedVersion: "v1", ExpiresAt: clock.Add(time.Hour)})
		if err != nil {
			return fmt.Errorf("case %d issue: %w", index, err)
		}
		callback, err := service.EncodeCallback(handle, contract4competios.InteractionActionAcceptInvite, "v1")
		if err != nil {
			return err
		}
		request := contract4competios.ExecuteInteractionRequest{BotProfileID: "bot", Subject: subject, Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback}
		first, err := service.ExecuteInteraction(ctx, request)
		if err != nil || first.Status != contract4competios.InteractionOutcomeInFlight {
			return fmt.Errorf("case %d lost reply outcome=%+v err=%v", index, first, err)
		}
		fixture.mutate(mutation)
		if _, err := service.ExecuteInteraction(ctx, request); !errors.Is(err, seriesinteraction.ErrInvalidInteraction) {
			return fmt.Errorf("case %d changed binding recovery err=%v", index, err)
		}
		stored, err := domainRepository.Get(ctx, space)
		if err != nil {
			return fmt.Errorf("case %d read aggregate: %w", index, err)
		}
		commitment := stored.Applications[creator].Commitments[edition]
		if len(stored.Commands) != 1 || commitment.State != series.CommitmentAccepted || len(commitment.History) != 1 {
			return fmt.Errorf("case %d aggregate=%+v", index, stored)
		}
	}
	return nil
}

type recoveryBoundary struct{}

func (recoveryBoundary) AuthorizeInteractionIssue(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction) error {
	return nil
}
func (recoveryBoundary) AuthorizeInteraction(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction, contract4competios.InteractionAction) error {
	return nil
}
func (recoveryBoundary) ValidateBinding(context.Context, seriesinteraction.Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error {
	return nil
}
func (recoveryBoundary) ValidatePersonalNavigation(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction, contract4competios.TournamentNavigationTarget) error {
	return nil
}

type mutableSeriesFixture struct {
	mu         sync.Mutex
	repository *seriesmemory.Repository
	binding    seriesinteraction.SeriesCommandBinding
}

func (f *mutableSeriesFixture) mutate(mutation func(*seriesinteraction.SeriesCommandBinding)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mutation(&f.binding)
}
func (f *mutableSeriesFixture) bindingSnapshot() seriesinteraction.SeriesCommandBinding {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.binding
}
func (f *mutableSeriesFixture) DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	return nil, nil
}
func (f *mutableSeriesFixture) PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error) {
	return contract4competios.PublicTournamentEditionProjection{}, nil
}
func (f *mutableSeriesFixture) CurrentInteractionProjection(ctx context.Context, subject seriesinteraction.Subject, interaction seriesinteraction.StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	binding := f.bindingSnapshot()
	aggregate, err := f.repository.Get(ctx, binding.SpaceID)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	return f.BuildPersonalSeriesProjection(ctx, subject, interaction, aggregate)
}
func (f *mutableSeriesFixture) ResolveSeriesCommandBinding(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction) (seriesinteraction.SeriesCommandBinding, error) {
	return f.bindingSnapshot(), nil
}
func (f *mutableSeriesFixture) BuildPersonalSeriesProjection(_ context.Context, _ seriesinteraction.Subject, _ seriesinteraction.StoredInteraction, aggregate *series.Series) (contract4competios.PersonalTournamentStatusProjection, error) {
	binding := f.bindingSnapshot()
	application := aggregate.Applications[binding.CreatorID]
	commitment := application.Commitments[binding.EditionID]
	return contract4competios.PersonalTournamentStatusProjection{ApplicationState: string(application.State), CommitmentState: string(commitment.State), ProjectionVersion: fmt.Sprintf("v%d", aggregate.Version)}, nil
}

type lostReplySource struct {
	seriesinteraction.ProjectionSource
}

func (s lostReplySource) ExecuteInteractionAction(ctx context.Context, subject seriesinteraction.Subject, interaction seriesinteraction.StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, error) {
	if _, err := s.ProjectionSource.ExecuteInteractionAction(ctx, subject, interaction, action, commandID, version); err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	return contract4competios.PersonalTournamentStatusProjection{}, errors.New("lost reply after aggregate commit")
}

type slowSource struct {
	mu            sync.Mutex
	attempts      int
	effects       int
	receipts      map[string]contract4competios.PersonalTournamentStatusProjection
	started       chan struct{}
	release       chan struct{}
	startOnce     sync.Once
	nonIdempotent bool
}

func newSlowSource(nonIdempotent bool) *slowSource {
	return &slowSource{receipts: make(map[string]contract4competios.PersonalTournamentStatusProjection), started: make(chan struct{}), release: make(chan struct{}), nonIdempotent: nonIdempotent}
}

func (s *slowSource) DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	return nil, nil
}
func (s *slowSource) PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error) {
	return contract4competios.PublicTournamentEditionProjection{}, nil
}
func (s *slowSource) CurrentInteractionProjection(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	return contract4competios.PersonalTournamentStatusProjection{CommitmentState: "invited", ProjectionVersion: "v1"}, nil
}
func (s *slowSource) ExecuteInteractionAction(_ context.Context, _ seriesinteraction.Subject, _ seriesinteraction.StoredInteraction, _ contract4competios.InteractionAction, commandID, _ string) (contract4competios.PersonalTournamentStatusProjection, error) {
	s.mu.Lock()
	s.attempts++
	attempt := s.attempts
	s.mu.Unlock()
	if attempt == 1 {
		s.startOnce.Do(func() { close(s.started) })
		<-s.release
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, found := s.receipts[commandID]; found && !s.nonIdempotent {
		return existing, nil
	}
	s.effects++
	projection := contract4competios.PersonalTournamentStatusProjection{CommitmentState: "accepted", ProjectionVersion: fmt.Sprintf("v%d", s.effects+1)}
	s.receipts[commandID] = projection
	return projection, nil
}
func (s *slowSource) FindInteractionCommand(_ context.Context, _ seriesinteraction.Subject, _ seriesinteraction.StoredInteraction, _ contract4competios.InteractionAction, commandID, _ string) (contract4competios.PersonalTournamentStatusProjection, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, found := s.receipts[commandID]
	return value, found, nil
}
func (s *slowSource) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempts, s.effects
}
