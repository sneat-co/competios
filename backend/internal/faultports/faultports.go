// Package faultports wraps the store ports of Competios so that a faulttest
// script can fail each of their calls. Tests that need a store which fails
// share these wrappers.
package faultports

import (
	"context"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
)

// EventStore is what a store of Events and their Competitions implements.
type EventStore interface {
	competios.EventRepository
	competios.CompetitionCreationRepository
}

// Competitions is a Competition store that follows a script.
type Competitions struct {
	competios.Repository
	Script *faulttest.Script
}

func (f Competitions) Create(a0 context.Context, a1 *competios.Competition) (err error) {
	err = f.Repository.Create(a0, a1)
	f.Script.Results("Create", &err)
	return
}

func (f Competitions) Get(a0 context.Context, a1 competios.CompetitionID) (r0 *competios.Competition, err error) {
	r0, err = f.Repository.Get(a0, a1)
	f.Script.Results("Get", &err, &r0)
	return
}

func (f Competitions) Update(a0 context.Context, a1 competios.CompetitionID, a2 func(competition *competios.Competition) error) (r0 *competios.Competition, err error) {
	r0, err = f.Repository.Update(a0, a1, a2)
	f.Script.Results("Update", &err, &r0)
	return
}

// Events is an Event store that follows a script.
type Events struct {
	EventStore
	Script *faulttest.Script
}

func (f Events) CreateEvent(a0 context.Context, a1 competios.EventCreation, a2 *competios.Competition, a3 competios.CompetitionCreationReceipt) (r0 competios.EventRecord, r1 competios.TournamentRecord, r2 *competios.Competition, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventStore.CreateEvent(a0, a1, a2, a3)
	f.Script.Results("CreateEvent", &err, &r0, &r1, &r2, &r3)
	return
}

func (f Events) AddTournament(a0 context.Context, a1 competios.TournamentAddition, a2 *competios.Competition, a3 competios.CompetitionCreationReceipt) (r0 competios.EventRecord, r1 competios.TournamentRecord, r2 *competios.Competition, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventStore.AddTournament(a0, a1, a2, a3)
	f.Script.Results("AddTournament", &err, &r0, &r1, &r2, &r3)
	return
}

func (f Events) PublishEvent(a0 context.Context, a1 competios.EventPublication) (r0 competios.EventRecord, r1 []competios.TournamentRecord, r2 bool, err error) {
	r0, r1, r2, err = f.EventStore.PublishEvent(a0, a1)
	f.Script.Results("PublishEvent", &err, &r0, &r1, &r2)
	return
}

func (f Events) EnsureLegacyCompetitionWrapper(a0 context.Context, a1 competios.LegacyCompetitionWrapper) (r0 competios.EventRecord, r1 competios.TournamentRecord, r2 *competios.Competition, r3 competios.LegacyCompetitionWrapperReceipt, r4 bool, err error) {
	r0, r1, r2, r3, r4, err = f.EventStore.EnsureLegacyCompetitionWrapper(a0, a1)
	f.Script.Results("EnsureLegacyCompetitionWrapper", &err, &r0, &r1, &r2, &r3, &r4)
	return
}

func (f Events) GetLegacyCompetitionWrapper(a0 context.Context, a1 competios.CompetitionID) (r0 competios.LegacyCompetitionWrapperReceipt, err error) {
	r0, err = f.EventStore.GetLegacyCompetitionWrapper(a0, a1)
	f.Script.Results("GetLegacyCompetitionWrapper", &err, &r0)
	return
}

func (f Events) GetEvent(a0 context.Context, a1 competios.EventID) (r0 competios.EventRecord, err error) {
	r0, err = f.EventStore.GetEvent(a0, a1)
	f.Script.Results("GetEvent", &err, &r0)
	return
}

func (f Events) GetEventBySlug(a0 context.Context, a1 string) (r0 competios.EventRecord, err error) {
	r0, err = f.EventStore.GetEventBySlug(a0, a1)
	f.Script.Results("GetEventBySlug", &err, &r0)
	return
}

