// Package seriesinteraction owns the opaque interaction layer used by bot and
// web clients of the Competios tournament-series capability. It deliberately
// does not model a second Series, application, qualification, roster, or
// competition domain: Binding is resolved by a composed adapter over the
// existing series and competition services.
package seriesinteraction

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	callbackPrefix = "i1"
	callbackLimit  = 64
)

var (
	ErrInvalidInteraction  = errors.New("series interaction: invalid interaction")
	ErrInteractionNotFound = errors.New("series interaction: interaction not found")
)

// Subject is supplied only after the host has verified a Telegram update or
// web session. Telegram IDs and account/Space authority evidence never appear
// in a callback, handle, or returned projection.
type Subject struct {
	BotProfileID    contract4competios.BotProfileID
	PrincipalRef    contract4competios.AuthenticatedPrincipalRef
	TelegramUserRef contract4competios.ValidatedTelegramUserRef
}

// IdentityDigest is a host-derived, non-PII SHA-256 digest. It is the only
// identity form permitted in a persisted interaction; raw account and
// Telegram references remain at the authenticated host boundary.
type IdentityDigest string

type StoredInteraction struct {
	Hash            string
	BotProfileID    contract4competios.BotProfileID
	PrincipalRef    IdentityDigest
	TelegramUserRef IdentityDigest
	Purpose         contract4competios.InteractionPurpose
	Surface         contract4competios.InteractionSurface
	AllowedActions  []contract4competios.InteractionAction
	OperationRef    contract4competios.OperationRef
	BindingRef      contract4competios.BindingRef
	ExpectedVersion string
	LastCommandID   string
	ExpiresAt       time.Time
	RevokedAt       time.Time
}

type CommandState string

const (
	CommandInFlight  CommandState = "in-flight"
	CommandCompleted CommandState = "completed"
)

type StoredCommand struct {
	Hash      string
	CommandID string
	// OperationKey is a non-reversible SHA-256 key for the logical operation
	// and authenticated product principal. It is independent of surface,
	// handle, action and callback version, so competing buttons cannot both
	// mutate one operation.
	OperationKey   string
	State          CommandState
	Action         contract4competios.InteractionAction
	Version        string
	Outcome        contract4competios.InteractionOutcome
	CreatedAt      time.Time
	LeaseExpiresAt time.Time
	CompletedAt    time.Time
}

// Repository stores only a SHA-256 hash of the random opaque handle. A
// production repository must preserve the same atomic get/update semantics as
// MemoryRepository; raw handles must never become storage keys or log values.
type Repository interface {
	Create(context.Context, StoredInteraction) error
	Get(context.Context, string) (StoredInteraction, error)
	Update(context.Context, string, func(*StoredInteraction) error) (StoredInteraction, error)
	GetCommand(context.Context, string) (StoredCommand, error)
	// ReserveAndLinkCommand persists a new command, LastCommandID and a shared
	// operation claim in one transaction.
	ReserveAndLinkCommand(context.Context, string, StoredCommand) (StoredCommand, bool, error)
	UpdateCommand(context.Context, string, func(*StoredCommand) error) (StoredCommand, error)
}

// Authority is current Competios authority, not token possession. It runs
// before a replay, outcome, projection, or mutation is disclosed.
type Authority interface {
	AuthorizeInteractionIssue(context.Context, Subject, StoredInteraction) error
	AuthorizeInteraction(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction) error
}

// IdentityBinder creates stable, deployment-keyed non-PII digests. Production
// composition must inject a key shared by every instance that reads the store.
type IdentityBinder interface {
	BindIdentity(context.Context, Subject) (IdentityDigest, IdentityDigest, error)
}

// BindingRegistry verifies that a sealed BindingRef was issued by the trusted
// Competios binding codec and remains valid for this subject and purpose.
type BindingRegistry interface {
	ValidateBinding(context.Context, Subject, contract4competios.OperationRef, contract4competios.BindingRef, contract4competios.InteractionPurpose) error
	ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, contract4competios.TournamentNavigationTarget) error
}

// StoredBindingRegistry is an optional stronger registry contract.  The
// original registry API predates surface-bound sealed bindings, so it cannot
// inspect the durable interaction's surface or expiry.  Production registries
// implement this interface and Service invokes it both at issue and before
// every replay/refresh.  Existing conformance fixtures remain valid through
// the narrower BindingRegistry contract.
type StoredBindingRegistry interface {
	ValidateStoredBinding(context.Context, Subject, StoredInteraction) error
}

type HMACIdentityBinder struct{ key []byte }

func NewHMACIdentityBinder(key []byte) (*HMACIdentityBinder, error) {
	if len(key) < 32 {
		return nil, ErrInvalidInteraction
	}
	return &HMACIdentityBinder{key: append([]byte(nil), key...)}, nil
}

func (b *HMACIdentityBinder) BindIdentity(_ context.Context, value Subject) (IdentityDigest, IdentityDigest, error) {
	if b == nil || len(b.key) < 32 {
		return "", "", ErrInvalidInteraction
	}
	return keyedIdentityDigest(b.key, "principal", string(value.PrincipalRef)), keyedIdentityDigest(b.key, "telegram", string(value.TelegramUserRef)), nil
}

// ProjectionSource adapts the existing Series, qualification, roster and
// competition services. It receives an opaque binding only inside Competios;
// callers cannot supply or inspect durable business identifiers.
type ProjectionSource interface {
	DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error)
	PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error)
	CurrentInteractionProjection(context.Context, Subject, StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error)
	ExecuteInteractionAction(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction, string, string) (contract4competios.PersonalTournamentStatusProjection, error)
	// FindInteractionCommand resolves the immutable aggregate receipt for the
	// exact command/action/version tuple. Implementations must share the same
	// transaction-bound receipt namespace as ExecuteInteractionAction.
	FindInteractionCommand(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction, string, string) (contract4competios.PersonalTournamentStatusProjection, bool, error)
}

