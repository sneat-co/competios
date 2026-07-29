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

// DraftApplication is the Milestone 1 surface-neutral authenticated draft
// boundary. Host surfaces provide CallerContext; the application authorises
// it independently before every protected operation. Later competition,
// enrolment and provisional-ownership APIs deliberately live in separate
// narrow interfaces when their delivery slices exist.
type DraftApplication interface {
	GetCapabilities(context.Context, CapabilitiesRequest) (CapabilitiesProjection, error)
	StartOrResumeDraft(context.Context, StartOrResumeDraftCommand) (DraftOutcome, error)
	GetDraft(context.Context, GetDraftRequest) (DraftProjection, error)
	ListDrafts(context.Context, ListDraftsRequest) (DraftListProjection, error)
	UpdateDraft(context.Context, UpdateDraftCommand) (DraftOutcome, error)
	AbandonDraft(context.Context, AbandonDraftCommand) (DraftOutcome, error)
	SubmitDraft(context.Context, SubmitDraftCommand) (SubmitDraftOutcome, error)
}

// MultiDraftApplication is the additive Milestone 2 application capability.
// Milestone 1 hosts can continue depending on DraftApplication unchanged.
type MultiDraftApplication interface {
	DraftApplication
	CreateAdditionalDraft(context.Context, CreateAdditionalDraftCommand) (DraftOutcome, error)
	MakePrimaryDraft(context.Context, MakePrimaryDraftCommand) (DraftOutcome, error)
}
