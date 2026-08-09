package api4competiosapp

import (
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

// validOrganiserOperationRecord is the integrity gate every persistence adapter
// runs a record through, and ValidateOrganiserOperationRecord is the exported
// door onto it. Its own doc comment explains why it returns a bare boolean:
// "so corrupt private payload detail is never reflected across a transport
// boundary." That makes it a security check whose only observable output is
// yes/no — which is exactly the kind that rots silently, because a branch that
// stops rejecting looks identical from outside to one that never fired.
//
// The tests below pin one refusal per rule. They are written as single-field
// corruptions of a known-good record so that a failure names the rule that
// stopped working, rather than reporting "a big struct is invalid".

func validOrganiserRecord(now time.Time) OrganiserOperationRecord {
	selection := OrganiserOperationSelection{
		Key: "trusted-operation", Action: api4competios.OrganiserOperationLockBracket, Label: "Lock tournament bracket",
		CompetitionID: "generic-cup", CompetitionVersion: 7,
		Seeding: &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}},
	}
	selection.StateDigest = canonicalSelectionDigest(selection)
	return OrganiserOperationRecord{
		Hash: hashOrganiserHandle("ops1.abcdefghijklmnop"), BindingDigest: hashOrganiserHandle("binding"), ActorDigest: hashOrganiserHandle("actor"),
		SeriesSpace: "generic-space", EditionID: "edition", Deployment: "test",
		Action: selection.Action, ExpectedVersion: selection.CompetitionVersion, Selection: &selection,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute),
		PrivatePayloadExpiresAt: now.Add(organiserPrivateRetention), ReplayExpiresAt: now.Add(organiserReceiptReplayWindow),
	}
}

func TestValidateOrganiserOperationRecord_AcceptsAKnownGoodRecord(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	if !ValidateOrganiserOperationRecord(validOrganiserRecord(now)) {
		t.Fatal("the known-good record was rejected; every refusal case below is meaningless until this passes")
	}
}

func TestValidateOrganiserOperationRecord_RefusesEveryCorruptedField(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	local := time.FixedZone("local", 3600)

	cases := map[string]func(r *OrganiserOperationRecord){
		// Hash-addressed identity: all three digests must be real SHA-256 hex.
		"hash is not a storage hash":    func(r *OrganiserOperationRecord) { r.Hash = "not-a-hash" },
		"binding digest truncated":      func(r *OrganiserOperationRecord) { r.BindingDigest = r.BindingDigest[:63] },
		"actor digest is not hex":       func(r *OrganiserOperationRecord) { r.ActorDigest = strings.Repeat("z", 64) },
		"unknown action":                func(r *OrganiserOperationRecord) { r.Action = "drop-everything" },
		"expected version below one":    func(r *OrganiserOperationRecord) { r.ExpectedVersion = 0 },
		"selection action disagrees":    func(r *OrganiserOperationRecord) { r.Action = api4competios.OrganiserOperationLaunchContest },
		"selection version disagrees":   func(r *OrganiserOperationRecord) { r.ExpectedVersion = 8 },
		"no series space":               func(r *OrganiserOperationRecord) { r.SeriesSpace = "" },
		"no edition":                    func(r *OrganiserOperationRecord) { r.EditionID = "" },
		"no deployment":                 func(r *OrganiserOperationRecord) { r.Deployment = "" },
		"deployment holds a space":      func(r *OrganiserOperationRecord) { r.Deployment = "two words" },
		"deployment holds a control ch": func(r *OrganiserOperationRecord) { r.Deployment = "dep\x7f" },
		"deployment over the 128 limit": func(r *OrganiserOperationRecord) { r.Deployment = strings.Repeat("d", 129) },
		"deployment is invalid utf-8":   func(r *OrganiserOperationRecord) { r.Deployment = "dep\xff" },

		// Every timestamp is stored in UTC. A local-zone value compares equal
		// on the wall clock and is a different instant, which is why the
		// validator checks Location() rather than the time itself.
		"issued at is not utf":      func(r *OrganiserOperationRecord) { r.IssuedAt = r.IssuedAt.In(local) },
		"expires at is not utc":     func(r *OrganiserOperationRecord) { r.ExpiresAt = r.ExpiresAt.In(local) },
		"private expiry is not utc": func(r *OrganiserOperationRecord) { r.PrivatePayloadExpiresAt = r.PrivatePayloadExpiresAt.In(local) },
		"replay expiry is not utc":  func(r *OrganiserOperationRecord) { r.ReplayExpiresAt = r.ReplayExpiresAt.In(local) },

		// The retention ladder: issued < expires <= private <= replay, each
		// with its own ceiling measured from issue.
		"expiry not after issue":        func(r *OrganiserOperationRecord) { r.ExpiresAt = r.IssuedAt },
		"handle outlives its lifetime":  func(r *OrganiserOperationRecord) { r.ExpiresAt = r.IssuedAt.Add(organiserHandleLifetime + time.Second) },
		"private payload expires first": func(r *OrganiserOperationRecord) { r.PrivatePayloadExpiresAt = r.ExpiresAt.Add(-time.Second) },
		"private retention exceeded": func(r *OrganiserOperationRecord) {
			r.PrivatePayloadExpiresAt = r.IssuedAt.Add(organiserPrivateRetention + time.Second)
		},
		"replay expires before private": func(r *OrganiserOperationRecord) { r.ReplayExpiresAt = r.PrivatePayloadExpiresAt.Add(-time.Second) },
		"replay window exceeded": func(r *OrganiserOperationRecord) {
			r.ReplayExpiresAt = r.IssuedAt.Add(organiserReceiptReplayWindow + time.Second)
		},

		// Unredeemed records (no command digest) must carry no redemption
		// bookkeeping at all — that combination would mean "never redeemed,
		// but here is when it was".
		"unredeemed yet has a generation": func(r *OrganiserOperationRecord) { r.RedemptionGeneration = 1 },
		"unredeemed yet redeemed at":      func(r *OrganiserOperationRecord) { r.RedeemedAt = now },
		"unredeemed yet holds a lease":    func(r *OrganiserOperationRecord) { r.LeaseIssuedAt = now; r.LeaseUntil = now.Add(organiserLease) },
		"unredeemed yet has an outcome": func(r *OrganiserOperationRecord) {
			r.Outcome = &api4competios.OrganiserOperationDTO{Action: string(r.Action), CompetitionVersion: r.ExpectedVersion}
		},

		// A compacted record has dropped its private selection; it must then
		// carry an outcome and no residual scope fields.
		"selection dropped without an outcome": func(r *OrganiserOperationRecord) { r.Selection = nil },

		// The freshness token must cover the whole selection.
		"selection digest does not cover the payload": func(r *OrganiserOperationRecord) {
			r.Selection.Seeding.AdminOrder[0] = "substituted"
		},
	}

	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			record := validOrganiserRecord(now)
			corrupt(&record)
			if ValidateOrganiserOperationRecord(record) {
				t.Fatalf("a record with %q was accepted", name)
			}
		})
	}
}

