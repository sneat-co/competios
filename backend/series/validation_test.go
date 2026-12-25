package series

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCatalogueCursorsHaveOneSpelling(t *testing.T) {
	t.Parallel()
	for _, offset := range []int{0, 1, 25} {
		cursor, err := NewSeriesCatalogueCursor(offset)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := SeriesCatalogueCursorOffset(cursor); got != offset || err != nil {
			t.Errorf("offset %d reads back as %d, %v", offset, got, err)
		}
	}
	if cursor, err := NewSeriesCatalogueCursor(-1); cursor != "" || !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("negative offset = %q, %v", cursor, err)
	}
	for _, cursor := range []SeriesCatalogueCursor{"1", "v1:0", "v1:-1", "v1:01", "v1:1x", "v2:1"} {
		if offset, err := SeriesCatalogueCursorOffset(cursor); offset != 0 || !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("cursor %q = %d, %v", cursor, offset, err)
		}
	}
}

// redactionSource serves one Series per page.
type redactionSource struct {
	values []*Series
	gets   int
}

func (s *redactionSource) ListSeriesCataloguePage(_ context.Context, cursor SeriesCatalogueCursor, _ int) (SeriesCataloguePage, error) {
	offset, err := SeriesCatalogueCursorOffset(cursor)
	if err != nil || offset >= len(s.values) {
		return SeriesCataloguePage{}, err
	}
	page := SeriesCataloguePage{Entries: []SeriesCatalogueEntry{{SpaceID: s.values[offset].SpaceID}}}
	if offset+1 < len(s.values) {
		page.NextCursor, err = NewSeriesCatalogueCursor(offset + 1)
	}
	return page, err
}

func (s *redactionSource) Get(_ context.Context, id SpaceID) (*Series, error) {
	s.gets++
	return s.values[slices.IndexFunc(s.values, func(value *Series) bool { return value.SpaceID == id })], nil
}

func TestPrivateDataRedactionScanResumesWhereItStopped(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	due := CreatorApplication{State: ApplicationWithdrawn, TerminalAt: now.Add(-TerminalPrivateRetention)}
	source := &redactionSource{}
	for index := range MaxPrivateDataRedactionScanAggregates + 2 {
		value := &Series{SpaceID: SpaceID("space-" + strconv.Itoa(index)), Version: int64(index + 1)}
		if index == 0 || index == MaxPrivateDataRedactionScanAggregates {
			value.Applications = map[CreatorID]CreatorApplication{"b": due, "a": due, "active": {State: ApplicationApproved}}
		}
		source.values = append(source.values, value)
	}
	var targets []PrivateDataRedactionTarget
	var cursor PrivateDataRedactionCursor
	var aggregates []int
	for {
		scan, err := ScanPrivateDataRedactionDueFromSource(ctx, source, now, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		targets, aggregates = append(targets, scan.Targets...), append(aggregates, scan.ScannedAggregates)
		if cursor = scan.NextCursor; cursor == "" {
			break
		}
	}
	last := SpaceID("space-" + strconv.Itoa(MaxPrivateDataRedactionScanAggregates))
	version := int64(MaxPrivateDataRedactionScanAggregates + 1)
	if want := []PrivateDataRedactionTarget{{"space-0", "a", 1}, {"space-0", "b", 1}, {last, "a", version}, {last, "b", version}}; !slices.Equal(targets, want) {
		t.Errorf("targets = %v, want %v", targets, want)
	}
	if want := []int{1, 1, MaxPrivateDataRedactionScanAggregates, 1, 1, 2}; !slices.Equal(aggregates, want) {
		t.Errorf("aggregates per pass = %v, want %v", aggregates, want)
	}
	if scan, err := ScanPrivateDataRedactionDueFromSource(ctx, &redactionSource{}, now, "", 1); err != nil || len(scan.Targets) != 0 || scan.NextCursor != "" {
		t.Errorf("empty catalogue = %+v, %v", scan, err)
	}

	gets := source.gets
	encoded := func(json string) PrivateDataRedactionCursor {
		return PrivateDataRedactionCursor(base64.RawURLEncoding.EncodeToString([]byte(json)))
	}
	for name, cursor := range map[string]PrivateDataRedactionCursor{
		"not base64":           "!",
		"not JSON":             encoded("x"),
		"other version":        encoded(`{"version":2}`),
		"other spelling":       encoded(`{ "version":1,"afterCreatorID":"a"}`),
		"bad catalogue cursor": encoded(`{"version":1,"catalogueCursor":"x"}`),
	} {
		if _, err := ScanPrivateDataRedactionDueFromSource(ctx, source, now, cursor, 1); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, limit := range []int{0, MaxPrivateDataRedactionTargets + 1} {
		if _, err := ScanPrivateDataRedactionDueFromSource(ctx, source, now, "", limit); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("limit %d: err = %v", limit, err)
		}
	}
	if source.gets != gets {
		t.Error("a refused scan read an aggregate")
	}
}

func TestPersistedSeriesEnvelope(t *testing.T) {
	t.Parallel()
	valid := validBoundApplicationSeries()
	if entry, err := CatalogueEntry(valid); err != nil || entry.SpaceID != valid.SpaceID || entry.Slug != valid.Slug || entry.Name != valid.Name {
		t.Errorf("entry = %+v, %v", entry, err)
	}
	for name, corrupt := range map[string]func(*Series){
		"space": func(s *Series) { s.SpaceID = "" }, "slug": func(s *Series) { s.Slug = "" }, "name": func(s *Series) { s.Name = "" },
	} {
		value := validBoundApplicationSeries()
		corrupt(value)
		if entry, err := CatalogueEntry(value); entry != (SeriesCatalogueEntry{}) || !errors.Is(err, ErrInvalidSeries) {
			t.Errorf("no %s: entry = %+v, %v", name, entry, err)
		}
		if err := ValidatePersistedSeries(value); !errors.Is(err, ErrInvalidSeries) {
			t.Errorf("no %s: err = %v", name, err)
		}
		if _, err := ValidateBoundCreatorApplication(value, "creator", "season-1"); !errors.Is(err, ErrInvalidSeries) {
			t.Errorf("no %s: bound err = %v", name, err)
		}
	}
	application := valid.Applications["creator"]
	application.TerminalAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) // not representable in JSON
	valid.Applications["creator"] = application
	if clone, err := Clone(valid); clone != nil || err == nil {
		t.Errorf("clone of an unencodable aggregate = %v, %v", clone, err)
	}
}

