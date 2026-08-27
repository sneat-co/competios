package competios

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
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
	var multiDrafts MultiDraftRepository
	if capable, ok := drafts.(MultiDraftRepository); ok {
		multiDrafts = capable
	}
	var provisionalDrafts ProvisionalDraftRepository
	if capable, ok := drafts.(ProvisionalDraftRepository); ok {
		provisionalDrafts = capable
	}
	var provisionalAuthority ProvisionalDraftAuthority
	if capable, ok := authority.(ProvisionalDraftAuthority); ok {
		provisionalAuthority = capable
	}
	var claimSourceAuthority DraftClaimSourceAuthority
	if capable, ok := authority.(DraftClaimSourceAuthority); ok {
		claimSourceAuthority = capable
	}
	var rulesetPins DraftRulesetPinReader
	if capable, ok := drafts.(DraftRulesetPinReader); ok {
		rulesetPins = capable
	}
	var results DraftCommandResultReader
	if capable, ok := drafts.(DraftCommandResultReader); ok {
		results = capable
	}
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
	approved, err := s.rulesets.ApprovedChessRaiders(ctx)
	if err != nil {
		return contract4competios.CapabilitiesProjection{}, err
	}
	if strings.TrimSpace(approved.Version) == "" {
		return contract4competios.CapabilitiesProjection{}, ErrInvalidDraft
	}
	defaults := contract4competios.DefaultChessRaidersDraftContent(contract4competios.RulesetVersion(approved.Version))
	format, err := milestoneOneFixedKnockoutCapability()
	if err != nil {
		return contract4competios.CapabilitiesProjection{}, err
	}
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