type Service struct {
	repository Repository
	authority  Authority
	source     ProjectionSource
	binder     IdentityBinder
	bindings   BindingRegistry
	now        func() time.Time
	random     func([]byte) error
}

func New(repository Repository, authority Authority, source ProjectionSource, binder IdentityBinder, bindings BindingRegistry, now func() time.Time) (*Service, error) {
	if repository == nil || authority == nil || source == nil || binder == nil || bindings == nil || now == nil {
		return nil, ErrInvalidInteraction
	}
	return &Service{repository: repository, authority: authority, source: source, binder: binder, bindings: bindings, now: now, random: func(b []byte) error { _, err := rand.Read(b); return err }}, nil
}

func (s *Service) DiscoverTournamentSeries(ctx context.Context, request contract4competios.TournamentSeriesDiscoveryRequest) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	if request.BotProfileID == "" {
		return nil, ErrInvalidInteraction
	}
	values, err := s.source.DiscoverTournamentSeries(ctx, request.BotProfileID)
	if err != nil {
		return nil, err
	}
	result := append([]contract4competios.PublicTournamentSeriesProjection(nil), values...)
	for _, value := range result {
		if !validPublicSeries(value) {
			return nil, ErrInvalidInteraction
		}
	}
	return result, nil
}

func (s *Service) GetPublicTournamentEdition(ctx context.Context, request contract4competios.TournamentEditionRequest) (contract4competios.PublicTournamentEditionProjection, error) {
	if request.BotProfileID == "" || request.SeriesSlug == "" || request.EditionSlug == "" {
		return contract4competios.PublicTournamentEditionProjection{}, ErrInvalidInteraction
	}
	value, err := s.source.PublicTournamentEdition(ctx, request.BotProfileID, request.SeriesSlug, request.EditionSlug)
	if err != nil {
		return contract4competios.PublicTournamentEditionProjection{}, err
	}
	if !validPublicEdition(value, request.SeriesSlug, request.EditionSlug) {
		return contract4competios.PublicTournamentEditionProjection{}, ErrInvalidInteraction
	}
	return value, nil
}

func (s *Service) IssueInteraction(ctx context.Context, request contract4competios.IssueInteractionRequest) (contract4competios.InteractionHandle, error) {
	if request.BotProfileID == "" || request.Purpose == "" || request.Surface == "" || !validBindingRef(request.BindingRef) || request.ExpiresAt.IsZero() || !request.ExpiresAt.After(s.now()) || (request.ExpectedVersion != "" && !validVersion(request.ExpectedVersion)) || !validPurposeSurface(request.Purpose, request.Surface) {
		return "", ErrInvalidInteraction
	}
	if request.Subject.PrincipalRef == "" && request.Purpose != contract4competios.InteractionPurposePublicDiscovery {
		return "", ErrInvalidInteraction
	}
	if len(request.AllowedActions) == 0 {
		request.AllowedActions = []contract4competios.InteractionAction{contract4competios.InteractionActionRefresh, contract4competios.InteractionActionOpenWeb}
	}
	for _, action := range request.AllowedActions {
		if !permittedAction(request.Purpose, request.Surface, action) {
			return "", ErrInvalidInteraction
		}
	}
	if !validOperationRef(request.OperationRef) {
		return "", ErrInvalidInteraction
	}
	requestedSubject := subject(request.BotProfileID, request.Subject)
	principalDigest, telegramDigest, err := s.binder.BindIdentity(ctx, requestedSubject)
	if err != nil {
		return "", err
	}
	// Do not consult binding existence/state before issue authority: a denied
	// caller must not be able to probe trusted binding state.
	raw := make([]byte, 18)
	if err := s.random(raw); err != nil {
		return "", err
	}
	handle := contract4competios.InteractionHandle(base64.RawURLEncoding.EncodeToString(raw))
	stored := StoredInteraction{Hash: hashHandle(handle), BotProfileID: request.BotProfileID, PrincipalRef: principalDigest, TelegramUserRef: telegramDigest, Purpose: request.Purpose, Surface: request.Surface, AllowedActions: append([]contract4competios.InteractionAction(nil), request.AllowedActions...), OperationRef: request.OperationRef, BindingRef: request.BindingRef, ExpectedVersion: request.ExpectedVersion, ExpiresAt: request.ExpiresAt.UTC()}
	if err := s.authority.AuthorizeInteractionIssue(ctx, requestedSubject, cloneInteraction(stored)); err != nil {
		return "", ErrInvalidInteraction
	}
	if err := s.bindings.ValidateBinding(ctx, requestedSubject, request.OperationRef, request.BindingRef, request.Purpose); err != nil {
		return "", ErrInvalidInteraction
	}
	if registry, ok := s.bindings.(StoredBindingRegistry); ok {
		if err := registry.ValidateStoredBinding(ctx, requestedSubject, cloneInteraction(stored)); err != nil {
			return "", ErrInvalidInteraction
		}
	}
	if err := s.repository.Create(ctx, stored); err != nil {
		return "", err
	}
	return handle, nil
}

func (s *Service) EncodeCallback(handle contract4competios.InteractionHandle, action contract4competios.InteractionAction, version string) (contract4competios.InteractionCallback, error) {
	if handle == "" || !validAction(action) || !validVersion(version) {
		return contract4competios.InteractionCallback{}, ErrInvalidInteraction
	}
	data := fmt.Sprintf("%s.%s.%s.%s", callbackPrefix, handle, action, version)
	if len(data) > callbackLimit {
		return contract4competios.InteractionCallback{}, ErrInvalidInteraction
	}
	return contract4competios.InteractionCallback{Data: data}, nil
}

