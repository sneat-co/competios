package dal4competios

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func encodingError[V, P any](encode func(V) (P, error)) error {
	var invalid V
	_, err := encode(invalid)
	return err
}

func TestInvalidValuesAreNeverEncoded(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ err, want error }{
		"registration":   {encodingError(encodeRegistrationReceipt), competios.ErrInvalidRegistrationCommand},
		"paid attempt":   {encodingError(encodePaidAttempt), competios.ErrInvalidRegistrationCommand},
		"attendance":     {encodingError(encodeAttendanceProjection), competios.ErrInvalidAttendanceProjection},
		"event":          {encodingError(encodeEventRecord), competios.ErrInvalidEventRecord},
		"tournament":     {encodingError(encodeTournamentRecord), competios.ErrInvalidEventRecord},
		"legacy wrapper": {encodingError(encodeLegacyCompetitionWrapper), competios.ErrInvalidEventRecord},
		"event series":   {encodingError(encodeEventSeriesRecord), competios.ErrInvalidSeriesRecord},
		"attachment":     {encodingError(encodeSeriesEditionAttachment), competios.ErrInvalidSeriesRecord},
		"plan": {encodingError(func(value competios.OrganiserOperationPlan) (persistedOrganiserOperationPlan, error) {
			return encodeOrganiserOperationPlan(&value)
		}), competios.ErrInvalidCommand},
		"operation":       {encodingError(encodeOrganiserOperation), api4competios.ErrInvalid},
		"interaction":     {encodingError(newInteractionPersistence), seriesinteraction.ErrInvalidInteraction},
		"command":         {encodingError(newCommandPersistence), seriesinteraction.ErrInvalidInteraction},
		"operation claim": {encodingError(newOperationClaimPersistence), seriesinteraction.ErrInvalidInteraction},
		"qualification":   {encodingError(encodeQualificationState), competios.ErrInvalidQualification},
	} {
		if test.err != test.want {
			t.Errorf("%s: error = %v, want %v", name, test.err, test.want)
		}
	}

	// Nothing reaches the database either.
	entry := newOrganiserOperationEntry("hash")
	store := func(context.Context, record.Record) error {
		t.Error("stored an invalid value")
		return nil
	}
	if err := storeEncoded(context.Background(), store, entry, encodeOrganiserOperation, api4competiosapp.OrganiserOperationRecord{}); err != api4competios.ErrInvalid {
		t.Errorf("store error = %v", err)
	}
	if err := writeCompetitionInTransaction(context.Background(), nil, &competios.Competition{}, persistedCompetitionRecord{}); err == nil {
		t.Error("stored an invalid Competition")
	}
}

func TestSealedPayloadLimits(t *testing.T) {
	t.Parallel()
	invalid := errors.New("invalid")
	for name, value := range map[string]any{"unmarshalable": func() {}, "too large": strings.Repeat("a", 20)} {
		if payload, digest, err := sealJSON(value, true, 20, invalid); err != invalid || payload != nil || digest != "" {
			t.Errorf("sealJSON %s = %q, %q, %v", name, payload, digest, err)
		}
	}

	format := chunkedFormat{schemaVersion: 1, chunkSize: 64, maxChunks: 2, maxJSONBytes: 1024}
	noise := make([]byte, 300)
	_, _ = rand.Read(noise) // cannot fail
	for name, test := range map[string]struct {
		value any
		want  string
	}{
		"unmarshalable":  {func() {}, "unsupported type"},
		"too large":      {strings.Repeat("a", 1023), "JSON is 1025 bytes"},
		"incompressible": {noise, "persistence chunks"},
	} {
		if _, chunks, err := format.seal(test.value); err == nil || !strings.Contains(err.Error(), test.want) || chunks != nil {
			t.Errorf("seal %s = %d chunks, %v", name, len(chunks), err)
		}
	}

	compress := func(value string) []byte {
		var buffer bytes.Buffer
		writer := gzip.NewWriter(&buffer)
		_, _ = writer.Write([]byte(value))
		_ = writer.Close()
		return buffer.Bytes()
	}
	valid := compress(`"value"`)
	for name, test := range map[string]struct {
		payload []byte
		want    string
	}{
		"intact":    {valid, ""},
		"no gzip":   {[]byte("not gzip"), "open compressed payload"},
		"truncated": {valid[:len(valid)-4], "decompress payload"},
		"bomb":      {compress(strings.Repeat(" ", 2000)), "decompressed payload is too large"},
	} {
		var value string
		err := format.open(chunkedPayload{SchemaVersion: 1, Encoding: chunkedPayloadEncoding, ChunkCount: 1, PayloadSize: len(test.payload), PayloadSHA256: sha256Hex(test.payload)}, [][]byte{test.payload}, &value)
		if test.want == "" && (err != nil || value != "value") || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Errorf("open %s = %q, %v", name, value, err)
		}
	}
}

