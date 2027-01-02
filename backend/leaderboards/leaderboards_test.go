package leaderboards

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"
)

func testPlace(n int) *int        { return &n }
func testRevision(n int64) *int64 { return &n }

func fixtureOutcome() Outcome {
	return Outcome{BoardID: "table", ProviderID: "provider", GameID: "game-01", RulesetID: "rules",
		Revision: 1, FinishedAt: time.Date(2027, 1, 3, 23, 59, 59, 0, time.UTC), Kind: Result, Entries: []Seat{
			{Seat: "D", Status: Placed, Place: testPlace(4), Points: 1},
			{Seat: "C", SubjectID: "player-c", Status: Placed, Place: testPlace(2), Points: 5},
			{Seat: "B", SubjectID: "player-b", Status: Placed, Place: testPlace(2), Points: 5},
			{Seat: "A", SubjectID: "player-a", Status: Placed, Place: testPlace(1), Points: 10},
		}}
}

func TestNormalizingOutcome(t *testing.T) {
	board := Board{ID: "table"}
	out, err := Normalize(fixtureOutcome(), board)
	if err != nil || out.Entries[0].Seat != "A" {
		t.Fatalf("Normalize valid result = %+v, %v", out, err)
	}
	cases := map[string]func(*Outcome){
		"wrong board":          func(o *Outcome) { o.BoardID = "other" },
		"bad key":              func(o *Outcome) { o.GameID = "bad/game" },
		"bad ruleset":          func(o *Outcome) { o.RulesetID = "" },
		"bad clock":            func(o *Outcome) { o.FinishedAt = o.FinishedAt.In(time.FixedZone("one", 3600)) },
		"wrong first revision": func(o *Outcome) { o.PreviousRevision = testRevision(1) },
		"wrong predecessor":    func(o *Outcome) { o.Revision = 3; o.PreviousRevision = testRevision(1) },
		"bad number":           func(o *Outcome) { o.Revision = 0 },
		"one seat":             func(o *Outcome) { o.Entries = o.Entries[:1] },
		"bad seat":             func(o *Outcome) { o.Entries[0].Seat = "" },
		"same seat":            func(o *Outcome) { o.Entries[0].Seat = o.Entries[1].Seat },
		"negative points":      func(o *Outcome) { o.Entries[0].Points = -1 },
		"excess points":        func(o *Outcome) { o.Entries[0].Points = MaxPoints + 1 },
		"bad subject":          func(o *Outcome) { o.Entries[0].SubjectID = " " },
		"duplicate subject":    func(o *Outcome) { o.Entries[0].SubjectID = o.Entries[1].SubjectID },
		"bad status":           func(o *Outcome) { o.Entries[0].Status = "other" },
		"missing place":        func(o *Outcome) { o.Entries[0].Place = nil },
		"zero place":           func(o *Outcome) { o.Entries[0].Place = testPlace(0) },
		"tie gap":              func(o *Outcome) { o.Entries[0].Place = testPlace(3) },
		"initial void":         func(o *Outcome) { o.Kind = Void; o.Entries = []Seat{} },
		"void with seats":      func(o *Outcome) { o.Kind = Void; o.Revision = 2; o.PreviousRevision = testRevision(1) },
		"void null seats":      func(o *Outcome) { o.Kind = Void; o.Revision = 2; o.PreviousRevision = testRevision(1); o.Entries = nil },
		"mixed walkover":       func(o *Outcome) { o.Entries[0].Status = Walkover; o.Entries[0].Place = nil },
		"drop with place":      func(o *Outcome) { o.Entries[0].Status = Dropped },
		"no eligible finish": func(o *Outcome) {
			for i := range o.Entries {
				o.Entries[i].Place = nil
				o.Entries[i].Status = Dropped
			}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := fixtureOutcome()
			mutate(&input)
			if _, err := Normalize(input, board); !errors.Is(err, ErrInvalid) {
				t.Fatalf("got %v", err)
			}
		})
	}
	void := fixtureOutcome()
	void.Revision, void.PreviousRevision, void.Kind, void.Entries = 2, testRevision(1), Void, []Seat{}
	if _, err := Normalize(void, board); err != nil {
		t.Fatal(err)
	}
	walk := fixtureOutcome()
	walk.Entries = []Seat{{Seat: "A", Status: Walkover, Points: 7}, {Seat: "B", Status: Dropped, Points: 2}}
	if _, err := Normalize(walk, board); err != nil {
		t.Fatal(err)
	}
	board.ZeroUnplacedAwards = true
	if _, err := Normalize(walk, board); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unplaced awards = %v", err)
	}
}