func (f Events) GetTournament(a0 context.Context, a1 competios.TournamentID) (r0 competios.TournamentRecord, err error) {
	r0, err = f.EventStore.GetTournament(a0, a1)
	f.Script.Results("GetTournament", &err, &r0)
	return
}

func (f Events) GetTournamentByCompetition(a0 context.Context, a1 competios.CompetitionID) (r0 competios.TournamentRecord, err error) {
	r0, err = f.EventStore.GetTournamentByCompetition(a0, a1)
	f.Script.Results("GetTournamentByCompetition", &err, &r0)
	return
}

func (f Events) ListEventTournaments(a0 context.Context, a1 competios.EventID) (r0 []competios.TournamentRecord, err error) {
	r0, err = f.EventStore.ListEventTournaments(a0, a1)
	f.Script.Results("ListEventTournaments", &err, &r0)
	return
}

func (f Events) ListEventsByOwner(a0 context.Context, a1 competios.SpaceID) (r0 []competios.EventRecord, err error) {
	r0, err = f.EventStore.ListEventsByOwner(a0, a1)
	f.Script.Results("ListEventsByOwner", &err, &r0)
	return
}

func (f Events) ListPublishedEvents(a0 context.Context) (r0 []competios.EventRecord, err error) {
	r0, err = f.EventStore.ListPublishedEvents(a0)
	f.Script.Results("ListPublishedEvents", &err, &r0)
	return
}

func (f Events) EnsureCompetitionCreation(a0 context.Context, a1 *competios.Competition, a2 competios.CompetitionCreationReceipt) (r0 *competios.Competition, r1 bool, err error) {
	r0, r1, err = f.EventStore.EnsureCompetitionCreation(a0, a1, a2)
	f.Script.Results("EnsureCompetitionCreation", &err, &r0, &r1)
	return
}

// Registrations is a registration store that follows a script.
type Registrations struct {
	competios.EventRegistrationRepository
	Script *faulttest.Script
}

func (f Registrations) EnsureEventRegistrationReceipt(a0 context.Context, a1 competios.EventRegistrationReceipt) (r0 competios.EventRegistrationReceipt, r1 bool, err error) {
	r0, r1, err = f.EventRegistrationRepository.EnsureEventRegistrationReceipt(a0, a1)
	f.Script.Results("EnsureEventRegistrationReceipt", &err, &r0, &r1)
	return
}

func (f Registrations) GetEventRegistrationReceipt(a0 context.Context, a1 string) (r0 competios.EventRegistrationReceipt, err error) {
	r0, err = f.EventRegistrationRepository.GetEventRegistrationReceipt(a0, a1)
	f.Script.Results("GetEventRegistrationReceipt", &err, &r0)
	return
}

func (f Registrations) ListEventRegistrationReceipts(a0 context.Context, a1 competios.EventID, a2 competios.AccountID) (r0 []competios.EventRegistrationReceipt, err error) {
	r0, err = f.EventRegistrationRepository.ListEventRegistrationReceipts(a0, a1, a2)
	f.Script.Results("ListEventRegistrationReceipts", &err, &r0)
	return
}

func (f Registrations) RecordRegistrationChildOutcome(a0 context.Context, a1 string, a2 competios.TournamentID, a3 competios.RegistrationChildOutcome) (r0 competios.EventRegistrationReceipt, err error) {
	r0, err = f.EventRegistrationRepository.RecordRegistrationChildOutcome(a0, a1, a2, a3)
	f.Script.Results("RecordRegistrationChildOutcome", &err, &r0)
	return
}

func (f Registrations) PutPaidParticipationAttempt(a0 context.Context, a1 competios.PaidParticipationAttempt) (r0 competios.PaidParticipationAttempt, r1 bool, err error) {
	r0, r1, err = f.EventRegistrationRepository.PutPaidParticipationAttempt(a0, a1)
	f.Script.Results("PutPaidParticipationAttempt", &err, &r0, &r1)
	return
}

func (f Registrations) GetPaidParticipationAttempt(a0 context.Context, a1 competios.ParticipationPaymentAttemptID) (r0 competios.PaidParticipationAttempt, err error) {
	r0, err = f.EventRegistrationRepository.GetPaidParticipationAttempt(a0, a1)
	f.Script.Results("GetPaidParticipationAttempt", &err, &r0)
	return
}