func TestBoundApplicationLifecycleFacts(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	then := func(from, to CommitmentState) func(*CreatorApplication, *Commitment) {
		return func(_ *CreatorApplication, c *Commitment) {
			c.State = to
			c.History = append(c.History, CommitmentFact{CommandID: "next", ActorID: "organiser", From: from, To: to, At: at})
		}
	}
	for name, test := range map[string]struct {
		change func(*CreatorApplication, *Commitment)
		valid  bool
	}{
		"withdrawn creator": {func(a *CreatorApplication, c *Commitment) {
			a.State, a.TerminalAt = ApplicationWithdrawn, at
			then(CommitmentConfirmed, CommitmentWithdrawn)(a, c)
		}, true},
		"redacted after retention": {func(a *CreatorApplication, c *Commitment) {
			a.State, a.TerminalAt, a.PrivateRedactedAt = ApplicationWithdrawn, at, at.Add(TerminalPrivateRetention)
			then(CommitmentConfirmed, CommitmentWithdrawn)(a, c)
		}, true},
		"redacted too early": {func(a *CreatorApplication, c *Commitment) {
			a.State, a.TerminalAt, a.PrivateRedactedAt = ApplicationWithdrawn, at, at
			then(CommitmentConfirmed, CommitmentWithdrawn)(a, c)
		}, false},
		"redacted while active":             {func(a *CreatorApplication, _ *Commitment) { a.PrivateRedactedAt = at }, false},
		"terminal without a time":           {func(a *CreatorApplication, _ *Commitment) { a.State = ApplicationDeclined }, false},
		"active commitment of a withdrawal": {func(a *CreatorApplication, _ *Commitment) { a.State, a.TerminalAt = ApplicationWithdrawn, at }, false},
		"commitment before approval":        {func(a *CreatorApplication, _ *Commitment) { a.State = ApplicationSubmitted }, false},
		"revoked":                           {then(CommitmentConfirmed, CommitmentRevoked), true},
		"confirmed twice":                   {then(CommitmentConfirmed, CommitmentConfirmed), false},
		"history continues past a revoke": {func(a *CreatorApplication, c *Commitment) {
			then(CommitmentConfirmed, CommitmentRevoked)(a, c)
			then(CommitmentRevoked, CommitmentCorrected)(a, c)
		}, false},
		"state differs from the last fact": {func(_ *CreatorApplication, c *Commitment) { c.State = CommitmentRevoked }, false},
	} {
		value := validBoundApplicationSeries()
		application := value.Applications["creator"]
		commitment := application.Commitments["season-1"]
		test.change(&application, &commitment)
		application.Commitments["season-1"], value.Applications["creator"] = commitment, application
		if bound, err := ValidateBoundCreatorApplication(value, "creator", "season-1"); (err == nil) != test.valid || test.valid && bound.Commitment.State != commitment.State {
			t.Errorf("%s: bound = %+v, %v", name, bound.Commitment, err)
		}
	}
}

