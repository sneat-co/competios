package competiostest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

type SchedulingPortFactory func() competios.SchedulingPort

// CheckSchedulingPort verifies the durable command semantics required when
// Competios reserves a scheduling request before invoking an external service.
func CheckSchedulingPort(factory SchedulingPortFactory) []error {
	return runChecks(factory, checkSchedulingPort)
}

func checkSchedulingPort(port competios.SchedulingPort) []error {
	ctx := context.Background()
	contest := competios.Contest{ID: "contest-1"}
	windowStart := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	windowEnd := windowStart.Add(24 * time.Hour)
	deadline := windowStart.Add(12 * time.Hour)
	first, err := port.CreateSchedulingRequest(
		ctx,
		"schedule-command",
		"competition-1",
		contest,
		windowStart,
		windowEnd,
		deadline,
	)
	if err != nil {
		return []error{fmt.Errorf("first scheduling request: %w", err)}
	}
	if first == "" {
		return []error{errors.New("first scheduling request returned an empty ID")}
	}
	replay, err := port.CreateSchedulingRequest(
		ctx,
		"schedule-command",
		"competition-1",
		contest,
		windowStart,
		windowEnd,
		deadline,
	)
	var violations []error
	if err != nil {
		violations = append(violations, fmt.Errorf("scheduling replay: %w", err))
	} else if replay != first {
		violations = append(violations, fmt.Errorf(
			"scheduling replay ID = %q, want %q",
			replay,
			first,
		))
	}
	if _, err = port.CreateSchedulingRequest(
		ctx,
		"schedule-command",
		"competition-1",
		contest,
		windowStart.Add(time.Hour),
		windowEnd,
		deadline,
	); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf(
			"conflicting scheduling request error = %v, want ErrCommandConflict",
			err,
		))
	}
	contest.Scheduling = competios.SchedulingDetails{
		RequestID:      first,
		Status:         competios.SchedulingStatusNegotiating,
		WindowStartsAt: windowStart,
		WindowEndsAt:   windowEnd,
		DeadlineAt:     deadline,
	}
	if err = port.AuthorizeScheduleConfirmation(
		ctx,
		"confirm-command",
		"competition-1",
		contest,
		windowStart.Add(time.Hour),
	); err != nil {
		violations = append(
			violations,
			fmt.Errorf("valid schedule confirmation rejected: %w", err),
		)
	}
	if err = port.AuthorizeScheduleConfirmation(
		ctx,
		"invalid-confirm-command",
		"competition-1",
		contest,
		windowEnd.Add(time.Hour),
	); err == nil {
		violations = append(
			violations,
			errors.New("out-of-window schedule confirmation was authorized"),
		)
	}
	distinctContest := competios.Contest{ID: "contest-2"}
	distinctID, err := port.CreateSchedulingRequest(
		ctx,
		"schedule-command-distinct",
		"competition-1",
		distinctContest,
		windowStart,
		windowEnd,
		deadline,
	)
	if err != nil {
		violations = append(violations, fmt.Errorf("distinct scheduling request: %w", err))
	} else if distinctID == "" || distinctID == first {
		violations = append(violations, fmt.Errorf(
			"distinct scheduling request ID = %q, first = %q",
			distinctID,
			first,
		))
	}
	return violations
}
