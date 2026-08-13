package api4competiosapp

// This file owns the protected organiser-operation adapter.  It deliberately
// keeps the browser contract small: the durable record below contains the
// internal operation selection while the browser receives only a random
// handle, an action, and display copy.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

const (
	organiserHandleLifetime      = 15 * time.Minute
	organiserLease               = 30 * time.Second
	organiserPrivateRetention    = time.Hour
	organiserReceiptReplayWindow = 7 * 24 * time.Hour
	maxOrganiserChoices          = 100
	maxOrganiserCompactionBatch  = 100
)

var errOrganiserOperation = api4competios.ErrInvalid

// OrganiserOperationAuthority is a current Space-authority check.  It is
// intentionally independent from the qualification authority reservation:
// both must be current when an action is redeemed.
type OrganiserOperationAuthority interface {
	AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error
}

// OrganiserOperationSelection is private, trusted composition data.  It is
// never serialised by the HTTP API. StateDigest MUST cover every mutable input
// below (including evidence, authority provenance, roster and launch input),
// so re-reading it at redemption detects stale or revoked choices.
type OrganiserOperationSelection struct {
	Key                string
	StateDigest        string
	Action             api4competios.OrganiserOperationAction
	Label              string
	CompetitionID      competios.CompetitionID
	CompetitionVersion int64
	Qualification      *competios.QualificationCommand
	RosterLock         *competios.EventRosterLockCommand
	RosterCorrection   *competios.QualifiedEventRosterCorrectionCommand
	Seeding            *competios.SeedInput
	ContestID          competios.ContestID
}

// organiserOperationState derives choices from durable Competios aggregates.
// Implementations must only return candidates whose evidence/provenance and
// programme/edition joins were read from trusted repositories; it is not a
// browser-facing extension point.
type organiserOperationState interface {
	ReadOrganiserOperationWorkspace(context.Context, series.SpaceID, series.EditionID) (organiserOperationWorkspace, error)
}

// organiserOperationWorkspace carries the current target/version even when no
// action is presently legal, allowing a protected console to render its safe
// null-action state without disclosing internal tournament data.
type organiserOperationWorkspace struct {
	CompetitionID      competios.CompetitionID
	CompetitionVersion int64
	Selections         []OrganiserOperationSelection
}

// organiserOperationFacts is the narrow durable join for facts that are not
// represented by a Competition aggregate alone: an approved programme record,
// trusted qualifier evidence, and an exact event-party/contest selection.
// It is Competios-owned data, not a host callback. The concrete adapter re-reads
// every exact view at redemption, while the owning mutation service supplies
// the final transactional fence. The state adapter below owns the Edition ->
// exact Competition closure around it.
type organiserOperationFacts interface {
	DeriveOrganiserOperationSelections(context.Context, series.SpaceID, series.EditionID, *competios.Competition) ([]OrganiserOperationSelection, error)
}

// repositoryOrganiserOperationState is the production join adapter over
// durable Edition and Competition repositories. It ensures a facts adapter
// cannot substitute an arbitrary competition for an edition route.
type repositoryOrganiserOperationState struct {
	editions     series.EditionSlugIdentityRepository
	competitions *competios.Service
	facts        organiserOperationFacts
}

func newRepositoryOrganiserOperationState(editions series.EditionSlugIdentityRepository, competitions *competios.Service, facts organiserOperationFacts) (*repositoryOrganiserOperationState, error) {
	if editions == nil || competitions == nil || facts == nil {
		return nil, errOrganiserOperation
	}
	return &repositoryOrganiserOperationState{editions: editions, competitions: competitions, facts: facts}, nil
}

