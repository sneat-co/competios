package leaderboards

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

type stubState struct {
	Tx
	board           Board
	grant           Grant
	head            Head
	record          Revision
	err             error
	missingRevision bool
}

func (s stubState) Board(string) (Board, error)         { return s.board, s.err }
func (s stubState) Grant(string, string) (Grant, error) { return s.grant, s.err }
func (s stubState) Head(GameKey) (Head, error)          { return s.head, s.err }
func (s stubState) Revision(GameKey, int64) (Revision, error) {
	if s.missingRevision {
		return Revision{}, ErrNotFound
	}
	return s.record, s.err
}
func (s stubState) Revoked(string, string) (Tombstone, error) { return Tombstone{}, s.err }

type stubRepository struct{ tx Tx }

func (r stubRepository) Read(_ context.Context, f func(Tx) error) error   { return f(r.tx) }
func (r stubRepository) Update(_ context.Context, f func(Tx) error) error { return f(r.tx) }

type stubViews struct {
	Views
	page Page
	err  error
}

func (v stubViews) Serve(_ context.Context, _ Board, _ Window, _ PageSelection, _ string, deliver func(Page) error) error {
	if v.err != nil {
		return v.err
	}
	return deliver(v.page)
}
func (v stubViews) Status(context.Context, Board, Window, GameKey, int64) (WindowStatus, error) {
	return WindowStatus{}, v.err
}

type stubIdentity struct {
	Identity
	err error
}

func (i stubIdentity) AuthorizeBinding(context.Context, Principal, BindingRequest) error {
	return i.err
}

type stubQuota struct{ err error }

func (l stubQuota) Allow(context.Context, string, string, string) error { return l.err }