func (s *Service) ResolveInteraction(ctx context.Context, request contract4competios.ResolveInteractionRequest) (contract4competios.InteractionOutcome, error) {
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, request.Handle, request.Surface, contract4competios.InteractionActionRefresh)
	if err != nil || outcome.Status != "" {
		return outcome, err
	}
	projection, err := s.currentProjection(ctx, request.BotProfileID, request.Subject, stored)
	if err != nil {
		return contract4competios.InteractionOutcome{}, err
	}
	return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Handle: request.Handle, Action: contract4competios.InteractionActionRefresh, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
}

func (s *Service) ExecuteInteraction(ctx context.Context, request contract4competios.ExecuteInteractionRequest) (contract4competios.InteractionOutcome, error) {
	handle, action, version, ok := parseCallback(request.Callback.Data)
	if !ok {
		return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeValidation}, nil
	}
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, handle, request.Surface, action)
	if err != nil || outcome.Status != "" {
		return outcome, err
	}
	if !allows(stored.AllowedActions, action) {
		return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeForbidden}, nil
	}
	if !navigationAction(action) {
		// Authority was checked by resolve above. Only then may a durable receipt
		// be returned; a changed projection after a successful command must not
		// turn its identical retry into a stale-result leak.
		commandID := commandID(stored, action, version)
		if stored.LastCommandID == commandID {
			command, commandErr := s.repository.GetCommand(ctx, hashString(commandID))
			if commandErr != nil {
				return contract4competios.InteractionOutcome{}, commandErr
			}
			if command.State == CommandCompleted {
				return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, command, handle)
			}
			settled, settleErr := s.settleCommand(ctx, contract4competios.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface}, stored, command)
			if settleErr != nil {
				return contract4competios.InteractionOutcome{}, settleErr
			}
			if settled.State == CommandCompleted {
				return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, settled, handle)
			}
			return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
		}
		if stored.LastCommandID != "" {
			return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeStale, Handle: handle, Action: action}, nil
		}
		if outcome, found, err := s.replayExistingCommand(ctx, request, stored, handle, action, version); found || err != nil {
			return outcome, err
		}
	}
	projection, err := s.currentProjection(ctx, request.BotProfileID, request.Subject, stored)
	if err != nil {
		return contract4competios.InteractionOutcome{}, err
	}
	// The callback revision is the current safe projection revision. The stored
	// expected version is a sealed domain-command precondition and may use a
	// different representation (for example Series v1 versus composite p1_*).
	if version != projection.ProjectionVersion {
		// Another surface can finish the command after our initial receipt miss.
		// Recheck the exact receipt before declaring the callback stale.
		if !navigationAction(action) {
			if outcome, found, err := s.replayExistingCommand(ctx, request, stored, handle, action, version); found || err != nil {
				return outcome, err
			}
		}
		return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeStale, Handle: handle, Action: action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
	}
	if navigationAction(action) {
		return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Handle: handle, Action: action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
	}
	commandID := commandID(stored, action, version)
	commandHash := hashString(commandID)
	command, created, err := s.repository.ReserveAndLinkCommand(ctx, stored.Hash, StoredCommand{Hash: commandHash, CommandID: commandID, OperationKey: OperationKey(stored), State: CommandInFlight, Action: action, Version: version, CreatedAt: s.now().UTC(), LeaseExpiresAt: s.now().UTC().Add(30 * time.Second)})
	if err != nil {
		return contract4competios.InteractionOutcome{}, err
	}
	if !created {
		if command.CommandID != commandID {
			return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeStale, Handle: handle, Action: action}, nil
		}
		if command.State == CommandCompleted {
			return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, command, handle)
		}
		settled, settleErr := s.settleCommand(ctx, contract4competios.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface}, stored, command)
		if settleErr != nil {
			return contract4competios.InteractionOutcome{}, settleErr
		}
		if settled.State == CommandCompleted {
			return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, settled, handle)
		}
		return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
	}
	result, err := s.source.ExecuteInteractionAction(ctx, subject(request.BotProfileID, request.Subject), cloneInteraction(stored), action, commandID, version)
	if err != nil {
		// The durable command remains in-flight. Refresh asks Competios for its
		// receipt rather than issuing a second domain command after a crash.
		return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
	}
	result = cloneProjection(result)
	if err := s.validatePersonalProjection(ctx, subject(request.BotProfileID, request.Subject), stored, result); err != nil {
		return contract4competios.InteractionOutcome{}, ErrInvalidInteraction
	}
	completed := contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: action, Projection: &result, ProjectionVersion: result.ProjectionVersion}
	persisted, err := s.repository.UpdateCommand(ctx, commandHash, func(value *StoredCommand) error {
		value.State = CommandCompleted
		value.Outcome = completed
		value.LeaseExpiresAt = time.Time{}
		value.CompletedAt = s.now().UTC()
		return nil
	})
	if err != nil {
		return contract4competios.InteractionOutcome{}, err
	}
	return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, persisted, handle)
}

