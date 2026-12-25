package competios

import (
	"fmt"
	"strings"
	"testing"
)

// history renders an entry's transitions as "command:state" pairs.
func (s *ledgerScript) history(id EntryID) string {
	s.t.Helper()
	snapshot, err := s.EntryLifecycleSnapshot(id)
	if err != nil {
		s.t.Fatal(err)
	}
	steps := make([]string, len(snapshot.History))
	from := EntryLifecycleState("")
	for index, transition := range snapshot.History {
		if transition.FromState != from {
			s.t.Errorf("%s: step %d starts from %q after %q", id, index, transition.FromState, from)
		}
		from = transition.ToState
		steps[index] = fmt.Sprintf("%s:%s", transition.CommandID, transition.ToState)
	}
	return strings.Join(steps, " ")
}

// TestEntryHistorySpansReleasedAndNewCommands guards entries that commands of
// several generations changed. Each of them used to lose its earlier history,
// and a later withdrawal then made the whole Competition invalid for good.
func TestEntryHistorySpansReleasedAndNewCommands(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		play func(*ledgerScript)
		want map[EntryID]string
	}{
		"promoted by a managed withdrawal, then left": {
			play: func(s *ledgerScript) {
				s.managed((*Competition).requestManagedEntry, "request-1", 1, "self")
				s.enrollPerson(2)
				s.enrollPerson(3)
				s.managed((*Competition).withdrawManagedEntry, "withdraw-1", 1, "self")
				s.withdrawIndividual("leave-3", 3)
			},
			want: map[EntryID]string{"entry-3": "enroll-3:waitlisted withdraw-1:enrolled leave-3:withdrawn"},
		},
		"enrolled again after a released withdrawal, then left": {
			play: func(s *ledgerScript) {
				s.enrollPerson(1)
				s.enrollPerson(2)
				s.enrollPerson(3)
				s.withdrawReleased("leave-1", "entry-1")
				entry := testEntry(1, ParticipantKindPerson)
				entry.Acceptance.ActorRole = "self"
				entry.Acceptance.AcceptedAt = s.tick()
				if _, err := s.enroll("again-1", entry, s.now); err != nil {
					s.t.Fatal(err)
				}
				s.withdrawIndividual("leave-again-1", 1)
			},
			want: map[EntryID]string{
				"entry-1": "enroll-1:enrolled leave-1:withdrawn again-1:waitlisted leave-again-1:withdrawn",
				"entry-3": "enroll-3:waitlisted leave-1:enrolled",
			},
		},
		"released withdrawal after the lock": {
			play: func(s *ledgerScript) {
				s.enrollPerson(1)
				s.request("request-2", 2)
				s.lock()
				s.withdrawReleased("leave-1", "entry-1")
			},
			want: map[EntryID]string{
				"entry-1": "enroll-1:enrolled leave-1:withdrawn",
				"entry-2": "request-2:enrolled",
			},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script := newLedgerScript(t, ParticipantKindPerson, knockout, EnrollmentPolicyOpen)
			test.play(script)
			if err := script.Validate(); err != nil {
				t.Errorf("Validate() = %v", err)
			}
			for id, want := range test.want {
				if got := script.history(id); got != want {
					t.Errorf("history of %s = %q, want %q", id, got, want)
				}
			}
		})
	}
}
