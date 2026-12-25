package competios

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const chessRaidersContractGameID contract4competios.GameID = "chess-raiders"

// DraftApplicationService is the authenticated, free-only Milestone 1
// application adapter. It depends only on trusted ports and the aggregate
// repositories; surface adapters import contract4competios instead.
type DraftApplicationService struct {
	drafts               DraftRepository
	multiDrafts          MultiDraftRepository
	provisionalDrafts    ProvisionalDraftRepository
	rulesetPins          DraftRulesetPinReader
	results              DraftCommandResultReader
	competitions         Repository
	authority            DraftAuthority
	provisionalAuthority ProvisionalDraftAuthority
	claimSourceAuthority DraftClaimSourceAuthority
	rulesets             DraftRulesetProvider
	clock                DraftClock
}

func NewDraftApplicationService(
	drafts DraftRepository,
	competitions Repository,
	authority DraftAuthority,
	rulesets DraftRulesetProvider,
	clock DraftClock,
) (*DraftApplicationService, error) {
	if drafts == nil || competitions == nil || authority == nil || rulesets == nil {
		return nil, ErrPortNotConfigured
	}
	if clock == nil {
		clock = time.Now
	}
	multiDrafts, _ := drafts.(MultiDraftRepository)
	provisionalDrafts, _ := drafts.(ProvisionalDraftRepository)
	provisionalAuthority, _ := authority.(ProvisionalDraftAuthority)
	claimSourceAuthority, _ := authority.(DraftClaimSourceAuthority)
	rulesetPins, _ := drafts.(DraftRulesetPinReader)
	results, _ := drafts.(DraftCommandResultReader)
	return &DraftApplicationService{
		drafts:               drafts,
		multiDrafts:          multiDrafts,
		provisionalDrafts:    provisionalDrafts,
		rulesetPins:          rulesetPins,
		results:              results,
		competitions:         competitions,
		authority:            authority,
		provisionalAuthority: provisionalAuthority,
		claimSourceAuthority: claimSourceAuthority,
		rulesets:             rulesets,
		clock:                clock,
	}, nil
}

var _ contract4competios.DraftApplication = (*DraftApplicationService)(nil)
var _ contract4competios.MultiDraftApplication = (*DraftApplicationService)(nil)
var _ contract4competios.ProvisionalDraftApplication = (*DraftApplicationService)(nil)

func (s *DraftApplicationService) GetCapabilities(
	ctx context.Context,
	request contract4competios.CapabilitiesRequest,
) (contract4competios.CapabilitiesProjection, error) {
	if _, err := s.resolveDraftOwner(ctx, request.Caller); err != nil {
		return contract4competios.CapabilitiesProjection{}, err
	}
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return contract4competios.CapabilitiesProjection{}, contract4competios.ErrNotFound
	}
	approved, err := s.approvedRuleset(ctx)
	if err != nil {
		return contract4competios.CapabilitiesProjection{}, err
	}
	defaults := contract4competios.DefaultChessRaidersDraftContent(contract4competios.RulesetVersion(approved.Version))
	format := milestoneOneFixedKnockoutCapability()
	byeCapable := contract4competios.ByeCapableKnockoutV1FormatCapability()
	return contract4competios.CapabilitiesProjection{
		Games: []contract4competios.GameCapability{{
			GameID:      chessRaidersContractGameID,
			DisplayName: "Chess Raiders",
			Rulesets:    []contract4competios.RulesetCapability{{RulesetVersion: contract4competios.RulesetVersion(approved.Version), DisplayName: approved.DisplayName}},
			FormatTemplateIDs: []contract4competios.FormatTemplateID{
				contract4competios.FormatTemplateFixedKnockout,
				contract4competios.FormatTemplateByeCapableKnockoutV1,
			},
			DefaultDraftContent: &defaults,
		}},
		Formats:       []contract4competios.FormatCapability{format, byeCapable},
		EconomicModes: contract4competios.FreeOnlyEconomicModeCapabilities(),
	}, nil
}

// approvedRuleset returns the ruleset of a new Draft.
func (s *DraftApplicationService) approvedRuleset(ctx context.Context) (ApprovedDraftRuleset, error) {
	approved, err := s.rulesets.ApprovedChessRaiders(ctx)
	if err == nil && strings.TrimSpace(approved.Version) == "" {
		err = ErrInvalidDraft
	}
	return approved, err
}

func (s *DraftApplicationService) StartOrResumeDraft(
	ctx context.Context,
	command contract4competios.StartOrResumeDraftCommand,
) (contract4competios.DraftOutcome, error) {
	owner, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID {
		return contract4competios.DraftOutcome{}, contract4competios.ErrInvalidTransition
	}
	if command.Metadata.CommandID == "" {
		return contract4competios.DraftOutcome{}, ErrInvalidDraftCommand
	}
	drafts := s.draftsOf(owner)
	return s.createDraft(ctx, draftCreation{
		owner: owner, action: DraftCreationActionStartOrResume,
		command: DraftOwnerStartOrResumeDraftCommand{
			CommandID: string(command.Metadata.CommandID),
			Principal: owner,
			GameID:    string(command.GameID),
			DraftID:   deterministicDraftID(owner, command.GameID, command.Metadata.CommandID),
		},
		create: drafts.start,
	})
}