// replayExistingCommand reuses an existing receipt without creating a claim.
func (s *Service) replayExistingCommand(ctx context.Context, request contract4competios.ExecuteInteractionRequest, stored StoredInteraction, handle contract4competios.InteractionHandle, action contract4competios.InteractionAction, version string) (contract4competios.InteractionOutcome, bool, error) {
	existing, err := s.repository.GetCommand(ctx, hashString(commandID(stored, action, version)))
	if errors.Is(err, ErrInteractionNotFound) {
		return contract4competios.InteractionOutcome{}, false, nil
	}
	if err != nil {
		return contract4competios.InteractionOutcome{}, false, err
	}
	linked, _, linkErr := s.repository.ReserveAndLinkCommand(ctx, stored.Hash, existing)
	if linkErr != nil {
		return contract4competios.InteractionOutcome{}, true, linkErr
	}
	if linked.State == CommandCompleted {
		outcome, err := s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, linked, handle)
		return outcome, true, err
	}
	settled, settleErr := s.settleCommand(ctx, contract4competios.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface}, stored, linked)
	if settleErr != nil {
		return contract4competios.InteractionOutcome{}, true, settleErr
	}
	if settled.State == CommandCompleted {
		outcome, err := s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, settled, handle)
		return outcome, true, err
	}
	return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, true, nil
}

func (s *Service) RefreshInteraction(ctx context.Context, request contract4competios.ResolveInteractionRequest) (contract4competios.InteractionOutcome, error) {
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, request.Handle, request.Surface, contract4competios.InteractionActionRefresh)
	if err != nil || outcome.Status != "" {
		return outcome, err
	}
	if stored.LastCommandID != "" {
		commandHash := hashString(stored.LastCommandID)
		if command, commandErr := s.repository.GetCommand(ctx, commandHash); commandErr != nil {
			return contract4competios.InteractionOutcome{}, commandErr
		} else if command.State == CommandInFlight {
			if _, settleErr := s.settleCommand(ctx, request, stored, command); settleErr != nil {
				return contract4competios.InteractionOutcome{}, settleErr
			}
		}
	}
	// Refresh settles any durable command first, then always reads the current
	// authorised projection. A receipt is not a substitute for current state.
	projection, err := s.currentProjection(ctx, request.BotProfileID, request.Subject, stored)
	if err != nil {
		return contract4competios.InteractionOutcome{}, err
	}
	return contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Handle: request.Handle, Action: contract4competios.InteractionActionRefresh, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
}

// settleCommand is the only crash-recovery path. Both ExecuteInteraction and
// RefreshInteraction first ask the authoritative domain receipt source before
// leasing or retrying a command. A callback that crashed after its domain
// effect therefore settles its existing receipt instead of issuing a second
// effect.
func (s *Service) settleCommand(ctx context.Context, request contract4competios.ResolveInteractionRequest, stored StoredInteraction, command StoredCommand) (StoredCommand, error) {
	if command.State == CommandCompleted {
		return command, nil
	}
	if completed, found, findErr := s.source.FindInteractionCommand(ctx, subject(request.BotProfileID, request.Subject), cloneInteraction(stored), command.Action, command.CommandID, command.Version); findErr != nil {
		return StoredCommand{}, findErr
	} else if found {
		return s.completeCommand(ctx, subject(request.BotProfileID, request.Subject), stored, command, completed)
	}
	if command.LeaseExpiresAt.After(s.now()) {
		return command, nil
	}
	claimed := false
	claimedCommand, err := s.repository.UpdateCommand(ctx, command.Hash, func(value *StoredCommand) error {
		if value.State != CommandInFlight || value.LeaseExpiresAt.After(s.now()) {
			return nil
		}
		value.LeaseExpiresAt = s.now().UTC().Add(30 * time.Second)
		claimed = true
		return nil
	})
	if err != nil || !claimed {
		return claimedCommand, err
	}
	// Re-check immediately after winning the lease. This closes the narrow
	// interval in which a prior worker commits the domain receipt as it dies.
	if completed, found, findErr := s.source.FindInteractionCommand(ctx, subject(request.BotProfileID, request.Subject), cloneInteraction(stored), claimedCommand.Action, claimedCommand.CommandID, claimedCommand.Version); findErr != nil {
		return StoredCommand{}, findErr
	} else if found {
		return s.completeCommand(ctx, subject(request.BotProfileID, request.Subject), stored, claimedCommand, completed)
	}
	result, executeErr := s.source.ExecuteInteractionAction(ctx, subject(request.BotProfileID, request.Subject), cloneInteraction(stored), claimedCommand.Action, claimedCommand.CommandID, claimedCommand.Version)
	if executeErr != nil {
		return claimedCommand, nil
	}
	return s.completeCommand(ctx, subject(request.BotProfileID, request.Subject), stored, claimedCommand, result)
}

func (s *Service) completeCommand(ctx context.Context, value Subject, stored StoredInteraction, command StoredCommand, projection contract4competios.PersonalTournamentStatusProjection) (StoredCommand, error) {
	projection = cloneProjection(projection)
	if err := s.validatePersonalProjection(ctx, value, stored, projection); err != nil {
		return StoredCommand{}, ErrInvalidInteraction
	}
	outcome := contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: command.Action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}
	return s.repository.UpdateCommand(ctx, command.Hash, func(value *StoredCommand) error {
		if value.State == CommandCompleted {
			return nil
		}
		value.State, value.CompletedAt, value.LeaseExpiresAt, value.Outcome = CommandCompleted, s.now().UTC(), time.Time{}, outcome
		return nil
	})
}

// completedOutcome treats a persisted receipt as untrusted input. Structural
// validation protects the envelope; OperationKey/CommandID bind it to the
// current bot, subject, binding and purpose; semantic navigation validation
// then rechecks every personal route against the current trusted registry.
func (s *Service) completedOutcome(ctx context.Context, value Subject, stored StoredInteraction, command StoredCommand, handle contract4competios.InteractionHandle) (contract4competios.InteractionOutcome, error) {
	if command.State != CommandCompleted || !ValidateStoredCommand(command) || command.OperationKey != OperationKey(stored) || command.CommandID != commandID(stored, command.Action, command.Version) || command.Outcome.Projection == nil {
		return contract4competios.InteractionOutcome{}, ErrInvalidInteraction
	}
	projection := cloneProjection(*command.Outcome.Projection)
	if err := s.validatePersonalProjection(ctx, value, stored, projection); err != nil {
		return contract4competios.InteractionOutcome{}, ErrInvalidInteraction
	}
	outcome := cloneOutcome(command.Outcome)
	outcome.Handle = handle
	return outcome, nil
}

