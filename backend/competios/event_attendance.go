package competios

import (
	"context"
	"sort"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// MaxAttendanceProjectionBatch bounds one worker pass. Attendance projection
// is at-least-once background work, never a request-time dependency, so a
// bounded page is enough and an unbounded scan would be a liability.
const MaxAttendanceProjectionBatch = 64

// AttendanceStatusView is the safe answer an organiser or a public page may
// read. It carries the Entry it belongs to and the projected status and
// deliberately no invitation token, link or contact detail: Competios does not
// hold RSVP authority and so cannot hand any out.
type AttendanceStatusView struct {
	EntryID      EntryID                   `json:"entryId"`
	TournamentID TournamentID              `json:"tournamentId"`
	State        AttendanceProjectionState `json:"state"`
	Status       string                    `json:"status,omitempty"`
	UpdatedAt    time.Time                 `json:"updatedAt"`
}

type AttendanceProjectionStats struct {
	Scanned   int
	Delivered int
	Revoked   int
}

// ensureAttendanceIntention records the durable intention to invite exactly
// one enrolled Entry. It is called after the Entry exists and never before, it
// is idempotent, and a Competition that placed the Entry on the waitlist or
// recorded a withdrawal produces no row at all.
func (s *EventRegistrationService) ensureAttendanceIntention(ctx context.Context, receipt EventRegistrationReceipt, child RegistrationChildReceipt) error {
	if child.Outcome.Status != RegistrationChildSucceeded || child.Outcome.EntryID == "" {
		return nil
	}
	competition, err := s.competitions.GetCompetition(ctx, child.Plan.CompetitionID)
	if err != nil || competition == nil {
		return err
	}
	snapshot, err := competition.EntryLifecycleSnapshot(child.Outcome.EntryID)
	if err != nil || snapshot.State != EntryLifecycleEnrolled {
		return nil
	}
	now := s.now().UTC()
	record := AttendanceProjectionRecord{EntryID: child.Outcome.EntryID, EventID: receipt.EventID,
		TournamentID: child.Plan.TournamentID, CompetitionID: child.Plan.CompetitionID,
		RegistrationCommandID: receipt.CommandID, State: AttendanceProjectionPending, EnqueuedAt: now, UpdatedAt: now}
	if err = ValidateAttendanceProjectionRecord(record); err != nil {
		return err
	}
	_, _, err = s.registrations.EnqueueAttendanceProjection(ctx, record)
	return err
}

// EventAttendanceService drains the attendance outbox and reads back the safe
// projection. It is separate from registration on purpose: attendance may be
// unavailable, retried or entirely absent in a host without Eventius, and none
// of that may block or alter an Entry.
type EventAttendanceService struct {
	registrations EventRegistrationRepository
	events        EventRepository
	competitions  *Service
	projector     AttendanceProjector
	authorizer    EventOrganiserAuthorizer
	now           func() time.Time
}

func NewEventAttendanceService(
	registrations EventRegistrationRepository,
	events EventRepository,
	competitions *Service,
	projector AttendanceProjector,
	authorizer EventOrganiserAuthorizer,
	now func() time.Time,
) (*EventAttendanceService, error) {
	if registrations == nil || events == nil || competitions == nil || authorizer == nil {
		return nil, ErrPortNotConfigured
	}
	if now == nil {
		now = time.Now
	}
	return &EventAttendanceService{registrations: registrations, events: events, competitions: competitions,
		projector: projector, authorizer: authorizer, now: now}, nil
}

// ProjectPendingAttendance is the durable outbox drain. Every call is safe to
// repeat and safe to run concurrently with another worker: ensure and revoke
// are externally keyed by the Entry, and settling a row that another worker
// already settled is a no-op under the transition rule.
func (s *EventAttendanceService) ProjectPendingAttendance(ctx context.Context, limit int) (AttendanceProjectionStats, error) {
	if s == nil || s.projector == nil {
		return AttendanceProjectionStats{}, ErrPortNotConfigured
	}
	if limit < 1 || limit > MaxAttendanceProjectionBatch {
		limit = MaxAttendanceProjectionBatch
	}
	pending, err := s.registrations.ListPendingAttendanceProjections(ctx, limit)
	if err != nil {
		return AttendanceProjectionStats{}, err
	}
	stats := AttendanceProjectionStats{Scanned: len(pending)}
	for _, record := range pending {
		switch record.State {
		case AttendanceProjectionPending:
			// Only an Entry that is enrolled right now is inviteable. One that
			// withdrew between enqueue and this pass is revoked instead.
			invitee, enrolled, checkErr := s.attendanceInvitee(ctx, record)
			if checkErr != nil {
				return stats, checkErr
			}
			if !enrolled {
				if _, err = s.registrations.SettleAttendanceProjection(ctx, record.EntryID, AttendanceProjectionRevokePending,
					record.Projection, s.now().UTC()); err != nil {
					return stats, err
				}
				continue
			}
			projection, ensureErr := s.projector.EnsureAttendanceInvitation(ctx, attendanceRequest(record, invitee))
			if ensureErr != nil {
				return stats, ensureErr
			}
			if err = ValidateSafeAttendanceProjection(projection); err != nil {
				return stats, err
			}
			if _, err = s.registrations.SettleAttendanceProjection(ctx, record.EntryID, AttendanceProjectionDelivered,
				projection, s.now().UTC()); err != nil {
				return stats, err
			}
			stats.Delivered++
		case AttendanceProjectionRevokePending:
			invitee, _, inviteeErr := s.attendanceInvitee(ctx, record)
			if inviteeErr != nil {
				return stats, inviteeErr
			}
			projection, revokeErr := s.projector.RevokeAttendanceInvitation(ctx, attendanceRequest(record, invitee))
			if revokeErr != nil {
				return stats, revokeErr
			}
			if err = ValidateSafeAttendanceProjection(projection); err != nil {
				return stats, err
			}
			if _, err = s.registrations.SettleAttendanceProjection(ctx, record.EntryID, AttendanceProjectionRevoked,
				projection, s.now().UTC()); err != nil {
				return stats, err
			}
			stats.Revoked++
		}
	}
	return stats, nil
}

// RefreshEventAttendance re-reads the current RSVP answers for one Event. It
// is an explicit organiser command rather than a side effect of reading,
// because a read that mutates is a read nobody can cache.
func (s *EventAttendanceService) RefreshEventAttendance(ctx context.Context, caller contract4competios.CallerContext, eventID EventID) ([]AttendanceStatusView, error) {
	records, err := s.organiserAttendanceRecords(ctx, caller, eventID)
	if err != nil {
		return nil, err
	}
	if s.projector == nil {
		return attendanceStatusViews(records), nil
	}
	refreshed := make([]AttendanceProjectionRecord, 0, len(records))
	for _, record := range records {
		if record.State != AttendanceProjectionDelivered {
			refreshed = append(refreshed, record)
			continue
		}
		invitee, _, inviteeErr := s.attendanceInvitee(ctx, record)
		if inviteeErr != nil {
			return nil, inviteeErr
		}
		projection, ensureErr := s.projector.EnsureAttendanceInvitation(ctx, attendanceRequest(record, invitee))
		if ensureErr != nil {
			return nil, ensureErr
		}
		if err = ValidateSafeAttendanceProjection(projection); err != nil {
			return nil, err
		}
		updated, settleErr := s.registrations.SettleAttendanceProjection(ctx, record.EntryID, AttendanceProjectionDelivered,
			projection, s.now().UTC())
		if settleErr != nil {
			return nil, settleErr
		}
		refreshed = append(refreshed, updated)
	}
	return attendanceStatusViews(refreshed), nil
}

// RequestAttendanceRevocation is how a withdrawal or an Event cancellation
// reaches attendance. It only queues the intention: refund remains Bookius and
// Paymentus policy, Entry history remains Competios-owned, and neither
// workflow commands the other.
func (s *EventAttendanceService) RequestAttendanceRevocation(ctx context.Context, caller contract4competios.CallerContext, eventID EventID, entryID EntryID) (AttendanceStatusView, error) {
	records, err := s.organiserAttendanceRecords(ctx, caller, eventID)
	if err != nil {
		return AttendanceStatusView{}, err
	}
	for _, record := range records {
		if record.EntryID != entryID {
			continue
		}
		if record.State == AttendanceProjectionRevoked || record.State == AttendanceProjectionRevokePending {
			return attendanceStatusView(record), nil
		}
		updated, settleErr := s.registrations.SettleAttendanceProjection(ctx, entryID, AttendanceProjectionRevokePending,
			record.Projection, s.now().UTC())
		if settleErr != nil {
			return AttendanceStatusView{}, settleErr
		}
		return attendanceStatusView(updated), nil
	}
	return AttendanceStatusView{}, ErrAttendanceProjectionMissing
}

func (s *EventAttendanceService) OrganiserEventAttendance(ctx context.Context, caller contract4competios.CallerContext, eventID EventID) ([]AttendanceStatusView, error) {
	records, err := s.organiserAttendanceRecords(ctx, caller, eventID)
	if err != nil {
		return nil, err
	}
	return attendanceStatusViews(records), nil
}

// PublicEventAttendanceCounts is the anonymous-safe answer: how many invited
// participants replied each way, with no Entry identity attached.
func (s *EventAttendanceService) PublicEventAttendanceCounts(ctx context.Context, eventID EventID) (map[string]int, error) {
	record, err := s.events.GetEvent(ctx, eventID)
	if err != nil || record.Event == nil || record.Event.Lifecycle != EventLifecyclePublished ||
		record.Event.Visibility != VisibilityPublic {
		return nil, ErrEventNotFound
	}
	records, err := s.registrations.ListEventAttendanceProjections(ctx, eventID)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int, 4)
	for _, value := range records {
		if value.State != AttendanceProjectionDelivered || value.Projection.Status == "" {
			continue
		}
		counts[value.Projection.Status]++
	}
	return counts, nil
}