func (s *DraftApplicationService) CreateAdditionalDraft(ctx context.Context, command contract4competios.CreateAdditionalDraftCommand) (contract4competios.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return contract4competios.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID || command.Metadata.CommandID == "" {
		return contract4competios.DraftOutcome{}, contract4competios.ErrInvalidTransition
	}
	owner := AuthenticatedDraftOwner(principal)
	return s.createDraft(ctx, draftCreation{
		owner: owner, action: DraftCreationActionAdditional,
		command: DraftOwnerStartOrResumeDraftCommand{
			CommandID: string(command.Metadata.CommandID),
			Principal: owner,
			GameID:    string(command.GameID),
			DraftID:   deterministicAdditionalDraftID(owner, command.GameID, command.Metadata.CommandID),
		},
		create: func(ctx context.Context, start DraftOwnerStartOrResumeDraftCommand, now time.Time) (StartOrResumeDraftOutcome, error) {
			return s.multiDrafts.CreateAdditionalDraft(ctx, CreateAdditionalDraftCommand{
				CommandID: start.CommandID, Principal: principal, GameID: start.GameID, RulesetVersion: start.RulesetVersion, DraftID: start.DraftID,
			}, now)
		},
	})
}

// draftCreation is a start or an additional creation, complete but for the
// ruleset that the Draft is pinned to.
type draftCreation struct {
	owner   DraftOwner
	action  DraftCreationAction
	command DraftOwnerStartOrResumeDraftCommand
	create  func(context.Context, DraftOwnerStartOrResumeDraftCommand, time.Time) (StartOrResumeDraftOutcome, error)
}

func (s *DraftApplicationService) createDraft(ctx context.Context, creation draftCreation) (contract4competios.DraftOutcome, error) {
	now := s.now()
	var err error
	if creation.command.RulesetVersion, err = s.creationRuleset(ctx, creation, now); err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	outcome, err := creation.create(ctx, creation.command, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, creation, outcome, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.DraftOutcome{Draft: draft, Replayed: outcome.Replayed}, nil
}

// creationRuleset returns the version that the creation is, or already was,
// pinned to. Historical answers come first and are pure reads: a durable replay
// must not list or lifecycle-project drafts before the repository command
// evaluates its own authority and expiry ordering.
func (s *DraftApplicationService) creationRuleset(ctx context.Context, creation draftCreation, now time.Time) (string, error) {
	drafts, command := s.draftsOf(creation.owner), creation.command
	pinned, err := drafts.rulesetPin(ctx, command.DraftID)
	if err != nil && !errors.Is(err, ErrDraftNotFound) {
		return "", err
	}
	// The receipt covers the important case where a normal start resumed an
	// existing primary, so its own candidate was never created and has no pin.
	receipt, err := drafts.creationReceipt(ctx, command.GameID, creation.action, command.CommandID)
	if err == nil {
		recorded, _, receiptErr := DraftCreationCommandFromReceipt(command.GameID, receipt)
		return cmp.Or(pinned, recorded.RulesetVersion), receiptErr
	}
	if !errors.Is(err, ErrDraftNotFound) {
		return "", err
	}
	if pinned != "" {
		return pinned, nil
	}
	// A new normal start resumes an active primary when one exists. An M1-only
	// repository falls through to the provider and lets its atomic command
	// canonicalise an existing primary: the legacy ListDrafts surface
	// lifecycle-projects expiry and is not a safe command preflight.
	if creation.action == DraftCreationActionStartOrResume && s.hasPrimarySlot(creation.owner) {
		primary, err := s.multiDrafts.GetPrimaryDraft(ctx, creation.owner.principal(), command.GameID, now)
		if err == nil {
			return primary.RulesetVersion, nil
		}
		if !errors.Is(err, ErrDraftNotFound) {
			return "", err
		}
	}
	approved, err := s.approvedRuleset(ctx)
	return approved.Version, err
}

func (s *DraftApplicationService) hasPrimarySlot(owner DraftOwner) bool {
	return s.multiDrafts != nil && owner.IsAuthenticated()
}

func (s *DraftApplicationService) MakePrimaryDraft(ctx context.Context, command contract4competios.MakePrimaryDraftCommand) (contract4competios.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return contract4competios.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	return s.changeDraft(ctx, AuthenticatedDraftOwner(principal), command.DraftID, command.Metadata, func(target DraftOwnerAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
		return s.multiDrafts.MakePrimaryDraft(ctx, MakePrimaryDraftCommand{
			CommandID: target.CommandID, Principal: principal, Target: target.Target, ExpectedAggregateVersion: target.ExpectedAggregateVersion,
		}, now)
	})
}

// changeDraft runs one command on an existing Draft and answers with the
// version that the command created, whatever happened to the Draft since.
func (s *DraftApplicationService) changeDraft(
	ctx context.Context,
	owner DraftOwner,
	draftID contract4competios.DraftID,
	metadata contract4competios.CommandMetadata,
	change func(DraftOwnerAbandonCommand, time.Time) (DraftMutationOutcome, error),
) (contract4competios.DraftOutcome, error) {
	result, replayed, err := s.changedDraft(ctx, owner, draftID, metadata, change)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	return contract4competios.DraftOutcome{Draft: projectDraftSnapshot(result.Snapshot), Replayed: replayed}, nil
}

// changedDraft runs change with the command ID, owner, target and version, which
// is all of an abandon command and part of every other one.
func (s *DraftApplicationService) changedDraft(
	ctx context.Context,
	owner DraftOwner,
	draftID contract4competios.DraftID,
	metadata contract4competios.CommandMetadata,
	change func(DraftOwnerAbandonCommand, time.Time) (DraftMutationOutcome, error),
) (DraftMutationResult, bool, error) {
	expected, err := parseOpaqueVersion(metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return DraftMutationResult{}, false, err
	}
	now := s.now()
	command := DraftOwnerAbandonCommand{CommandID: string(metadata.CommandID), Principal: owner, Target: DraftID(draftID), ExpectedAggregateVersion: expected}
	outcome, err := change(command, now)
	if err != nil {
		return DraftMutationResult{}, false, mapDraftApplicationError(err)
	}
	result, err := s.mutationResult(ctx, command, outcome, now)
	return result, outcome.Replayed, mapDraftApplicationError(err)
}

func (s *DraftApplicationService) GetDraft(
	ctx context.Context,
	request contract4competios.GetDraftRequest,
) (contract4competios.DraftProjection, error) {
	owner, err := s.resolveDraftOwner(ctx, request.Caller)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	draft, err := s.draftsOf(owner).get(ctx, DraftID(request.DraftID), s.now())
	if err != nil {
		return contract4competios.DraftProjection{}, mapDraftApplicationError(err)
	}
	return projectDraft(draft), nil
}

func (s *DraftApplicationService) ListDrafts(
	ctx context.Context,
	request contract4competios.ListDraftsRequest,
) (contract4competios.DraftListProjection, error) {
	owner, err := s.resolveDraftOwner(ctx, request.Caller)
	if err != nil {
		return contract4competios.DraftListProjection{}, err
	}
	// Chess Raiders is the only game that a Draft can be for.
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return contract4competios.DraftListProjection{}, contract4competios.ErrNotFound
	}
	now := s.now()
	drafts, err := s.draftsOf(owner).list(ctx, now)
	if err != nil {
		return contract4competios.DraftListProjection{}, mapDraftApplicationError(err)
	}
	primaryID, err := s.primaryDraftID(ctx, owner, drafts, now)
	if err != nil {
		return contract4competios.DraftListProjection{}, mapDraftApplicationError(err)
	}
	projection := contract4competios.DraftListProjection{
		PrimaryDraftID: contract4competios.DraftID(primaryID),
		Drafts:         make([]contract4competios.DraftProjection, 0, len(drafts)),
	}
	for _, draft := range drafts {
		item := projectDraft(draft)
		if owner.IsAuthenticated() && draft.State == DraftStateActive && draft.ID != primaryID {
			item.AvailableActions = append(item.AvailableActions, contract4competios.DraftActionMakePrimary)
		}
		projection.Drafts = append(projection.Drafts, item)
	}
	return projection, nil
}

