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

	"github.com/sneat-co/competios/backend/competioscontract"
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
	BotProfileID    competioscontract.BotProfileID
	PrincipalRef    competioscontract.AuthenticatedPrincipalRef
	TelegramUserRef competioscontract.ValidatedTelegramUserRef
}

// IdentityDigest is a host-derived, non-PII SHA-256 digest. It is the only
// identity form permitted in a persisted interaction; raw account and
// Telegram references remain at the authenticated host boundary.
type IdentityDigest string

type StoredInteraction struct {
	Hash            string
	BotProfileID    competioscontract.BotProfileID
	PrincipalRef    IdentityDigest
	TelegramUserRef IdentityDigest
	Purpose         competioscontract.InteractionPurpose
	Surface         competioscontract.InteractionSurface
	AllowedActions  []competioscontract.InteractionAction
	OperationRef    competioscontract.OperationRef
	BindingRef      competioscontract.BindingRef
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
	Action         competioscontract.InteractionAction
	Version        string
	Outcome        competioscontract.InteractionOutcome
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
	AuthorizeInteraction(context.Context, Subject, StoredInteraction, competioscontract.InteractionAction) error
}

// IdentityBinder creates stable, deployment-keyed non-PII digests. Production
// composition must inject a key shared by every instance that reads the store.
type IdentityBinder interface {
	BindIdentity(context.Context, Subject) (IdentityDigest, IdentityDigest, error)
}

