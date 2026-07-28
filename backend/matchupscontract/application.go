package matchupscontract

import "context"

type EntryListRequest struct {
	Caller        CallerContext     `json:"caller"`
	CompetitionID CompetitionID     `json:"competitionID"`
	Purpose       ProjectionPurpose `json:"purpose"`
}

type GetCompetitionRequest struct {
	Caller        CallerContext     `json:"caller"`
	CompetitionID CompetitionID     `json:"competitionID"`
	Purpose       ProjectionPurpose `json:"purpose"`
}

type GetEntryRequest struct {
	Caller        CallerContext     `json:"caller"`
	CompetitionID CompetitionID     `json:"competitionID"`
	EntryID       EntryID           `json:"entryID"`
	Purpose       ProjectionPurpose `json:"purpose"`
}

type GetTeamRosterRequest struct {
	Caller      CallerContext `json:"caller"`
	TeamSpaceID SpaceID       `json:"teamSpaceID"`
}

type DraftOutcome struct {
	Draft    DraftProjection `json:"draft"`
	Replayed bool            `json:"replayed,omitempty"`
}

type SubmitDraftOutcome struct {
	Draft       DraftProjection       `json:"draft"`
	Competition CompetitionProjection `json:"competition"`
	Replayed    bool                  `json:"replayed,omitempty"`
}

type EntryOutcome struct {
	CompetitionID CompetitionID   `json:"competitionID"`
	Entry         EntryProjection `json:"entry"`
	Replayed      bool            `json:"replayed,omitempty"`
}

type CompetitionOutcome struct {
	Competition CompetitionProjection `json:"competition"`
	Replayed    bool                  `json:"replayed,omitempty"`
}

// DraftApplication is the surface-neutral application boundary. Host
// surfaces provide CallerContext and a requested projection purpose. The
// application authorises the principal independently before returning fields
// and actions.
type DraftApplication interface {
	GetCapabilities(context.Context, CapabilitiesRequest) (CapabilitiesProjection, error)
	StartOrResumeDraft(context.Context, StartOrResumeDraftCommand) (DraftOutcome, error)
	CreateAdditionalDraft(context.Context, CreateAdditionalDraftCommand) (DraftOutcome, error)
	MakePrimaryDraft(context.Context, MakePrimaryDraftCommand) (DraftOutcome, error)
	GetDraft(context.Context, GetDraftRequest) (DraftProjection, error)
	ListDrafts(context.Context, ListDraftsRequest) (DraftListProjection, error)
	UpdateDraft(context.Context, UpdateDraftCommand) (DraftOutcome, error)
	AbandonDraft(context.Context, AbandonDraftCommand) (DraftOutcome, error)
	SubmitDraft(context.Context, SubmitDraftCommand) (SubmitDraftOutcome, error)
	ClaimAndSubmitDraft(context.Context, ClaimAndSubmitDraftCommand) (SubmitDraftOutcome, error)

	GetCompetition(context.Context, GetCompetitionRequest) (CompetitionProjection, error)
	ListEntries(context.Context, EntryListRequest) ([]EntryProjection, error)
	GetEntry(context.Context, GetEntryRequest) (EntryProjection, error)
	GetTeamRoster(context.Context, GetTeamRosterRequest) (TeamRosterProjection, error)
	InviteEntry(context.Context, InviteEntryCommand) (EntryOutcome, error)
	RequestEntry(context.Context, RequestEntryCommand) (EntryOutcome, error)
	AcceptEntry(context.Context, AcceptEntryCommand) (EntryOutcome, error)
	ApproveEntry(context.Context, ApproveEntryCommand) (EntryOutcome, error)
	RejectEntry(context.Context, RejectEntryCommand) (EntryOutcome, error)
	RevokeInvitation(context.Context, RevokeInvitationCommand) (EntryOutcome, error)
	WithdrawEntry(context.Context, WithdrawEntryCommand) (EntryOutcome, error)
	LockEnrolment(context.Context, LockEnrolmentCommand) (CompetitionOutcome, error)
	SeedCompetition(context.Context, SeedCompetitionCommand) (CompetitionOutcome, error)
}