// primaryDraftID returns the Draft that a normal start resumes, if any. Where
// there is no slot, it is the only active Draft.
func (s *DraftApplicationService) primaryDraftID(ctx context.Context, owner DraftOwner, owned []*Draft, now time.Time) (DraftID, error) {
	if s.hasPrimarySlot(owner) {
		primary, err := s.multiDrafts.GetPrimaryDraft(ctx, owner.principal(), string(chessRaidersContractGameID), now)
		if errors.Is(err, ErrDraftNotFound) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		// A primary that the list does not contain appeared after it was read.
		if !slices.ContainsFunc(owned, func(draft *Draft) bool { return draft.ID == primary.ID }) {
			return "", nil
		}
		return primary.ID, nil
	}
	var primaryID DraftID
	for _, draft := range owned {
		if draft.State != DraftStateActive {
			continue
		}
		if primaryID != "" {
			return "", ErrInvalidDraft
		}
		primaryID = draft.ID
	}
	return primaryID, nil
}

func (s *DraftApplicationService) UpdateDraft(
	ctx context.Context,
	command contract4competios.UpdateDraftCommand,
) (contract4competios.DraftOutcome, error) {
	owner, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	return s.changeDraft(ctx, owner, command.DraftID, command.Metadata, func(target DraftOwnerAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
		patch, err := translateDraftPatch(command.Patch)
		if err != nil {
			return DraftMutationOutcome{}, err
		}
		return s.draftsOf(owner).update(ctx, DraftOwnerUpdateCommand{
			CommandID: target.CommandID, Principal: owner, Target: target.Target,
			ExpectedAggregateVersion: target.ExpectedAggregateVersion, Patch: patch,
		}, now)
	})
}

func (s *DraftApplicationService) AbandonDraft(
	ctx context.Context,
	command contract4competios.AbandonDraftCommand,
) (contract4competios.DraftOutcome, error) {
	owner, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	return s.changeDraft(ctx, owner, command.DraftID, command.Metadata, func(target DraftOwnerAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
		return s.draftsOf(owner).abandon(ctx, target, now)
	})
}