// A redeemed record is a different shape from an unredeemed one, and the
// validator switches on CommandDigest to decide which rules apply. These pin
// the redeemed branch, which the corruption table above cannot reach.
func TestValidateOrganiserOperationRecord_RedeemedRecordsCarryALeaseUntilTheyCarryAnOutcome(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)

	redeemedInFlight := func() OrganiserOperationRecord {
		r := validOrganiserRecord(now)
		r.CommandDigest = hashOrganiserHandle("command")
		r.RedemptionGeneration = 1
		r.RedeemedAt = now
		r.LeaseIssuedAt = now
		r.LeaseUntil = now.Add(organiserLease)
		return r
	}

	if !ValidateOrganiserOperationRecord(redeemedInFlight()) {
		t.Fatal("a redeemed, leased, not-yet-completed record was rejected")
	}

	completed := redeemedInFlight()
	completed.LeaseIssuedAt, completed.LeaseUntil = time.Time{}, time.Time{}
	completed.Outcome = &api4competios.OrganiserOperationDTO{Action: string(completed.Action), CompetitionVersion: completed.ExpectedVersion}
	if !ValidateOrganiserOperationRecord(completed) {
		t.Fatal("a completed record with its lease released was rejected")
	}

	cases := map[string]func(r *OrganiserOperationRecord){
		"redeemed without a generation":       func(r *OrganiserOperationRecord) { r.RedemptionGeneration = 0 },
		"redeemed before it was issued":       func(r *OrganiserOperationRecord) { r.RedeemedAt = r.IssuedAt.Add(-time.Second) },
		"redeemed after it expired":           func(r *OrganiserOperationRecord) { r.RedeemedAt = r.ExpiresAt.Add(time.Second) },
		"command digest is not a hash":        func(r *OrganiserOperationRecord) { r.CommandDigest = "nope" },
		"in flight without a lease":           func(r *OrganiserOperationRecord) { r.LeaseIssuedAt, r.LeaseUntil = time.Time{}, time.Time{} },
		"lease starts before redemption":      func(r *OrganiserOperationRecord) { r.LeaseIssuedAt = r.RedeemedAt.Add(-time.Second) },
		"lease ends before it starts":         func(r *OrganiserOperationRecord) { r.LeaseUntil = r.LeaseIssuedAt },
		"lease longer than the lease ceiling": func(r *OrganiserOperationRecord) { r.LeaseUntil = r.LeaseIssuedAt.Add(organiserLease + time.Second) },
		"outcome reports the wrong action": func(r *OrganiserOperationRecord) {
			r.LeaseIssuedAt, r.LeaseUntil = time.Time{}, time.Time{}
			r.Outcome = &api4competios.OrganiserOperationDTO{Action: "launch-contest", CompetitionVersion: r.ExpectedVersion}
		},
		"outcome reports a stale version": func(r *OrganiserOperationRecord) {
			r.LeaseIssuedAt, r.LeaseUntil = time.Time{}, time.Time{}
			r.Outcome = &api4competios.OrganiserOperationDTO{Action: string(r.Action), CompetitionVersion: r.ExpectedVersion - 1}
		},
		"completed but still holding a lease": func(r *OrganiserOperationRecord) {
			r.Outcome = &api4competios.OrganiserOperationDTO{Action: string(r.Action), CompetitionVersion: r.ExpectedVersion}
		},
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			record := redeemedInFlight()
			corrupt(&record)
			if ValidateOrganiserOperationRecord(record) {
				t.Fatalf("a redeemed record with %q was accepted", name)
			}
		})
	}
}

