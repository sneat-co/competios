package competios

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// TestSeedOrderRandomPolicyIsDeterministicForAGivenSeed proves seedOrder's
// random policy is a pure function of its RandomSeed input, not of process
// entropy. Regression caught: "two runs of the same tournament seed
// differently" — a bracket published from one seed order and then silently
// recomputed with another on a retry or replica, which is indistinguishable
// from a rigged draw to a participant.
func TestSeedOrderRandomPolicyIsDeterministicForAGivenSeed(t *testing.T) {
	t.Parallel()
	entries := []Entry{testEntry(1, ParticipantKindPerson), testEntry(2, ParticipantKindPerson), testEntry(3, ParticipantKindPerson), testEntry(4, ParticipantKindPerson)}
	input := SeedInput{Policy: SeedPolicyRandom, RandomSeed: 42, ActorUserID: "organiser"}
	first, err := seedOrder(entries, input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := seedOrder(entries, input)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("seedOrder(random) produced different orders for the same seed: %v vs %v", first, second)
	}
	if !sameEntrySet(entries, first) {
		t.Fatalf("seedOrder(random) = %v, does not contain exactly the input entries", first)
	}
	// A different RandomSeed is not required to collide with this one, but it
	// does prove the seed value is actually consulted rather than ignored.
	differentSeed, err := seedOrder(entries, SeedInput{Policy: SeedPolicyRandom, RandomSeed: 43, ActorUserID: "organiser"})
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(first, differentSeed) {
		t.Fatalf("seedOrder(random) with two different seeds produced identical orders (fixture collision, not a real proof): %v", first)
	}
}

// TestSeedOrderRankedPolicyOrdersBySeedRank proves the ranked policy places
// entries strictly by their SeedRank, independent of slice input order, and
// refuses malformed ranking input rather than guessing.
func TestSeedOrderRankedPolicyOrdersBySeedRank(t *testing.T) {
	t.Parallel()
	ranked := []Entry{
		{ID: "c", SeedRank: 3},
		{ID: "a", SeedRank: 1},
		{ID: "b", SeedRank: 2},
	}
	order, err := seedOrder(ranked, SeedInput{Policy: SeedPolicyRanked, RankingSnapshotID: "snapshot-1", ActorUserID: "organiser"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []EntryID{"a", "b", "c"}) {
		t.Fatalf("seedOrder(ranked) = %v, want strict rank order [a b c]", order)
	}
	if _, err := seedOrder(ranked, SeedInput{Policy: SeedPolicyRanked, ActorUserID: "organiser"}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder(ranked) with no RankingSnapshotID = %v, want ErrInvalidSeeding", err)
	}
	unranked := []Entry{{ID: "a", SeedRank: 0}, {ID: "b", SeedRank: 1}}
	if _, err := seedOrder(unranked, SeedInput{Policy: SeedPolicyRanked, RankingSnapshotID: "snapshot-1", ActorUserID: "organiser"}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder(ranked) with an entry ranked below 1 = %v, want ErrInvalidSeeding", err)
	}
	duplicate := []Entry{{ID: "a", SeedRank: 1}, {ID: "b", SeedRank: 1}}
	if _, err := seedOrder(duplicate, SeedInput{Policy: SeedPolicyRanked, RankingSnapshotID: "snapshot-1", ActorUserID: "organiser"}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder(ranked) with a duplicate rank = %v, want ErrInvalidSeeding", err)
	}
}

// TestSeedOrderAdminPolicyRequiresExactSet proves the admin policy is
// refused, not silently reconciled, when the submitted order does not name
// exactly the entries actually enrolled — the organiser equivalent of the
// ranked and random policies' own strictness.
func TestSeedOrderAdminPolicyRequiresExactSet(t *testing.T) {
	t.Parallel()
	entries := []Entry{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	order, err := seedOrder(entries, SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{"c", "a", "b"}, ActorUserID: "organiser"})
	if err != nil || !reflect.DeepEqual(order, []EntryID{"c", "a", "b"}) {
		t.Fatalf("seedOrder(admin) = (%v, %v), want the submitted order verbatim", order, err)
	}
	if _, err := seedOrder(entries, SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{"a", "b"}, ActorUserID: "organiser"}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder(admin) missing an entry = %v, want ErrInvalidSeeding", err)
	}
	if _, err := seedOrder(entries, SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{"a", "b", "c", "d"}, ActorUserID: "organiser"}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder(admin) with an unknown entry = %v, want ErrInvalidSeeding", err)
	}
}

