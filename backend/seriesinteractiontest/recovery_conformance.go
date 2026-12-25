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

// recoveryTimeout bounds the slow worker, so a suite cannot outlive an adapter
// that never lets it finish.
const recoveryTimeout = 5 * time.Second

// CheckServiceRecoveryConformance drives the full Service over the supplied
// repository. The first source call remains slow past the lease; the second
// attempt is allowed to recover, but the source's atomic command receipt must
// permit exactly one domain effect and one canonical completed projection.
func CheckServiceRecoveryConformance(ctx context.Context, repository seriesinteraction.Repository, clock *time.Time, options RecoveryOptions) error {
	if clock == nil || clock.IsZero() {
		return errors.New("invalid recovery conformance fixture")
	}
	source := newSlowSource(options.DeliberatelyNonIdempotent)
	service, request, err := issueAccept(ctx, repository, clock, source, contract4competios.InteractionSubject{PrincipalRef: "account-a", TelegramUserRef: "telegram-a"}, "MDEyMzQ1Njc4OWFiY2RlZg")
	if err != nil {
		return err
	}
	slowCtx, cancel := context.WithTimeout(ctx, recoveryTimeout)
	defer cancel()
	type result struct {
		outcome contract4competios.InteractionOutcome
		err     error
	}
	firstResult := make(chan result, 1)
	go func() {
		outcome, executeErr := service.ExecuteInteraction(slowCtx, request)
		firstResult <- result{outcome: outcome, err: executeErr}
	}()
	select {
	case <-source.started:
	case early := <-firstResult:
		return fmt.Errorf("slow source did not start: outcome=%+v err=%w", early.outcome, early.err)
	}
	*clock = clock.Add(31 * time.Second)
	second, secondErr := service.ExecuteInteraction(ctx, request)
	close(source.release)
	first := <-firstResult
	if err := errors.Join(secondErr, first.err); err != nil {
		return fmt.Errorf("recovery and slow execute: %w", err)
	}
	attempts, effects := source.counts()
	if first.outcome.Status != contract4competios.InteractionOutcomeCompleted || second.Status != contract4competios.InteractionOutcomeCompleted || first.outcome.ProjectionVersion != second.ProjectionVersion || attempts < 2 || effects != 1 {
		return fmt.Errorf("non-canonical recovery after %d attempts with %d domain effects: first=%+v second=%+v", attempts, effects, first.outcome, second)
	}
	return nil
}

// issueAccept composes the full Service over a source and issues one Telegram
// invitation whose references carry the given opaque value.
func issueAccept(ctx context.Context, repository seriesinteraction.Repository, clock *time.Time, source seriesinteraction.ProjectionSource, subject contract4competios.InteractionSubject, opaque string) (*seriesinteraction.Service, contract4competios.ExecuteInteractionRequest, error) {
	boundary := recoveryBoundary{}
	binder, binderErr := seriesinteraction.NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	service, serviceErr := seriesinteraction.New(repository, boundary, source, binder, boundary, func() time.Time { return *clock })
	if err := errors.Join(binderErr, serviceErr); err != nil {
		return nil, contract4competios.ExecuteInteractionRequest{}, err
	}
	accept := contract4competios.InteractionActionAcceptInvite
	handle, issueErr := service.IssueInteraction(ctx, contract4competios.IssueInteractionRequest{BotProfileID: "bot", Subject: subject, Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, AllowedActions: []contract4competios.InteractionAction{accept}, OperationRef: contract4competios.OperationRef("op1." + opaque), BindingRef: contract4competios.BindingRef("br1." + opaque), ExpectedVersion: "v1", ExpiresAt: clock.Add(time.Hour)})
	callback, callbackErr := service.EncodeCallback(handle, accept, "v1")
	if err := errors.Join(issueErr, callbackErr); err != nil {
		return nil, contract4competios.ExecuteInteractionRequest{}, fmt.Errorf("issue: %w", err)
	}
	return service, contract4competios.ExecuteInteractionRequest{BotProfileID: "bot", Subject: subject, Surface: contract4competios.InteractionSurfaceTelegram, Callback: callback}, nil
}