// BindingRegistry verifies that a sealed BindingRef was issued by the trusted
// Competios binding codec and remains valid for this subject and purpose.
type BindingRegistry interface {
	ValidateBinding(context.Context, Subject, competioscontract.OperationRef, competioscontract.BindingRef, competioscontract.InteractionPurpose) error
	ValidatePersonalNavigation(context.Context, Subject, StoredInteraction, competioscontract.TournamentNavigationTarget) error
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
	DiscoverTournamentSeries(context.Context, competioscontract.BotProfileID) ([]competioscontract.PublicTournamentSeriesProjection, error)
	PublicTournamentEdition(context.Context, competioscontract.BotProfileID, string, string) (competioscontract.PublicTournamentEditionProjection, error)
	CurrentInteractionProjection(context.Context, Subject, StoredInteraction) (competioscontract.PersonalTournamentStatusProjection, error)
	ExecuteInteractionAction(context.Context, Subject, StoredInteraction, competioscontract.InteractionAction, string, string) (competioscontract.PersonalTournamentStatusProjection, error)
	// FindInteractionCommand resolves the immutable aggregate receipt for the
	// exact command/action/version tuple. Implementations must share the same
	// transaction-bound receipt namespace as ExecuteInteractionAction.
	FindInteractionCommand(context.Context, Subject, StoredInteraction, competioscontract.InteractionAction, string, string) (competioscontract.PersonalTournamentStatusProjection, bool, error)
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

func (s *Service) DiscoverTournamentSeries(ctx context.Context, request competioscontract.TournamentSeriesDiscoveryRequest) ([]competioscontract.PublicTournamentSeriesProjection, error) {
	if request.BotProfileID == "" {
		return nil, ErrInvalidInteraction
	}
	values, err := s.source.DiscoverTournamentSeries(ctx, request.BotProfileID)
	if err != nil {
		return nil, err
	}
	result := append([]competioscontract.PublicTournamentSeriesProjection(nil), values...)
	for _, value := range result {
		if !validPublicSeries(value) {
			return nil, ErrInvalidInteraction
		}
	}
	return result, nil
}

func (s *Service) GetPublicTournamentEdition(ctx context.Context, request competioscontract.TournamentEditionRequest) (competioscontract.PublicTournamentEditionProjection, error) {
	if request.BotProfileID == "" || request.SeriesSlug == "" || request.EditionSlug == "" {
		return competioscontract.PublicTournamentEditionProjection{}, ErrInvalidInteraction
	}
	value, err := s.source.PublicTournamentEdition(ctx, request.BotProfileID, request.SeriesSlug, request.EditionSlug)
	if err != nil {
		return competioscontract.PublicTournamentEditionProjection{}, err
	}
	if !validPublicEdition(value, request.SeriesSlug, request.EditionSlug) {
		return competioscontract.PublicTournamentEditionProjection{}, ErrInvalidInteraction
	}
	return value, nil
}

func (s *Service) IssueInteraction(ctx context.Context, request competioscontract.IssueInteractionRequest) (competioscontract.InteractionHandle, error) {
	if request.BotProfileID == "" || request.Purpose == "" || request.Surface == "" || !validBindingRef(request.BindingRef) || request.ExpiresAt.IsZero() || !request.ExpiresAt.After(s.now()) || (request.ExpectedVersion != "" && !validVersion(request.ExpectedVersion)) || !validPurposeSurface(request.Purpose, request.Surface) {
		return "", ErrInvalidInteraction
	}
	if request.Subject.PrincipalRef == "" && request.Purpose != competioscontract.InteractionPurposePublicDiscovery {
		return "", ErrInvalidInteraction
	}
	if len(request.AllowedActions) == 0 {
		request.AllowedActions = []competioscontract.InteractionAction{competioscontract.InteractionActionRefresh, competioscontract.InteractionActionOpenWeb}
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
	handle := competioscontract.InteractionHandle(base64.RawURLEncoding.EncodeToString(raw))
	stored := StoredInteraction{Hash: hashHandle(handle), BotProfileID: request.BotProfileID, PrincipalRef: principalDigest, TelegramUserRef: telegramDigest, Purpose: request.Purpose, Surface: request.Surface, AllowedActions: append([]competioscontract.InteractionAction(nil), request.AllowedActions...), OperationRef: request.OperationRef, BindingRef: request.BindingRef, ExpectedVersion: request.ExpectedVersion, ExpiresAt: request.ExpiresAt.UTC()}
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

func (s *Service) EncodeCallback(handle competioscontract.InteractionHandle, action competioscontract.InteractionAction, version string) (competioscontract.InteractionCallback, error) {
	if handle == "" || !validAction(action) || !validVersion(version) {
		return competioscontract.InteractionCallback{}, ErrInvalidInteraction
	}
	data := fmt.Sprintf("%s.%s.%s.%s", callbackPrefix, handle, action, version)
	if len(data) > callbackLimit {
		return competioscontract.InteractionCallback{}, ErrInvalidInteraction
	}
	return competioscontract.InteractionCallback{Data: data}, nil
}

func (s *Service) ResolveInteraction(ctx context.Context, request competioscontract.ResolveInteractionRequest) (competioscontract.InteractionOutcome, error) {
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, request.Handle, request.Surface, competioscontract.InteractionActionRefresh)
	if err != nil || outcome.Status != "" {
		return outcome, err
	}
	projection, err := s.currentProjection(ctx, request.BotProfileID, request.Subject, stored)
	if err != nil {
		return competioscontract.InteractionOutcome{}, err
	}
	return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeCompleted, Handle: request.Handle, Action: competioscontract.InteractionActionRefresh, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
}

func (s *Service) ExecuteInteraction(ctx context.Context, request competioscontract.ExecuteInteractionRequest) (competioscontract.InteractionOutcome, error) {
	handle, action, version, ok := parseCallback(request.Callback.Data)
	if !ok {
		return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeValidation}, nil
	}
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, handle, request.Surface, action)
	if err != nil || outcome.Status != "" {
		return outcome, err
	}
	if !allows(stored.AllowedActions, action) {
		return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeForbidden}, nil
	}
	if !navigationAction(action) {
		// Authority was checked by resolve above. Only then may a durable receipt
		// be returned; a changed projection after a successful command must not
		// turn its identical retry into a stale-result leak.
		commandID := commandID(stored, action, version)
		if stored.LastCommandID == commandID {
			command, commandErr := s.repository.GetCommand(ctx, hashString(commandID))
			if commandErr != nil {
				return competioscontract.InteractionOutcome{}, commandErr
			}
			if command.State == CommandCompleted {
				return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, command, handle)
			}
			settled, settleErr := s.settleCommand(ctx, competioscontract.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface}, stored, command)
			if settleErr != nil {
				return competioscontract.InteractionOutcome{}, settleErr
			}
			if settled.State == CommandCompleted {
				return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, settled, handle)
			}
			return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
		}
		if stored.LastCommandID != "" {
			return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeStale, Handle: handle, Action: action}, nil
		}
		commandHash := hashString(commandID)
		if existing, commandErr := s.repository.GetCommand(ctx, commandHash); commandErr == nil {
			linked, _, linkErr := s.repository.ReserveAndLinkCommand(ctx, stored.Hash, existing)
			if linkErr != nil {
				return competioscontract.InteractionOutcome{}, linkErr
			}
			if linked.State == CommandCompleted {
				return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, linked, handle)
			}
			settled, settleErr := s.settleCommand(ctx, competioscontract.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface}, stored, linked)
			if settleErr != nil {
				return competioscontract.InteractionOutcome{}, settleErr
			}
			if settled.State == CommandCompleted {
				return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, settled, handle)
			}
			return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
		} else if !errors.Is(commandErr, ErrInteractionNotFound) {
			return competioscontract.InteractionOutcome{}, commandErr
		}
	}
	projection, err := s.currentProjection(ctx, request.BotProfileID, request.Subject, stored)
	if err != nil {
		return competioscontract.InteractionOutcome{}, err
	}
	// The callback revision is the current safe projection revision. The stored
	// expected version is a sealed domain-command precondition and may use a
	// different representation (for example Series v1 versus composite p1_*).
	if version != projection.ProjectionVersion {
		return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeStale, Handle: handle, Action: action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
	}
	if navigationAction(action) {
		return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeCompleted, Handle: handle, Action: action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
	}
	commandID := commandID(stored, action, version)
	commandHash := hashString(commandID)
	command, created, err := s.repository.ReserveAndLinkCommand(ctx, stored.Hash, StoredCommand{Hash: commandHash, CommandID: commandID, OperationKey: OperationKey(stored), State: CommandInFlight, Action: action, Version: version, CreatedAt: s.now().UTC(), LeaseExpiresAt: s.now().UTC().Add(30 * time.Second)})
	if err != nil {
		return competioscontract.InteractionOutcome{}, err
	}
	if !created {
		if command.CommandID != commandID {
			return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeStale, Handle: handle, Action: action}, nil
		}
		if command.State == CommandCompleted {
			return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, command, handle)
		}
		settled, settleErr := s.settleCommand(ctx, competioscontract.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface}, stored, command)
		if settleErr != nil {
			return competioscontract.InteractionOutcome{}, settleErr
		}
		if settled.State == CommandCompleted {
			return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, settled, handle)
		}
		return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
	}
	result, err := s.source.ExecuteInteractionAction(ctx, subject(request.BotProfileID, request.Subject), cloneInteraction(stored), action, commandID, version)
	if err != nil {
		// The durable command remains in-flight. Refresh asks Competios for its
		// receipt rather than issuing a second domain command after a crash.
		return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeInFlight, Handle: handle, Action: action, RetryAfter: s.now().UTC().Add(2 * time.Second)}, nil
	}
	result = cloneProjection(result)
	if err := s.validatePersonalProjection(ctx, subject(request.BotProfileID, request.Subject), stored, result); err != nil {
		return competioscontract.InteractionOutcome{}, ErrInvalidInteraction
	}
	completed := competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeCompleted, Action: action, Projection: &result, ProjectionVersion: result.ProjectionVersion}
	persisted, err := s.repository.UpdateCommand(ctx, commandHash, func(value *StoredCommand) error {
		value.State = CommandCompleted
		value.Outcome = completed
		value.LeaseExpiresAt = time.Time{}
		value.CompletedAt = s.now().UTC()
		return nil
	})
	if err != nil {
		return competioscontract.InteractionOutcome{}, err
	}
	return s.completedOutcome(ctx, subject(request.BotProfileID, request.Subject), stored, persisted, handle)
}