func TestUTCWindows(t *testing.T) {
	at := fixtureOutcome().FinishedAt
	for _, tc := range []struct {
		period     Period
		start, end string
	}{
		{Week, "2026-12-28", "2027-01-04"}, {Month, "2027-01-01", "2027-02-01"}, {Year, "2027-01-01", "2028-01-01"},
	} {
		got, err := CalendarWindow(tc.period, at)
		if err != nil || got.Start.Format(time.DateOnly) != tc.start || got.End.Format(time.DateOnly) != tc.end {
			t.Fatalf("Window %s = %+v, %v", tc.period, got, err)
		}
	}
	for _, input := range []struct {
		period Period
		at     time.Time
	}{{"month", time.Time{}}, {"other", at}} {
		if _, err := CalendarWindow(input.period, input.at); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Bad window = %v", err)
		}
	}
}

func TestRankingAndOverlay(t *testing.T) {
	var rows []Row
	for _, entry := range fixtureOutcome().Entries {
		row, err := (Row{Handle: entry.Seat, Label: entry.Seat}).AddSeat(entry, 1)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	ranked := Rank(rows)
	for i, want := range []int64{1, 2, 2, 4} {
		if ranked[i].Rank != want {
			t.Fatalf("Rank at %d = %d, want %d", i, ranked[i].Rank, want)
		}
	}
	overlay, err := NewOverlay([]Change{{Ordinal: 0, Points: 10, Excluded: true}, {Ordinal: 2, Label: "renamed"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int64{0, 1, 1, 3} {
		row, visible := overlay.Apply(i, ranked[i])
		if visible != (i != 0) || row.Rank != want || i == 2 && row.Label != "renamed" {
			t.Fatalf("Overlay row %d = %+v (%v)", i, row, visible)
		}
	}
	for _, changes := range [][]Change{make([]Change, 257), {{Ordinal: -1}}, {{Ordinal: 0}, {Ordinal: 0}}} {
		if _, err := NewOverlay(changes); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("Bad overlay = %v", err)
		}
	}
	standings, err := (Row{}).AddSeat(Seat{Status: Walkover, Points: 7}, 1)
	if err != nil || standings.Walkovers != 1 || standings.Played != 1 {
		t.Fatalf("Walkover = %+v, %v", standings, err)
	}
	standings, err = standings.AddSeat(Seat{Status: Dropped, Points: 2}, 1)
	if err != nil || standings.Drops != 1 || standings.Points != 9 {
		t.Fatalf("Drop = %+v, %v", standings, err)
	}
	standings, err = standings.AddSeat(Seat{Status: Dropped, Points: 2}, -1)
	if err != nil || standings.Drops != 0 || standings.Played != 1 {
		t.Fatalf("Reverse drop = %+v, %v", standings, err)
	}
	for _, bad := range []struct {
		row   Row
		seat  Seat
		delta int64
	}{
		{Row{}, Seat{}, 2}, {Row{}, Seat{Points: 1}, -1}, {Row{Points: math.MaxInt64}, Seat{Points: 1}, 1},
		{Row{}, Seat{Status: Placed}, 1}, {Row{}, Seat{Status: "other"}, 1},
		{Row{Played: 2}, Seat{Status: Placed, Place: testPlace(1)}, -1},
	} {
		if _, err = bad.row.AddSeat(bad.seat, bad.delta); err == nil {
			t.Fatalf("Invalid delta = %+v", bad)
		}
	}
}

func TestConsentOrderingAndCooldown(t *testing.T) {
	now := fixtureOutcome().FinishedAt
	part := Participant{IdentityVersion: 7}
	hidden, tightens, err := NextVisibility(part, VisibilityRequest{ExpectedVersion: 7}, now)
	if err != nil || tightens || hidden.IdentityVersion != 8 || !hidden.LastWithdrawal.IsZero() {
		t.Fatalf("Private hide = %+v, %v, %v", hidden, tightens, err)
	}
	if _, _, err = NextVisibility(hidden, VisibilityRequest{ExpectedVersion: 7, Visible: true}, now); !errors.Is(err, ErrStale) {
		t.Fatalf("Late opt-in = %v", err)
	}
	if stale, _, err := NextVisibility(hidden, VisibilityRequest{ExpectedVersion: 7}, now); err != nil || stale != hidden {
		t.Fatalf("Stale hide = %+v, %v", stale, err)
	}
	visible, _, err := NextVisibility(hidden, VisibilityRequest{ExpectedVersion: 8, Visible: true}, now)
	if err != nil || !visible.Visible || visible.IdentityVersion != 9 {
		t.Fatalf("Fresh opt-in = %+v, %v", visible, err)
	}
	if repeated, _, err := NextVisibility(visible, VisibilityRequest{ExpectedVersion: 9, Visible: true}, now); err != nil || repeated != visible {
		t.Fatalf("Repeated opt-in = %+v, %v", repeated, err)
	}
	withdrawn, changed, err := NextVisibility(visible, VisibilityRequest{ExpectedVersion: 8}, now)
	if err != nil || !changed || withdrawn.Visible || withdrawn.IdentityVersion != 10 || withdrawn.LastWithdrawal != now {
		t.Fatalf("Effective withdrawal = %+v, %v", withdrawn, err)
	}
	_, _, err = NextVisibility(withdrawn, VisibilityRequest{ExpectedVersion: 10, Visible: true}, now.Add(time.Hour))
	want := now.Add(24 * time.Hour)
	if retryAt := RetryAt(err); retryAt == nil || *retryAt != want {
		t.Fatalf("Cooldown = %v", err)
	}
	if _, _, err = NextVisibility(withdrawn, VisibilityRequest{ExpectedVersion: 10, Visible: true}, want); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"", " A", "A\nB", "A\u202eB", "A\u200bB"} {
		if ValidLabel(label) {
			t.Fatalf("Accepted invalid label %q", label)
		}
	}
	if !ValidLabel("Gamer 42") || !ValidLabel("A\u200cB") || !ValidLabel("A\u200dB") || DefaultLabel("abcdefghijk") != "Player abcdefghij" {
		t.Fatal("Unexpected label format")
	}
}

func TestExplicitSeatPointsAndExactRounding(t *testing.T) {
	var seat Seat
	if err := json.Unmarshal([]byte(`{"seat":"A","status":"dropped","points":0}`), &seat); err != nil ||
		seat.Seat != "A" || seat.Points != 0 || seat.Status != Dropped {
		t.Fatalf("Zero award = %+v, %v", seat, err)
	}
	for _, bad := range []string{
		`{"seat":"A","status":"dropped"}`,
		`{"seat":"A","status":"dropped","points":0,"other":0}`,
	} {
		if err := json.Unmarshal([]byte(bad), &seat); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Invalid seat = %v", err)
		}
	}
	rows := Rank([]Row{{Wins: 1, Played: 6}})
	if rows[0].WinPercentage == nil || *rows[0].WinPercentage != 16.7 {
		t.Fatalf("Exact rounding = %+v", rows[0])
	}
}