func (s *EventAttendanceService) organiserAttendanceRecords(ctx context.Context, caller contract4competios.CallerContext, eventID EventID) ([]AttendanceProjectionRecord, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return nil, err
	}
	record, err := s.events.GetEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, record.Event.OwnerSpaceID); err != nil {
		return nil, err
	}
	return s.registrations.ListEventAttendanceProjections(ctx, eventID)
}

// attendanceInvitee names who one row's invitation belongs to and says whether
// the Entry is inviteable right now. The invitee is read from the Competition
// rather than stored on the row, so a revocation always addresses the same
// participant the ensure did, and Competios keeps one copy of that fact.
func (s *EventAttendanceService) attendanceInvitee(ctx context.Context, record AttendanceProjectionRecord) (ParticipantID, bool, error) {
	competition, err := s.competitions.GetCompetition(ctx, record.CompetitionID)
	if err != nil {
		return "", false, err
	}
	snapshot, err := competition.EntryLifecycleSnapshot(record.EntryID)
	if err != nil {
		return "", false, nil
	}
	return snapshot.ParticipantID, snapshot.State == EntryLifecycleEnrolled, nil
}

func attendanceRequest(record AttendanceProjectionRecord, invitee ParticipantID) AttendanceInvitationRequest {
	requestID, _ := derivedIdentity(attendanceRequestIdentityDomain, "atn", record.RegistrationCommandID, string(record.EntryID))
	return AttendanceInvitationRequest{RequestID: requestID, EventID: record.EventID, TournamentID: record.TournamentID,
		CompetitionID: record.CompetitionID, EntryID: record.EntryID, ParticipantID: invitee}
}

func attendanceStatusView(record AttendanceProjectionRecord) AttendanceStatusView {
	return AttendanceStatusView{EntryID: record.EntryID, TournamentID: record.TournamentID, State: record.State,
		Status: record.Projection.Status, UpdatedAt: record.UpdatedAt}
}

func attendanceStatusViews(records []AttendanceProjectionRecord) []AttendanceStatusView {
	result := make([]AttendanceStatusView, 0, len(records))
	for _, record := range records {
		result = append(result, attendanceStatusView(record))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].EntryID < result[j].EntryID })
	return result
}