func (s *DraftApplicationService) SubmitDraft(
	ctx context.Context,
	command contract4competios.SubmitDraftCommand,
) (contract4competios.SubmitDraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, err
	}
	return s.submitDraft(ctx, principal, command.DraftID, command.Metadata, func(target DraftOwnerAbandonCommand, now time.Time) (DraftSubmissionOutcome, error) {
		// This read is after authority resolution and before the atomic
		// repository submit. The provider call remains outside that transaction.
		draft, err := s.drafts.GetDraft(ctx, principal, target.Target, now)
		if err != nil {
			return DraftSubmissionOutcome{}, err
		}
		// A submitted draft may be an exact replay and must reach its receipt
		// during provider rotation or outage.
		if draft.State != DraftStateSubmitted {
			if err = s.revalidateRuleset(ctx, draft); err != nil {
				return DraftSubmissionOutcome{}, err
			}
		}
		return s.drafts.SubmitDraft(ctx, DraftSubmitCommand{
			CommandID: target.CommandID, Principal: principal, Target: target.Target, ExpectedAggregateVersion: target.ExpectedAggregateVersion,
		}, now)
	})
}

// revalidateRuleset checks the pin of an active Draft. Terminal lifecycle state
// is authoritative, because reads project an authorised expiry durably, and is
// returned before consulting the mutable ruleset provider.
func (s *DraftApplicationService) revalidateRuleset(ctx context.Context, draft *Draft) error {
	switch draft.State {
	case DraftStateActive:
		return s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion)
	case DraftStateExpired:
		return contract4competios.ErrDraftExpired
	default:
		return contract4competios.ErrInvalidTransition
	}
}

func (s *DraftApplicationService) ClaimAndSubmitDraft(
	ctx context.Context,
	command contract4competios.ClaimAndSubmitDraftCommand,
) (contract4competios.SubmitDraftOutcome, error) {
	if s.provisionalDrafts == nil || s.claimSourceAuthority == nil {
		return contract4competios.SubmitDraftOutcome{}, ErrPortNotConfigured
	}
	target, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, err
	}
	if command.DraftID == "" || command.Metadata.CommandID == "" {
		return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrNotFound
	}
	source, err := s.claimSourceAuthority.ResolveProvisionalDraftClaimSource(ctx, command.DraftID)
	if err != nil || ValidateDraftOwner(source) != nil || !source.IsProvisional() {
		return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrNotFound
	}
	return s.submitDraft(ctx, target, command.DraftID, command.Metadata, func(claim DraftOwnerAbandonCommand, now time.Time) (DraftSubmissionOutcome, error) {
		// An exact durable result proves that provider validation already won the
		// original commit. Replays therefore remain available during provider
		// rotation or outage, while a new claim revalidates its immutable pin.
		_, err := s.results.GetDraftMutationResult(ctx, target, claim.Target, claim.CommandID)
		if errors.Is(err, ErrDraftNotFound) {
			var draft *Draft
			if draft, err = s.draftsOf(source).get(ctx, claim.Target, now); err == nil {
				err = s.revalidateRuleset(ctx, draft)
			}
		}
		if err != nil {
			return DraftSubmissionOutcome{}, err
		}
		return s.provisionalDrafts.ClaimAndSubmitDraft(ctx, DraftClaimAndSubmitCommand{
			CommandID: claim.CommandID, Source: source, Target: claim.Principal, DraftID: claim.Target, ExpectedAggregateVersion: claim.ExpectedAggregateVersion,
		}, now)
	})
}

// submitDraft runs a submission and answers with the Draft and the Competition
// that it created, both as they were then.
func (s *DraftApplicationService) submitDraft(
	ctx context.Context,
	principal DraftPrincipal,
	draftID contract4competios.DraftID,
	metadata contract4competios.CommandMetadata,
	submit func(DraftOwnerAbandonCommand, time.Time) (DraftSubmissionOutcome, error),
) (contract4competios.SubmitDraftOutcome, error) {
	owner := AuthenticatedDraftOwner(principal)
	result, replayed, err := s.changedDraft(ctx, owner, draftID, metadata, func(command DraftOwnerAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
		submission, err := submit(command, now)
		submission.Draft.Replayed = submission.Replayed
		return submission.Draft, err
	})
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, err
	}
	if result.CompetitionSnapshot == nil || result.CompetitionSnapshot.OwnerSpaceID != owner.SpaceID {
		return contract4competios.SubmitDraftOutcome{}, ErrInvalidDraft
	}
	return contract4competios.SubmitDraftOutcome{
		Draft:       projectDraftSnapshot(result.Snapshot),
		Competition: projectCompetitionSnapshot(result.CompetitionSnapshot),
		Replayed:    replayed,
	}, nil
}