func (s *Service) RevokeInteraction(ctx context.Context, request contract4competios.ResolveInteractionRequest) error {
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, request.Handle, request.Surface, contract4competios.InteractionActionRefresh)
	if err != nil {
		return err
	}
	if outcome.Status != "" {
		return ErrInvalidInteraction
	}
	_, err = s.repository.Update(ctx, stored.Hash, func(value *StoredInteraction) error { value.RevokedAt = s.now().UTC(); return nil })
	return err
}

func (s *Service) resolve(ctx context.Context, bot contract4competios.BotProfileID, requested contract4competios.InteractionSubject, handle contract4competios.InteractionHandle, surface contract4competios.InteractionSurface, action contract4competios.InteractionAction) (StoredInteraction, contract4competios.InteractionOutcome, error) {
	if bot == "" || handle == "" || surface == "" {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeValidation}, nil
	}
	stored, err := s.repository.Get(ctx, hashHandle(handle))
	if errors.Is(err, ErrInteractionNotFound) {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeExpired}, nil
	}
	if err != nil {
		return StoredInteraction{}, contract4competios.InteractionOutcome{}, err
	}
	if !stored.RevokedAt.IsZero() || !stored.ExpiresAt.After(s.now()) {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeExpired}, nil
	}
	if !validStoredInteraction(stored) {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeValidation}, nil
	}
	requestedSubject := subject(bot, requested)
	principalDigest, telegramDigest, bindErr := s.binder.BindIdentity(ctx, requestedSubject)
	if bindErr != nil || stored.BotProfileID != bot || stored.Surface != surface || stored.PrincipalRef != principalDigest || stored.TelegramUserRef != telegramDigest {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeForbidden}, nil
	}
	if err := s.authority.AuthorizeInteraction(ctx, requestedSubject, cloneInteraction(stored), action); err != nil {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeForbidden}, nil
	}
	// Binding existence and state are deliberately consulted last. Wrong
	// principals, bots, surfaces and callers without current authority must not
	// be able to probe whether an opaque binding exists or remains current.
	if err := s.bindings.ValidateBinding(ctx, requestedSubject, stored.OperationRef, stored.BindingRef, stored.Purpose); err != nil {
		return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeForbidden}, nil
	}
	if registry, ok := s.bindings.(StoredBindingRegistry); ok {
		if err := registry.ValidateStoredBinding(ctx, requestedSubject, cloneInteraction(stored)); err != nil {
			return StoredInteraction{}, contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeForbidden}, nil
		}
	}
	return cloneInteraction(stored), contract4competios.InteractionOutcome{}, nil
}

func hashHandle(value contract4competios.InteractionHandle) string { return hashString(string(value)) }
func keyedIdentityDigest(key []byte, kind, value string) IdentityDigest {
	if value == "" {
		return ""
	}
	digest := hmac.New(sha256.New, key)
	_, _ = digest.Write([]byte("competios:interaction-subject:v1\x00" + kind + "\x00" + value))
	return IdentityDigest(hex.EncodeToString(digest.Sum(nil)))
}

