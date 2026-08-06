// Package series contains the game-agnostic tournament-series and creator
// programme domain. It deliberately owns no Space membership, role, or
// official-association data; those facts are resolved through trusted ports.
package series

import "errors"

var (
	ErrInvalidSeries                     = errors.New("series: invalid series")
	ErrSeriesNotFound                    = errors.New("series: series not found")
	ErrSeriesAlreadyExists               = errors.New("series: series already exists")
	ErrSeriesSlugTaken                   = errors.New("series: series slug already exists")
	ErrInvalidCommand                    = errors.New("series: invalid command")
	ErrCommandConflict                   = errors.New("series: command ID reused with a different payload")
	ErrStaleVersion                      = errors.New("series: stale aggregate version")
	ErrApplicationNotFound               = errors.New("series: creator application not found")
	ErrApplicationExists                 = errors.New("series: creator application already exists")
	ErrInvalidTransition                 = errors.New("series: invalid lifecycle transition")
	ErrCapacityReached                   = errors.New("series: confirmed creator capacity reached")
	ErrPrivateRetentionNotDue            = errors.New("series: private-data retention deadline has not elapsed")
	ErrNotPubliclyListable               = errors.New("series: creator is not publicly listable")
	ErrPortNotConfigured                 = errors.New("series: required port is not configured")
	ErrUnauthorized                      = errors.New("series: unauthorized")
	ErrReferenceBootstrapCommandConflict = errors.New("series: reference bootstrap command ID reused with a different payload")
	ErrReferenceBootstrapAuthority       = errors.New("series: reference bootstrap authority is no longer current")
	ErrEditionNotFound                   = errors.New("series: edition not found")
	ErrEditionTargetConflict             = errors.New("series: edition target competition conflict")
)