func TestInputBounds(t *testing.T) {
	t.Parallel()
	profile := PublicProfile{DisplayName: "Creator", AvatarURL: "https://a.example/x.png", Primary: Channel{ID: "c", Platform: "youtube", URL: "https://a.example/c"}}
	if err := validateProfile(profile, true); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*PublicProfile){
		"no name":          func(p *PublicProfile) { p.DisplayName = "" },
		"padded category":  func(p *PublicProfile) { p.Category = " Chess" },
		"plain avatar URL": func(p *PublicProfile) { p.AvatarURL = "http://a.example/x.png" },
		"no channel URL":   func(p *PublicProfile) { p.Primary.URL = "" },
		"no channel ID":    func(p *PublicProfile) { p.Primary.ID = "" },
	} {
		changed := profile
		change(&changed)
		if err := validateProfile(changed, true); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	trusted := MetricObservation{ChannelID: "c", Platform: "youtube", Type: MetricFollowers, ExactValue: 1, Source: "platform-api", ReportedAt: now,
		VerificationStatus: VerificationVerified, VerifiedAt: now, Provenance: MetricProvenance{EvidenceID: "evidence"}}
	if !validTrusted(trusted, profile.Primary) {
		t.Fatal("trusted observation refused")
	}
	for name, change := range map[string]func(*MetricObservation){
		"other channel":       func(o *MetricObservation) { o.ChannelID = "other" },
		"unknown type":        func(o *MetricObservation) { o.Type = "likes" },
		"unknown status":      func(o *MetricObservation) { o.VerificationStatus = "maybe" },
		"creator's own claim": func(o *MetricObservation) { o.Source = MetricSourceCreatorReported },
		"no evidence":         func(o *MetricObservation) { o.Provenance.EvidenceID = "" },
		"unverified time":     func(o *MetricObservation) { o.VerifiedAt = time.Time{} },
	} {
		changed := trusted
		change(&changed)
		if validTrusted(changed, profile.Primary) {
			t.Errorf("%s: accepted", name)
		}
	}

	followers, subscribers, views := InitialMetric{Type: MetricFollowers}, InitialMetric{Type: MetricSubscribers}, InitialMetric{Type: MetricMonthlyViews}
	for _, test := range []struct {
		values []InitialMetric
		valid  bool
	}{
		{[]InitialMetric{followers, views}, true}, {[]InitialMetric{views, subscribers}, true},
		{nil, false}, {[]InitialMetric{views}, false}, {[]InitialMetric{views, views}, false},
		{[]InitialMetric{followers, subscribers}, false}, {[]InitialMetric{followers, {Type: "likes"}}, false},
		{[]InitialMetric{{Type: MetricFollowers, ExactValue: -1}, views}, false},
	} {
		if validInitialMetrics(test.values) != test.valid {
			t.Errorf("initial metrics %v: valid = %t", test.values, !test.valid)
		}
	}
	for slug, valid := range map[string]bool{"cup-1": true, "": false, "-cup": false, "cup-": false, "Cup": false, strings.Repeat("a", 81): false} {
		if validSlug(slug) != valid {
			t.Errorf("slug %q: valid = %t", slug, !valid)
		}
	}
	claim := ReferenceBootstrapClaim{CommandID: "command", Fingerprint: strings.Repeat("ab", ReferenceBootstrapFingerprintLength/2)}
	for name, change := range map[string]func(*ReferenceBootstrapClaim){
		"no command": func(c *ReferenceBootstrapClaim) { c.CommandID = "" },
		"upper case": func(c *ReferenceBootstrapClaim) { c.Fingerprint = strings.ToUpper(c.Fingerprint) },
		"not hex": func(c *ReferenceBootstrapClaim) {
			c.Fingerprint = strings.Repeat("z", ReferenceBootstrapFingerprintLength)
		},
	} {
		changed := claim
		change(&changed)
		if ValidReferenceBootstrapClaim(changed) || !ValidReferenceBootstrapClaim(claim) {
			t.Errorf("claim with %s accepted, or the valid one refused", name)
		}
	}
	for state, want := range map[ApplicationState]bool{ApplicationSubmitted: true, ApplicationUnderReview: true, ApplicationShortlisted: true, ApplicationDraft: false, ApplicationDeclined: false} {
		if canReview(state, ApplicationDeclined) != want {
			t.Errorf("%s may be declined: %t", state, !want)
		}
	}
}

func TestBootstrapReceiptsCompareByInstant(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	receipt := SeriesCatalogueBootstrapReceipt{Authority: ReferenceBootstrapAuthorityReservation{EvidenceID: "evidence", ReservedAt: now, ExpiresAt: now.Add(time.Minute)}}
	other := receipt
	other.Authority.ReservedAt = now.In(time.FixedZone("local", 3600))
	if !SameSeriesCatalogueBootstrapReceipt(receipt, other) {
		t.Error("the same instant in another zone differs")
	}
	other.Authority.ExpiresAt = now
	if SameSeriesCatalogueBootstrapReceipt(receipt, other) {
		t.Error("another expiry is the same")
	}
}