// projectStartOutcome and mutationResult prefer the durable semantic snapshot.
// Snapshot-less compatibility receipts are reconstructed from immutable draft
// history; they must never load and project a later aggregate state.
func (s *DraftApplicationService) projectStartOutcome(ctx context.Context, creation draftCreation, outcome StartOrResumeDraftOutcome, now time.Time) (contract4competios.DraftProjection, error) {
	drafts := s.draftsOf(creation.owner)
	if s.results == nil {
		draft, err := drafts.get(ctx, outcome.DraftID, now)
		if err != nil {
			return contract4competios.DraftProjection{}, err
		}
		snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, outcome)
		if err != nil {
			return contract4competios.DraftProjection{}, err
		}
		return projectDraftSnapshot(snapshot), nil
	}
	receipt, err := drafts.creationReceipt(ctx, creation.command.GameID, creation.action, creation.command.CommandID)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	if !sameStartOutcome(outcome, receipt.Receipt.Outcome) || receipt.Snapshot == nil {
		return contract4competios.DraftProjection{}, ErrInvalidDraft
	}
	return projectDraftSnapshot(receipt.Snapshot), nil
}

func (s *DraftApplicationService) mutationResult(ctx context.Context, command DraftOwnerAbandonCommand, outcome DraftMutationOutcome, now time.Time) (DraftMutationResult, error) {
	drafts := s.draftsOf(command.Principal)
	var result DraftMutationResult
	var err error
	if s.results != nil {
		result, err = drafts.mutationResult(ctx, command.Target, command.CommandID)
	} else {
		var draft *Draft
		if draft, err = drafts.get(ctx, command.Target, now); err == nil {
			result, err = NewDraftMutationResult(draft, command.CommandID)
		}
	}
	if err == nil && (!sameMutationOutcome(outcome, result.Outcome) || result.Snapshot == nil) {
		err = ErrInvalidDraft
	}
	if err != nil {
		return DraftMutationResult{}, err
	}
	return result, nil
}

// ownedDrafts is the store as one resolved owner sees it: the released
// authenticated methods and the additive provisional ones answer the same
// questions. A capability that the store does not have knows no history.
type ownedDrafts interface {
	start(context.Context, DraftOwnerStartOrResumeDraftCommand, time.Time) (StartOrResumeDraftOutcome, error)
	get(context.Context, DraftID, time.Time) (*Draft, error)
	list(context.Context, time.Time) ([]*Draft, error)
	update(context.Context, DraftOwnerUpdateCommand, time.Time) (DraftMutationOutcome, error)
	abandon(context.Context, DraftOwnerAbandonCommand, time.Time) (DraftMutationOutcome, error)
	rulesetPin(context.Context, DraftID) (string, error)
	creationReceipt(context.Context, string, DraftCreationAction, string) (DraftCreationReceipt, error)
	mutationResult(context.Context, DraftID, string) (DraftMutationResult, error)
}

func (s *DraftApplicationService) draftsOf(owner DraftOwner) ownedDrafts {
	if owner.IsProvisional() {
		return provisionalOwnedDrafts{s.provisionalDrafts, owner}
	}
	return authenticatedOwnedDrafts{s, owner.principal()}
}

// principal returns the released identity of an authenticated owner. A store
// refuses that of any other.
func (p DraftOwner) principal() DraftPrincipal {
	principal, _ := p.AuthenticatedPrincipal()
	return principal
}

type authenticatedOwnedDrafts struct {
	service   *DraftApplicationService
	principal DraftPrincipal
}

func (d authenticatedOwnedDrafts) start(ctx context.Context, command DraftOwnerStartOrResumeDraftCommand, now time.Time) (StartOrResumeDraftOutcome, error) {
	return d.service.drafts.StartOrResumeDraft(ctx, StartOrResumeDraftCommand{
		CommandID: command.CommandID, Principal: d.principal, GameID: command.GameID, RulesetVersion: command.RulesetVersion, DraftID: command.DraftID,
	}, now)
}

func (d authenticatedOwnedDrafts) get(ctx context.Context, id DraftID, now time.Time) (*Draft, error) {
	return d.service.drafts.GetDraft(ctx, d.principal, id, now)
}

func (d authenticatedOwnedDrafts) list(ctx context.Context, now time.Time) ([]*Draft, error) {
	return d.service.drafts.ListDrafts(ctx, d.principal, now)
}

func (d authenticatedOwnedDrafts) update(ctx context.Context, command DraftOwnerUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	return d.service.drafts.UpdateDraft(ctx, DraftUpdateCommand{
		CommandID: command.CommandID, Principal: d.principal, Target: command.Target,
		ExpectedAggregateVersion: command.ExpectedAggregateVersion, Patch: command.Patch,
	}, now)
}

func (d authenticatedOwnedDrafts) abandon(ctx context.Context, command DraftOwnerAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
	return d.service.drafts.AbandonDraft(ctx, DraftAbandonCommand{
		CommandID: command.CommandID, Principal: d.principal, Target: command.Target, ExpectedAggregateVersion: command.ExpectedAggregateVersion,
	}, now)
}

func (d authenticatedOwnedDrafts) rulesetPin(ctx context.Context, id DraftID) (string, error) {
	if d.service.rulesetPins == nil {
		return "", ErrDraftNotFound
	}
	return d.service.rulesetPins.GetDraftRulesetPin(ctx, d.principal, id)
}

func (d authenticatedOwnedDrafts) creationReceipt(ctx context.Context, gameID string, action DraftCreationAction, commandID string) (DraftCreationReceipt, error) {
	if d.service.results == nil {
		return DraftCreationReceipt{}, ErrDraftNotFound
	}
	return d.service.results.GetDraftCreationReceipt(ctx, d.principal, gameID, action, commandID)
}