// ValidStorageHash is the shared storage-key validator. Every persisted
// interaction, command and operation claim uses a canonical lowercase SHA-256
// hex digest, rather than accepting a merely decodable arbitrary string.
func ValidStorageHash(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}
func hashString(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

// OperationKey binds all surface handles for one logical operation and
// authenticated product principal. It intentionally excludes action/version:
// those values must not let an accept and decline race past each other.
func OperationKey(stored StoredInteraction) string {
	return hashString(strings.Join([]string{"competios:interaction-operation:v2", string(stored.BotProfileID), string(stored.OperationRef), string(stored.PrincipalRef), string(stored.BindingRef), string(stored.Purpose)}, "\x00"))
}

func commandID(stored StoredInteraction, action contract4competios.InteractionAction, version string) string {
	return "bot-i1-" + hashString(strings.Join([]string{OperationKey(stored), string(action), version}, "\x00"))
}

func validAction(action contract4competios.InteractionAction) bool {
	switch action {
	case contract4competios.InteractionActionRefresh, contract4competios.InteractionActionOpenWeb, contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite, contract4competios.InteractionActionOpenQualifier, contract4competios.InteractionActionOpenEntry, contract4competios.InteractionActionOpenPairing, contract4competios.InteractionActionOpenBattle, contract4competios.InteractionActionOpenHistory:
		return true
	default:
		return false
	}
}
func navigationAction(action contract4competios.InteractionAction) bool {
	switch action {
	case contract4competios.InteractionActionRefresh, contract4competios.InteractionActionOpenWeb, contract4competios.InteractionActionOpenQualifier, contract4competios.InteractionActionOpenEntry, contract4competios.InteractionActionOpenPairing, contract4competios.InteractionActionOpenBattle, contract4competios.InteractionActionOpenHistory:
		return true
	default:
		return false
	}
}

func validPurposeSurface(purpose contract4competios.InteractionPurpose, surface contract4competios.InteractionSurface) bool {
	switch surface {
	case contract4competios.InteractionSurfaceTelegram, contract4competios.InteractionSurfaceWeb, contract4competios.InteractionSurfaceMiniApp:
		return purpose == contract4competios.InteractionPurposePublicDiscovery || purpose == contract4competios.InteractionPurposePersonalStatus || purpose == contract4competios.InteractionPurposeApplication || purpose == contract4competios.InteractionPurposeCommitment || purpose == contract4competios.InteractionPurposeQualifier || purpose == contract4competios.InteractionPurposeEntryRoster || purpose == contract4competios.InteractionPurposePairing || purpose == contract4competios.InteractionPurposeHistory || purpose == contract4competios.InteractionPurposeNotification
	default:
		return false
	}
}

// permittedAction is deliberately a closed purpose/surface/action matrix. A
// persisted interaction is revalidated on every resolve as well as issue.
func permittedAction(purpose contract4competios.InteractionPurpose, surface contract4competios.InteractionSurface, action contract4competios.InteractionAction) bool {
	if !validPurposeSurface(purpose, surface) {
		return false
	}
	switch purpose {
	case contract4competios.InteractionPurposePublicDiscovery, contract4competios.InteractionPurposePersonalStatus, contract4competios.InteractionPurposeApplication, contract4competios.InteractionPurposeNotification:
		return action == contract4competios.InteractionActionRefresh || action == contract4competios.InteractionActionOpenWeb
	case contract4competios.InteractionPurposeCommitment:
		return action == contract4competios.InteractionActionRefresh || action == contract4competios.InteractionActionOpenWeb || action == contract4competios.InteractionActionAcceptInvite || action == contract4competios.InteractionActionDeclineInvite
	case contract4competios.InteractionPurposeQualifier:
		return action == contract4competios.InteractionActionRefresh || action == contract4competios.InteractionActionOpenWeb || action == contract4competios.InteractionActionOpenQualifier
	case contract4competios.InteractionPurposeEntryRoster:
		return action == contract4competios.InteractionActionRefresh || action == contract4competios.InteractionActionOpenWeb || action == contract4competios.InteractionActionOpenEntry
	case contract4competios.InteractionPurposePairing:
		return action == contract4competios.InteractionActionRefresh || action == contract4competios.InteractionActionOpenWeb || action == contract4competios.InteractionActionOpenPairing || action == contract4competios.InteractionActionOpenBattle
	case contract4competios.InteractionPurposeHistory:
		return action == contract4competios.InteractionActionRefresh || action == contract4competios.InteractionActionOpenWeb || action == contract4competios.InteractionActionOpenHistory
	default:
		return false
	}
}

func validStoredInteraction(value StoredInteraction) bool {
	return ValidateStoredInteraction(value, time.Time{}, 0)
}

// ValidateStoredInteraction is the single semantic validator shared by
// service, memory, and production persistence adapters.
func ValidateStoredInteraction(value StoredInteraction, now time.Time, maxLifetime time.Duration) bool {
	if !validPurposeSurface(value.Purpose, value.Surface) || !ValidStorageHash(value.Hash) || value.BotProfileID == "" || !validOperationRef(value.OperationRef) || !validBindingRef(value.BindingRef) || value.ExpiresAt.IsZero() || value.ExpiresAt.Location() != time.UTC || (value.ExpectedVersion != "" && !validVersion(value.ExpectedVersion)) || (value.PrincipalRef != "" && !ValidIdentityDigest(value.PrincipalRef)) || (value.TelegramUserRef != "" && !ValidIdentityDigest(value.TelegramUserRef)) {
		return false
	}
	if value.PrincipalRef == "" && value.Purpose != contract4competios.InteractionPurposePublicDiscovery {
		return false
	}
	for _, action := range value.AllowedActions {
		if !permittedAction(value.Purpose, value.Surface, action) {
			return false
		}
	}
	if len(value.AllowedActions) == 0 || len(value.AllowedActions) > 12 {
		return false
	}
	if !now.IsZero() && (!value.ExpiresAt.After(now) || maxLifetime > 0 && value.ExpiresAt.After(now.Add(maxLifetime))) {
		return false
	}
	return true
}

func ValidateInteractionUpdate(before, after StoredInteraction) bool {
	if before.Hash != after.Hash || before.BotProfileID != after.BotProfileID || before.PrincipalRef != after.PrincipalRef || before.TelegramUserRef != after.TelegramUserRef || before.Purpose != after.Purpose || before.Surface != after.Surface || before.OperationRef != after.OperationRef || before.BindingRef != after.BindingRef || before.ExpectedVersion != after.ExpectedVersion || before.ExpiresAt != after.ExpiresAt || before.LastCommandID != after.LastCommandID || len(before.AllowedActions) != len(after.AllowedActions) {
		return false
	}
	for index := range before.AllowedActions {
		if before.AllowedActions[index] != after.AllowedActions[index] {
			return false
		}
	}
	return before.RevokedAt.IsZero() || after.RevokedAt.Equal(before.RevokedAt)
}

func ValidateStoredCommand(value StoredCommand) bool {
	if !ValidStorageHash(value.Hash) || value.CommandID == "" || value.Hash != hashString(value.CommandID) || !ValidStorageHash(value.OperationKey) || !statefulAction(value.Action) || !validVersion(value.Version) || value.CreatedAt.IsZero() || value.CreatedAt.Location() != time.UTC || (!value.CompletedAt.IsZero() && value.CompletedAt.Location() != time.UTC) || (!value.LeaseExpiresAt.IsZero() && value.LeaseExpiresAt.Location() != time.UTC) {
		return false
	}
	switch value.State {
	case CommandInFlight:
		return value.CompletedAt.IsZero() && emptyStoredOutcome(value.Outcome) && value.LeaseExpiresAt.After(value.CreatedAt) && value.LeaseExpiresAt.Sub(value.CreatedAt) <= 7*24*time.Hour
	case CommandCompleted:
		return !value.CompletedAt.IsZero() && !value.CompletedAt.Before(value.CreatedAt) && value.LeaseExpiresAt.IsZero() && validStoredCompletedOutcome(value.Outcome, value.Action)
	default:
		return false
	}
}

func statefulAction(action contract4competios.InteractionAction) bool {
	return action == contract4competios.InteractionActionAcceptInvite || action == contract4competios.InteractionActionDeclineInvite
}

func emptyStoredOutcome(value contract4competios.InteractionOutcome) bool {
	return value.Status == "" && value.Handle == "" && value.Action == "" && value.Projection == nil && value.Public == nil && value.Notification == nil && value.ProjectionVersion == "" && value.RetryAfter.IsZero()
}

func validStoredCompletedOutcome(value contract4competios.InteractionOutcome, action contract4competios.InteractionAction) bool {
	return value.Status == contract4competios.InteractionOutcomeCompleted && value.Handle == "" && value.Action == action && value.Projection != nil && value.Public == nil && value.Notification == nil && value.RetryAfter.IsZero() && value.ProjectionVersion == value.Projection.ProjectionVersion && validPersonalProjection(*value.Projection)
}

func ValidateCommandUpdate(before, after StoredCommand) bool {
	if before.Hash != after.Hash || before.CommandID != after.CommandID || before.OperationKey != after.OperationKey || before.Action != after.Action || before.Version != after.Version || !before.CreatedAt.Equal(after.CreatedAt) || !ValidateStoredCommand(after) {
		return false
	}
	if before.State == CommandCompleted {
		return equalStoredCommand(before, after)
	}
	return before.State == CommandInFlight && (after.State == CommandInFlight || after.State == CommandCompleted)
}

func equalStoredCommand(left, right StoredCommand) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && string(leftJSON) == string(rightJSON)
}

