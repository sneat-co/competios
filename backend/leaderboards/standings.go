package leaderboards

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
	"sort"
	"time"
)

type Participant struct {
	Handle          string    `firestore:"participantHandle"`
	SubjectRef      string    `firestore:"userRef"`
	Label           string    `firestore:"label"`
	Visible         bool      `firestore:"publicationConsent"`
	IdentityVersion int64     `firestore:"identityVersion"`
	LastWithdrawal  time.Time `firestore:"lastEffectiveWithdrawalAt"`
	FenceOperation  string    `firestore:"fenceOperation,omitempty"`
	Bindings        int       `firestore:"bindingCount"`
}

type Row struct {
	Handle        string        `json:"publicParticipantHandle"`
	Label         string        `json:"displayLabel"`
	Rank          int64         `json:"rank"`
	Points        int64         `json:"points"`
	Places        map[int]int64 `json:"places"`
	Played        int64         `json:"played"`
	Wins          int64         `json:"wins"`
	WinPercentage *float64      `json:"winPercentage"`
	Drops         int64         `json:"drops"`
	Walkovers     int64         `json:"walkovers"`
}

// AddSeat applies one effective result's contribution. Callers discard the
// copy on error; negative deltas compensate a replaced or voided revision.
func (r Row) AddSeat(seat Seat, delta int64) (Row, error) {
	if (delta != 1 && delta != -1) || seat.Points < 0 || seat.Points > MaxPoints {
		return Row{}, ErrInvalid
	}
	var err error
	if r.Points, err = increment(r.Points, seat.Points*delta); err != nil {
		return Row{}, err
	}
	if r.Played, err = increment(r.Played, delta); err != nil {
		return Row{}, err
	}
	switch seat.Status {
	case Dropped:
		r.Drops, err = increment(r.Drops, delta)
	case Walkover:
		r.Walkovers, err = increment(r.Walkovers, delta)
	case Placed:
		if seat.Place == nil || *seat.Place < 1 || *seat.Place > MaxSeats {
			return Row{}, ErrInvalid
		}
		r.Places = clonePlaces(r.Places)
		count, countErr := increment(r.Places[*seat.Place], delta)
		if countErr != nil {
			return Row{}, countErr
		}
		if count == 0 {
			delete(r.Places, *seat.Place)
		} else {
			r.Places[*seat.Place] = count
		}
		if *seat.Place == 1 {
			r.Wins, err = increment(r.Wins, delta)
		}
	default:
		return Row{}, ErrInvalid
	}
	return r, err
}

func clonePlaces(src map[int]int64) map[int]int64 {
	dst := make(map[int]int64, len(src))
	for place, count := range src {
		dst[place] = count
	}
	return dst
}

func increment(value, delta int64) (int64, error) {
	if value < 0 || delta > 0 && value > math.MaxInt64-delta || delta < 0 && value < -delta {
		return 0, ErrConflict
	}
	return value + delta, nil
}

// Rank derives shared competition ranks; a handle only resolves page order.
func Rank(rows []Row) []Row {
	result := slices.Clone(rows)
	slices.SortFunc(result, func(a, b Row) int {
		if order := cmp.Compare(b.Points, a.Points); order != 0 {
			return order
		}
		return cmp.Compare(a.Handle, b.Handle)
	})
	for i := range result {
		row := &result[i]
		if i == 0 || result[i-1].Points != row.Points {
			row.Rank = int64(i) + 1
		} else {
			row.Rank = result[i-1].Rank
		}
		if len(row.Places) == 0 {
			row.Places = map[int]int64{}
		}
		if row.Played > 0 && row.Wins >= 0 && row.Wins <= row.Played {
			played := uint64(row.Played)
			high, low := bits.Mul64(uint64(row.Wins), 1000)
			rounded, remainder := bits.Div64(high, low, played)
			if remainder >= played-remainder {
				rounded++
			}
			pct := float64(rounded) / 10
			row.WinPercentage = &pct
		}
	}
	return result
}

// Change represents a validated privacy edit against a base row ordinal.
type Change struct {
	Ordinal  int
	Points   int64
	Excluded bool
	Label    string
}

type Overlay struct {
	ByOrdinal      map[int]Change
	ExcludedPoints []int64
}

func NewOverlay(changes []Change) (Overlay, error) {
	if len(changes) > 256 {
		return Overlay{}, ErrUnavailable
	}
	o := Overlay{ByOrdinal: make(map[int]Change, len(changes))}
	for _, change := range changes {
		if change.Ordinal < 0 {
			return Overlay{}, ErrUnavailable
		}
		if _, exists := o.ByOrdinal[change.Ordinal]; exists {
			return Overlay{}, ErrUnavailable
		}
		o.ByOrdinal[change.Ordinal] = change
		if change.Excluded {
			o.ExcludedPoints = append(o.ExcludedPoints, change.Points)
		}
	}
	slices.Sort(o.ExcludedPoints)
	return o, nil
}

func (o Overlay) Apply(ordinal int, row Row) (Row, bool) {
	if change, ok := o.ByOrdinal[ordinal]; ok {
		if change.Excluded {
			return Row{}, false
		}
		row.Label = change.Label
	}
	higher := len(o.ExcludedPoints) - sort.Search(len(o.ExcludedPoints), func(i int) bool { return o.ExcludedPoints[i] > row.Points })
	row.Rank -= int64(higher)
	return row, true
}