// A compacted record has had its private selection dropped after the retention
// deadline. It keeps the outcome and must have surrendered every scope field —
// that is what compaction IS, and a record that kept them would be private data
// surviving its own expiry.
func TestValidateOrganiserOperationRecord_CompactedRecordsSurrenderEveryPrivateField(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)

	compacted := func() OrganiserOperationRecord {
		r := validOrganiserRecord(now)
		r.CommandDigest = hashOrganiserHandle("command")
		r.RedemptionGeneration = 1
		r.RedeemedAt = now
		r.Outcome = &api4competios.OrganiserOperationDTO{Action: string(r.Action), CompetitionVersion: r.ExpectedVersion}
		r.Selection = nil
		r.SeriesSpace, r.EditionID, r.Deployment = "", "", ""
		r.CompactedAt = r.PrivatePayloadExpiresAt
		return r
	}

	if !ValidateOrganiserOperationRecord(compacted()) {
		t.Fatal("a correctly compacted record was rejected")
	}

	cases := map[string]func(r *OrganiserOperationRecord){
		"compacted before the private payload expired": func(r *OrganiserOperationRecord) {
			r.CompactedAt = r.PrivatePayloadExpiresAt.Add(-time.Second)
		},
		"compacted after the replay window closed": func(r *OrganiserOperationRecord) {
			r.CompactedAt = r.ReplayExpiresAt
		},
		"compacted but kept the series space": func(r *OrganiserOperationRecord) { r.SeriesSpace = "generic-space" },
		"compacted but kept the edition":      func(r *OrganiserOperationRecord) { r.EditionID = "edition" },
		"compacted but kept the deployment":   func(r *OrganiserOperationRecord) { r.Deployment = "test" },
		"compacted without an outcome":        func(r *OrganiserOperationRecord) { r.Outcome = nil },
		"compacted without a timestamp":       func(r *OrganiserOperationRecord) { r.CompactedAt = time.Time{} },
		"compaction timestamp is not utc": func(r *OrganiserOperationRecord) {
			r.CompactedAt = r.CompactedAt.In(time.FixedZone("local", 3600))
		},
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			record := compacted()
			corrupt(&record)
			if ValidateOrganiserOperationRecord(record) {
				t.Fatalf("a compacted record with %q was accepted", name)
			}
		})
	}
}

// validOrganiserInternalRef guards every internal reference string. Its rule is
// "printable ASCII, no space, no DEL, valid UTF-8, within a limit" — pinned at
// the boundaries because each bound is one comparison away from wrong.
func TestValidOrganiserInternalRef_BoundariesOfThePrintableRange(t *testing.T) {
	accepted := map[string]string{
		"single printable":       "!",
		"lowest printable 0x21":  "\x21",
		"highest printable 0x7e": "~",
		"exactly at the limit":   strings.Repeat("d", 8),
	}
	for name, value := range accepted {
		if !validOrganiserInternalRef(value, 8) {
			t.Errorf("%s (%q) was rejected", name, value)
		}
	}

	refused := map[string]string{
		"empty":               "",
		"space is below 0x21": "a b",
		"tab":                 "a\tb",
		"newline":             "a\nb",
		"DEL 0x7f":            "a\x7f",
		"NUL":                 "a\x00",
		"one past the limit":  strings.Repeat("d", 9),
		"invalid utf-8":       "a\xffb",
	}
	for name, value := range refused {
		if validOrganiserInternalRef(value, 8) {
			t.Errorf("%s (%q) was accepted", name, value)
		}
	}
}

func TestValidStorageHash_AcceptsOnlySha256Hex(t *testing.T) {
	good := hashOrganiserHandle("anything")
	if !validStorageHash(good) {
		t.Fatalf("a real sha-256 hex digest was rejected: %q", good)
	}
	for name, value := range map[string]string{
		"empty":     "",
		"too short": good[:63],
		"too long":  good + "0",
		"not hex":   strings.Repeat("g", 64),
		"upper-case hex is still hex but wrong length": strings.ToUpper(good)[:63],
	} {
		if validStorageHash(value) {
			t.Errorf("%s (%q) was accepted", name, value)
		}
	}
}