func TestOversizedAggregatesAreNotEncoded(t *testing.T) {
	t.Parallel()
	oversized := strings.Repeat("a", maxCompetitionJSONBytes)
	competition := testCompetition(t)
	competition.Name = oversized
	if _, chunks, err := encodeCompetition(competition); !errors.Is(err, competios.ErrInvalidCompetition) || chunks != nil {
		t.Errorf("Competition: %d chunks, %v", len(chunks), err)
	}
	value := persistenceSeriesFixture("space", "slug")
	application := value.Applications["creator"]
	application.Private.Contact = oversized
	value.Applications["creator"] = application
	if err := series.ValidatePersistedSeries(value); err != nil {
		t.Fatal(err)
	}
	if _, chunks, err := encodeSeries(value); err != series.ErrInvalidSeries || chunks != nil {
		t.Errorf("Series: %d chunks, %v", len(chunks), err)
	}
}

type undeletable struct {
	dal.ReadwriteTransaction
	err error
}

func (tx undeletable) Delete(context.Context, *record.Key) error { return tx.err }

func TestStaleChunkThatCannotBeDeleted(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused")
	write := chunkWrite{previous: 1, key: func(index int) *record.Key { return competitionChunkKey("cup", index) }}
	if err := write.set(context.Background(), undeletable{err: refused}); err != refused {
		t.Errorf("error = %v", err)
	}
}

func TestContentionGateRefusals(t *testing.T) {
	t.Parallel()
	var gate draftStartContentionGate
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, test := range map[string]struct {
		ctx  context.Context
		key  string
		want error
	}{
		"no context": {nil, "key", context.Canceled},
		"cancelled":  {cancelled, "key", context.Canceled},
		"no key":     {context.Background(), "", competios.ErrInvalidDraftCommand},
	} {
		if release, err := gate.acquire(test.ctx, test.key); err != test.want || release != nil {
			t.Errorf("%s: error = %v, want %v", name, err, test.want)
		}
	}

	release, err := gate.acquire(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	waiting, stopWaiting := context.WithCancel(context.Background())
	stopped := make(chan error)
	go func() {
		_, err := gate.acquire(waiting, "key")
		stopped <- err
	}()
	stopWaiting()
	if err := <-stopped; err != context.Canceled {
		t.Errorf("cancelled wait error = %v", err)
	}
	release()
	if len(gate.entries) != 0 {
		t.Errorf("gate retains %v", gate.entries)
	}
}

// TestRepositoryLiteralHasItsOwnGates guards a Repository that no constructor
// made: it shares fallback gates with others but never waits for them.
func TestRepositoryLiteralHasItsOwnGates(t *testing.T) {
	t.Parallel()
	first, second := &Repository{}, &Repository{}
	for name, acquire := range map[string]func(context.Context, *Repository) (func(), error){
		"draft start": func(ctx context.Context, r *Repository) (func(), error) {
			return r.acquireDraftStart(ctx, storyPrincipal, storyGame)
		},
		"competition update": func(ctx context.Context, r *Repository) (func(), error) {
			return r.acquireCompetitionUpdate(ctx, "cup")
		},
	} {
		release, err := acquire(context.Background(), first)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if releaseSecond, err := acquire(context.Background(), second); err != nil {
			t.Errorf("%s of another repository: %v", name, err)
		} else {
			releaseSecond()
		}
		waiting, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		if _, err := acquire(waiting, first); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: second entry error = %v", name, err)
		}
		cancel()
		release()
	}
}

func TestOrganiserOperationRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("handles")
	repository := NewOrganiserOperationsRepository(db)
	var fresh []api4competiosapp.OrganiserOperationRecord
	for _, persisted := range storedRecords[persistedOrganiserOperation](t, db, organiserOperationsCollection) {
		var value api4competiosapp.OrganiserOperationRecord
		if !openJSON(persisted.Payload, persisted.SHA256, maxOrganiserOperationBytes, &value) {
			t.Fatal("corrupt fixture")
		}
		if value.CommandDigest == "" {
			fresh = append(fresh, value)
		}
	}
	if len(fresh) < 2 {
		t.Fatalf("fixture has %d fresh operations", len(fresh))
	}
	unknown, digest := interactionTestHash("unknown"), interactionTestHash("digest")
	reserve := func(hash string, at time.Time) error {
		value, execute, err := repository.ReserveOrganiserOperation(ctx, hash, digest, at, at.Add(time.Second))
		if execute || value.Hash != "" {
			t.Errorf("refused reservation = %+v, %t", value, execute)
		}
		return err
	}
	unused, settled := fresh[0], fresh[1].Hash
	done, execute, err := repository.ReserveOrganiserOperation(ctx, settled, digest, fresh[1].IssuedAt, fresh[1].IssuedAt.Add(time.Second))
	if err != nil || !execute {
		t.Fatalf("reservation = %t, %v", execute, err)
	}
	done.Outcome = &api4competios.OrganiserOperationDTO{Action: string(done.Action), CompetitionVersion: done.ExpectedVersion}
	other := *done.Outcome
	other.CompetitionVersion++
	complete := func(hash string, outcome api4competios.OrganiserOperationDTO, at time.Time) error {
		return repository.CompleteOrganiserOperation(ctx, hash, done.CommandDigest, done.RedemptionGeneration, outcome, at)
	}
	if err := complete(settled, *done.Outcome, done.RedeemedAt); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct{ err, want error }{
		"reserve after replay window":  {reserve(unused.Hash, unused.ReplayExpiresAt), api4competios.ErrNotFound},
		"reserve expired handle":       {reserve(unused.Hash, unused.ExpiresAt), api4competios.ErrNotFound},
		"complete unknown":             {complete(unknown, *done.Outcome, done.IssuedAt), api4competios.ErrNotFound},
		"complete after replay window": {complete(settled, *done.Outcome, done.ReplayExpiresAt), api4competios.ErrNotFound},
		"complete otherwise":           {complete(settled, other, done.RedeemedAt), api4competios.ErrConflict},
		"complete again":               {complete(settled, *done.Outcome, done.RedeemedAt), nil},
	} {
		if test.err != test.want {
			t.Errorf("%s: error = %v, want %v", name, test.err, test.want)
		}
	}
	if stored, err := repository.GetOrganiserOperation(ctx, settled); err != nil || *stored.Outcome != *done.Outcome {
		t.Errorf("operation after refusals = %+v, %v", stored, err)
	}
	if value, err := repository.GetOrganiserOperation(ctx, unknown); err != api4competios.ErrNotFound || value.Hash != "" {
		t.Errorf("unknown operation = %+v, %v", value, err)
	}
	persisted, err := encodeOrganiserOperation(unused)
	if err != nil {
		t.Fatal(err)
	}
	plant(t, db, row(newOrganiserOperationEntry(unknown), persisted))
	if value, err := repository.GetOrganiserOperation(ctx, unknown); err != api4competios.ErrInvalid || value.Hash != "" {
		t.Errorf("operation under another hash = %+v, %v", value, err)
	}
}

func TestOrganiserPlanRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := filledStore("plans")
	repository := NewOrganiserOperationPlanRepository(db)
	if plan, err := repository.GetOrganiserOperationPlan(ctx, "space", "unknown"); err != contract4competios.ErrNotFound || plan != nil {
		t.Errorf("unknown plan = %+v, %v", plan, err)
	}
	refused := errors.New("refused")
	if plan, err := repository.UpdateOrganiserOperationPlan(ctx, "space", "edition", func(*competios.OrganiserOperationPlan) error { return refused }); err != refused || plan != nil {
		t.Errorf("refused update = %+v, %v", plan, err)
	}
}

func TestSeriesInteractionRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := storeSuiteTime
	clock := now
	repository := NewSeriesInteractionRepository(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return clock })
	interaction := interactionTestValue("refusals", now)
	if err := repository.Create(ctx, interaction); err != nil {
		t.Fatal(err)
	}
	command := interactionTestCommand("refused", contract4competios.InteractionActionAcceptInvite, now)
	reserve := func(change func(*seriesinteraction.StoredCommand)) error {
		candidate := command
		change(&candidate)
		value, created, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, candidate)
		if created || value.CommandID != "" {
			t.Errorf("refused reservation = %+v, %t", value, created)
		}
		return err
	}
	refused := errors.New("refused")
	update := func(change func(*seriesinteraction.StoredInteraction) error) error {
		value, err := repository.Update(ctx, interaction.Hash, change)
		if value.Hash != "" {
			t.Errorf("refused update = %+v", value)
		}
		return err
	}
	_, unknown := repository.Get(ctx, interactionTestHash("unknown"))
	check := func(name string, err, want error) {
		if err != want {
			t.Errorf("%s: error = %v, want %v", name, err, want)
		}
	}
	check("unknown interaction", unknown, seriesinteraction.ErrInteractionNotFound)
	check("hash of another command", reserve(func(value *seriesinteraction.StoredCommand) { value.Hash = interactionTestHash("other") }), seriesinteraction.ErrInvalidInteraction)
	check("completed command", reserve(func(value *seriesinteraction.StoredCommand) {
		projection := contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
		value.State, value.LeaseExpiresAt, value.CompletedAt = seriesinteraction.CommandCompleted, time.Time{}, now
		value.Outcome = contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: value.Action, Projection: &projection, ProjectionVersion: projection.ProjectionVersion}
	}), seriesinteraction.ErrInvalidInteraction)
	check("refused update", update(func(*seriesinteraction.StoredInteraction) error { return refused }), refused)
	clock = interaction.ExpiresAt
	check("expired update", update(func(*seriesinteraction.StoredInteraction) error { return nil }), seriesinteraction.ErrInteractionNotFound)
	clock = now.AddDate(-1, 0, 0)
	check("update before issue", update(func(*seriesinteraction.StoredInteraction) error { return nil }), seriesinteraction.ErrInvalidInteraction)
	clock = now

	claim := func(command string) record.Record {
		value, err := newOperationClaimPersistence(persistedOperationClaim{OperationKey: seriesinteraction.OperationKey(interaction), CommandHash: interactionTestHash(command)})
		if err != nil {
			t.Fatal(err)
		}
		return row(newSeriesInteractionOperationEntry(seriesinteraction.OperationKey(interaction)), value)
	}
	plant(t, repository.DB, claim("lost"))
	check("claim without its command", reserve(func(*seriesinteraction.StoredCommand) {}), seriesinteraction.ErrInteractionNotFound)
	foreign := interactionTestCommand("foreign", contract4competios.InteractionActionAcceptInvite, now)
	foreign.OperationKey = interactionTestHash("other-operation")
	if err := plantCommandOnly(ctx, repository, foreign); err != nil {
		t.Fatal(err)
	}
	plant(t, repository.DB, claim("foreign"))
	check("claim of another operation", reserve(func(*seriesinteraction.StoredCommand) {}), seriesinteraction.ErrInvalidInteraction)
	plant(t, repository.DB, record.NewRecordWithData(seriesInteractionCommandKey(foreign.Hash), &persistedSeriesInteraction{SchemaVersion: seriesInteractionSchemaVersion}))
	check("claim of a corrupt command", reserve(func(*seriesinteraction.StoredCommand) {}), seriesinteraction.ErrInvalidInteraction)

	if err := plantCommandOnly(ctx, repository, command); err != nil {
		t.Fatal(err)
	}
	value, err := repository.UpdateCommand(ctx, command.Hash, func(*seriesinteraction.StoredCommand) error { return refused })
	if value.CommandID != "" {
		t.Errorf("refused command update = %+v", value)
	}
	check("refused command update", err, refused)

	stored, err := repository.Get(ctx, interaction.Hash)
	if err != nil || stored.LastCommandID != "" {
		t.Errorf("interaction after refusals = %+v, %v", stored, err)
	}

	broken := interaction
	broken.BotProfileID = ""
	payload, digest, err := sealJSON(broken, true, maxSeriesInteractionPayloadBytes, nil)
	if err != nil {
		t.Fatal(err)
	}
	plant(t, repository.DB, row(newSeriesInteractionEntry(interaction.Hash), persistedSeriesInteraction{SchemaVersion: seriesInteractionSchemaVersion, Payload: payload, PayloadSHA256: digest, ExpiresAt: interaction.ExpiresAt}))
	_, err = repository.Get(ctx, interaction.Hash)
	check("invalid stored interaction", err, seriesinteraction.ErrInvalidInteraction)
}