func (f Registrations) GetPaidParticipationAttemptByBooking(a0 context.Context, a1 competios.BookingReference) (r0 competios.PaidParticipationAttempt, err error) {
	r0, err = f.EventRegistrationRepository.GetPaidParticipationAttemptByBooking(a0, a1)
	f.Script.Results("GetPaidParticipationAttemptByBooking", &err, &r0)
	return
}

func (f Registrations) EnqueueAttendanceProjection(a0 context.Context, a1 competios.AttendanceProjectionRecord) (r0 competios.AttendanceProjectionRecord, r1 bool, err error) {
	r0, r1, err = f.EventRegistrationRepository.EnqueueAttendanceProjection(a0, a1)
	f.Script.Results("EnqueueAttendanceProjection", &err, &r0, &r1)
	return
}

func (f Registrations) ListPendingAttendanceProjections(a0 context.Context, a1 int) (r0 []competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.ListPendingAttendanceProjections(a0, a1)
	f.Script.Results("ListPendingAttendanceProjections", &err, &r0)
	return
}

func (f Registrations) SettleAttendanceProjection(a0 context.Context, a1 competios.EntryID, a2 competios.AttendanceProjectionState, a3 competios.AttendanceProjection, a4 time.Time) (r0 competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.SettleAttendanceProjection(a0, a1, a2, a3, a4)
	f.Script.Results("SettleAttendanceProjection", &err, &r0)
	return
}

func (f Registrations) GetAttendanceProjection(a0 context.Context, a1 competios.EntryID) (r0 competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.GetAttendanceProjection(a0, a1)
	f.Script.Results("GetAttendanceProjection", &err, &r0)
	return
}

func (f Registrations) ListEventAttendanceProjections(a0 context.Context, a1 competios.EventID) (r0 []competios.AttendanceProjectionRecord, err error) {
	r0, err = f.EventRegistrationRepository.ListEventAttendanceProjections(a0, a1)
	f.Script.Results("ListEventAttendanceProjections", &err, &r0)
	return
}

// EventSeries is a Series store that follows a script, as its Events do.
type EventSeries struct {
	Events
	competios.EventSeriesRepository
	Script *faulttest.Script
}

func (f EventSeries) CreateSeriesFromEvent(a0 context.Context, a1 competios.SeriesCreationFromEvent) (r0 competios.EventSeriesRecord, r1 competios.EventRecord, r2 competios.SeriesEditionAttachment, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventSeriesRepository.CreateSeriesFromEvent(a0, a1)
	f.Script.Results("CreateSeriesFromEvent", &err, &r0, &r1, &r2, &r3)
	return
}

func (f EventSeries) AttachEventToSeries(a0 context.Context, a1 competios.SeriesEditionAddition) (r0 competios.EventSeriesRecord, r1 competios.EventRecord, r2 competios.SeriesEditionAttachment, r3 bool, err error) {
	r0, r1, r2, r3, err = f.EventSeriesRepository.AttachEventToSeries(a0, a1)
	f.Script.Results("AttachEventToSeries", &err, &r0, &r1, &r2, &r3)
	return
}

func (f EventSeries) GetEventSeries(a0 context.Context, a1 competios.SeriesSpaceID) (r0 competios.EventSeriesRecord, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeries(a0, a1)
	f.Script.Results("GetEventSeries", &err, &r0)
	return
}

func (f EventSeries) GetEventSeriesBySlug(a0 context.Context, a1 string) (r0 competios.EventSeriesRecord, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeriesBySlug(a0, a1)
	f.Script.Results("GetEventSeriesBySlug", &err, &r0)
	return
}

func (f EventSeries) GetEventSeriesAttachment(a0 context.Context, a1 competios.EventID) (r0 competios.SeriesEditionAttachment, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeriesAttachment(a0, a1)
	f.Script.Results("GetEventSeriesAttachment", &err, &r0)
	return
}