func (s *repositoryOrganiserOperationState) ReadOrganiserOperationWorkspace(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID) (organiserOperationWorkspace, error) {
	if s == nil || s.editions == nil || s.competitions == nil || s.facts == nil || spaceID == "" || editionID == "" {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	edition, err := s.editions.GetEdition(ctx, spaceID, editionID)
	if err != nil || edition.SpaceID != spaceID || edition.ID != editionID || edition.Target == nil || series.ValidatePersistedEdition(edition) != nil {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	competition, err := s.competitions.GetCompetition(ctx, edition.Target.CompetitionID)
	if err != nil || competition == nil || competition.ID != edition.Target.CompetitionID || competition.OwnerSpaceID != competios.SpaceID(spaceID) || competition.Version < 1 {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	selections, err := s.facts.DeriveOrganiserOperationSelections(ctx, spaceID, editionID, competition)
	if err != nil || len(selections) > maxOrganiserChoices {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	for _, selection := range selections {
		if !validPrivateSelection(selection) || selection.CompetitionID != competition.ID || selection.CompetitionVersion != competition.Version {
			return organiserOperationWorkspace{}, errOrganiserOperation
		}
	}
	return cloneOrganiserWorkspace(organiserOperationWorkspace{CompetitionID: competition.ID, CompetitionVersion: competition.Version, Selections: selections}), nil
}

// OrganiserOperationRecord is server-only persistence data. Although exported
// for the dal4competios adapter, it has no JSON/wire use and must never leave
// Competios composition.
type OrganiserOperationRecord struct {
	Hash                    string
	BindingDigest           string
	ActorDigest             string
	SeriesSpace             series.SpaceID
	EditionID               series.EditionID
	Deployment              string
	Action                  api4competios.OrganiserOperationAction
	ExpectedVersion         int64
	Selection               *OrganiserOperationSelection
	IssuedAt                time.Time
	ExpiresAt               time.Time
	PrivatePayloadExpiresAt time.Time
	ReplayExpiresAt         time.Time
	CommandDigest           string
	RedemptionGeneration    int64
	RedeemedAt              time.Time
	LeaseIssuedAt           time.Time
	LeaseUntil              time.Time
	Outcome                 *api4competios.OrganiserOperationDTO
	CompactedAt             time.Time
}

type OrganiserOperationCompactionOutcome struct {
	Processed int
	More      bool
}

// OrganiserOperationHandleRepository is deliberately hash-addressed. Raw
// handles are capabilities and must neither be persistence keys nor logs.
// Reserve and completion have to be durable/atomic in production adapters.
type OrganiserOperationHandleRepository interface {
	CreateOrganiserOperation(context.Context, OrganiserOperationRecord) error
	GetOrganiserOperation(context.Context, string) (OrganiserOperationRecord, error)
	ReserveOrganiserOperation(context.Context, string, string, time.Time, time.Time) (OrganiserOperationRecord, bool, error)
	CompleteOrganiserOperation(context.Context, string, string, int64, api4competios.OrganiserOperationDTO, time.Time) error
	CompactOrganiserOperations(context.Context, time.Time, int) (OrganiserOperationCompactionOutcome, error)
}

// ProductionOrganiserOperationsConfig requires every authority, durable-state,
// mutation, secret, clock and entropy dependency explicitly.  The factory
// exposes only the high-level OrganiserOperations interface.
type ProductionOrganiserOperationsConfig struct {
	Authority       OrganiserOperationAuthority
	Series          series.Repository
	Editions        series.EditionSlugIdentityRepository
	Plans           competios.OrganiserOperationPlanRepository
	Handles         OrganiserOperationHandleRepository
	Qualifications  *competios.QualificationService
	Competitions    *competios.Service
	IdentityKey     []byte
	DeploymentScope string
	Now             func() time.Time
	Random          func([]byte) error
}

type productionOrganiserOperations struct {
	authority OrganiserOperationAuthority
	state     organiserOperationState
	editions  series.EditionSlugIdentityRepository
	handles   OrganiserOperationHandleRepository
	qualify   *competios.QualificationService
	compete   *competios.Service
	identity  []byte
	scope     string
	now       func() time.Time
	random    func([]byte) error
}

// NewProductionOrganiserOperations creates the Competios-owned adapter. A
// caller cannot construct a partially protected implementation.
func NewProductionOrganiserOperations(config ProductionOrganiserOperationsConfig) (OrganiserOperations, error) {
	if config.Authority == nil || config.Series == nil || config.Editions == nil || config.Plans == nil ||
		config.Handles == nil || config.Qualifications == nil || config.Competitions == nil ||
		len(config.IdentityKey) < 32 || !validOrganiserInternalRef(config.DeploymentScope, 128) || config.Now == nil || config.Random == nil {
		return nil, errOrganiserOperation
	}
	facts, err := newRepositoryOrganiserOperationFacts(config.Series, config.Qualifications, config.Plans)
	if err != nil {
		return nil, err
	}
	state, err := newRepositoryOrganiserOperationState(config.Editions, config.Competitions, facts)
	if err != nil {
		return nil, err
	}
	return &productionOrganiserOperations{authority: config.Authority, state: state, editions: config.Editions, handles: config.Handles, qualify: config.Qualifications, compete: config.Competitions, identity: append([]byte(nil), config.IdentityKey...), scope: config.DeploymentScope, now: config.Now, random: config.Random}, nil
}

func (p *productionOrganiserOperations) ReadOrganiserOperations(ctx context.Context, op OrganiserOperationContext) (api4competios.OrganiserOperationsWorkspaceDTO, error) {
	if err := p.authorize(ctx, op); err != nil {
		return api4competios.OrganiserOperationsWorkspaceDTO{}, err
	}
	workspace, err := p.current(ctx, op)
	if err != nil {
		return api4competios.OrganiserOperationsWorkspaceDTO{}, err
	}
	result := api4competios.OrganiserOperationsWorkspaceDTO{CompetitionVersion: workspace.CompetitionVersion, Options: make([]api4competios.OrganiserOperationOptionDTO, 0, len(workspace.Selections))}
	for _, choice := range workspace.Selections {
		handle, record, err := p.issue(ctx, op, choice)
		if err != nil {
			return api4competios.OrganiserOperationsWorkspaceDTO{}, err
		}
		if record.Selection.CompetitionVersion != workspace.CompetitionVersion {
			return api4competios.OrganiserOperationsWorkspaceDTO{}, errOrganiserOperation
		}
		result.Options = append(result.Options, api4competios.OrganiserOperationOptionDTO{Action: string(choice.Action), Label: choice.Label, SelectionHandle: handle})
	}
	return result, nil
}

func (p *productionOrganiserOperations) ExecuteOrganiserOperation(ctx context.Context, op OrganiserOperationContext, command api4competios.OrganiserOperationCommand) (api4competios.OrganiserOperationDTO, error) {
	if !validOrganiserInternalRef(command.IdempotencyKey, 128) || !validOpaqueSelectionHandle(command.SelectionHandle) {
		return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
	}
	if err := p.authorize(ctx, op); err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	hash := hashOrganiserHandle(command.SelectionHandle)
	record, err := p.handles.GetOrganiserOperation(ctx, hash)
	now := p.now().UTC()
	if err != nil || !p.binds(record, op) || record.Action != command.Action || command.ExpectedVersion != record.ExpectedVersion || !record.ReplayExpiresAt.After(now) ||
		(record.Outcome == nil && !record.PrivatePayloadExpiresAt.After(now)) {
		return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
	}
	commandDigest := digestOrganiserCommand(p.identity, command.IdempotencyKey)
	if record.CommandDigest == "" && !record.ExpiresAt.After(now) {
		return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
	}
	if record.CommandDigest != "" && record.CommandDigest != commandDigest {
		return api4competios.OrganiserOperationDTO{}, api4competios.ErrConflict
	}
	// A completed receipt is returned after current authority has been checked,
	// but before re-deriving mutable state. The successful mutation itself is
	// expected to change that state, so a retry must not become falsely stale.
	if record.Outcome != nil {
		if record.CommandDigest != commandDigest {
			return api4competios.OrganiserOperationDTO{}, api4competios.ErrConflict
		}
		outcome := *record.Outcome
		outcome.Replayed = true
		return outcome, nil
	}
	reserved, execute, err := p.handles.ReserveOrganiserOperation(ctx, hash, commandDigest, now, now.Add(organiserLease))
	if err != nil {
		return api4competios.OrganiserOperationDTO{}, mapError(err)
	}
	if reserved.Outcome != nil {
		outcome := *reserved.Outcome
		outcome.Replayed = true
		return outcome, nil
	}
	if !execute {
		return api4competios.OrganiserOperationDTO{}, api4competios.ErrConflict
	}
	if reserved.Selection == nil {
		return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
	}
	storedSelection := clonePrivateSelection(*reserved.Selection)
	// Recover a committed domain receipt before re-deriving selection state.
	// This closes crash-after-domain-commit/before-handle-complete: the domain
	// action necessarily changes the current selection, but its deterministic
	// command ID remains a trusted durable receipt key.
	domainCommandID := operationCommandID(p.identity, p.scope, op.ActorSubject, storedSelection, command.IdempotencyKey)
	if err := p.authorize(ctx, op); err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	if recovered, found, recoveryErr := p.recoverExact(ctx, op, storedSelection, domainCommandID); recoveryErr != nil {
		return api4competios.OrganiserOperationDTO{}, recoveryErr
	} else if found {
		if recovered.Action != string(command.Action) || recovered.CompetitionVersion < 1 {
			return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
		}
		if completeErr := p.handles.CompleteOrganiserOperation(ctx, hash, commandDigest, reserved.RedemptionGeneration, recovered, p.now().UTC()); completeErr != nil {
			return api4competios.OrganiserOperationDTO{}, completeErr
		}
		return recovered, nil
	}
	// Re-derive only for an unexecuted lease. Possession of an old handle never
	// bypasses changed evidence, exact roster, contest readiness, or authority.
	choice, err := p.findCurrent(ctx, op, storedSelection)
	if err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	if choice.CompetitionVersion != command.ExpectedVersion {
		return api4competios.OrganiserOperationDTO{}, api4competios.ErrStale
	}
	// findCurrent intentionally performs a broad, read-only derivation. Do not
	// let that earlier authority result admit the mutation: a membership or
	// organiser-role revocation between the read and the command must fail
	// closed. The domain calls below carry the competition revision into their
	// repository transaction as the second, durable fence.
	if err := p.authorize(ctx, op); err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	outcome, err := p.execute(ctx, op, choice, command.IdempotencyKey)
	if err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	if err = p.handles.CompleteOrganiserOperation(ctx, hash, commandDigest, reserved.RedemptionGeneration, outcome, p.now().UTC()); err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	return outcome, nil
}

func (p *productionOrganiserOperations) authorize(ctx context.Context, op OrganiserOperationContext) error {
	if op.ActorSubject == "" || op.SeriesSpace == "" || op.EditionID == "" {
		return errOrganiserOperation
	}
	if err := p.authority.AuthorizeOrganiserOperation(ctx, op.SeriesSpace, op.ActorSubject); err != nil {
		return api4competios.ErrForbidden
	}
	return nil
}

func (p *productionOrganiserOperations) current(ctx context.Context, op OrganiserOperationContext) (organiserOperationWorkspace, error) {
	edition, err := p.editions.GetEdition(ctx, op.SeriesSpace, op.EditionID)
	if err != nil || edition.SpaceID != op.SeriesSpace || edition.ID != op.EditionID || edition.Target == nil || series.ValidatePersistedEdition(edition) != nil {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	workspace, err := p.state.ReadOrganiserOperationWorkspace(ctx, op.SeriesSpace, op.EditionID)
	if err != nil || workspace.CompetitionID != edition.Target.CompetitionID || workspace.CompetitionVersion < 1 || len(workspace.Selections) > maxOrganiserChoices {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	competition, getErr := p.compete.GetCompetition(ctx, workspace.CompetitionID)
	if getErr != nil || competition == nil || competition.ID != workspace.CompetitionID || competition.OwnerSpaceID != competios.SpaceID(op.SeriesSpace) || competition.Version != workspace.CompetitionVersion {
		return organiserOperationWorkspace{}, errOrganiserOperation
	}
	seen := make(map[string]bool, len(workspace.Selections))
	for _, value := range workspace.Selections {
		if !validPrivateSelection(value) || value.CompetitionID != workspace.CompetitionID || value.CompetitionVersion != workspace.CompetitionVersion || seen[value.Key] {
			return organiserOperationWorkspace{}, errOrganiserOperation
		}
		seen[value.Key] = true
	}
	return cloneOrganiserWorkspace(workspace), nil
}

func (p *productionOrganiserOperations) findCurrent(ctx context.Context, op OrganiserOperationContext, wanted OrganiserOperationSelection) (OrganiserOperationSelection, error) {
	workspace, err := p.current(ctx, op)
	if err != nil {
		return OrganiserOperationSelection{}, err
	}
	for _, value := range workspace.Selections {
		if value.Key == wanted.Key && value.Action == wanted.Action && value.StateDigest == wanted.StateDigest && value.CompetitionID == wanted.CompetitionID && value.CompetitionVersion == wanted.CompetitionVersion {
			return value, nil
		}
	}
	return OrganiserOperationSelection{}, api4competios.ErrStale
}

func (p *productionOrganiserOperations) issue(ctx context.Context, op OrganiserOperationContext, selection OrganiserOperationSelection) (string, OrganiserOperationRecord, error) {
	raw := make([]byte, 24)
	if err := p.random(raw); err != nil {
		return "", OrganiserOperationRecord{}, err
	}
	handle := "ops1." + base64.RawURLEncoding.EncodeToString(raw)
	now := p.now().UTC()
	storedSelection := clonePrivateSelection(selection)
	record := OrganiserOperationRecord{
		Hash: hashOrganiserHandle(handle), BindingDigest: digestOperationBinding(p.identity, p.scope, op), ActorDigest: digestActor(p.identity, op.ActorSubject),
		SeriesSpace: op.SeriesSpace, EditionID: op.EditionID, Deployment: p.scope, Action: selection.Action, ExpectedVersion: selection.CompetitionVersion,
		Selection: &storedSelection, IssuedAt: now, ExpiresAt: now.Add(organiserHandleLifetime),
		PrivatePayloadExpiresAt: now.Add(organiserPrivateRetention), ReplayExpiresAt: now.Add(organiserReceiptReplayWindow),
	}
	if err := p.handles.CreateOrganiserOperation(ctx, record); err != nil {
		return "", OrganiserOperationRecord{}, err
	}
	return handle, record, nil
}

func (p *productionOrganiserOperations) binds(record OrganiserOperationRecord, op OrganiserOperationContext) bool {
	return record.Hash != "" && hmac.Equal([]byte(record.BindingDigest), []byte(digestOperationBinding(p.identity, p.scope, op))) && hmac.Equal([]byte(record.ActorDigest), []byte(digestActor(p.identity, op.ActorSubject)))
}

func (p *productionOrganiserOperations) recoverExact(ctx context.Context, op OrganiserOperationContext, choice OrganiserOperationSelection, commandID string) (api4competios.OrganiserOperationDTO, bool, error) {
	switch choice.Action {
	case api4competios.OrganiserOperationQualifyChampion:
		command := qualificationCommand(choice, op.ActorSubject, commandID)
		_, found, err := p.qualify.ProbeQualifiedChampionReceipt(ctx, command)
		if err != nil || !found {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		outcome, err := p.qualify.AssignQualifiedChampion(ctx, command, p.now().UTC())
		if err != nil || !outcome.Replayed {
			return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
		}
		return recoveredOrganiserOutcome(choice, choice.CompetitionVersion), true, nil
	case api4competios.OrganiserOperationCorrectQualifiedRoster:
		command := rosterCorrectionCommand(choice, op.ActorSubject, commandID)
		qualificationOutcome, qualificationFound, err := p.qualify.ProbeQualifiedRosterCorrectionReceipt(ctx, command)
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		competitionOutcome, version, competitionFound, err := p.compete.ProbeQualifiedRosterCorrectionReceipt(ctx, choice.CompetitionID, command)
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		if qualificationFound != competitionFound {
			return api4competios.OrganiserOperationDTO{}, false, competios.ErrInvalidQualification
		}
		if !qualificationFound {
			return api4competios.OrganiserOperationDTO{}, false, nil
		}
		if !sameCorrectionOutcome(qualificationOutcome, competitionOutcome) {
			return api4competios.OrganiserOperationDTO{}, false, competios.ErrInvalidQualification
		}
		outcome, err := p.qualify.CorrectQualifiedEventRoster(ctx, command, p.now().UTC())
		if err != nil || !outcome.Replayed {
			return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
		}
		return recoveredOrganiserOutcome(choice, version), true, nil
	case api4competios.OrganiserOperationLockQualifiedRoster:
		command := rosterLockCommand(choice, commandID)
		rosterFound, err := p.qualify.ProbeQualifiedEventRoster(ctx, command, op.ActorSubject)
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		_, version, competitionFound, err := p.compete.ProbeEnrollmentReceipt(ctx, choice.CompetitionID, commandID, command.Entry)
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		if rosterFound != competitionFound {
			return api4competios.OrganiserOperationDTO{}, false, competios.ErrInvalidEventRoster
		}
		if !rosterFound {
			return api4competios.OrganiserOperationDTO{}, false, nil
		}
		outcome, err := p.qualify.LockQualifiedEventRoster(ctx, command, op.ActorSubject)
		if err != nil || !outcome.Replayed {
			return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
		}
		return recoveredOrganiserOutcome(choice, version), true, nil
	case api4competios.OrganiserOperationLockBracket:
		seeding := seedingCommand(choice, op.ActorSubject)
		_, version, found, err := p.compete.ProbeLockEnrollmentReceipt(ctx, choice.CompetitionID, commandID, seeding)
		if err != nil || !found {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		outcome, err := p.compete.LockEnrollment(ctx, choice.CompetitionID, commandID, seeding, p.now().UTC())
		if err != nil || !outcome.Replayed {
			return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
		}
		return recoveredOrganiserOutcome(choice, version), true, nil
	case api4competios.OrganiserOperationLaunchContest:
		_, version, completed, pending, err := p.compete.ProbeLaunchReceipt(ctx, choice.CompetitionID, commandID, choice.ContestID)
		if err != nil || (!completed && !pending) {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		outcome, err := p.compete.LaunchContestAtVersion(ctx, choice.CompetitionID, commandID, choice.CompetitionVersion, choice.ContestID, p.now().UTC())
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, false, err
		}
		if pending {
			_, version, completed, _, err = p.compete.ProbeLaunchReceipt(ctx, choice.CompetitionID, commandID, choice.ContestID)
			if err != nil || !completed {
				return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
			}
		} else if !outcome.Replayed {
			return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
		}
		return recoveredOrganiserOutcome(choice, version), true, nil
	default:
		return api4competios.OrganiserOperationDTO{}, false, errOrganiserOperation
	}
}

func qualificationCommand(choice OrganiserOperationSelection, actor, commandID string) competios.QualificationCommand {
	value := *choice.Qualification
	value.CommandID, value.ActorUserID, value.ExpectedCompetitionVersion = commandID, actor, choice.CompetitionVersion
	return value
}
func rosterLockCommand(choice OrganiserOperationSelection, commandID string) competios.EventRosterLockCommand {
	value := *choice.RosterLock
	value.CommandID, value.ExpectedCompetitionVersion = commandID, choice.CompetitionVersion
	return value
}
func rosterCorrectionCommand(choice OrganiserOperationSelection, actor, commandID string) competios.QualifiedEventRosterCorrectionCommand {
	value := *choice.RosterCorrection
	value.CommandID, value.ExpectedCompetitionVersion = commandID, choice.CompetitionVersion
	value.Qualification.CommandID, value.Qualification.ActorUserID = commandID, actor
	return value
}
func seedingCommand(choice OrganiserOperationSelection, actor string) competios.SeedInput {
	value := *choice.Seeding
	value.ActorUserID, value.ExpectedCompetitionVersion = actor, choice.CompetitionVersion
	return value
}
func recoveredOrganiserOutcome(choice OrganiserOperationSelection, version int64) api4competios.OrganiserOperationDTO {
	return api4competios.OrganiserOperationDTO{CompetitionVersion: version, Action: string(choice.Action), Replayed: true}
}
func sameCorrectionOutcome(left, right competios.QualifiedEventRosterCorrectionOutcome) bool {
	left.Replayed, right.Replayed = false, false
	a, errA := json.Marshal(left)
	b, errB := json.Marshal(right)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

func (p *productionOrganiserOperations) execute(ctx context.Context, op OrganiserOperationContext, choice OrganiserOperationSelection, idempotencyKey string) (api4competios.OrganiserOperationDTO, error) {
	commandID := operationCommandID(p.identity, p.scope, op.ActorSubject, choice, idempotencyKey)
	replayed := false
	switch choice.Action {
	case api4competios.OrganiserOperationQualifyChampion:
		value := qualificationCommand(choice, op.ActorSubject, commandID)
		o, err := p.qualify.AssignQualifiedChampion(ctx, value, p.now().UTC())
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, err
		}
		replayed = o.Replayed
	case api4competios.OrganiserOperationCorrectQualifiedRoster:
		value := rosterCorrectionCommand(choice, op.ActorSubject, commandID)
		o, err := p.qualify.CorrectQualifiedEventRoster(ctx, value, p.now().UTC())
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, err
		}
		replayed = o.Replayed
	case api4competios.OrganiserOperationLockQualifiedRoster:
		value := rosterLockCommand(choice, commandID)
		o, err := p.qualify.LockQualifiedEventRoster(ctx, value, op.ActorSubject)
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, err
		}
		replayed = o.Replayed
	case api4competios.OrganiserOperationLockBracket:
		value := seedingCommand(choice, op.ActorSubject)
		o, err := p.compete.LockEnrollmentAtVersion(ctx, choice.CompetitionID, commandID, choice.CompetitionVersion, value, p.now().UTC())
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, err
		}
		replayed = o.Replayed
	case api4competios.OrganiserOperationLaunchContest:
		o, err := p.compete.LaunchContestAtVersion(ctx, choice.CompetitionID, commandID, choice.CompetitionVersion, choice.ContestID, p.now().UTC())
		if err != nil {
			return api4competios.OrganiserOperationDTO{}, err
		}
		replayed = o.Replayed
	default:
		return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
	}
	competition, err := p.compete.GetCompetition(ctx, choice.CompetitionID)
	if err != nil || competition == nil || competition.Version < 1 {
		return api4competios.OrganiserOperationDTO{}, errOrganiserOperation
	}
	return api4competios.OrganiserOperationDTO{CompetitionVersion: competition.Version, Action: string(choice.Action), Replayed: replayed}, nil
}

func validPrivateSelection(value OrganiserOperationSelection) bool {
	if !validOrganiserInternalRef(value.Key, 128) || len(value.StateDigest) != 64 || !validOrganiserInternalRef(string(value.CompetitionID), 128) || value.CompetitionVersion < 1 || !validOrganiserAction(string(value.Action)) || !validOrganiserOptionLabel(value.Label) {
		return false
	}
	if _, err := hex.DecodeString(value.StateDigest); err != nil || value.StateDigest != canonicalSelectionDigest(value) {
		return false
	}
	switch value.Action {
	case api4competios.OrganiserOperationQualifyChampion:
		return value.Qualification != nil && value.RosterLock == nil && value.RosterCorrection == nil && value.Seeding == nil && value.ContestID == ""
	case api4competios.OrganiserOperationCorrectQualifiedRoster:
		return value.Qualification == nil && value.RosterCorrection != nil && value.RosterLock == nil && value.Seeding == nil && value.ContestID == ""
	case api4competios.OrganiserOperationLockQualifiedRoster:
		return value.Qualification == nil && value.RosterLock != nil && value.RosterCorrection == nil && value.Seeding == nil && value.ContestID == ""
	case api4competios.OrganiserOperationLockBracket:
		return value.Qualification == nil && value.RosterLock == nil && value.RosterCorrection == nil && value.Seeding != nil && value.ContestID == ""
	case api4competios.OrganiserOperationLaunchContest:
		return value.Qualification == nil && value.RosterLock == nil && value.RosterCorrection == nil && value.Seeding == nil && value.ContestID != ""
	}
	return false
}

func validOrganiserInternalRef(value string, limit int) bool {
	if value == "" || len(value) > limit || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}
	return true
}

// canonicalSelectionDigest makes the state port prove that its freshness token
// covers every private execution field, rather than letting an opaque string
// stand in for an assertion. Selection has no maps, so JSON is canonical for
// this fixed struct layout.
func canonicalSelectionDigest(value OrganiserOperationSelection) string {
	value.StateDigest = ""
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func clonePrivateSelection(value OrganiserOperationSelection) OrganiserOperationSelection {
	if value.Qualification != nil {
		clone := *value.Qualification
		value.Qualification = &clone
	}
	if value.Seeding != nil {
		clone := *value.Seeding
		clone.AdminOrder = append([]competios.EntryID(nil), clone.AdminOrder...)
		value.Seeding = &clone
	}
	if value.RosterLock != nil {
		clone := *value.RosterLock
		clone.Entry.Roster = append([]competios.RosterMember(nil), clone.Entry.Roster...)
		clone.Roster.Members = append([]competios.EventRosterMember(nil), clone.Roster.Members...)
		clone.Roster.Policy.Roles = append([]competios.EventRosterRolePolicy(nil), clone.Roster.Policy.Roles...)
		value.RosterLock = &clone
	}
	if value.RosterCorrection != nil {
		clone := *value.RosterCorrection
		clone.ReplacementRoster.Members = append([]competios.EventRosterMember(nil), clone.ReplacementRoster.Members...)
		clone.ReplacementRoster.Policy.Roles = append([]competios.EventRosterRolePolicy(nil), clone.ReplacementRoster.Policy.Roles...)
		value.RosterCorrection = &clone
	}
	return value
}

func cloneOrganiserWorkspace(value organiserOperationWorkspace) organiserOperationWorkspace {
	clone := organiserOperationWorkspace{CompetitionID: value.CompetitionID, CompetitionVersion: value.CompetitionVersion, Selections: make([]OrganiserOperationSelection, len(value.Selections))}
	for i := range value.Selections {
		clone.Selections[i] = clonePrivateSelection(value.Selections[i])
	}
	return clone
}

func validStorageHash(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validOrganiserOperationRecord(value OrganiserOperationRecord) bool {
	if !validStorageHash(value.Hash) || !validStorageHash(value.BindingDigest) || !validStorageHash(value.ActorDigest) ||
		!validOrganiserAction(string(value.Action)) || value.ExpectedVersion < 1 ||
		value.IssuedAt.Location() != time.UTC || value.ExpiresAt.Location() != time.UTC || value.PrivatePayloadExpiresAt.Location() != time.UTC || value.ReplayExpiresAt.Location() != time.UTC ||
		!value.ExpiresAt.After(value.IssuedAt) || value.ExpiresAt.Sub(value.IssuedAt) > organiserHandleLifetime ||
		value.PrivatePayloadExpiresAt.Before(value.ExpiresAt) || value.PrivatePayloadExpiresAt.Sub(value.IssuedAt) > organiserPrivateRetention ||
		value.ReplayExpiresAt.Before(value.PrivatePayloadExpiresAt) || value.ReplayExpiresAt.Sub(value.IssuedAt) > organiserReceiptReplayWindow {
		return false
	}
	if value.CommandDigest == "" {
		if value.RedemptionGeneration != 0 || !value.RedeemedAt.IsZero() || !value.LeaseIssuedAt.IsZero() || !value.LeaseUntil.IsZero() || value.Outcome != nil {
			return false
		}
	} else if !validStorageHash(value.CommandDigest) || value.RedemptionGeneration < 1 || value.RedeemedAt.Location() != time.UTC || value.RedeemedAt.Before(value.IssuedAt) || !value.ExpiresAt.After(value.RedeemedAt) || (!value.LeaseIssuedAt.IsZero() && value.LeaseIssuedAt.Location() != time.UTC) || (!value.LeaseUntil.IsZero() && value.LeaseUntil.Location() != time.UTC) {
		return false
	}
	if value.Outcome != nil && !validOrganiserOutcome(value.Action, value.ExpectedVersion, *value.Outcome) {
		return false
	}
	if value.CommandDigest != "" {
		if value.Outcome != nil {
			if !value.LeaseIssuedAt.IsZero() || !value.LeaseUntil.IsZero() {
				return false
			}
		} else if value.LeaseIssuedAt.IsZero() || value.LeaseUntil.IsZero() || value.LeaseIssuedAt.Before(value.RedeemedAt) || !value.LeaseUntil.After(value.LeaseIssuedAt) || value.LeaseUntil.Sub(value.LeaseIssuedAt) > organiserLease {
			return false
		}
	}
	if value.Selection == nil {
		return value.Outcome != nil && !value.CompactedAt.IsZero() && value.CompactedAt.Location() == time.UTC &&
			!value.CompactedAt.Before(value.PrivatePayloadExpiresAt) && value.ReplayExpiresAt.After(value.CompactedAt) &&
			value.SeriesSpace == "" && value.EditionID == "" && value.Deployment == ""
	}
	return value.CompactedAt.IsZero() && value.SeriesSpace != "" && value.EditionID != "" && validOrganiserInternalRef(value.Deployment, 128) &&
		value.Selection.Action == value.Action && value.Selection.CompetitionVersion == value.ExpectedVersion && validPrivateSelection(*value.Selection)
}

func validOrganiserOutcome(action api4competios.OrganiserOperationAction, expectedVersion int64, outcome api4competios.OrganiserOperationDTO) bool {
	return outcome.Action == string(action) && outcome.CompetitionVersion >= expectedVersion
}

// ValidateOrganiserOperationRecord is shared by concrete persistence adapters.
// It intentionally returns only a boolean so corrupt private payload detail is
// never reflected across a transport boundary.
func ValidateOrganiserOperationRecord(value OrganiserOperationRecord) bool {
	return validOrganiserOperationRecord(value)
}
func hashOrganiserHandle(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func digestActor(key []byte, actor string) string {
	return digestOrganiserCommand(key, "actor\x00"+actor)
}
func digestOrganiserCommand(key []byte, value string) string {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte("competios:organiser-operations:v1\x00" + value))
	return hex.EncodeToString(h.Sum(nil))
}
func digestOperationBinding(key []byte, deployment string, op OrganiserOperationContext) string {
	return digestOrganiserCommand(key, "binding\x00"+deployment+"\x00"+string(op.SeriesSpace)+"\x00"+string(op.EditionID)+"\x00"+digestActor(key, op.ActorSubject))
}
func operationCommandID(key []byte, deployment, actor string, value OrganiserOperationSelection, idempotencyKey string) string {
	return "ops-" + digestOrganiserCommand(key, deployment+"\x00"+digestActor(key, actor)+"\x00"+value.Key+"\x00"+value.StateDigest+"\x00"+idempotencyKey)[:48]
}

// MemoryOrganiserOperationHandleRepository is the strict conformance fixture.
// Production wiring must provide a repository with identical atomic semantics.
type MemoryOrganiserOperationHandleRepository struct {
	mu      sync.Mutex
	records map[string]OrganiserOperationRecord
}

func (r *MemoryOrganiserOperationHandleRepository) CreateOrganiserOperation(_ context.Context, value OrganiserOperationRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validOrganiserOperationRecord(value) {
		return errOrganiserOperation
	}
	if r.records == nil {
		r.records = map[string]OrganiserOperationRecord{}
	}
	if _, ok := r.records[value.Hash]; ok {
		return api4competios.ErrConflict
	}
	r.records[value.Hash] = cloneStoredOrganiserOperation(value)
	return nil
}
func (r *MemoryOrganiserOperationHandleRepository) GetOrganiserOperation(_ context.Context, hash string) (OrganiserOperationRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.records[hash]
	if !ok {
		return OrganiserOperationRecord{}, errOrganiserOperation
	}
	return cloneStoredOrganiserOperation(value), nil
}
func (r *MemoryOrganiserOperationHandleRepository) ReserveOrganiserOperation(_ context.Context, hash, commandDigest string, observed, lease time.Time) (OrganiserOperationRecord, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.records[hash]
	if !ok || !validStorageHash(commandDigest) || observed.IsZero() || !lease.After(observed) || lease.Sub(observed) > organiserLease || !value.ReplayExpiresAt.After(observed) ||
		(value.Outcome == nil && !value.PrivatePayloadExpiresAt.After(observed)) {
		return OrganiserOperationRecord{}, false, errOrganiserOperation
	}
	if value.CommandDigest == "" {
		if !value.ExpiresAt.After(observed) {
			return OrganiserOperationRecord{}, false, errOrganiserOperation
		}
		value.CommandDigest = commandDigest
		value.RedeemedAt = observed.UTC()
	} else if value.CommandDigest != commandDigest {
		return OrganiserOperationRecord{}, false, api4competios.ErrConflict
	}
	if value.Outcome != nil {
		return cloneStoredOrganiserOperation(value), false, nil
	}
	if value.Selection == nil || value.RedeemedAt.IsZero() || !value.ExpiresAt.After(value.RedeemedAt) {
		return OrganiserOperationRecord{}, false, errOrganiserOperation
	}
	if value.LeaseUntil.After(observed) {
		return cloneStoredOrganiserOperation(value), false, nil
	}
	value.RedemptionGeneration++
	value.LeaseIssuedAt = observed.UTC()
	value.LeaseUntil = lease.UTC()
	r.records[hash] = cloneStoredOrganiserOperation(value)
	return cloneStoredOrganiserOperation(value), true, nil
}
func (r *MemoryOrganiserOperationHandleRepository) CompleteOrganiserOperation(_ context.Context, hash, commandDigest string, generation int64, outcome api4competios.OrganiserOperationDTO, observed time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.records[hash]
	if !ok || value.RedeemedAt.IsZero() || !value.ExpiresAt.After(value.RedeemedAt) || !value.ReplayExpiresAt.After(observed) ||
		!validOrganiserOutcome(value.Action, value.ExpectedVersion, outcome) {
		return errOrganiserOperation
	}
	if value.CommandDigest != commandDigest || generation < 1 || value.RedemptionGeneration != generation {
		return api4competios.ErrConflict
	}
	if value.Outcome != nil {
		if *value.Outcome != outcome {
			return api4competios.ErrConflict
		}
		return nil
	}
	value.Outcome = &outcome
	value.LeaseIssuedAt = time.Time{}
	value.LeaseUntil = time.Time{}
	r.records[hash] = value
	return nil
}

func (r *MemoryOrganiserOperationHandleRepository) CompactOrganiserOperations(_ context.Context, observed time.Time, limit int) (OrganiserOperationCompactionOutcome, error) {
	if observed.IsZero() || limit < 1 || limit > maxOrganiserCompactionBatch {
		return OrganiserOperationCompactionOutcome{}, errOrganiserOperation
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := make([]string, 0, len(r.records))
	for key := range r.records {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := OrganiserOperationCompactionOutcome{}
	for _, key := range keys {
		value := r.records[key]
		if value.LeaseUntil.After(observed) {
			continue
		}
		dueDelete := !value.ReplayExpiresAt.After(observed) || (value.Outcome == nil && !value.PrivatePayloadExpiresAt.After(observed))
		dueCompact := value.Outcome != nil && value.Selection != nil && !value.PrivatePayloadExpiresAt.After(observed)
		if !dueDelete && !dueCompact {
			continue
		}
		if result.Processed == limit {
			result.More = true
			break
		}
		if dueDelete {
			delete(r.records, key)
		} else {
			value.Selection = nil
			value.SeriesSpace, value.EditionID, value.Deployment = "", "", ""
			value.CompactedAt = observed.UTC()
			r.records[key] = cloneStoredOrganiserOperation(value)
		}
		result.Processed++
	}
	return result, nil
}
func cloneStoredOrganiserOperation(value OrganiserOperationRecord) OrganiserOperationRecord {
	if value.Selection != nil {
		selection := clonePrivateSelection(*value.Selection)
		value.Selection = &selection
	}
	if value.Outcome != nil {
		clone := *value.Outcome
		value.Outcome = &clone
	}
	return value
}

// DefaultOrganiserRandom is provided for production composition without
// allowing a factory to silently use process-local pseudo-randomness.
func DefaultOrganiserRandom(value []byte) error { _, err := rand.Read(value); return err }

var _ OrganiserOperations = (*productionOrganiserOperations)(nil)

// OfflineTournamentPort resolves the competition ID for an offline organiser
// mutation after verifying authority.  The implementation is Competios-owned;
// hosts cannot substitute authority or bypass the edition → competition join.
type OfflineTournamentPort interface {
	ResolveOfflineCompetition(context.Context, OrganiserOperationContext) (competios.CompetitionID, error)
}

// OfflineTournamentPortConfig bundles the two trust sources required by the
// offline port production implementation.
type OfflineTournamentPortConfig struct {
	Authority OrganiserOperationAuthority
	Editions  series.EditionSlugIdentityRepository
}

type productionOfflineTournamentPort struct {
	authority OrganiserOperationAuthority
	editions  series.EditionSlugIdentityRepository
}

// NewOfflineTournamentPort returns the production OfflineTournamentPort.
// All dependencies must be non-nil; the factory fails closed.
func NewOfflineTournamentPort(config OfflineTournamentPortConfig) (OfflineTournamentPort, error) {
	if config.Authority == nil || config.Editions == nil {
		return nil, errOrganiserOperation
	}
	return &productionOfflineTournamentPort{authority: config.Authority, editions: config.Editions}, nil
}

func (p *productionOfflineTournamentPort) ResolveOfflineCompetition(ctx context.Context, op OrganiserOperationContext) (competios.CompetitionID, error) {
	if op.ActorSubject == "" || op.SeriesSpace == "" || op.EditionID == "" {
		return "", errOrganiserOperation
	}
	if err := p.authority.AuthorizeOrganiserOperation(ctx, op.SeriesSpace, op.ActorSubject); err != nil {
		return "", api4competios.ErrForbidden
	}
	edition, err := p.editions.GetEdition(ctx, op.SeriesSpace, op.EditionID)
	if err != nil || edition.SpaceID != op.SeriesSpace || edition.ID != op.EditionID || edition.Target == nil || series.ValidatePersistedEdition(edition) != nil {
		return "", errOrganiserOperation
	}
	return edition.Target.CompetitionID, nil
}

var _ OfflineTournamentPort = (*productionOfflineTournamentPort)(nil)