func (s *Service) RefreshInteraction(ctx context.Context, request competioscontract.ResolveInteractionRequest) (competioscontract.InteractionOutcome, error) {
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, request.Handle, request.Surface, competioscontract.InteractionActionRefresh)
	if err != nil || outcome.Status != "" {
		return outcome, err
	}
	if stored.LastCommandID != "" {
		commandHash := hashString(stored.LastCommandID)
		if command, commandErr := s.repository.GetCommand(ctx, commandHash); commandErr != nil {
			return competioscontract.InteractionOutcome{}, commandErr
		} else if command.State == CommandInFlight {
			if _, settleErr := s.settleCommand(ctx, request, stored, command); settleErr != nil {
				return competioscontract.InteractionOutcome{}, settleErr
			}
		}
	}
	// Refresh settles any durable command first, then always reads the current
	// authorised projection. A receipt is not a substitute for current state.
	projection, err := s.currentProjection(ctx, request.BotProfileID, request.Subject, stored)
	if err != nil {
		return competioscontract.InteractionOutcome{}, err
	}
	return competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeCompleted, Handle: request.Handle, Action: competioscontract.InteractionActionRefresh, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}, nil
}

// settleCommand is the only crash-recovery path. Both ExecuteInteraction and
// RefreshInteraction first ask the authoritative domain receipt source before
// leasing or retrying a command. A callback that crashed after its domain
// effect therefore settles its existing receipt instead of issuing a second
// effect.
func (s *Service) settleCommand(ctx context.Context, request competioscontract.ResolveInteractionRequest, stored StoredInteraction, command StoredCommand) (StoredCommand, error) {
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

func (s *Service) completeCommand(ctx context.Context, value Subject, stored StoredInteraction, command StoredCommand, projection competioscontract.PersonalTournamentStatusProjection) (StoredCommand, error) {
	projection = cloneProjection(projection)
	if err := s.validatePersonalProjection(ctx, value, stored, projection); err != nil {
		return StoredCommand{}, ErrInvalidInteraction
	}
	outcome := competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeCompleted, Action: command.Action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}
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
func (s *Service) completedOutcome(ctx context.Context, value Subject, stored StoredInteraction, command StoredCommand, handle competioscontract.InteractionHandle) (competioscontract.InteractionOutcome, error) {
	if command.State != CommandCompleted || !ValidateStoredCommand(command) || command.OperationKey != OperationKey(stored) || command.CommandID != commandID(stored, command.Action, command.Version) || command.Outcome.Projection == nil {
		return competioscontract.InteractionOutcome{}, ErrInvalidInteraction
	}
	projection := cloneProjection(*command.Outcome.Projection)
	if err := s.validatePersonalProjection(ctx, value, stored, projection); err != nil {
		return competioscontract.InteractionOutcome{}, ErrInvalidInteraction
	}
	outcome := cloneOutcome(command.Outcome)
	outcome.Handle = handle
	return outcome, nil
}

func (s *Service) RevokeInteraction(ctx context.Context, request competioscontract.ResolveInteractionRequest) error {
	stored, outcome, err := s.resolve(ctx, request.BotProfileID, request.Subject, request.Handle, request.Surface, competioscontract.InteractionActionRefresh)
	if err != nil {
		return err
	}
	if outcome.Status != "" {
		return ErrInvalidInteraction
	}
	_, err = s.repository.Update(ctx, stored.Hash, func(value *StoredInteraction) error { value.RevokedAt = s.now().UTC(); return nil })
	return err
}

func (s *Service) resolve(ctx context.Context, bot competioscontract.BotProfileID, requested competioscontract.InteractionSubject, handle competioscontract.InteractionHandle, surface competioscontract.InteractionSurface, action competioscontract.InteractionAction) (StoredInteraction, competioscontract.InteractionOutcome, error) {
	if bot == "" || handle == "" || surface == "" {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeValidation}, nil
	}
	stored, err := s.repository.Get(ctx, hashHandle(handle))
	if errors.Is(err, ErrInteractionNotFound) {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeExpired}, nil
	}
	if err != nil {
		return StoredInteraction{}, competioscontract.InteractionOutcome{}, err
	}
	if !stored.RevokedAt.IsZero() || !stored.ExpiresAt.After(s.now()) {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeExpired}, nil
	}
	if !validStoredInteraction(stored) {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeValidation}, nil
	}
	requestedSubject := subject(bot, requested)
	principalDigest, telegramDigest, bindErr := s.binder.BindIdentity(ctx, requestedSubject)
	if bindErr != nil || stored.BotProfileID != bot || stored.Surface != surface || stored.PrincipalRef != principalDigest || stored.TelegramUserRef != telegramDigest {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeForbidden}, nil
	}
	if err := s.authority.AuthorizeInteraction(ctx, requestedSubject, cloneInteraction(stored), action); err != nil {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeForbidden}, nil
	}
	// Binding existence and state are deliberately consulted last. Wrong
	// principals, bots, surfaces and callers without current authority must not
	// be able to probe whether an opaque binding exists or remains current.
	if err := s.bindings.ValidateBinding(ctx, requestedSubject, stored.OperationRef, stored.BindingRef, stored.Purpose); err != nil {
		return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeForbidden}, nil
	}
	if registry, ok := s.bindings.(StoredBindingRegistry); ok {
		if err := registry.ValidateStoredBinding(ctx, requestedSubject, cloneInteraction(stored)); err != nil {
			return StoredInteraction{}, competioscontract.InteractionOutcome{Status: competioscontract.InteractionOutcomeForbidden}, nil
		}
	}
	return cloneInteraction(stored), competioscontract.InteractionOutcome{}, nil
}