func (d authenticatedOwnedDrafts) mutationResult(ctx context.Context, id DraftID, commandID string) (DraftMutationResult, error) {
	return d.service.results.GetDraftMutationResult(ctx, d.principal, id, commandID)
}

type provisionalOwnedDrafts struct {
	drafts ProvisionalDraftRepository
	owner  DraftOwner
}

func (d provisionalOwnedDrafts) start(ctx context.Context, command DraftOwnerStartOrResumeDraftCommand, now time.Time) (StartOrResumeDraftOutcome, error) {
	return d.drafts.StartOrResumeProvisionalDraft(ctx, command, now)
}

func (d provisionalOwnedDrafts) get(ctx context.Context, id DraftID, now time.Time) (*Draft, error) {
	return d.drafts.GetProvisionalDraft(ctx, d.owner, id, now)
}

func (d provisionalOwnedDrafts) list(ctx context.Context, now time.Time) ([]*Draft, error) {
	return d.drafts.ListProvisionalDrafts(ctx, d.owner, now)
}

func (d provisionalOwnedDrafts) update(ctx context.Context, command DraftOwnerUpdateCommand, now time.Time) (DraftMutationOutcome, error) {
	return d.drafts.UpdateProvisionalDraft(ctx, command, now)
}

func (d provisionalOwnedDrafts) abandon(ctx context.Context, command DraftOwnerAbandonCommand, now time.Time) (DraftMutationOutcome, error) {
	return d.drafts.AbandonProvisionalDraft(ctx, command, now)
}

func (d provisionalOwnedDrafts) rulesetPin(ctx context.Context, id DraftID) (string, error) {
	return d.drafts.GetProvisionalDraftRulesetPin(ctx, d.owner, id)
}

func (d provisionalOwnedDrafts) creationReceipt(ctx context.Context, gameID string, action DraftCreationAction, commandID string) (DraftCreationReceipt, error) {
	return d.drafts.GetProvisionalDraftCreationReceipt(ctx, d.owner, gameID, action, commandID)
}

func (d provisionalOwnedDrafts) mutationResult(ctx context.Context, id DraftID, commandID string) (DraftMutationResult, error) {
	return d.drafts.GetProvisionalDraftMutationResult(ctx, d.owner, id, commandID)
}

func (s *DraftApplicationService) resolveAuthenticated(ctx context.Context, caller contract4competios.CallerContext) (DraftPrincipal, error) {
	principal, err := s.authority.ResolveDraftPrincipal(ctx, caller)
	if err != nil || caller.Principal.Kind != contract4competios.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		ValidateDraftPrincipal(principal) != nil {
		return DraftPrincipal{}, contract4competios.ErrNotFound
	}
	return principal, nil
}

func (s *DraftApplicationService) resolveDraftOwner(ctx context.Context, caller contract4competios.CallerContext) (DraftOwner, error) {
	if caller.Principal.Kind == contract4competios.PrincipalAuthenticated {
		principal, err := s.resolveAuthenticated(ctx, caller)
		if err != nil {
			return DraftOwner{}, err
		}
		return AuthenticatedDraftOwner(principal), nil
	}
	if caller.Principal.Kind != contract4competios.PrincipalProvisional ||
		s.provisionalDrafts == nil || s.provisionalAuthority == nil {
		// Preserve the M1 authority-before-repository fence for unsupported and
		// anonymous callers without treating the authenticated resolver's
		// output as provisional authority.
		_, _ = s.authority.ResolveDraftPrincipal(ctx, caller)
		return DraftOwner{}, contract4competios.ErrNotFound
	}
	if caller.Principal.Provisional == nil ||
		caller.Principal.Provisional.BotProfileID == "" ||
		caller.Principal.Provisional.TelegramUserRef == "" {
		return DraftOwner{}, contract4competios.ErrNotFound
	}
	principal, err := s.provisionalAuthority.ResolveProvisionalDraftPrincipal(ctx, caller)
	// The Space must be the one that the caller named. An owner without one
	// has a context instead, as ValidateDraftOwner checks.
	if err != nil || ValidateDraftOwner(principal) != nil || !principal.IsProvisional() || principal.SpaceID != SpaceID(caller.SpaceID) {
		return DraftOwner{}, contract4competios.ErrNotFound
	}
	return canonicalDraftPrincipal(principal), nil
}

func (s *DraftApplicationService) now() time.Time { return s.clock().UTC() }

func deterministicDraftID(principal DraftOwner, gameID contract4competios.GameID, commandID contract4competios.CommandID) DraftID {
	// The candidate contains only resolved trusted context and the durable start
	// command. A repository's primary-slot operation still decides whether an
	// existing active draft wins a concurrent normal start.
	namespace := "competios:draft-start:v1\x00"
	context := string(principal.SpaceID)
	if principal.IsProvisional() {
		namespace = "competios:draft-start:v2:provisional\x00"
		context += "\x00" + principal.ContextRef
	}
	sum := sha256.Sum256([]byte(namespace + principal.Subject + "\x00" + context + "\x00" + string(gameID) + "\x00" + string(commandID)))
	return DraftID("draft-" + fmt.Sprintf("%x", sum[:]))
}