func SameCommandReservation(left, right StoredCommand) bool {
	return left.Hash == right.Hash && left.CommandID == right.CommandID && left.OperationKey == right.OperationKey && left.Action == right.Action && left.Version == right.Version
}

func validOperationRef(value contract4competios.OperationRef) bool {
	return validOpaqueRef(string(value), "op1") || validOpaqueRef(string(value), "op2")
}
func validBindingRef(value contract4competios.BindingRef) bool {
	return validOpaqueRef(string(value), "br1") || validSealedBindingRef(string(value))
}
func validOpaqueRef(value, prefix string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 2 || parts[0] != prefix || len(parts[1]) < 22 || len(parts[1]) > 64 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	return err == nil && len(decoded) >= 16 && len(decoded) <= 48
}

func validSealedBindingRef(value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 2 || parts[0] != "br2" || len(parts[1]) < 40 || len(parts[1]) > 2048 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	return err == nil && len(decoded) >= 28 && len(decoded) <= 1536
}

func ValidIdentityDigest(value IdentityDigest) bool { return ValidStorageHash(string(value)) }

func subject(bot contract4competios.BotProfileID, value contract4competios.InteractionSubject) Subject {
	return Subject{BotProfileID: bot, PrincipalRef: value.PrincipalRef, TelegramUserRef: value.TelegramUserRef}
}

func (s *Service) currentProjection(ctx context.Context, bot contract4competios.BotProfileID, requested contract4competios.InteractionSubject, stored StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	projection, err := s.source.CurrentInteractionProjection(ctx, subject(bot, requested), cloneInteraction(stored))
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	projection = cloneProjection(projection)
	if err := s.validatePersonalProjection(ctx, subject(bot, requested), stored, projection); err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	return projection, nil
}

// validatePersonalProjection is the trust boundary for route targets emitted
// by composed projections. Structural route validation alone prevents URLs,
// but does not prove that a valid-looking target belongs to this bound person,
// purpose and edition. The registry performs that semantic proof.
func (s *Service) validatePersonalProjection(ctx context.Context, value Subject, stored StoredInteraction, projection contract4competios.PersonalTournamentStatusProjection) error {
	if !validPersonalProjection(projection) {
		return ErrInvalidInteraction
	}
	for _, target := range personalNavigationTargets(projection) {
		if target.Kind == "" {
			continue
		}
		if err := s.bindings.ValidatePersonalNavigation(ctx, value, cloneInteraction(stored), target); err != nil {
			return ErrInvalidInteraction
		}
	}
	return nil
}

func personalNavigationTargets(value contract4competios.PersonalTournamentStatusProjection) []contract4competios.TournamentNavigationTarget {
	result := make([]contract4competios.TournamentNavigationTarget, 0, 3)
	if value.Qualifier != nil {
		result = append(result, value.Qualifier.Registration)
	}
	if value.Pairing != nil {
		result = append(result, value.Pairing.Battle)
	}
	if value.Completion != nil {
		result = append(result, value.Completion.History)
	}
	return result
}

func cloneInteraction(value StoredInteraction) StoredInteraction {
	value.AllowedActions = append([]contract4competios.InteractionAction(nil), value.AllowedActions...)
	return value
}

func cloneProjection(value contract4competios.PersonalTournamentStatusProjection) contract4competios.PersonalTournamentStatusProjection {
	if value.Qualifier != nil {
		copy := *value.Qualifier
		value.Qualifier = &copy
	}
	if value.EntryRoster != nil {
		copy := *value.EntryRoster
		copy.Members = append([]contract4competios.PersonalEventRosterMemberProjection(nil), value.EntryRoster.Members...)
		value.EntryRoster = &copy
	}
	if value.Pairing != nil {
		copy := *value.Pairing
		value.Pairing = &copy
	}
	if value.Completion != nil {
		copy := *value.Completion
		value.Completion = &copy
	}
	return value
}