func hashHandle(value competioscontract.InteractionHandle) string { return hashString(string(value)) }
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

func commandID(stored StoredInteraction, action competioscontract.InteractionAction, version string) string {
	return "bot-i1-" + hashString(strings.Join([]string{OperationKey(stored), string(action), version}, "\x00"))
}

func validAction(action competioscontract.InteractionAction) bool {
	switch action {
	case competioscontract.InteractionActionRefresh, competioscontract.InteractionActionOpenWeb, competioscontract.InteractionActionAcceptInvite, competioscontract.InteractionActionDeclineInvite, competioscontract.InteractionActionOpenQualifier, competioscontract.InteractionActionOpenEntry, competioscontract.InteractionActionOpenPairing, competioscontract.InteractionActionOpenBattle, competioscontract.InteractionActionOpenHistory:
		return true
	default:
		return false
	}
}
func navigationAction(action competioscontract.InteractionAction) bool {
	switch action {
	case competioscontract.InteractionActionRefresh, competioscontract.InteractionActionOpenWeb, competioscontract.InteractionActionOpenQualifier, competioscontract.InteractionActionOpenEntry, competioscontract.InteractionActionOpenPairing, competioscontract.InteractionActionOpenBattle, competioscontract.InteractionActionOpenHistory:
		return true
	default:
		return false
	}
}