// CheckSeriesReceiptBindingRecoveryConformance proves that crash recovery does
// not adopt an aggregate receipt under a changed edition or expected-version
// binding. It drives the real SeriesProjectionSource through the full Service;
// callers supply memory or Firestore interaction persistence.
func CheckSeriesReceiptBindingRecoveryConformance(ctx context.Context, repository seriesinteraction.Repository, clock *time.Time) error {
	if clock == nil || clock.IsZero() {
		return errors.New("invalid Series receipt recovery fixture")
	}
	for index, test := range []struct {
		opaque string
		mutate func(*seriesinteraction.SeriesCommandBinding)
	}{
		{"MDEyMzQ1Njc4OWFiY2RlZg", func(binding *seriesinteraction.SeriesCommandBinding) { binding.EditionID = "wrong-edition" }},
		{"YWJjZGVmZ2hpamtsbW5vcA", func(binding *seriesinteraction.SeriesCommandBinding) { binding.ExpectedVersion++ }},
	} {
		space := series.SpaceID(fmt.Sprintf("receipt-space-%d", index))
		creator := series.CreatorID(fmt.Sprintf("receipt-creator-%d", index))
		edition := series.EditionID("season-1")
		domainRepository := seriesmemory.NewRepository()
		createErr := domainRepository.Create(ctx, &series.Series{SpaceID: space, Slug: fmt.Sprintf("receipt-series-%d", index), Name: "Receipt Series", Visibility: series.VisibilityPublic, ConfirmedCapacity: 16, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{creator: {CreatorID: creator, State: series.ApplicationApproved, Commitments: map[series.EditionID]series.Commitment{edition: {State: series.CommitmentInvited, EditionID: edition, RecipientID: creator, TermsVersion: "terms-v1"}}}}, Commands: map[series.CommandID]series.CommandReceipt{}})
		domainService, domainErr := series.NewService(domainRepository, &seriestest.Spaces{}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{}, &seriestest.Editions{Capacity: 16, TermsVersion: "terms-v1"}, func() time.Time { return *clock })
		fixture := &mutableSeriesFixture{repository: domainRepository, binding: seriesinteraction.SeriesCommandBinding{SpaceID: space, CreatorID: creator, EditionID: edition, CallerSubjectID: string(creator), ExpectedVersion: 1}}
		source := lostReplySource{ProjectionSource: &seriesinteraction.SeriesProjectionSource{Reader: fixture, Service: domainService, Repository: domainRepository, Bindings: fixture, Projector: fixture}}
		subject := contract4competios.InteractionSubject{PrincipalRef: contract4competios.AuthenticatedPrincipalRef(creator), TelegramUserRef: contract4competios.ValidatedTelegramUserRef("telegram-" + string(creator))}
		service, request, issueErr := issueAccept(ctx, repository, clock, source, subject, test.opaque)
		if err := errors.Join(createErr, domainErr, issueErr); err != nil {
			return fmt.Errorf("case %d: %w", index, err)
		}
		first, err := service.ExecuteInteraction(ctx, request)
		if err != nil || first.Status != contract4competios.InteractionOutcomeInFlight {
			return fmt.Errorf("case %d lost reply outcome=%+v err=%w", index, first, err)
		}
		test.mutate(&fixture.binding)
		recovered, recoveryErr := service.ExecuteInteraction(ctx, request)
		stored, err := domainRepository.Get(ctx, space)
		if err != nil || !errors.Is(recoveryErr, seriesinteraction.ErrInvalidInteraction) || len(stored.Commands) != 1 || stored.Applications[creator].Commitments[edition].State != series.CommitmentAccepted || len(stored.Applications[creator].Commitments[edition].History) != 1 {
			return fmt.Errorf("case %d recovered a changed binding: outcome=%+v err=%v aggregate=%+v read err=%v", index, recovered, recoveryErr, stored, err)
		}
	}
	return nil
}