func (s *DraftApplicationService) StartOrResumeDraft(
	ctx context.Context,
	command contract4competios.StartOrResumeDraftCommand,
) (contract4competios.DraftOutcome, error) {
	principal, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID {
		return contract4competios.DraftOutcome{}, contract4competios.ErrInvalidTransition
	}
	if command.Metadata.CommandID == "" {
		return contract4competios.DraftOutcome{}, ErrInvalidDraftCommand
	}
	now := s.now()
	candidateID := deterministicDraftID(principal, command.GameID, command.Metadata.CommandID)
	rulesetVersion := ""
	// A command-keyed result lookup is a pure historical read. It covers the
	// important case where a normal-start command resumed an existing primary,
	// so its deterministic candidate was never created and cannot supply a pin.
	if s.results != nil {
		receipt, receiptErr := s.getDraftCreationReceipt(
			ctx,
			principal,
			string(command.GameID),
			DraftCreationActionStartOrResume,
			string(command.Metadata.CommandID),
		)
		if receiptErr == nil {
			canonical, _, canonicalErr := DraftCreationCommandFromReceipt(string(command.GameID), receipt)
			if canonicalErr != nil {
				return contract4competios.DraftOutcome{}, mapDraftApplicationError(canonicalErr)
			}
			rulesetVersion = canonical.RulesetVersion
		} else if !errors.Is(receiptErr, ErrDraftNotFound) {
			return contract4competios.DraftOutcome{}, mapDraftApplicationError(receiptErr)
		}
	}
	// Resolve the deterministic candidate through a pure historical-pin read.
	// A durable replay must not list or lifecycle-project drafts before the
	// repository command evaluates its own authority and expiry ordering.
	if s.rulesetPins != nil {
		pin, pinErr := s.getDraftRulesetPin(ctx, principal, candidateID)
		if pinErr == nil {
			rulesetVersion = pin
		} else if !errors.Is(pinErr, ErrDraftNotFound) {
			return contract4competios.DraftOutcome{}, mapDraftApplicationError(pinErr)
		}
	}
	// A new normal start resumes an active primary when one exists. M2 has a
	// focused primary-slot read. An M1-only repository deliberately falls
	// through to the provider and lets its atomic command canonicalise an
	// existing primary or durable replay: the legacy ListDrafts surface
	// lifecycle-projects expiry and is therefore not a safe command preflight.
	if rulesetVersion == "" && s.multiDrafts != nil && principal.IsAuthenticated() {
		authenticated, conversionErr := principal.AuthenticatedPrincipal()
		if conversionErr != nil {
			return contract4competios.DraftOutcome{}, mapDraftApplicationError(conversionErr)
		}
		primary, primaryErr := s.multiDrafts.GetPrimaryDraft(ctx, authenticated, string(command.GameID), now)
		if primaryErr == nil {
			rulesetVersion = primary.RulesetVersion
		} else if !errors.Is(primaryErr, ErrDraftNotFound) {
			return contract4competios.DraftOutcome{}, mapDraftApplicationError(primaryErr)
		}
	}
	if rulesetVersion == "" {
		approved, providerErr := s.rulesets.ApprovedChessRaiders(ctx)
		if providerErr != nil {
			return contract4competios.DraftOutcome{}, providerErr
		}
		if strings.TrimSpace(approved.Version) == "" {
			return contract4competios.DraftOutcome{}, ErrInvalidDraft
		}
		rulesetVersion = approved.Version
	}
	result, err := s.startOrResumeDraft(ctx, principal, string(command.Metadata.CommandID), string(command.GameID), rulesetVersion, candidateID, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, principal, string(command.GameID), DraftCreationActionStartOrResume, string(command.Metadata.CommandID), result, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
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
	now := s.now()
	owner := AuthenticatedDraftOwner(principal)
	candidateID := deterministicAdditionalDraftID(owner, command.GameID, command.Metadata.CommandID)
	rulesetVersion := ""
	if s.results != nil {
		receipt, receiptErr := s.results.GetDraftCreationReceipt(
			ctx,
			principal,
			string(command.GameID),
			DraftCreationActionAdditional,
			string(command.Metadata.CommandID),
		)
		if receiptErr == nil {
			canonical, _, canonicalErr := DraftCreationCommandFromReceipt(string(command.GameID), receipt)
			if canonicalErr != nil {
				return contract4competios.DraftOutcome{}, mapDraftApplicationError(canonicalErr)
			}
			rulesetVersion = canonical.RulesetVersion
		} else if !errors.Is(receiptErr, ErrDraftNotFound) {
			return contract4competios.DraftOutcome{}, mapDraftApplicationError(receiptErr)
		}
	}
	// MultiDraftRepository includes the pure pin reader, so an exact replay
	// reaches no lifecycle-projecting preflight operation.
	pin, pinErr := s.rulesetPins.GetDraftRulesetPin(ctx, principal, candidateID)
	if pinErr == nil {
		rulesetVersion = pin
	} else if !errors.Is(pinErr, ErrDraftNotFound) {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(pinErr)
	}
	if rulesetVersion == "" {
		approved, providerErr := s.rulesets.ApprovedChessRaiders(ctx)
		if providerErr != nil {
			return contract4competios.DraftOutcome{}, providerErr
		}
		rulesetVersion = approved.Version
	}
	if strings.TrimSpace(rulesetVersion) == "" {
		return contract4competios.DraftOutcome{}, ErrInvalidDraft
	}
	result, err := s.multiDrafts.CreateAdditionalDraft(ctx, CreateAdditionalDraftCommand{CommandID: string(command.Metadata.CommandID), Principal: principal, GameID: string(command.GameID), RulesetVersion: rulesetVersion, DraftID: candidateID}, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, owner, string(command.GameID), DraftCreationActionAdditional, string(command.Metadata.CommandID), result, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) MakePrimaryDraft(ctx context.Context, command contract4competios.MakePrimaryDraftCommand) (contract4competios.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return contract4competios.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	now := s.now()
	result, err := s.multiDrafts.MakePrimaryDraft(ctx, MakePrimaryDraftCommand{CommandID: string(command.Metadata.CommandID), Principal: principal, Target: DraftID(command.DraftID), ExpectedAggregateVersion: expected}, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, AuthenticatedDraftOwner(principal), DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) GetDraft(
	ctx context.Context,
	request contract4competios.GetDraftRequest,
) (contract4competios.DraftProjection, error) {
	principal, err := s.resolveDraftOwner(ctx, request.Caller)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	now := s.now()
	draft, err := s.getDraftForOwner(ctx, principal, DraftID(request.DraftID), now)
	if err != nil {
		return contract4competios.DraftProjection{}, mapDraftApplicationError(err)
	}
	return projectDraft(draft), nil
}

func (s *DraftApplicationService) ListDrafts(
	ctx context.Context,
	request contract4competios.ListDraftsRequest,
) (contract4competios.DraftListProjection, error) {
	principal, err := s.resolveDraftOwner(ctx, request.Caller)
	if err != nil {
		return contract4competios.DraftListProjection{}, err
	}
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return contract4competios.DraftListProjection{}, contract4competios.ErrNotFound
	}
	now := s.now()
	drafts, err := s.listDraftsForOwner(ctx, principal, now)
	if err != nil {
		return contract4competios.DraftListProjection{}, mapDraftApplicationError(err)
	}
	primaryGameID := string(request.GameID)
	if primaryGameID == "" {
		primaryGameID = string(chessRaidersContractGameID)
	}
	primary, primaryErr := s.getPrimaryDraft(ctx, principal, primaryGameID, drafts, now)
	if primaryErr != nil && !errors.Is(primaryErr, ErrDraftNotFound) {
		return contract4competios.DraftListProjection{}, mapDraftApplicationError(primaryErr)
	}
	projection := contract4competios.DraftListProjection{Drafts: make([]contract4competios.DraftProjection, 0, len(drafts))}
	for _, draft := range drafts {
		if request.GameID != "" && string(request.GameID) != draft.GameID {
			continue
		}
		isPrimary := primary != nil && draft.ID == primary.ID
		item := projectDraft(draft)
		if principal.IsAuthenticated() && draft.State == DraftStateActive && !isPrimary {
			item.AvailableActions = append(item.AvailableActions, contract4competios.DraftActionMakePrimary)
		}
		projection.Drafts = append(projection.Drafts, item)
		if isPrimary {
			projection.PrimaryDraftID = item.DraftID
		}
	}
	return projection, nil
}

func (s *DraftApplicationService) getPrimaryDraft(
	ctx context.Context,
	principal DraftOwner,
	gameID string,
	ownedDrafts []*Draft,
	now time.Time,
) (*Draft, error) {
	if s.multiDrafts != nil && principal.IsAuthenticated() {
		authenticated, err := principal.AuthenticatedPrincipal()
		if err != nil {
			return nil, err
		}
		return s.multiDrafts.GetPrimaryDraft(ctx, authenticated, gameID, now)
	}
	var primary *Draft
	for _, draft := range ownedDrafts {
		if draft == nil || draft.GameID != gameID || draft.State != DraftStateActive {
			continue
		}
		if primary != nil {
			return nil, ErrInvalidDraft
		}
		primary = draft
	}
	if primary == nil {
		return nil, ErrDraftNotFound
	}
	return primary, nil
}

func (s *DraftApplicationService) UpdateDraft(
	ctx context.Context,
	command contract4competios.UpdateDraftCommand,
) (contract4competios.DraftOutcome, error) {
	principal, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	patch, err := translateDraftPatch(command.Patch)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	result, err := s.updateDraftForOwner(ctx, principal, string(command.Metadata.CommandID), DraftID(command.DraftID), expected, patch, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) AbandonDraft(
	ctx context.Context,
	command contract4competios.AbandonDraftCommand,
) (contract4competios.DraftOutcome, error) {
	principal, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return contract4competios.DraftOutcome{}, err
	}
	result, err := s.abandonDraftForOwner(ctx, principal, string(command.Metadata.CommandID), DraftID(command.DraftID), expected, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return contract4competios.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) SubmitDraft(
	ctx context.Context,
	command contract4competios.SubmitDraftCommand,
) (contract4competios.SubmitDraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, err
	}
	// This read is after authority resolution and before the atomic repository
	// submit. The provider call below remains outside that transaction.
	draft, err := s.drafts.GetDraft(ctx, principal, DraftID(command.DraftID), now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	if draft.GameID != string(chessRaidersContractGameID) {
		return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrInvalidTransition
	}
	// GetDraft projects an authorised expiry durably. Terminal lifecycle state
	// is therefore authoritative and must be returned before consulting the
	// mutable ruleset provider. A submitted draft may be an exact replay and
	// must likewise reach its receipt during provider rotation or outage.
	switch draft.State {
	case DraftStateExpired:
		return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrDraftExpired
	case DraftStateAbandoned:
		return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrInvalidTransition
	case DraftStateActive:
		if err := s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion); err != nil {
			return contract4competios.SubmitDraftOutcome{}, err
		}
	case DraftStateSubmitted:
		// Repository receipt evaluation below is the authoritative replay gate.
	default:
		return contract4competios.SubmitDraftOutcome{}, ErrInvalidDraft
	}
	result, err := s.drafts.SubmitDraft(ctx, DraftSubmitCommand{
		CommandID:                string(command.Metadata.CommandID),
		Principal:                principal,
		Target:                   DraftID(command.DraftID),
		ExpectedAggregateVersion: expected,
	}, now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	owner := AuthenticatedDraftOwner(principal)
	committedDraft, err := s.projectMutationOutcome(ctx, owner, DraftID(command.DraftID), string(command.Metadata.CommandID), result.Draft, now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	competition, err := s.projectSubmissionCompetition(ctx, owner, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.SubmitDraftOutcome{
		Draft:       committedDraft,
		Competition: competition,
		Replayed:    result.Replayed,
	}, nil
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
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, err
	}
	draftID := DraftID(command.DraftID)
	commandID := string(command.Metadata.CommandID)
	now := s.now()

	// An exact durable result proves that provider validation already won the
	// original commit. Replays therefore remain available during provider
	// rotation or outage, while a new claim revalidates its immutable pin.
	hasResult := false
	if s.results != nil {
		if _, resultErr := s.results.GetDraftMutationResult(ctx, target, draftID, commandID); resultErr == nil {
			hasResult = true
		} else if !errors.Is(resultErr, ErrDraftNotFound) {
			return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(resultErr)
		}
	}
	if !hasResult {
		draft, draftErr := s.getDraftForOwner(ctx, source, draftID, now)
		if draftErr != nil {
			return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(draftErr)
		}
		if draft.State == DraftStateExpired {
			return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrDraftExpired
		}
		if draft.State != DraftStateActive || draft.GameID != string(chessRaidersContractGameID) {
			return contract4competios.SubmitDraftOutcome{}, contract4competios.ErrInvalidTransition
		}
		if err := s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion); err != nil {
			return contract4competios.SubmitDraftOutcome{}, err
		}
	}
	result, err := s.provisionalDrafts.ClaimAndSubmitDraft(ctx, DraftClaimAndSubmitCommand{
		CommandID:                commandID,
		Source:                   source,
		Target:                   AuthenticatedDraftOwner(target),
		DraftID:                  draftID,
		ExpectedAggregateVersion: expected,
	}, now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	targetOwner := AuthenticatedDraftOwner(target)
	committedDraft, err := s.projectMutationOutcome(ctx, targetOwner, draftID, commandID, result.Draft, now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	competition, err := s.projectSubmissionCompetition(ctx, targetOwner, draftID, commandID, result, now)
	if err != nil {
		return contract4competios.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	return contract4competios.SubmitDraftOutcome{
		Draft:       committedDraft,
		Competition: competition,
		Replayed:    result.Replayed,
	}, nil
}

// projectStartOutcome and projectMutationOutcome prefer the durable semantic
// snapshot. Snapshot-less compatibility receipts are reconstructed from
// immutable draft history; they must never load and project a later aggregate
// state.
func (s *DraftApplicationService) projectStartOutcome(ctx context.Context, principal DraftOwner, gameID string, action DraftCreationAction, commandID string, outcome StartOrResumeDraftOutcome, now time.Time) (contract4competios.DraftProjection, error) {
	if s.results != nil || principal.IsProvisional() {
		receipt, err := s.getDraftCreationReceipt(ctx, principal, gameID, action, commandID)
		if err != nil {
			return contract4competios.DraftProjection{}, err
		}
		if !sameStartOutcome(outcome, receipt.Receipt.Outcome) || receipt.Snapshot == nil {
			return contract4competios.DraftProjection{}, ErrInvalidDraft
		}
		return projectDraftSnapshot(receipt.Snapshot), nil
	}
	draft, err := s.getDraftForOwner(ctx, principal, outcome.DraftID, now)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, outcome)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	return projectDraftSnapshot(snapshot), nil
}

func (s *DraftApplicationService) projectMutationOutcome(ctx context.Context, principal DraftOwner, target DraftID, commandID string, outcome DraftMutationOutcome, now time.Time) (contract4competios.DraftProjection, error) {
	if s.results != nil || principal.IsProvisional() {
		result, err := s.getDraftMutationResult(ctx, principal, target, commandID)
		if err != nil {
			return contract4competios.DraftProjection{}, err
		}
		if !sameMutationOutcome(outcome, result.Outcome) || result.Snapshot == nil {
			return contract4competios.DraftProjection{}, ErrInvalidDraft
		}
		return projectDraftSnapshot(result.Snapshot), nil
	}
	draft, err := s.getDraftForOwner(ctx, principal, outcome.DraftID, now)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, outcome)
	if err != nil {
		return contract4competios.DraftProjection{}, err
	}
	return projectDraftSnapshot(snapshot), nil
}

func (s *DraftApplicationService) projectSubmissionCompetition(ctx context.Context, principal DraftOwner, target DraftID, commandID string, outcome DraftSubmissionOutcome, now time.Time) (contract4competios.CompetitionProjection, error) {
	if s.results != nil || principal.IsProvisional() {
		result, err := s.getDraftMutationResult(ctx, principal, target, commandID)
		if err != nil {
			return contract4competios.CompetitionProjection{}, err
		}
		if !sameMutationOutcome(outcome.Draft, result.Outcome) || result.CompetitionSnapshot == nil || result.CompetitionSnapshot.OwnerSpaceID != principal.SpaceID {
			return contract4competios.CompetitionProjection{}, ErrInvalidDraft
		}
		return projectCompetitionSnapshot(result.CompetitionSnapshot), nil
	}
	draft, err := s.getDraftForOwner(ctx, principal, outcome.Draft.DraftID, now)
	if err != nil {
		return contract4competios.CompetitionProjection{}, err
	}
	snapshot, err := ReconstructDraftSubmissionCompetitionSnapshot(draft, outcome.Draft)
	if err != nil || snapshot.OwnerSpaceID != principal.SpaceID {
		return contract4competios.CompetitionProjection{}, ErrInvalidDraft
	}
	return projectCompetitionSnapshot(snapshot), nil
}

func sameStartOutcome(returned, persisted StartOrResumeDraftOutcome) bool {
	return returned.DraftID == persisted.DraftID &&
		returned.AggregateVersion == persisted.AggregateVersion &&
		returned.ContentRevision == persisted.ContentRevision &&
		returned.ExpiresAt.Equal(persisted.ExpiresAt)
}

func sameMutationOutcome(returned, persisted DraftMutationOutcome) bool {
	return returned.DraftID == persisted.DraftID &&
		returned.State == persisted.State &&
		returned.CompetitionID == persisted.CompetitionID &&
		returned.AggregateVersion == persisted.AggregateVersion &&
		returned.ContentRevision == persisted.ContentRevision &&
		returned.ExpiresAt.Equal(persisted.ExpiresAt)
}

func (s *DraftApplicationService) startOrResumeDraft(
	ctx context.Context,
	owner DraftOwner,
	commandID, gameID, rulesetVersion string,
	draftID DraftID,
	now time.Time,
) (StartOrResumeDraftOutcome, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return StartOrResumeDraftOutcome{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.StartOrResumeProvisionalDraft(ctx, ProvisionalStartOrResumeDraftCommand{
			CommandID:      commandID,
			Principal:      owner,
			GameID:         gameID,
			RulesetVersion: rulesetVersion,
			DraftID:        draftID,
		}, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return StartOrResumeDraftOutcome{}, err
	}
	return s.drafts.StartOrResumeDraft(ctx, StartOrResumeDraftCommand{
		CommandID:      commandID,
		Principal:      principal,
		GameID:         gameID,
		RulesetVersion: rulesetVersion,
		DraftID:        draftID,
	}, now)
}

func (s *DraftApplicationService) getDraftForOwner(ctx context.Context, owner DraftOwner, draftID DraftID, now time.Time) (*Draft, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return nil, ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraft(ctx, owner, draftID, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return nil, err
	}
	return s.drafts.GetDraft(ctx, principal, draftID, now)
}

func (s *DraftApplicationService) listDraftsForOwner(ctx context.Context, owner DraftOwner, now time.Time) ([]*Draft, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return nil, ErrPortNotConfigured
		}
		return s.provisionalDrafts.ListProvisionalDrafts(ctx, owner, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return nil, err
	}
	return s.drafts.ListDrafts(ctx, principal, now)
}

func (s *DraftApplicationService) updateDraftForOwner(
	ctx context.Context,
	owner DraftOwner,
	commandID string,
	draftID DraftID,
	expected int64,
	patch DraftPatch,
	now time.Time,
) (DraftMutationOutcome, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftMutationOutcome{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.UpdateProvisionalDraft(ctx, ProvisionalDraftUpdateCommand{
			CommandID:                commandID,
			Principal:                owner,
			Target:                   draftID,
			ExpectedAggregateVersion: expected,
			Patch:                    patch,
		}, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	return s.drafts.UpdateDraft(ctx, DraftUpdateCommand{
		CommandID:                commandID,
		Principal:                principal,
		Target:                   draftID,
		ExpectedAggregateVersion: expected,
		Patch:                    patch,
	}, now)
}

func (s *DraftApplicationService) abandonDraftForOwner(
	ctx context.Context,
	owner DraftOwner,
	commandID string,
	draftID DraftID,
	expected int64,
	now time.Time,
) (DraftMutationOutcome, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftMutationOutcome{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.AbandonProvisionalDraft(ctx, ProvisionalDraftAbandonCommand{
			CommandID:                commandID,
			Principal:                owner,
			Target:                   draftID,
			ExpectedAggregateVersion: expected,
		}, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	return s.drafts.AbandonDraft(ctx, DraftAbandonCommand{
		CommandID:                commandID,
		Principal:                principal,
		Target:                   draftID,
		ExpectedAggregateVersion: expected,
	}, now)
}

func (s *DraftApplicationService) getDraftRulesetPin(ctx context.Context, owner DraftOwner, draftID DraftID) (string, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return "", ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraftRulesetPin(ctx, owner, draftID)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return "", err
	}
	return s.rulesetPins.GetDraftRulesetPin(ctx, principal, draftID)
}

func (s *DraftApplicationService) getDraftCreationReceipt(
	ctx context.Context,
	owner DraftOwner,
	gameID string,
	action DraftCreationAction,
	commandID string,
) (DraftCreationReceipt, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftCreationReceipt{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraftCreationReceipt(ctx, owner, gameID, action, commandID)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	return s.results.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
}

func (s *DraftApplicationService) getDraftMutationResult(
	ctx context.Context,
	owner DraftOwner,
	draftID DraftID,
	commandID string,
) (DraftMutationResult, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftMutationResult{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraftMutationResult(ctx, owner, draftID, commandID)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftMutationResult{}, err
	}
	return s.results.GetDraftMutationResult(ctx, principal, draftID, commandID)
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
	if err != nil || ValidateDraftOwner(principal) != nil || !principal.IsProvisional() {
		return DraftOwner{}, contract4competios.ErrNotFound
	}
	if caller.SpaceID != "" {
		if principal.SpaceID != SpaceID(caller.SpaceID) || principal.ContextRef != "" {
			return DraftOwner{}, contract4competios.ErrNotFound
		}
	} else if principal.SpaceID != "" || principal.ContextRef == "" {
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
func milestoneOneFixedKnockoutCapability() (contract4competios.FormatCapability, error) {
	capability := contract4competios.FixedKnockoutFormatCapability()
	for _, option := range capability.CapacityOptions {
		if option.Rounds == 2 && option.Capacity == 4 {
			capability.CapacityOptions = []contract4competios.FormatCapacityOption{option}
			return capability, nil
		}
	}
	return contract4competios.FormatCapability{}, ErrInvalidDraft
}

func translateDraftPatch(patch contract4competios.DraftPatch) (DraftPatch, error) {
	if patch.GameID != nil || patch.RulesetVersion != nil || patch.ParticipantKind != nil || patch.Format != nil ||
		patch.SeedingPolicy != nil || patch.SchedulingPolicy != nil || patch.EconomicMode != nil {
		return DraftPatch{}, contract4competios.ErrInvalidTransition
	}
	translated := DraftPatch{Title: patch.Title}
	if patch.Visibility != nil {
		value, ok := visibilityFromContract(*patch.Visibility)
		if !ok {
			return DraftPatch{}, contract4competios.ErrInvalidTransition
		}
		translated.Visibility = &value
	}
	if patch.EnrolmentPolicy != nil {
		value, ok := enrollmentPolicyFromContract(*patch.EnrolmentPolicy)
		if !ok {
			return DraftPatch{}, contract4competios.ErrInvalidTransition
		}
		translated.EnrollmentPolicy = &value
	}
	if translated.Title == nil && translated.Visibility == nil && translated.EnrollmentPolicy == nil {
		return DraftPatch{}, contract4competios.ErrInvalidTransition
	}
	return translated, nil
}

func projectDraft(draft *Draft) contract4competios.DraftProjection {
	capacity, _ := draft.Content.Format.RequiredEntries()
	owner := draft.EffectivePrincipal()
	projection := contract4competios.DraftProjection{
		DraftID:          contract4competios.DraftID(draft.ID),
		AggregateVersion: opaqueAggregateVersion(draft.AggregateVersion),
		ContentRevision:  opaqueContentRevision(draft.ContentRevision),
		State:            draftStateToContract(draft.State),
		OwnerKind:        ownerKindToContract(owner),
		Content:          projectDraftContent(draft),
		Capacity:         uint16(capacity),
		CreatedAt:        draft.CreatedAt,
		UpdatedAt:        draft.LastMutation,
		ExpiresAt:        draft.ExpiresAt,
	}
	if owner.IsAuthenticated() {
		projection.OwningSpaceID = contract4competios.SpaceID(owner.SpaceID)
	}
	if draft.CompetitionID != "" {
		projection.SubmittedCompetitionID = contract4competios.CompetitionID(draft.CompetitionID)
	}
	if draft.State == DraftStateActive {
		if owner.IsAuthenticated() {
			projection.AvailableActions = []contract4competios.DraftAction{contract4competios.DraftActionEdit, contract4competios.DraftActionSubmit, contract4competios.DraftActionAbandon}
		} else {
			projection.AvailableActions = []contract4competios.DraftAction{contract4competios.DraftActionEdit, contract4competios.DraftActionAbandon}
		}
	}
	return projection
}

func projectDraftSnapshot(snapshot *DraftOutcomeSnapshot) contract4competios.DraftProjection {
	if snapshot == nil {
		return contract4competios.DraftProjection{}
	}
	capacity, _ := snapshot.Content.Format.RequiredEntries()
	projection := contract4competios.DraftProjection{
		DraftID:          contract4competios.DraftID(snapshot.DraftID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.ContentRevision),
		State:            draftStateToContract(snapshot.State),
		OwnerKind:        snapshotOwnerKindToContract(snapshot),
		Content:          projectDraftContentSnapshot(snapshot),
		Capacity:         uint16(capacity),
		CreatedAt:        snapshot.CreatedAt,
		UpdatedAt:        snapshot.LastMutation,
		ExpiresAt:        snapshot.ExpiresAt,
	}
	if normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerAuthenticated {
		projection.OwningSpaceID = contract4competios.SpaceID(snapshot.OwnerSpaceID)
	}
	if snapshot.CompetitionID != "" {
		projection.SubmittedCompetitionID = contract4competios.CompetitionID(snapshot.CompetitionID)
	}
	if snapshot.State == DraftStateActive {
		if normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerAuthenticated {
			projection.AvailableActions = []contract4competios.DraftAction{contract4competios.DraftActionEdit, contract4competios.DraftActionSubmit, contract4competios.DraftActionAbandon}
		} else {
			projection.AvailableActions = []contract4competios.DraftAction{contract4competios.DraftActionEdit, contract4competios.DraftActionAbandon}
		}
	}
	return projection
}

func ownerKindToContract(owner DraftOwner) contract4competios.PrincipalKind {
	if owner.IsProvisional() {
		return contract4competios.PrincipalProvisional
	}
	return contract4competios.PrincipalAuthenticated
}

func snapshotOwnerKindToContract(snapshot *DraftOutcomeSnapshot) contract4competios.PrincipalKind {
	if snapshot != nil && normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerProvisional {
		return contract4competios.PrincipalProvisional
	}
	return contract4competios.PrincipalAuthenticated
}

func projectDraftContent(draft *Draft) contract4competios.DraftContent {
	return projectDraftContentFields(draft.Content, draft.GameID, draft.RulesetVersion)
}

func projectDraftContentSnapshot(snapshot *DraftOutcomeSnapshot) contract4competios.DraftContent {
	return projectDraftContentFields(snapshot.Content, snapshot.GameID, snapshot.RulesetVersion)
}

func projectDraftContentFields(content DraftContent, gameID, rulesetVersion string) contract4competios.DraftContent {
	return contract4competios.DraftContent{
		Title:            content.Title,
		GameID:           contract4competios.GameID(gameID),
		RulesetVersion:   contract4competios.RulesetVersion(rulesetVersion),
		ParticipantKind:  participantKindToContract(content.ParticipantKind),
		Visibility:       visibilityToContract(content.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(content.EnrollmentPolicy),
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
		State:            competitionStateToContract(snapshot.State),
		Title:            snapshot.Title,
		GameID:           contract4competios.GameID(snapshot.GameID),
		RulesetVersion:   contract4competios.RulesetVersion(snapshot.RulesetVersion),
		ParticipantKind:  participantKindToContract(snapshot.ParticipantKind),
		Visibility:       visibilityToContract(snapshot.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(snapshot.EnrollmentPolicy),
		Format:           formatToContract(snapshot.Format),
		Capacity:         uint16(capacity),
		EnrolledCount:    uint16(snapshot.EnrolledCount),
		WaitlistedCount:  uint16(snapshot.WaitlistedCount),
		EnrolmentLocked:  snapshot.State != CompetitionStatusEnrolling,
	}
}

func draftStateToContract(state DraftState) contract4competios.DraftState {
	switch state {
	case DraftStateActive:
		return contract4competios.DraftActive
	case DraftStateSubmitted:
		return contract4competios.DraftSubmitted
	case DraftStateAbandoned:
		return contract4competios.DraftAbandoned
	case DraftStateExpired:
		return contract4competios.DraftExpired
	default:
		return ""
	}
}

func participantKindToContract(kind ParticipantKind) contract4competios.ParticipantKind {
	switch kind {
	case ParticipantKindTeam:
		return contract4competios.ParticipantTeam
	case ParticipantKindPair:
		return contract4competios.ParticipantPair
	case ParticipantKindPerson:
		return contract4competios.ParticipantIndividual
	default:
		// provider-entity does not have a current contract mapping;
		// return individual as the closest safe fallback
		return contract4competios.ParticipantIndividual
	}
}

func visibilityToContract(visibility Visibility) contract4competios.Visibility {
	if visibility == VisibilityUnlisted {
		return contract4competios.VisibilityUnlisted
	}
	return contract4competios.VisibilityPublic
}

func visibilityFromContract(visibility contract4competios.Visibility) (Visibility, bool) {
	switch visibility {
	case contract4competios.VisibilityPublic:
		return VisibilityPublic, true
	case contract4competios.VisibilityUnlisted:
		return VisibilityUnlisted, true
	default:
		return "", false
	}
}

func enrollmentPolicyToContract(policy EnrollmentPolicy) contract4competios.EnrolmentPolicy {
	switch policy {
	case EnrollmentPolicyOpen:
		return contract4competios.EnrolmentOpen
	case EnrollmentPolicyApprovalRequired:
		return contract4competios.EnrolmentApprovalRequired
	case EnrollmentPolicyInviteOnly:
		return contract4competios.EnrolmentInviteOnly
	default:
		return ""
	}
}

func enrollmentPolicyFromContract(policy contract4competios.EnrolmentPolicy) (EnrollmentPolicy, bool) {
	switch policy {
	case contract4competios.EnrolmentOpen:
		return EnrollmentPolicyOpen, true
	case contract4competios.EnrolmentApprovalRequired:
		return EnrollmentPolicyApprovalRequired, true
	case contract4competios.EnrolmentInviteOnly:
		return EnrollmentPolicyInviteOnly, true
	default:
		return "", false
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

func competitionStateToContract(status CompetitionStatus) contract4competios.CompetitionState {
	switch status {
	case CompetitionStatusEnrolling:
		return contract4competios.CompetitionEnrolling
	case CompetitionStatusLocked:
		return contract4competios.CompetitionLocked
	case CompetitionStatusActive:
		return contract4competios.CompetitionInProgress
	case CompetitionStatusCompleted:
		return contract4competios.CompetitionCompleted
	case CompetitionStatusCancelled:
		return contract4competios.CompetitionCancelled
	default:
		return ""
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