func validPurposeSurface(purpose competioscontract.InteractionPurpose, surface competioscontract.InteractionSurface) bool {
	switch surface {
	case competioscontract.InteractionSurfaceTelegram, competioscontract.InteractionSurfaceWeb, competioscontract.InteractionSurfaceMiniApp:
		return purpose == competioscontract.InteractionPurposePublicDiscovery || purpose == competioscontract.InteractionPurposePersonalStatus || purpose == competioscontract.InteractionPurposeApplication || purpose == competioscontract.InteractionPurposeCommitment || purpose == competioscontract.InteractionPurposeQualifier || purpose == competioscontract.InteractionPurposeEntryRoster || purpose == competioscontract.InteractionPurposePairing || purpose == competioscontract.InteractionPurposeHistory || purpose == competioscontract.InteractionPurposeNotification
	default:
		return false
	}
}

// permittedAction is deliberately a closed purpose/surface/action matrix. A
// persisted interaction is revalidated on every resolve as well as issue.
func permittedAction(purpose competioscontract.InteractionPurpose, surface competioscontract.InteractionSurface, action competioscontract.InteractionAction) bool {
	if !validPurposeSurface(purpose, surface) {
		return false
	}
	switch purpose {
	case competioscontract.InteractionPurposePublicDiscovery, competioscontract.InteractionPurposePersonalStatus, competioscontract.InteractionPurposeApplication, competioscontract.InteractionPurposeNotification:
		return action == competioscontract.InteractionActionRefresh || action == competioscontract.InteractionActionOpenWeb
	case competioscontract.InteractionPurposeCommitment:
		return action == competioscontract.InteractionActionRefresh || action == competioscontract.InteractionActionOpenWeb || action == competioscontract.InteractionActionAcceptInvite || action == competioscontract.InteractionActionDeclineInvite
	case competioscontract.InteractionPurposeQualifier:
		return action == competioscontract.InteractionActionRefresh || action == competioscontract.InteractionActionOpenWeb || action == competioscontract.InteractionActionOpenQualifier
	case competioscontract.InteractionPurposeEntryRoster:
		return action == competioscontract.InteractionActionRefresh || action == competioscontract.InteractionActionOpenWeb || action == competioscontract.InteractionActionOpenEntry
	case competioscontract.InteractionPurposePairing:
		return action == competioscontract.InteractionActionRefresh || action == competioscontract.InteractionActionOpenWeb || action == competioscontract.InteractionActionOpenPairing || action == competioscontract.InteractionActionOpenBattle
	case competioscontract.InteractionPurposeHistory:
		return action == competioscontract.InteractionActionRefresh || action == competioscontract.InteractionActionOpenWeb || action == competioscontract.InteractionActionOpenHistory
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
	if value.PrincipalRef == "" && value.Purpose != competioscontract.InteractionPurposePublicDiscovery {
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

func statefulAction(action competioscontract.InteractionAction) bool {
	return action == competioscontract.InteractionActionAcceptInvite || action == competioscontract.InteractionActionDeclineInvite
}

func emptyStoredOutcome(value competioscontract.InteractionOutcome) bool {
	return value.Status == "" && value.Handle == "" && value.Action == "" && value.Projection == nil && value.Public == nil && value.Notification == nil && value.ProjectionVersion == "" && value.RetryAfter.IsZero()
}

func validStoredCompletedOutcome(value competioscontract.InteractionOutcome, action competioscontract.InteractionAction) bool {
	return value.Status == competioscontract.InteractionOutcomeCompleted && value.Handle == "" && value.Action == action && value.Projection != nil && value.Public == nil && value.Notification == nil && value.RetryAfter.IsZero() && value.ProjectionVersion == value.Projection.ProjectionVersion && validPersonalProjection(*value.Projection)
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

func validOperationRef(value competioscontract.OperationRef) bool {
	return validOpaqueRef(string(value), "op1") || validOpaqueRef(string(value), "op2")
}
func validBindingRef(value competioscontract.BindingRef) bool {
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

func subject(bot competioscontract.BotProfileID, value competioscontract.InteractionSubject) Subject {
	return Subject{BotProfileID: bot, PrincipalRef: value.PrincipalRef, TelegramUserRef: value.TelegramUserRef}
}

func (s *Service) currentProjection(ctx context.Context, bot competioscontract.BotProfileID, requested competioscontract.InteractionSubject, stored StoredInteraction) (competioscontract.PersonalTournamentStatusProjection, error) {
	projection, err := s.source.CurrentInteractionProjection(ctx, subject(bot, requested), cloneInteraction(stored))
	if err != nil {
		return competioscontract.PersonalTournamentStatusProjection{}, err
	}
	projection = cloneProjection(projection)
	if err := s.validatePersonalProjection(ctx, subject(bot, requested), stored, projection); err != nil {
		return competioscontract.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	return projection, nil
}

// validatePersonalProjection is the trust boundary for route targets emitted
// by composed projections. Structural route validation alone prevents URLs,
// but does not prove that a valid-looking target belongs to this bound person,
// purpose and edition. The registry performs that semantic proof.
func (s *Service) validatePersonalProjection(ctx context.Context, value Subject, stored StoredInteraction, projection competioscontract.PersonalTournamentStatusProjection) error {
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

func personalNavigationTargets(value competioscontract.PersonalTournamentStatusProjection) []competioscontract.TournamentNavigationTarget {
	result := make([]competioscontract.TournamentNavigationTarget, 0, 3)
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
	value.AllowedActions = append([]competioscontract.InteractionAction(nil), value.AllowedActions...)
	return value
}

func cloneProjection(value competioscontract.PersonalTournamentStatusProjection) competioscontract.PersonalTournamentStatusProjection {
	if value.Qualifier != nil {
		copy := *value.Qualifier
		value.Qualifier = &copy
	}
	if value.EntryRoster != nil {
		copy := *value.EntryRoster
		copy.Members = append([]competioscontract.PersonalEventRosterMemberProjection(nil), value.EntryRoster.Members...)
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

func cloneOutcome(value competioscontract.InteractionOutcome) competioscontract.InteractionOutcome {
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
func allows(actions []competioscontract.InteractionAction, action competioscontract.InteractionAction) bool {
	for _, candidate := range actions {
		if candidate == action {
			return true
		}
	}
	return false
}

func parseCallback(data string) (competioscontract.InteractionHandle, competioscontract.InteractionAction, string, bool) {
	if len(data) == 0 || len(data) > callbackLimit {
		return "", "", "", false
	}
	parts := strings.Split(data, ".")
	if len(parts) != 4 || parts[0] != callbackPrefix || parts[1] == "" || len(parts[2]) > 16 || !validVersion(parts[3]) {
		return "", "", "", false
	}
	action := competioscontract.InteractionAction(parts[2])
	if !validAction(action) {
		return "", "", "", false
	}
	return competioscontract.InteractionHandle(parts[1]), action, parts[3], true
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

func validPublicSeries(value competioscontract.PublicTournamentSeriesProjection) bool {
	return validSlug(value.Slug) && (value.CurrentEdition == "" || validSlug(value.CurrentEdition)) && validDisplay(value.Name, 120) && validVersion(value.ProjectionVersion) && value.MinimumParties <= value.TargetParties && value.TargetParties <= value.MaximumParties && validNavigation(value.Navigation) && value.Navigation.Kind == competioscontract.TournamentNavigationSeries && value.Navigation.SeriesSlug == value.Slug
}

func validPublicEdition(value competioscontract.PublicTournamentEditionProjection, seriesSlug, editionSlug string) bool {
	if value.Slug != editionSlug || !validSlug(seriesSlug) || !validSlug(value.Slug) || !validDisplay(value.Name, 120) || !validSafeToken(value.State, 32) || !validVersion(value.ProjectionVersion) || value.ConfirmedParties > value.MaximumParties {
		return false
	}
	for _, navigation := range []competioscontract.TournamentNavigationTarget{value.Bracket, value.History} {
		if navigation.Kind != "" && (!validNavigation(navigation) || navigation.SeriesSlug != seriesSlug || navigation.EditionSlug != editionSlug) {
			return false
		}
	}
	return true
}

func validPersonalProjection(value competioscontract.PersonalTournamentStatusProjection) bool {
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

func validNavigation(value competioscontract.TournamentNavigationTarget) bool {
	if value.SeriesSlug != "" && !validSlug(value.SeriesSlug) || value.EditionSlug != "" && !validSlug(value.EditionSlug) || value.DocumentVersion != "" && !validDocumentVersion(value.DocumentVersion) || value.OpaqueRef != "" && !validOpaqueRef(value.OpaqueRef, "nav1") {
		return false
	}
	switch value.Kind {
	case competioscontract.TournamentNavigationSeries:
		return value.SeriesSlug != "" && value.EditionSlug == "" && value.DocumentVersion == "" && value.OpaqueRef == ""
	case competioscontract.TournamentNavigationEditionParticipationRequirements:
		return value.SeriesSlug != "" && value.EditionSlug != "" && value.DocumentVersion != "" && value.OpaqueRef == ""
	case competioscontract.TournamentNavigationEdition, competioscontract.TournamentNavigationCreatorApplication, competioscontract.TournamentNavigationQualifier, competioscontract.TournamentNavigationEntry, competioscontract.TournamentNavigationPairing, competioscontract.TournamentNavigationHistory:
		return value.SeriesSlug != "" && value.EditionSlug != "" && value.DocumentVersion == "" && value.OpaqueRef == ""
	case competioscontract.TournamentNavigationBattle:
		return value.SeriesSlug != "" && value.EditionSlug != "" && value.DocumentVersion == "" && value.OpaqueRef != ""
	default:
		return false
	}
}

func validDocumentVersion(value competioscontract.DocumentVersion) bool {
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