func TestRateLimiterRefusesWithoutTimeOrContext(t *testing.T) {
	t.Parallel()
	limiter, now, request := rateLimiterFixture(t, 1)
	at := *now
	*now = time.Time{}
	if err := limiter.Allow(context.Background(), request); err != api4competios.ErrInvalid {
		t.Errorf("error without time = %v", err)
	}
	*now = at
	ctx, cancel := context.WithCancel(context.Background())
	limiter.now = func() time.Time {
		cancel()
		return at
	}
	if err := limiter.Allow(ctx, request); !errors.Is(err, context.Canceled) {
		t.Errorf("error of a request cancelled before its transaction = %v", err)
	}
	limiter.now = func() time.Time { return at }
	if err := limiter.Allow(context.Background(), request); err != nil {
		t.Errorf("refused requests were counted: %v", err)
	}
}

func TestQualifiedRosterRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	scenario := qualifiedRosterRaceFixture(t, repository, repository, "refused-cup")
	refused := errors.New("refused")
	lock := competios.EventRosterLockCommand{CommandID: "lock"}
	update := func(err error) func(*competios.QualificationState) error {
		return func(*competios.QualificationState) error { return err }
	}
	change := func(ctx context.Context, repository *Repository, target competios.CompetitionID, updated error) error {
		lock.Roster.TargetCompetitionID = target
		outcome, err := repository.LockQualifiedEventRoster(ctx, lock, update(updated))
		if outcome != (competios.EnrollOutcome{}) {
			t.Errorf("refused lock = %+v", outcome)
		}
		return err
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, missing := repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, "missing", 1, update(nil))
	for name, test := range map[string]struct{ err, want error }{
		"no target":         {change(ctx, repository, "", nil), competios.ErrInvalidQualification},
		"no repository":     {change(ctx, nil, scenario.competitionID, nil), competios.ErrPortNotConfigured},
		"cancelled":         {change(cancelled, repository, scenario.competitionID, nil), context.Canceled},
		"refused by caller": {change(ctx, repository, scenario.competitionID, refused), refused},
		"no Competition":    {missing, competios.ErrCompetitionNotFound},
	} {
		if !errors.Is(test.err, test.want) {
			t.Errorf("%s: error = %v, want %v", name, test.err, test.want)
		}
	}
}

// TestCorrectionOfAnUnlockedQualification needs no adjudication although
// another party of the Competition has started.
func TestCorrectionOfAnUnlockedQualification(t *testing.T) {
	t.Parallel()
	relation := competios.QualificationRelation{ID: "unlocked", CreatorProgrammeRecordID: "record", CreatorUserID: "creator"}
	command := competios.QualificationCommand{SupersedesID: relation.ID, CreatorProgrammeRecordID: "record", CreatorUserID: "creator"}
	started := &competios.Competition{
		Entries: []competios.Entry{{ID: "entry", ParticipantID: "party"}},
		Stages:  []competios.Stage{{Contests: []competios.Contest{{Status: competios.ContestStatusStarted, Slots: []competios.Slot{{EntryID: "entry"}}}}}},
	}
	state := &competios.QualificationState{Relations: []competios.QualificationRelation{relation}}
	if !correctionFenceProvesAffectedParty(started, state, command) {
		t.Error("refused a correction that affects no locked party")
	}
	state.EventRosters.Snapshots = []competios.EventRosterSnapshot{{ParticipantID: "party", Members: []competios.EventRosterMember{{QualificationRelationID: relation.ID}}}}
	if correctionFenceProvesAffectedParty(started, state, command) {
		t.Error("accepted a correction of a started party without an adjudication")
	}
}