func (f EventSeries) GetEventSeriesEditionByPath(a0 context.Context, a1 string) (r0 competios.SeriesEditionAttachment, err error) {
	r0, err = f.EventSeriesRepository.GetEventSeriesEditionByPath(a0, a1)
	f.Script.Results("GetEventSeriesEditionByPath", &err, &r0)
	return
}

func (f EventSeries) ListEventSeriesEditions(a0 context.Context, a1 competios.SeriesSpaceID) (r0 []competios.SeriesEditionAttachment, err error) {
	r0, err = f.EventSeriesRepository.ListEventSeriesEditions(a0, a1)
	f.Script.Results("ListEventSeriesEditions", &err, &r0)
	return
}

// Drafts is a Draft store that follows a script.
type Drafts struct {
	competios.ProvisionalDraftRepository
	Script *faulttest.Script
}

func (f Drafts) StartOrResumeDraft(a0 context.Context, a1 competios.StartOrResumeDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.StartOrResumeDraft(a0, a1, a2)
	f.Script.Results("StartOrResumeDraft", &err, &r0)
	return
}

func (f Drafts) GetDraft(a0 context.Context, a1 competios.DraftPrincipal, a2 competios.DraftID, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.ProvisionalDraftRepository.GetDraft(a0, a1, a2, a3)
	f.Script.Results("GetDraft", &err, &r0)
	return
}

func (f Drafts) ListDrafts(a0 context.Context, a1 competios.DraftPrincipal, a2 time.Time) (r0 []*competios.Draft, err error) {
	r0, err = f.ProvisionalDraftRepository.ListDrafts(a0, a1, a2)
	f.Script.Results("ListDrafts", &err, &r0)
	return
}

func (f Drafts) UpdateDraft(a0 context.Context, a1 competios.DraftUpdateCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.UpdateDraft(a0, a1, a2)
	f.Script.Results("UpdateDraft", &err, &r0)
	return
}

func (f Drafts) AbandonDraft(a0 context.Context, a1 competios.DraftAbandonCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.AbandonDraft(a0, a1, a2)
	f.Script.Results("AbandonDraft", &err, &r0)
	return
}

func (f Drafts) SubmitDraft(a0 context.Context, a1 competios.DraftSubmitCommand, a2 time.Time) (r0 competios.DraftSubmissionOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.SubmitDraft(a0, a1, a2)
	f.Script.Results("SubmitDraft", &err, &r0)
	return
}

func (f Drafts) GetDraftRulesetPin(a0 context.Context, a1 competios.DraftPrincipal, a2 competios.DraftID) (r0 string, err error) {
	r0, err = f.ProvisionalDraftRepository.GetDraftRulesetPin(a0, a1, a2)
	f.Script.Results("GetDraftRulesetPin", &err, &r0)
	return
}

func (f Drafts) GetDraftCreationReceipt(a0 context.Context, a1 competios.DraftPrincipal, a2 string, a3 competios.DraftCreationAction, a4 string) (r0 competios.DraftCreationReceipt, err error) {
	r0, err = f.ProvisionalDraftRepository.GetDraftCreationReceipt(a0, a1, a2, a3, a4)
	f.Script.Results("GetDraftCreationReceipt", &err, &r0)
	return
}

func (f Drafts) GetDraftMutationResult(a0 context.Context, a1 competios.DraftPrincipal, a2 competios.DraftID, a3 string) (r0 competios.DraftMutationResult, err error) {
	r0, err = f.ProvisionalDraftRepository.GetDraftMutationResult(a0, a1, a2, a3)
	f.Script.Results("GetDraftMutationResult", &err, &r0)
	return
}

func (f Drafts) CreateAdditionalDraft(a0 context.Context, a1 competios.CreateAdditionalDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.CreateAdditionalDraft(a0, a1, a2)
	f.Script.Results("CreateAdditionalDraft", &err, &r0)
	return
}

func (f Drafts) MakePrimaryDraft(a0 context.Context, a1 competios.MakePrimaryDraftCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.MakePrimaryDraft(a0, a1, a2)
	f.Script.Results("MakePrimaryDraft", &err, &r0)
	return
}