// TestSeedOrderRejectsMissingActorAndUnknownPolicy covers the two guard
// clauses shared by every policy: an unattributed seed command and an
// unrecognised policy both fail closed rather than defaulting to any one
// concrete ordering.
func TestSeedOrderRejectsMissingActorAndUnknownPolicy(t *testing.T) {
	t.Parallel()
	entries := []Entry{{ID: "a"}}
	if _, err := seedOrder(entries, SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{"a"}}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder() with no ActorUserID = %v, want ErrInvalidSeeding", err)
	}
	if _, err := seedOrder(entries, SeedInput{Policy: "unknown-policy", ActorUserID: "organiser"}); !errors.Is(err, ErrInvalidSeeding) {
		t.Fatalf("seedOrder() with an unknown policy = %v, want ErrInvalidSeeding", err)
	}
}

// TestLegacyWithdrawalPromotesOnlyTheEarliestWaitlistedEntry strengthens the
// existing single-waitlisted-entry promotion coverage with a second entry
// still on the waitlist: withdrawing an enrolled entry must promote exactly
// the earliest queued attempt and leave the later one waitlisted, not both
// and not the wrong one. The competition also carries one managed (M4b)
// receipt so this exercises managedWaitlistPositions' consistency check on a
// promotion the managed ledger did not itself originate — the mixed
// legacy/managed path most likely to regress silently.
//
// Regression caught: a withdrawal promoting the wrong queued attempt (or
// more than one), which participants would see as an unarguable but
// incorrect capacity decision.
func TestLegacyWithdrawalPromotesOnlyTheEarliestWaitlistedEntry(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(t, ParticipantKindTeam, EnrollmentPolicyOpen)
	request := managedCommand(
		competition, "request-managed-team", "managed-team-entry", "managed-team-space",
		ParticipantKindTeam, ManagedEntryOriginRequest, []RosterMember{{UserID: "captain"}},
		"delegate", "delegate", "proposal-evidence",
	)
	requested, err := competition.requestManagedEntry(request, testNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	accept := managedCommandForAttempt(competition, "accept-managed-team", requested.Attempt, "captain", "captain", "acceptance-evidence")
	accept.AcceptedAt = testNow.Add(2 * time.Minute)
	accept.AcceptedRoster = []RosterMember{{UserID: "captain"}}
	if _, err := competition.acceptManagedEntry(accept, accept.AcceptedAt); err != nil {
		t.Fatal(err)
	}
	// The managed Team entry above fills the format's one remaining slot
	// (capacity 2, one already taken by the legacy entry below), so both
	// subsequent legacy entries land on the waitlist in enrollment order.
	legacyFirst := testEntry(2, ParticipantKindTeam)
	if _, err := competition.enroll("legacy-team-two", legacyFirst, testNow.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	earliestWaitlisted := testEntry(3, ParticipantKindTeam)
	if outcome, err := competition.enroll("legacy-team-three", earliestWaitlisted, testNow.Add(4*time.Minute)); err != nil || !outcome.Waitlisted {
		t.Fatalf("first waitlisted legacy enroll = %#v, %v", outcome, err)
	}
	laterWaitlisted := testEntry(4, ParticipantKindTeam)
	if outcome, err := competition.enroll("legacy-team-four", laterWaitlisted, testNow.Add(5*time.Minute)); err != nil || !outcome.Waitlisted {
		t.Fatalf("second waitlisted legacy enroll = %#v, %v", outcome, err)
	}
	if len(competition.Waitlist) != 2 || competition.Waitlist[0].ID != earliestWaitlisted.ID || competition.Waitlist[1].ID != laterWaitlisted.ID {
		t.Fatalf("waitlist before withdrawal = %+v, want [%q %q] in that order", competition.Waitlist, earliestWaitlisted.ID, laterWaitlisted.ID)
	}

	outcome, err := competition.withdraw("legacy-withdraw-two", legacyFirst.ID, testNow.Add(6*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if outcome.PromotedEntryID != earliestWaitlisted.ID {
		t.Fatalf("withdrawal promoted %q, want the earliest waitlisted entry %q", outcome.PromotedEntryID, earliestWaitlisted.ID)
	}
	if entryIndex(competition.Entries, earliestWaitlisted.ID) < 0 {
		t.Fatalf("earliest waitlisted entry was not moved into Entries: %+v", competition.Entries)
	}
	if len(competition.Waitlist) != 1 || competition.Waitlist[0].ID != laterWaitlisted.ID {
		t.Fatalf("waitlist after withdrawal = %+v, want exactly the later entry %q still queued", competition.Waitlist, laterWaitlisted.ID)
	}
	assertCompetitionValid(t, competition)
}