func deterministicAdditionalDraftID(principal DraftOwner, gameID contract4competios.GameID, commandID contract4competios.CommandID) DraftID {
	sum := sha256.Sum256([]byte("competios:draft-additional:v1\x00" + principal.Subject + "\x00" + string(principal.SpaceID) + "\x00" + string(gameID) + "\x00" + string(commandID)))
	return DraftID("draft-" + fmt.Sprintf("%x", sum[:]))
}

func parseOpaqueVersion(value contract4competios.AggregateVersion, prefix byte) (int64, error) {
	encoded := string(value)
	if len(encoded) < 2 || encoded[0] != prefix {
		return 0, ErrInvalidDraftCommand
	}
	parsed, err := strconv.ParseInt(encoded[1:], 10, 64)
	if err != nil || parsed < 1 || encoded != string(prefix)+strconv.FormatInt(parsed, 10) {
		return 0, ErrInvalidDraftCommand
	}
	return parsed, nil
}

func opaqueAggregateVersion(version int64) contract4competios.AggregateVersion {
	return contract4competios.AggregateVersion(fmt.Sprintf("v%d", version))
}

func opaqueContentRevision(revision int64) contract4competios.ContentRevision {
	return contract4competios.ContentRevision(fmt.Sprintf("r%d", revision))
}

// milestoneOneFixedKnockoutCapability projects the generic contract helper
// onto the only format control this delivery slice can edit. Later slices may
// advertise further helper options, but clients must not infer them now.
func milestoneOneFixedKnockoutCapability() contract4competios.FormatCapability {
	capability := contract4competios.FixedKnockoutFormatCapability()
	capability.CapacityOptions = slices.DeleteFunc(slices.Clone(capability.CapacityOptions), func(option contract4competios.FormatCapacityOption) bool {
		return option.Rounds != 2 || option.Capacity != 4
	})
	return capability
}

func translateDraftPatch(patch contract4competios.DraftPatch) (DraftPatch, error) {
	if patch.GameID != nil || patch.RulesetVersion != nil || patch.ParticipantKind != nil || patch.Format != nil ||
		patch.SeedingPolicy != nil || patch.SchedulingPolicy != nil || patch.EconomicMode != nil ||
		patch.Title == nil && patch.Visibility == nil && patch.EnrolmentPolicy == nil {
		return DraftPatch{}, contract4competios.ErrInvalidTransition
	}
	visibility, visibilityErr := fromContract(visibilitiesInContract, patch.Visibility)
	policy, policyErr := fromContract(enrolmentPoliciesInContract, patch.EnrolmentPolicy)
	if err := cmp.Or(visibilityErr, policyErr); err != nil {
		return DraftPatch{}, err
	}
	return DraftPatch{Title: patch.Title, Visibility: visibility, EnrollmentPolicy: policy}, nil
}

func projectDraft(draft *Draft) contract4competios.DraftProjection {
	return projectDraftSnapshot(draft.outcomeSnapshot())
}

func projectDraftSnapshot(snapshot *DraftOutcomeSnapshot) contract4competios.DraftProjection {
	capacity, _ := snapshot.Content.Format.RequiredEntries()
	projection := contract4competios.DraftProjection{
		DraftID:          contract4competios.DraftID(snapshot.DraftID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.ContentRevision),
		State:            draftStatesInContract[snapshot.State],
		OwnerKind:        contract4competios.PrincipalProvisional,
		Content:          projectDraftContent(snapshot),
		Capacity:         uint16(capacity),
		CreatedAt:        snapshot.CreatedAt,
		UpdatedAt:        snapshot.LastMutation,
		ExpiresAt:        snapshot.ExpiresAt,

		SubmittedCompetitionID: contract4competios.CompetitionID(snapshot.CompetitionID),
	}
	active := snapshot.State == DraftStateActive
	if active {
		projection.AvailableActions = []contract4competios.DraftAction{contract4competios.DraftActionEdit, contract4competios.DraftActionAbandon}
	}
	// Only an application account owns a Space and can submit to it.
	if normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerAuthenticated {
		projection.OwnerKind = contract4competios.PrincipalAuthenticated
		projection.OwningSpaceID = contract4competios.SpaceID(snapshot.OwnerSpaceID)
		if active {
			projection.AvailableActions = slices.Insert(projection.AvailableActions, 1, contract4competios.DraftActionSubmit)
		}
	}
	return projection
}

func projectDraftContent(snapshot *DraftOutcomeSnapshot) contract4competios.DraftContent {
	content := snapshot.Content
	return contract4competios.DraftContent{
		Title:            content.Title,
		GameID:           contract4competios.GameID(snapshot.GameID),
		RulesetVersion:   contract4competios.RulesetVersion(snapshot.RulesetVersion),
		ParticipantKind:  participantKindToContract(content.ParticipantKind),
		Visibility:       visibilitiesInContract[content.Visibility],
		EnrolmentPolicy:  enrolmentPoliciesInContract[content.EnrollmentPolicy],
		Format:           formatToContract(content.Format),
		SeedingPolicy:    contract4competios.SeedingRandom,
		SchedulingPolicy: contract4competios.SchedulingAfterDraw,
		EconomicMode:     contract4competios.EconomicModeFree,
	}
}