func (f Drafts) GetPrimaryDraft(a0 context.Context, a1 competios.DraftPrincipal, a2 string, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.ProvisionalDraftRepository.GetPrimaryDraft(a0, a1, a2, a3)
	f.Script.Results("GetPrimaryDraft", &err, &r0)
	return
}

func (f Drafts) StartOrResumeProvisionalDraft(a0 context.Context, a1 competios.ProvisionalStartOrResumeDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.StartOrResumeProvisionalDraft(a0, a1, a2)
	f.Script.Results("StartOrResumeProvisionalDraft", &err, &r0)
	return
}

func (f Drafts) CreateAdditionalProvisionalDraft(a0 context.Context, a1 competios.ProvisionalCreateAdditionalDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.CreateAdditionalProvisionalDraft(a0, a1, a2)
	f.Script.Results("CreateAdditionalProvisionalDraft", &err, &r0)
	return
}

func (f Drafts) GetProvisionalDraft(a0 context.Context, a1 competios.DraftOwner, a2 competios.DraftID, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.ProvisionalDraftRepository.GetProvisionalDraft(a0, a1, a2, a3)
	f.Script.Results("GetProvisionalDraft", &err, &r0)
	return
}

func (f Drafts) ListProvisionalDrafts(a0 context.Context, a1 competios.DraftOwner, a2 time.Time) (r0 []*competios.Draft, err error) {
	r0, err = f.ProvisionalDraftRepository.ListProvisionalDrafts(a0, a1, a2)
	f.Script.Results("ListProvisionalDrafts", &err, &r0)
	return
}

func (f Drafts) GetProvisionalPrimaryDraft(a0 context.Context, a1 competios.DraftOwner, a2 string, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.ProvisionalDraftRepository.GetProvisionalPrimaryDraft(a0, a1, a2, a3)
	f.Script.Results("GetProvisionalPrimaryDraft", &err, &r0)
	return
}

func (f Drafts) UpdateProvisionalDraft(a0 context.Context, a1 competios.ProvisionalDraftUpdateCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.UpdateProvisionalDraft(a0, a1, a2)
	f.Script.Results("UpdateProvisionalDraft", &err, &r0)
	return
}

func (f Drafts) AbandonProvisionalDraft(a0 context.Context, a1 competios.ProvisionalDraftAbandonCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.AbandonProvisionalDraft(a0, a1, a2)
	f.Script.Results("AbandonProvisionalDraft", &err, &r0)
	return
}

func (f Drafts) GetProvisionalDraftRulesetPin(a0 context.Context, a1 competios.DraftOwner, a2 competios.DraftID) (r0 string, err error) {
	r0, err = f.ProvisionalDraftRepository.GetProvisionalDraftRulesetPin(a0, a1, a2)
	f.Script.Results("GetProvisionalDraftRulesetPin", &err, &r0)
	return
}

func (f Drafts) GetProvisionalDraftCreationReceipt(a0 context.Context, a1 competios.DraftOwner, a2 string, a3 competios.DraftCreationAction, a4 string) (r0 competios.DraftCreationReceipt, err error) {
	r0, err = f.ProvisionalDraftRepository.GetProvisionalDraftCreationReceipt(a0, a1, a2, a3, a4)
	f.Script.Results("GetProvisionalDraftCreationReceipt", &err, &r0)
	return
}

func (f Drafts) GetProvisionalDraftMutationResult(a0 context.Context, a1 competios.DraftOwner, a2 competios.DraftID, a3 string) (r0 competios.DraftMutationResult, err error) {
	r0, err = f.ProvisionalDraftRepository.GetProvisionalDraftMutationResult(a0, a1, a2, a3)
	f.Script.Results("GetProvisionalDraftMutationResult", &err, &r0)
	return
}

func (f Drafts) ClaimAndSubmitDraft(a0 context.Context, a1 competios.DraftClaimAndSubmitCommand, a2 time.Time) (r0 competios.DraftSubmissionOutcome, err error) {
	r0, err = f.ProvisionalDraftRepository.ClaimAndSubmitDraft(a0, a1, a2)
	f.Script.Results("ClaimAndSubmitDraft", &err, &r0)
	return
}