func serviceFixture(t *testing.T, tx Tx, views Views, identity Identity, limit RateLimiter, now func() time.Time) *Service {
	t.Helper()
	s, err := New(stubRepository{tx}, views, identity, limit, bytes.Repeat([]byte{9}, 32), now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestServiceBoundaryValidation(t *testing.T) {
	ctx := t.Context()
	input := fixtureOutcome()
	board := Board{ID: input.BoardID, State: "enabled", AudienceID: "owners"}
	tx := stubState{board: board, grant: Grant{Enabled: true, Rulesets: []string{input.RulesetID}}}
	s := serviceFixture(t, tx, stubViews{}, stubIdentity{err: ErrNotFound}, stubQuota{ErrThrottled}, nil)
	provider := Principal{ProviderID: input.ProviderID}
	viewer := Principal{ViewerRef: "viewer", AudienceKeys: []string{"owners"}}
	for _, tc := range []struct {
		name string
		want error
		call func() error
	}{
		{"missing service ports", ErrUnavailable, func() error { _, err := New(nil, nil, nil, nil, nil, nil); return err }},
		{"bad game", ErrInvalid, func() error { _, err := s.Submit(ctx, provider, Outcome{}); return err }},
		{"limited submit", ErrThrottled, func() error { _, err := s.Submit(ctx, provider, input); return err }},
		{"bad status query", ErrInvalid, func() error { _, err := s.Status(ctx, provider, StatusRequest{}); return err }},
		{"invalid comparison scope", ErrInvalid, func() error {
			_, err := s.Status(ctx, provider, StatusRequest{
				BoardID: input.BoardID, ProviderID: input.ProviderID, GameID: input.GameID, Submitted: &input})
			return err
		}},
		{"limited status", ErrThrottled, func() error {
			_, err := s.Status(ctx, provider, StatusRequest{
				BoardID: input.BoardID, ProviderID: input.ProviderID, GameID: input.GameID})
			return err
		}},
		{"limited revocation lookup", ErrThrottled, func() error {
			_, err := s.Revocations(ctx, provider, RevocationsRequest{
				BoardID: input.BoardID, ProviderID: input.ProviderID, SubjectIDs: []string{"a"}})
			return err
		}},
		{"empty revocation lookup", ErrInvalid, func() error {
			_, err := s.Revocations(ctx, provider, RevocationsRequest{
				BoardID: input.BoardID, ProviderID: input.ProviderID})
			return err
		}},
		{"invalid visibility", ErrInvalid, func() error {
			_, err := s.SetVisibility(ctx, viewer, VisibilityRequest{BoardID: input.BoardID})
			return err
		}},
		{"anonymous hide", ErrNotFound, func() error {
			_, err := s.SetVisibility(ctx, Principal{}, VisibilityRequest{BoardID: input.BoardID, OperationID: "hide"})
			return err
		}},
		{"restricted opt in", ErrNotFound, func() error {
			_, err := s.SetVisibility(ctx, Principal{ViewerRef: "viewer"}, VisibilityRequest{BoardID: input.BoardID, OperationID: "opt", Visible: true})
			return err
		}},
		{"limited opt in", ErrThrottled, func() error {
			_, err := s.SetVisibility(ctx, viewer, VisibilityRequest{BoardID: input.BoardID, OperationID: "opt", Visible: true})
			return err
		}},
		{"malformed erase", ErrInvalid, func() error { _, err := s.Erase(ctx, provider, ErasureRequest{}); return err }},
		{"viewer erase", ErrNotFound, func() error {
			_, err := s.Erase(ctx, viewer, ErasureRequest{BoardID: input.BoardID, ProviderID: input.ProviderID, SubjectID: "a", OperationID: "erase"})
			return err
		}},
		{"malformed binding", ErrInvalid, func() error { _, err := s.Bind(ctx, viewer, BindingRequest{}); return err }},
		{"unverified authority", ErrNotFound, func() error {
			_, err := s.Bind(ctx, viewer, BindingRequest{BoardID: input.BoardID, ProviderID: input.ProviderID, SubjectID: "a", ParticipantRef: "viewer", OperationID: "bind"})
			return err
		}},
		{"authority lacks grant", ErrNotFound, func() error {
			_, err := s.Bind(ctx, Principal{IdentityAuthorityRef: "issuer"}, BindingRequest{BoardID: input.BoardID, ProviderID: input.ProviderID, SubjectID: "a", ParticipantRef: "viewer", OperationID: "bind"})
			return err
		}},
		{"illegal label", ErrInvalid, func() error {
			label := "a\u202eb"
			_, err := s.Bind(ctx, Principal{IdentityAuthorityRef: "issuer"}, BindingRequest{BoardID: input.BoardID, ProviderID: input.ProviderID, SubjectID: "a", ParticipantRef: "viewer", OperationID: "bind", DisplayLabel: &label})
			return err
		}},
		{"invalid read", ErrInvalid, func() error { return s.Read(ctx, viewer, ReadRequest{}, nil) }},
		{"bad period", ErrInvalid, func() error {
			return s.Read(ctx, viewer, ReadRequest{BoardID: input.BoardID, Period: "other", At: input.FinishedAt}, func(Standings) error { return nil })
		}},
		{"private board", ErrNotFound, func() error {
			return s.Read(ctx, Principal{}, ReadRequest{BoardID: input.BoardID, Period: Week, At: input.FinishedAt}, func(Standings) error { return nil })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestServiceVersionAndCursorEdges(t *testing.T) {
	ctx := t.Context()
	input, err := Normalize(fixtureOutcome(), Board{ID: "table"})
	if err != nil {
		t.Fatal(err)
	}
	now := input.FinishedAt
	board := Board{ID: input.BoardID, State: "enabled", AudienceID: "public"}
	views := stubViews{page: Page{PublicationID: "pub", Epoch: 4, NextOffset: 1,
		Participant: &Participant{IdentityVersion: 9, LastWithdrawal: now}}}
	s := serviceFixture(t, stubState{board: board}, views, stubIdentity{}, stubQuota{}, func() time.Time { return now })
	req := ReadRequest{BoardID: input.BoardID, Period: Week, At: now, Limit: 1}
	var page Standings
	if err := s.Read(ctx, Principal{ViewerRef: "viewer"}, req, func(view Standings) error { page = view; return nil }); err != nil ||
		page.NextCursor == "" || page.ViewerVisibility == nil || page.ViewerVisibility.OptInRetryAt == nil {
		t.Fatalf("Read = %+v, %v", page, err)
	}
	req.Cursor = page.NextCursor
	now = now.Add(6 * time.Minute)
	if err := s.Read(ctx, Principal{ViewerRef: "viewer"}, req, func(Standings) error { return nil }); !errors.Is(err, ErrRestart) {
		t.Fatal(err)
	}
	for _, body := range []string{"!", "YmFk"} {
		if _, err := s.decodeCursor(body + "." + s.opaque("leaderboard-cursor", body)); !errors.Is(err, ErrRestart) {
			t.Fatal(err)
		}
	}
	if s.fingerprint(make(chan int)) != "" {
		t.Fatal("Fingerprint accepted unsupported input")
	}
	s.repo = stubRepository{stubState{board: Board{State: "disabled"}}}
	if err := s.Read(ctx, Principal{}, ReadRequest{BoardID: "absent", Period: Week, At: now},
		func(Standings) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	s.repo = stubRepository{stubState{err: ErrUnavailable}}
	if err := s.Read(ctx, Principal{}, ReadRequest{BoardID: "absent", Period: Week, At: now},
		func(Standings) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if (CooldownError{RetryAt: now}).Error() != "opt-in-cooldown" {
		t.Fatal("Unexpected cooldown protocol")
	}
}

func TestImmutableRevisionAndRevocationComparisons(t *testing.T) {
	old, err := Normalize(fixtureOutcome(), Board{ID: "table"})
	if err != nil {
		t.Fatal(err)
	}
	board := Board{ID: old.BoardID}
	head := Head{Revision: 1, RulesetID: old.RulesetID, FinishedAt: old.FinishedAt, Seats: []string{"A", "B", "C", "D"}}
	newRevision := old
	newRevision.Revision = 2
	newRevision.PreviousRevision = testRevision(1)
	if err := canAppend(board, Grant{DenyRevisions: true}, head, newRevision, old.FinishedAt); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := canAppend(board, Grant{}, head, newRevision, old.FinishedAt.Add(30*24*time.Hour)); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	seatChange := newRevision
	seatChange.Entries = append([]Seat(nil), newRevision.Entries...)
	seatChange.Entries[0].Seat = "Q"
	if err := canAppend(board, Grant{}, head, seatChange, old.FinishedAt); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	for _, storeError := range []error{nil, ErrUnavailable, ErrNotFound} {
		newer := old
		newer.Entries = append([]Seat(nil), old.Entries...)
		newer.Entries[1].SubjectID = ""
		match, err := matchesOutcome(stubState{err: storeError}, old, newer)
		if match != (storeError == nil) || (err != nil) != (storeError == ErrUnavailable) {
			t.Fatalf("Comparison: %v, %v", match, err)
		}
		newer.Entries[1].SubjectID = "replaced"
		err = preserveRevocations(stubState{err: storeError}, old, newer)
		if (err != nil) != (storeError != ErrNotFound) {
			t.Fatalf("Rebinding: %v", err)
		}
	}
	if match, _ := matchesOutcome(stubState{}, old, newRevision); match {
		t.Fatal("Different revision matched")
	}
	if !samePlace(nil, nil) || samePlace(nil, testPlace(1)) {
		t.Fatal("Omitted place comparison")
	}
	if err := preserveRevocations(stubState{}, Outcome{Entries: []Seat{{}}}, Outcome{Entries: []Seat{{SubjectID: "fake"}}}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestProviderStatusAndRevocationStoreFailures(t *testing.T) {
	ctx := t.Context()
	input, err := Normalize(fixtureOutcome(), Board{ID: "table"})
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{ProviderID: input.ProviderID}
	board := Board{ID: input.BoardID, State: "enabled", AudienceID: "public"}
	grant := Grant{Enabled: true, Rulesets: []string{input.RulesetID}}
	head := Head{Revision: 1, Kind: Result, RulesetID: input.RulesetID, FinishedAt: input.FinishedAt}
	accepted := Revision{Outcome: input, Receipt: Receipt{Revision: 1}}
	lookup := RevocationsRequest{BoardID: input.BoardID, ProviderID: input.ProviderID, SubjectIDs: []string{"known"}}
	closed := serviceFixture(t, stubState{board: board, grant: Grant{}}, stubViews{}, stubIdentity{}, stubQuota{}, nil)
	if _, err = closed.Revocations(ctx, p, lookup); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	state := stubState{board: board, grant: grant, head: head, record: accepted}
	req := StatusRequest{BoardID: input.BoardID, ProviderID: input.ProviderID, GameID: input.GameID, Revision: testRevision(1)}
	s := serviceFixture(t, state, stubViews{err: ErrUnavailable}, stubIdentity{}, stubQuota{}, nil)
	if response, err := s.Status(ctx, p, req); err != nil || response.Accepted == nil ||
		len(response.Windows) != 3 || response.Windows[0].Status != "blocked" {
		t.Fatalf("Durable receipt through projection outage = %+v, %v", response, err)
	}
	state.head.FinishedAt = time.Time{}
	s.repo = stubRepository{state}
	if _, err = s.Status(ctx, p, req); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	wrong := input
	wrong.Kind = "unknown"
	req.Submitted = &wrong
	if _, err = s.Status(ctx, p, req); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, p, wrong); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	state.err = ErrUnavailable
	if err = s.compareStatus(state, input.Key(), board, head, StatusRequest{Revision: testRevision(1)}, &Status{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.repo = stubRepository{revocationLookupFault{stubState{board: board, grant: grant, head: head, record: accepted}}}
	if _, err = s.Revocations(ctx, p, lookup); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	omitted := input
	omitted.Entries = append([]Seat(nil), input.Entries...)
	omitted.Entries[0].SubjectID = ""
	if _, err = s.Submit(ctx, p, omitted); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	lookupFault := revocationLookupFault{stubState{board: board, grant: grant, head: head, record: accepted}}
	req.Submitted = &omitted
	if err = s.compareStatus(lookupFault, input.Key(), board, head, req, &Status{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}

}

type revocationLookupFault struct{ stubState }

func (revocationLookupFault) Revoked(string, string) (Tombstone, error) {
	return Tombstone{}, ErrUnavailable
}