func projectCompetitionSnapshot(snapshot *CompetitionOutcomeSnapshot) contract4competios.CompetitionProjection {
	capacity, _ := snapshot.Format.RequiredEntries()
	return contract4competios.CompetitionProjection{
		CompetitionID:    contract4competios.CompetitionID(snapshot.CompetitionID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.AggregateVersion),
		State:            competitionStatesInContract[snapshot.State],
		Title:            snapshot.Title,
		GameID:           contract4competios.GameID(snapshot.GameID),
		RulesetVersion:   contract4competios.RulesetVersion(snapshot.RulesetVersion),
		ParticipantKind:  participantKindToContract(snapshot.ParticipantKind),
		Visibility:       visibilitiesInContract[snapshot.Visibility],
		EnrolmentPolicy:  enrolmentPoliciesInContract[snapshot.EnrollmentPolicy],
		Format:           formatToContract(snapshot.Format),
		Capacity:         uint16(capacity),
		EnrolledCount:    uint16(snapshot.EnrolledCount),
		WaitlistedCount:  uint16(snapshot.WaitlistedCount),
		EnrolmentLocked:  snapshot.State != CompetitionStatusEnrolling,
	}
}

// The domain vocabulary as the contract spells it. A value that is not listed
// has no public name.
var (
	draftStatesInContract = map[DraftState]contract4competios.DraftState{
		DraftStateActive:    contract4competios.DraftActive,
		DraftStateSubmitted: contract4competios.DraftSubmitted,
		DraftStateAbandoned: contract4competios.DraftAbandoned,
		DraftStateExpired:   contract4competios.DraftExpired,
	}
	visibilitiesInContract = map[Visibility]contract4competios.Visibility{
		VisibilityPublic:   contract4competios.VisibilityPublic,
		VisibilityUnlisted: contract4competios.VisibilityUnlisted,
	}
	enrolmentPoliciesInContract = map[EnrollmentPolicy]contract4competios.EnrolmentPolicy{
		EnrollmentPolicyOpen:             contract4competios.EnrolmentOpen,
		EnrollmentPolicyApprovalRequired: contract4competios.EnrolmentApprovalRequired,
		EnrollmentPolicyInviteOnly:       contract4competios.EnrolmentInviteOnly,
	}
	competitionStatesInContract = map[CompetitionStatus]contract4competios.CompetitionState{
		CompetitionStatusEnrolling: contract4competios.CompetitionEnrolling,
		CompetitionStatusLocked:    contract4competios.CompetitionLocked,
		CompetitionStatusActive:    contract4competios.CompetitionInProgress,
		CompetitionStatusCompleted: contract4competios.CompetitionCompleted,
		CompetitionStatusCancelled: contract4competios.CompetitionCancelled,
	}
)

// fromContract finds the domain value of an optional contract value.
func fromContract[D, C comparable](vocabulary map[D]C, value *C) (*D, error) {
	if value == nil {
		return nil, nil
	}
	for domain, contract := range vocabulary {
		if contract == *value {
			return &domain, nil
		}
	}
	return nil, contract4competios.ErrInvalidTransition
}

func participantKindToContract(kind ParticipantKind) contract4competios.ParticipantKind {
	switch kind {
	case ParticipantKindTeam:
		return contract4competios.ParticipantTeam
	case ParticipantKindPair:
		return contract4competios.ParticipantPair
	default:
		// provider-entity does not have a current contract mapping;
		// return individual as the closest safe fallback
		return contract4competios.ParticipantIndividual
	}
}

func formatToContract(format Format) contract4competios.FormatSelection {
	switch format.Kind {
	case FormatKindPreferans9:
		return contract4competios.FormatSelection{TemplateID: contract4competios.FormatTemplatePreferans9}
	case FormatKindByeCapableKnockoutV1:
		return contract4competios.FormatSelection{TemplateID: contract4competios.FormatTemplateByeCapableKnockoutV1, Parameters: contract4competios.FormatParameters{Rounds: uint8(format.KnockoutRounds)}}
	default:
		return contract4competios.FormatSelection{TemplateID: contract4competios.FormatTemplateFixedKnockout, Parameters: contract4competios.FormatParameters{Rounds: uint8(format.KnockoutRounds)}}
	}
}

func mapDraftApplicationError(err error) error {
	// Application entrypoints call this only after resolving current authority.
	// Therefore a typed stale error may reveal the current opaque version here;
	// callers that fail authority receive ErrNotFound before this mapper runs.
	var staleVersion *DraftStaleVersionError
	if errors.As(err, &staleVersion) {
		return &contract4competios.StaleVersionError{
			CurrentAggregateVersion: opaqueAggregateVersion(staleVersion.CurrentVersion()),
		}
	}
	switch {
	case errors.Is(err, ErrDraftNotFound), errors.Is(err, ErrDraftUnauthorized):
		return contract4competios.ErrNotFound
	case errors.Is(err, ErrCommandConflict):
		return contract4competios.ErrCommandConflict
	case errors.Is(err, ErrDraftExpired):
		return contract4competios.ErrDraftExpired
	case errors.Is(err, ErrDraftClosed):
		return contract4competios.ErrInvalidTransition
	default:
		return err
	}
}
