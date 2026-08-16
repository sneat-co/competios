package competios

import "errors"

var (
	ErrInvalidCompetition         = errors.New("competios: invalid competition")
	ErrInvalidFormat              = errors.New("competios: invalid format")
	ErrInvalidEntry               = errors.New("competios: invalid entry")
	ErrInvalidResult              = errors.New("competios: invalid result")
	ErrInvalidCommand             = errors.New("competios: invalid command")
	ErrInvalidSeeding             = errors.New("competios: invalid seeding")
	ErrCompetitionStaleVersion    = errors.New("competios: stale competition version")
	ErrCompetitionNotFound        = errors.New("competios: competition not found")
	ErrCompetitionAlreadyExists   = errors.New("competios: competition already exists")
	ErrCompetitionNotEnrolling    = errors.New("competios: competition is not enrolling")
	ErrCompetitionNotLocked       = errors.New("competios: competition is not locked")
	ErrCompetitionUnderfilled     = errors.New("competios: competition is underfilled")
	ErrCompetitionFull            = errors.New("competios: competition is full")
	ErrEntryNotFound              = errors.New("competios: entry not found")
	ErrDuplicateParticipant       = errors.New("competios: participant is already enrolled")
	ErrDuplicateRosterMember      = errors.New("competios: roster member appears on multiple teams")
	ErrContestNotFound            = errors.New("competios: contest not found")
	ErrContestNotReady            = errors.New("competios: contest participants are not resolved")
	ErrInvalidSchedule            = errors.New("competios: invalid contest schedule")
	ErrScheduleNotNegotiating     = errors.New("competios: contest schedule is not being negotiated")
	ErrScheduleNotConfirmed       = errors.New("competios: contest schedule is not confirmed")
	ErrInvalidLineup              = errors.New("competios: invalid contest lineup")
	ErrContestAlreadyScheduled    = errors.New("competios: contest scheduling already requested")
	ErrLineupsAlreadyLocked       = errors.New("competios: contest lineups already locked")
	ErrContestAlreadyStarted      = errors.New("competios: contest already started")
	ErrContestNotStarted          = errors.New("competios: contest has not started")
	ErrPortNotConfigured          = errors.New("competios: required application port is not configured")
	ErrResultAlreadyFinal         = errors.New("competios: contest already has a final result")
	ErrQualificationTie           = errors.New("competios: tie crosses the qualification cutoff")
	ErrCommandConflict            = errors.New("competios: command ID reused with a different payload")
	ErrInvalidAdjudication        = errors.New("competios: invalid adjudication")
	ErrEntryAlreadyWithdrawn      = errors.New("competios: entry already withdrawn")
	ErrWithdrawalConflict         = errors.New("competios: withdrawal conflicts with an unresolved withdrawal")
	ErrExternalOperationPending   = errors.New("competios: external operation is pending")
	ErrInvalidEventRecord         = errors.New("competios: invalid Event or Tournament record")
	ErrInvalidEventClassification = errors.New("competios: invalid Event sport or tag classification")
	ErrInvalidParticipationOffer  = errors.New("competios: invalid Tournament participation offer")
	ErrEventNotFound              = errors.New("competios: Event not found")
	ErrTournamentNotFound         = errors.New("competios: Tournament not found")
	ErrEventMappingConflict       = errors.New("competios: Event or Tournament mapping conflict")
	ErrEventStaleVersion          = errors.New("competios: stale Event or Tournament version")
)

var (
	ErrInvalidSeriesRecord        = errors.New("competios: invalid Series record")
	ErrInvalidSeriesCommand       = errors.New("competios: invalid Series command")
	ErrInvalidSeriesScoringPolicy = errors.New("competios: invalid Series scoring policy reference")
	ErrSeriesNotFound             = errors.New("competios: Series not found")
	ErrSeriesAlreadyExists        = errors.New("competios: Series already exists")
	ErrSeriesStaleVersion         = errors.New("competios: stale Series version")
	ErrSeriesRouteConflict        = errors.New("competios: Series season key or edition route is already taken")
	// ErrSeriesEventNotTerminal is the first-release attachment gate: only a
	// completed Event with no pending result, adjudication or external
	// operation may become an edition.
	ErrSeriesEventNotTerminal = errors.New("competios: Event is not a completed attachment source")
	// ErrSeriesAssignmentFinal is the audited rejection every reattachment,
	// cross-Series move, season change and route reassignment receives.
	ErrSeriesAssignmentFinal = errors.New("competios: Series assignment and route vocabulary are final")
)

var (
	ErrInvalidRegistrationCommand   = errors.New("competios: invalid Event registration command")
	ErrRegistrationSelectionInvalid = errors.New("competios: Event registration selection is not registerable")
	ErrRegistrationNotFound         = errors.New("competios: Event registration not found")
	ErrRegistrationOutcomeFinal     = errors.New("competios: Event registration outcome is already final")
	ErrRegistrationAttemptNotFound  = errors.New("competios: paid participation attempt not found")
	// ErrRegistrationPaymentExpired is the late-payment answer. It is a refund
	// obligation for Bookius and, in Competios, the guarantee that no Entry was
	// created for the settlement that arrived after the hold died.
	ErrRegistrationPaymentExpired  = errors.New("competios: participation payment arrived after its hold expired")
	ErrInvalidAttendanceProjection = errors.New("competios: invalid attendance projection")
	ErrAttendanceProjectionMissing = errors.New("competios: attendance projection not found")
)

var (
	ErrEntryTransitionNotAllowed    = errors.New("competios: entry transition is not allowed")
	ErrEnrollmentInvitationRequired = errors.New("competios: enrolment requires an invitation")
)

var (
	// ErrInvalidExecutionPolicy is returned when an execution policy is absent,
	// structurally malformed, or does not satisfy its kind-specific invariants
	// (e.g. a run window with start >= end, or a missing payload pointer).
	ErrInvalidExecutionPolicy = errors.New("competios: invalid execution policy")

	// ErrExecutionPolicyImmutable is returned when a caller attempts to change
	// the execution policy after enrolment has been locked. The policy is frozen
	// atomically with the competition terms and is never writable afterwards.
	ErrExecutionPolicyImmutable = errors.New("competios: execution policy is immutable after lock")

	// ErrExecutionPolicyRequired is returned when lockEnrollment is called
	// without an execution policy having been set on the competition.
	ErrExecutionPolicyRequired = errors.New("competios: execution policy must be set before lock")

	// ErrExecutionPolicyMismatch is returned when a lifecycle operation that
	// belongs to one execution profile is attempted on a competition frozen
	// under the opposite profile. It makes cross-profile state impossible to
	// produce at the service layer, not just rejected at validation time.
	// Examples: calling RequestScheduling on a provider-executed competition or
	// calling LaunchProviderExecutedContest on a participant-scheduled one.
	ErrExecutionPolicyMismatch = errors.New("competios: operation is not permitted for this competition's execution policy")
)
