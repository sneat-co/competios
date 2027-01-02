// Package leaderboards owns standings derived from provider-finalized ordinary games.
package leaderboards

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalid            = errors.New("invalid")
	ErrNotFound           = errors.New("not_found")
	ErrConflict           = errors.New("conflict")
	ErrStale              = errors.New("stale")
	ErrUnavailable        = errors.New("unavailable")
	ErrPublicationBlocked = fmt.Errorf("publication_blocked: %w", ErrUnavailable)
	ErrRestart            = errors.New("restart_required")
	ErrThrottled          = errors.New("throttled")
	ErrWindow             = errors.New("unavailable_window")
)

const MaxSeats = 64
const MaxPoints = 1_000_000

type Period string

const (
	Week  Period = "week"
	Month Period = "month"
	Year  Period = "year"
)

type Window struct {
	Period Period
	Start  time.Time
	End    time.Time
}

func CalendarWindow(period Period, at time.Time) (Window, error) {
	if !utcInstant(at) {
		return Window{}, ErrInvalid
	}
	start := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	var end time.Time
	switch period {
	case Week:
		start = start.AddDate(0, 0, -(int(start.Weekday())+6)%7)
		end = start.AddDate(0, 0, 7)
	case Month:
		start = start.AddDate(0, 0, 1-start.Day())
		end = start.AddDate(0, 1, 0)
	case Year:
		start = time.Date(start.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		end = start.AddDate(1, 0, 0)
	default:
		return Window{}, ErrInvalid
	}
	return Window{period, start, end}, nil
}

func utcInstant(at time.Time) bool {
	_, offset := at.Zone()
	return !at.IsZero() && offset == 0
}

type OutcomeKind string
type SeatStatus string

const (
	Result   OutcomeKind = "result"
	Void     OutcomeKind = "void"
	Placed   SeatStatus  = "placed"
	Dropped  SeatStatus  = "dropped"
	Walkover SeatStatus  = "walkover"
)

type Seat struct {
	Seat      string     `json:"seat" firestore:"seat"`
	SubjectID string     `json:"subjectId,omitempty" firestore:"subject,omitempty"`
	Status    SeatStatus `json:"status" firestore:"status"`
	Place     *int       `json:"place,omitempty" firestore:"place,omitempty"`
	Points    int64      `json:"points" firestore:"points"`
}

// UnmarshalJSON distinguishes an explicit zero award from an omitted award
// while keeping nested entries under the same strict wire field policy.
func (s *Seat) UnmarshalJSON(raw []byte) error {
	type seatFields Seat
	wire := struct {
		*seatFields
		Award *int64 `json:"points"`
	}{seatFields: (*seatFields)(s)}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil || wire.Award == nil {
		return ErrInvalid
	}
	s.Points = *wire.Award
	return nil
}

type Outcome struct {
	BoardID          string      `json:"boardId" firestore:"boardRef"`
	ProviderID       string      `json:"providerId" firestore:"providerId"`
	GameID           string      `json:"gameId" firestore:"gameId"`
	RulesetID        string      `json:"rulesetId" firestore:"rulesetId"`
	Revision         int64       `json:"revision" firestore:"revision"`
	PreviousRevision *int64      `json:"previousRevision,omitempty" firestore:"previousRevision,omitempty"`
	FinishedAt       time.Time   `json:"finishedAt" firestore:"finishedAt"`
	Kind             OutcomeKind `json:"kind" firestore:"kind"`
	Entries          []Seat      `json:"entries" firestore:"entries"`
}

type GameKey struct {
	BoardID    string
	ProviderID string
	GameID     string
}

func (o Outcome) Key() GameKey { return GameKey{o.BoardID, o.ProviderID, o.GameID} }

type Board struct {
	ID                 string    `firestore:"boardId"`
	AudienceID         string    `firestore:"audience"`
	State              string    `firestore:"state"`
	FirstFinish        time.Time `firestore:"firstFinish"`
	MaxSeats           int       `firestore:"maxSeats"`
	MaxPoints          int64     `firestore:"maxPoints"`
	AdmissionDays      int       `firestore:"admissionDays"`
	RetentionDays      int       `firestore:"retentionDays"`
	ZeroUnplacedAwards bool      `firestore:"zeroUnplacedAwards"`
	IdentityGeneration int64     `firestore:"identityGeneration"`
	BindingGeneration  int64     `firestore:"bindingGeneration"`
}

type Grant struct {
	Enabled       bool     `firestore:"enabled"`
	Rulesets      []string `firestore:"rulesets"`
	DenyRevisions bool     `firestore:"denyRevisions"`
	DenyVoid      bool     `firestore:"denyVoid"`
}

func Identifier(value string) bool {
	if value == "" || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	return value != "." && value != ".." && !strings.ContainsFunc(value, func(r rune) bool { return r < '!' || r == 127 || r == '/' || r == '%' || r == '\\' })
}

func (key GameKey) Valid() bool {
	return Identifier(key.BoardID) && Identifier(key.ProviderID) && Identifier(key.GameID)
}

func Normalize(out Outcome, board Board) (Outcome, error) {
	if !out.Key().Valid() || out.BoardID != board.ID || !Identifier(out.RulesetID) ||
		!utcInstant(out.FinishedAt) || out.Revision < 1 ||
		(out.Revision == 1 && out.PreviousRevision != nil) ||
		(out.Revision > 1 && (out.PreviousRevision == nil || *out.PreviousRevision != out.Revision-1)) {
		return Outcome{}, ErrInvalid
	}
	out.FinishedAt = out.FinishedAt.UTC().Truncate(time.Microsecond)
	if out.Kind == Void {
		if out.Revision == 1 || out.Entries == nil || len(out.Entries) != 0 {
			return Outcome{}, ErrInvalid
		}
		return out, nil
	}
	maxSeats := board.MaxSeats
	if maxSeats <= 0 || maxSeats > MaxSeats {
		maxSeats = MaxSeats
	}
	if out.Kind != Result || len(out.Entries) < 2 || len(out.Entries) > maxSeats {
		return Outcome{}, ErrInvalid
	}
	out.Entries = slices.Clone(out.Entries)
	slices.SortFunc(out.Entries, func(a, b Seat) int { return cmp.Compare(a.Seat, b.Seat) })
	if !validSeats(out.Entries, board) {
		return Outcome{}, ErrInvalid
	}
	return out, nil
}

func validSeats(entries []Seat, board Board) bool {
	maxPoints := board.MaxPoints
	if maxPoints <= 0 || maxPoints > MaxPoints {
		maxPoints = MaxPoints
	}
	subjects := make(map[string]bool)
	var places []int
	var walkovers int
	for i, entry := range entries {
		if !Identifier(entry.Seat) || i > 0 && entry.Seat == entries[i-1].Seat ||
			entry.Points < 0 || entry.Points > maxPoints {
			return false
		}
		if entry.SubjectID != "" {
			if !Identifier(entry.SubjectID) || subjects[entry.SubjectID] {
				return false
			}
			subjects[entry.SubjectID] = true
		}
		switch entry.Status {
		case Placed:
			if entry.Place == nil || *entry.Place < 1 {
				return false
			}
			places = append(places, *entry.Place)
		case Dropped, Walkover:
			if entry.Place != nil || board.ZeroUnplacedAwards && entry.Points != 0 {
				return false
			}
			if entry.Status == Walkover {
				walkovers++
			}
		default:
			return false
		}
	}
	if len(places) == 0 {
		return walkovers == 1
	}
	if walkovers != 0 {
		return false
	}
	slices.Sort(places)
	previous := 0
	for i, place := range places {
		if place != previous && place != i+1 {
			return false
		}
		previous = place
	}
	return true
}