// recoveryBoundary allows everything. The projections it guards carry no
// navigation, so the embedded registry is never consulted for one.
type recoveryBoundary struct {
	seriesinteraction.BindingRegistry
}

func (recoveryBoundary) AuthorizeInteractionIssue(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction) error {
	return nil
}
func (recoveryBoundary) AuthorizeInteraction(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction, contract4competios.InteractionAction) error {
	return nil
}
func (recoveryBoundary) ValidateBinding(context.Context, seriesinteraction.Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error {
	return nil
}

// mutableSeriesFixture reads the commitment its current binding names. Public
// discovery is outside the recovery path, so the embedded reader stays nil.
type mutableSeriesFixture struct {
	seriesinteraction.ProjectionReader
	repository *seriesmemory.Repository
	binding    seriesinteraction.SeriesCommandBinding
}

func (f *mutableSeriesFixture) CurrentInteractionProjection(ctx context.Context, subject seriesinteraction.Subject, interaction seriesinteraction.StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	aggregate, err := f.repository.Get(ctx, f.binding.SpaceID)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	return f.BuildPersonalSeriesProjection(ctx, subject, interaction, aggregate)
}
func (f *mutableSeriesFixture) ResolveSeriesCommandBinding(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction) (seriesinteraction.SeriesCommandBinding, error) {
	return f.binding, nil
}
func (f *mutableSeriesFixture) BuildPersonalSeriesProjection(_ context.Context, _ seriesinteraction.Subject, _ seriesinteraction.StoredInteraction, aggregate *series.Series) (contract4competios.PersonalTournamentStatusProjection, error) {
	application := aggregate.Applications[f.binding.CreatorID]
	commitment := application.Commitments[f.binding.EditionID]
	return contract4competios.PersonalTournamentStatusProjection{ApplicationState: string(application.State), CommitmentState: string(commitment.State), ProjectionVersion: fmt.Sprintf("v%d", aggregate.Version)}, nil
}

var errLostReply = errors.New("lost reply after aggregate commit")

type lostReplySource struct {
	seriesinteraction.ProjectionSource
}

func (s lostReplySource) ExecuteInteractionAction(ctx context.Context, subject seriesinteraction.Subject, interaction seriesinteraction.StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, error) {
	_, err := s.ProjectionSource.ExecuteInteractionAction(ctx, subject, interaction, action, commandID, version)
	return contract4competios.PersonalTournamentStatusProjection{}, errors.Join(errLostReply, err)
}

// slowSource blocks its first command until released. It only serves commands;
// the embedded source stays nil because recovery never uses public discovery.
type slowSource struct {
	seriesinteraction.ProjectionSource
	mu            sync.Mutex
	attempts      int
	effects       int
	receipts      map[string]contract4competios.PersonalTournamentStatusProjection
	started       chan struct{}
	release       chan struct{}
	nonIdempotent bool
}

func newSlowSource(nonIdempotent bool) *slowSource {
	return &slowSource{receipts: make(map[string]contract4competios.PersonalTournamentStatusProjection), started: make(chan struct{}), release: make(chan struct{}), nonIdempotent: nonIdempotent}
}

func (s *slowSource) CurrentInteractionProjection(context.Context, seriesinteraction.Subject, seriesinteraction.StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	return contract4competios.PersonalTournamentStatusProjection{CommitmentState: "invited", ProjectionVersion: "v1"}, nil
}
func (s *slowSource) ExecuteInteractionAction(ctx context.Context, _ seriesinteraction.Subject, _ seriesinteraction.StoredInteraction, _ contract4competios.InteractionAction, commandID, _ string) (contract4competios.PersonalTournamentStatusProjection, error) {
	s.mu.Lock()
	s.attempts++
	attempt := s.attempts
	s.mu.Unlock()
	if attempt == 1 {
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			return contract4competios.PersonalTournamentStatusProjection{}, ctx.Err()
		}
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