func cloneOutcome(value contract4competios.InteractionOutcome) contract4competios.InteractionOutcome {
	if value.Projection != nil {
		projection := cloneProjection(*value.Projection)
		value.Projection = &projection
	}
	if value.Public != nil {
		public := *value.Public
		value.Public = &public
	}
	if value.Notification != nil {
		notification := *value.Notification
		value.Notification = &notification
	}
	return value
}
func allows(actions []contract4competios.InteractionAction, action contract4competios.InteractionAction) bool {
	for _, candidate := range actions {
		if candidate == action {
			return true
		}
	}
	return false
}

func parseCallback(data string) (contract4competios.InteractionHandle, contract4competios.InteractionAction, string, bool) {
	if len(data) == 0 || len(data) > callbackLimit {
		return "", "", "", false
	}
	parts := strings.Split(data, ".")
	if len(parts) != 4 || parts[0] != callbackPrefix || parts[1] == "" || len(parts[2]) > 16 || !validVersion(parts[3]) {
		return "", "", "", false
	}
	action := contract4competios.InteractionAction(parts[2])
	if !validAction(action) {
		return "", "", "", false
	}
	return contract4competios.InteractionHandle(parts[1]), action, parts[3], true
}

func validVersion(value string) bool {
	if value == "" || len(value) > 16 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func validPublicSeries(value contract4competios.PublicTournamentSeriesProjection) bool {
	return validSlug(value.Slug) && (value.CurrentEdition == "" || validSlug(value.CurrentEdition)) && validDisplay(value.Name, 120) && validVersion(value.ProjectionVersion) && value.MinimumParties <= value.TargetParties && value.TargetParties <= value.MaximumParties && validNavigation(value.Navigation) && value.Navigation.Kind == contract4competios.TournamentNavigationSeries && value.Navigation.SeriesSlug == value.Slug
}

func validPublicEdition(value contract4competios.PublicTournamentEditionProjection, seriesSlug, editionSlug string) bool {
	if value.Slug != editionSlug || !validSlug(seriesSlug) || !validSlug(value.Slug) || !validDisplay(value.Name, 120) || !validSafeToken(value.State, 32) || !validVersion(value.ProjectionVersion) || value.ConfirmedParties > value.MaximumParties {
		return false
	}
	for _, navigation := range []contract4competios.TournamentNavigationTarget{value.Bracket, value.History} {
		if navigation.Kind != "" && (!validNavigation(navigation) || navigation.SeriesSlug != seriesSlug || navigation.EditionSlug != editionSlug) {
			return false
		}
	}
	return true
}

func validPersonalProjection(value contract4competios.PersonalTournamentStatusProjection) bool {
	if !validVersion(value.ProjectionVersion) || (value.ApplicationState != "" && !validSafeToken(value.ApplicationState, 32)) || (value.CommitmentState != "" && !validSafeToken(value.CommitmentState, 32)) || (value.NextAction != "" && !validSafeToken(value.NextAction, 32)) {
		return false
	}
	if value.Qualifier != nil && (!validSafeToken(value.Qualifier.State, 32) || (value.Qualifier.Registration.Kind != "" && !validNavigation(value.Qualifier.Registration))) {
		return false
	}
	if value.EntryRoster != nil {
		if len(value.EntryRoster.Members) > 8 {
			return false
		}
		for _, member := range value.EntryRoster.Members {
			if !validSafeToken(string(member.Role), 40) || (member.DisplayName != "" && !validDisplay(member.DisplayName, 80)) {
				return false
			}
		}
	}
	if value.Pairing != nil && (!validSafeToken(value.Pairing.State, 32) || (value.Pairing.Battle.Kind != "" && !validNavigation(value.Pairing.Battle))) {
		return false
	}
	return value.Completion == nil || validSafeToken(value.Completion.State, 32) && (value.Completion.EditionSlug == "" || validSlug(value.Completion.EditionSlug)) && (value.Completion.History.Kind == "" || validNavigation(value.Completion.History))
}

func validNavigation(value contract4competios.TournamentNavigationTarget) bool {
	if value.SeriesSlug != "" && !validSlug(value.SeriesSlug) || value.EditionSlug != "" && !validSlug(value.EditionSlug) || value.DocumentVersion != "" && !validDocumentVersion(value.DocumentVersion) || value.OpaqueRef != "" && !validOpaqueRef(value.OpaqueRef, "nav1") {
		return false
	}
	switch value.Kind {
	case contract4competios.TournamentNavigationSeries:
		return value.SeriesSlug != "" && value.EditionSlug == "" && value.DocumentVersion == "" && value.OpaqueRef == ""
	case contract4competios.TournamentNavigationEditionParticipationRequirements:
		return value.SeriesSlug != "" && value.EditionSlug != "" && value.DocumentVersion != "" && value.OpaqueRef == ""
	case contract4competios.TournamentNavigationEdition, contract4competios.TournamentNavigationCreatorApplication, contract4competios.TournamentNavigationQualifier, contract4competios.TournamentNavigationEntry, contract4competios.TournamentNavigationPairing, contract4competios.TournamentNavigationHistory:
		return value.SeriesSlug != "" && value.EditionSlug != "" && value.DocumentVersion == "" && value.OpaqueRef == ""
	case contract4competios.TournamentNavigationBattle:
		return value.SeriesSlug != "" && value.EditionSlug != "" && value.DocumentVersion == "" && value.OpaqueRef != ""
	default:
		return false
	}
}

func validDocumentVersion(value contract4competios.DocumentVersion) bool {
	if value == "" || len(value) > 120 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func validSlug(value string) bool {
	if value == "" || len(value) > 64 || value[0] == '-' || value[len(value)-1] == '-' {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func validSafeToken(value string, max int) bool {
	if value == "" || len(value) > max {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func validDisplay(value string, max int) bool {
	if value == "" || len(value) > max || strings.ContainsAny(value, "\r\n\x00") || strings.Contains(strings.ToLower(value), "internal:") {
		return false
	}
	return true
}
