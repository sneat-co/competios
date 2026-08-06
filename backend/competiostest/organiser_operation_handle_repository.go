package competiostest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
)

type OrganiserOperationHandleRepositoryFactory func() api4competiosapp.OrganiserOperationHandleRepository

// CheckOrganiserOperationHandleRepository runs the same atomic lease,
// retention, corruption, and deep-clone contract against every adapter.
func CheckOrganiserOperationHandleRepository(factory OrganiserOperationHandleRepositoryFactory) []error {
	if factory == nil {
		return []error{fmt.Errorf("organiser handle repository factory is nil")}
	}
	checks := []struct {
		name string
		run  func(OrganiserOperationHandleRepositoryFactory) error
	}{
		{"retry-conflict-and-outcome", checkOrganiserRetryConflictAndOutcome},
		{"expiry-admission-race", checkOrganiserExpiryAdmissionRace},
		{"generation-fence", checkOrganiserGenerationFence},
		{"lease-time-invariants", checkOrganiserLeaseTimeInvariants},
		{"private-retention-and-compaction", checkOrganiserPrivateRetentionAndCompaction},
		{"concurrent-command-admission", checkOrganiserConcurrentCommandAdmission},
		{"deep-clone-action-family", checkOrganiserDeepCloneActionFamily},
	}
	result := make([]error, 0)
	for _, check := range checks {
		if err := check.run(factory); err != nil {
			result = append(result, fmt.Errorf("%s: %w", check.name, err))
		}
	}
	return result
}

func checkOrganiserLeaseTimeInvariants(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	now := organiserConformanceNow()
	// Corrupt records must be rejected consistently by memory and durable
	// adapters: admission is before expiry, a generation lease is bounded from
	// its own issue instant, and neither timestamp can travel before issue.
	for name, mutate := range map[string]func(*api4competiosapp.OrganiserOperationRecord){
		"redeemed-before-issued": func(v *api4competiosapp.OrganiserOperationRecord) { v.RedeemedAt = v.IssuedAt.Add(-time.Nanosecond) },
		"redeemed-at-expiry":     func(v *api4competiosapp.OrganiserOperationRecord) { v.RedeemedAt = v.ExpiresAt },
		"lease-before-redeemed": func(v *api4competiosapp.OrganiserOperationRecord) {
			v.LeaseIssuedAt = v.RedeemedAt.Add(-time.Nanosecond)
		},
		"lease-too-long": func(v *api4competiosapp.OrganiserOperationRecord) {
			v.LeaseUntil = v.LeaseIssuedAt.Add(31 * time.Second)
		},
	} {
		value := organiserConformanceRecord("time-"+name, organiserBracketSelection())
		value.CommandDigest = organiserHash("time-command-" + name)
		value.RedemptionGeneration = 1
		value.RedeemedAt = now
		value.LeaseIssuedAt = now
		value.LeaseUntil = now.Add(30 * time.Second)
		mutate(&value)
		if err := factory().CreateOrganiserOperation(ctx, value); err == nil {
			return fmt.Errorf("accepted %s", name)
		}
	}
	repository := factory()
	record := organiserConformanceRecord("time-live", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
		return err
	}
	reserved, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, organiserHash("time-live-command"), now, now.Add(30*time.Second))
	if err != nil || !execute || !reserved.LeaseIssuedAt.Equal(now) || !reserved.LeaseUntil.Equal(now.Add(30*time.Second)) {
		return fmt.Errorf("bounded lease = (%+v, %v, %v)", reserved, execute, err)
	}
	return nil
}

func checkOrganiserRetryConflictAndOutcome(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	now := organiserConformanceNow()
	repository := factory()
	record := organiserConformanceRecord("retry", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
		return fmt.Errorf("create: %w", err)
	}
	if err := repository.CreateOrganiserOperation(ctx, record); err == nil {
		return fmt.Errorf("duplicate create succeeded")
	}
	command := organiserHash("command-a")
	reserved, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, command, now, now.Add(30*time.Second))
	if err != nil || !execute || reserved.RedemptionGeneration != 1 {
		return fmt.Errorf("initial reserve = (%v, generation %d, %v)", execute, reserved.RedemptionGeneration, err)
	}
	if _, execute, err = repository.ReserveOrganiserOperation(ctx, record.Hash, command, now.Add(time.Second), now.Add(31*time.Second)); err != nil || execute {
		return fmt.Errorf("active same-command lease = (%v, %v)", execute, err)
	}
	if _, execute, err = repository.ReserveOrganiserOperation(ctx, record.Hash, organiserHash("command-b"), now.Add(time.Second), now.Add(31*time.Second)); err == nil || execute {
		return fmt.Errorf("conflicting command was admitted")
	}
	wrongAction := api4competios.OrganiserOperationDTO{Action: string(api4competios.OrganiserOperationLaunchContest), CompetitionVersion: record.ExpectedVersion + 1}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, command, reserved.RedemptionGeneration, wrongAction, now.Add(time.Second)); err == nil {
		return fmt.Errorf("wrong-action outcome was accepted")
	}
	wrongVersion := api4competios.OrganiserOperationDTO{Action: string(record.Action), CompetitionVersion: record.ExpectedVersion - 1}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, command, reserved.RedemptionGeneration, wrongVersion, now.Add(time.Second)); err == nil {
		return fmt.Errorf("regressed-version outcome was accepted")
	}
	outcome := api4competios.OrganiserOperationDTO{Action: string(record.Action), CompetitionVersion: record.ExpectedVersion + 1}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, command, reserved.RedemptionGeneration, outcome, now.Add(time.Second)); err != nil {
		return fmt.Errorf("complete: %w", err)
	}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, command, reserved.RedemptionGeneration, outcome, now.Add(2*time.Second)); err != nil {
		return fmt.Errorf("idempotent complete: %w", err)
	}
	replay, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, command, record.ExpiresAt.Add(time.Minute), record.ExpiresAt.Add(time.Minute+30*time.Second))
	if err != nil || execute || replay.Outcome == nil || *replay.Outcome != outcome {
		return fmt.Errorf("post-expiry receipt replay = (%v, %+v, %v)", execute, replay.Outcome, err)
	}
	replay.Outcome.Action = "mutated"
	again, err := repository.GetOrganiserOperation(ctx, record.Hash)
	if err != nil || again.Outcome == nil || *again.Outcome != outcome {
		return fmt.Errorf("outcome alias escaped repository: %+v, %v", again.Outcome, err)
	}
	return nil
}

func checkOrganiserExpiryAdmissionRace(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	repository := factory()
	record := organiserConformanceRecord("expiry", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
		return err
	}
	observed := record.ExpiresAt.Add(-time.Nanosecond)
	reserved, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, organiserHash("expiry-command"), observed, observed.Add(30*time.Second))
	if err != nil || !execute {
		return fmt.Errorf("last-instant admission = (%v, %v)", execute, err)
	}
	outcome := api4competios.OrganiserOperationDTO{Action: string(record.Action), CompetitionVersion: record.ExpectedVersion + 1}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, reserved.CommandDigest, reserved.RedemptionGeneration, outcome, record.ExpiresAt.Add(5*time.Minute)); err != nil {
		return fmt.Errorf("admitted completion after public expiry: %w", err)
	}
	return nil
}

func checkOrganiserGenerationFence(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	now := organiserConformanceNow()
	repository := factory()
	record := organiserConformanceRecord("generation", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
		return err
	}
	command := organiserHash("generation-command")
	first, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, command, now, now.Add(30*time.Second))
	if err != nil || !execute {
		return fmt.Errorf("first generation: %v, %v", execute, err)
	}
	second, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, command, now.Add(30*time.Second), now.Add(60*time.Second))
	if err != nil || !execute || second.RedemptionGeneration != first.RedemptionGeneration+1 {
		return fmt.Errorf("second generation = (%d, %v, %v)", second.RedemptionGeneration, execute, err)
	}
	outcome := api4competios.OrganiserOperationDTO{Action: string(record.Action), CompetitionVersion: record.ExpectedVersion + 1}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, command, first.RedemptionGeneration, outcome, now.Add(31*time.Second)); err == nil {
		return fmt.Errorf("stale generation completed")
	}
	if err := repository.CompleteOrganiserOperation(ctx, record.Hash, command, second.RedemptionGeneration, outcome, now.Add(31*time.Second)); err != nil {
		return fmt.Errorf("current generation completion: %w", err)
	}
	return nil
}

func checkOrganiserPrivateRetentionAndCompaction(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	now := organiserConformanceNow()
	repository := factory()
	incomplete := organiserConformanceRecord("private-incomplete", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, incomplete); err != nil {
		return err
	}
	reserved, execute, err := repository.ReserveOrganiserOperation(ctx, incomplete.Hash, organiserHash("private-command"), now, now.Add(30*time.Second))
	if err != nil || !execute || reserved.Selection == nil {
		return fmt.Errorf("reserve incomplete = (%v, %v)", execute, err)
	}
	if _, execute, err = repository.ReserveOrganiserOperation(ctx, incomplete.Hash, reserved.CommandDigest, incomplete.PrivatePayloadExpiresAt, incomplete.PrivatePayloadExpiresAt.Add(30*time.Second)); err == nil || execute {
		return fmt.Errorf("private payload remained executable after retention")
	}
	if result, err := repository.CompactOrganiserOperations(ctx, incomplete.PrivatePayloadExpiresAt, 100); err != nil || result.Processed != 1 {
		return fmt.Errorf("delete incomplete = (%+v, %v)", result, err)
	}
	if _, err := repository.GetOrganiserOperation(ctx, incomplete.Hash); err == nil {
		return fmt.Errorf("incomplete private payload survived compaction")
	}

	completed := organiserConformanceRecord("private-completed", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, completed); err != nil {
		return err
	}
	reserved, execute, err = repository.ReserveOrganiserOperation(ctx, completed.Hash, organiserHash("complete-command"), now, now.Add(30*time.Second))
	if err != nil || !execute {
		return fmt.Errorf("reserve completed fixture = (%v, %v)", execute, err)
	}
	outcome := api4competios.OrganiserOperationDTO{Action: string(completed.Action), CompetitionVersion: completed.ExpectedVersion + 1}
	if err := repository.CompleteOrganiserOperation(ctx, completed.Hash, reserved.CommandDigest, reserved.RedemptionGeneration, outcome, now.Add(time.Second)); err != nil {
		return err
	}
	if result, err := repository.CompactOrganiserOperations(ctx, completed.PrivatePayloadExpiresAt, 100); err != nil || result.Processed != 1 {
		return fmt.Errorf("compact receipt = (%+v, %v)", result, err)
	}
	compacted, err := repository.GetOrganiserOperation(ctx, completed.Hash)
	if err != nil || compacted.Selection != nil || compacted.Outcome == nil || compacted.SeriesSpace != "" || compacted.EditionID != "" || compacted.Deployment != "" {
		return fmt.Errorf("compacted receipt = (%+v, %v)", compacted, err)
	}
	if replay, execute, err := repository.ReserveOrganiserOperation(ctx, completed.Hash, reserved.CommandDigest, completed.PrivatePayloadExpiresAt.Add(time.Second), completed.PrivatePayloadExpiresAt.Add(31*time.Second)); err != nil || execute || replay.Outcome == nil {
		return fmt.Errorf("minimal receipt replay = (%v, %+v, %v)", execute, replay.Outcome, err)
	}
	if result, err := repository.CompactOrganiserOperations(ctx, completed.ReplayExpiresAt, 100); err != nil || result.Processed != 1 {
		return fmt.Errorf("delete receipt = (%+v, %v)", result, err)
	}
	if _, err := repository.GetOrganiserOperation(ctx, completed.Hash); err == nil {
		return fmt.Errorf("receipt survived replay retention")
	}

	repository = factory()
	leased := organiserConformanceRecord("private-leased", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, leased); err != nil {
		return err
	}
	leasedCommand := organiserHash("leased-command")
	if _, execute, err := repository.ReserveOrganiserOperation(ctx, leased.Hash, leasedCommand, now, now.Add(30*time.Second)); err != nil || !execute {
		return fmt.Errorf("initial retention lease = (%v, %v)", execute, err)
	}
	leaseObserved := leased.PrivatePayloadExpiresAt.Add(-time.Second)
	if _, execute, err := repository.ReserveOrganiserOperation(ctx, leased.Hash, leasedCommand, leaseObserved, leaseObserved.Add(30*time.Second)); err != nil || !execute {
		return fmt.Errorf("retention-boundary lease = (%v, %v)", execute, err)
	}
	if result, err := repository.CompactOrganiserOperations(ctx, leased.PrivatePayloadExpiresAt, 100); err != nil || result.Processed != 0 {
		return fmt.Errorf("live lease was compacted = (%+v, %v)", result, err)
	}
	if result, err := repository.CompactOrganiserOperations(ctx, leaseObserved.Add(30*time.Second), 100); err != nil || result.Processed != 1 {
		return fmt.Errorf("expired private lease was not deleted = (%+v, %v)", result, err)
	}

	repository = factory()
	firstBatch := organiserConformanceRecord("batch-one", organiserBracketSelection())
	secondBatch := organiserConformanceRecord("batch-two", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, firstBatch); err != nil {
		return err
	}
	if err := repository.CreateOrganiserOperation(ctx, secondBatch); err != nil {
		return err
	}
	if result, err := repository.CompactOrganiserOperations(ctx, firstBatch.PrivatePayloadExpiresAt, 1); err != nil || result.Processed != 1 || !result.More {
		return fmt.Errorf("bounded first batch = (%+v, %v)", result, err)
	}
	if result, err := repository.CompactOrganiserOperations(ctx, firstBatch.PrivatePayloadExpiresAt, 1); err != nil || result.Processed != 1 || result.More {
		return fmt.Errorf("bounded final batch = (%+v, %v)", result, err)
	}
	return nil
}

func checkOrganiserConcurrentCommandAdmission(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	now := organiserConformanceNow()
	repository := factory()
	record := organiserConformanceRecord("concurrent-different", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
		return err
	}
	type result struct {
		execute bool
		err     error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var wait sync.WaitGroup
	for _, command := range []string{organiserHash("concurrent-a"), organiserHash("concurrent-b")} {
		wait.Add(1)
		go func(command string) {
			defer wait.Done()
			<-start
			_, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, command, now, now.Add(30*time.Second))
			results <- result{execute: execute, err: err}
		}(command)
	}
	close(start)
	wait.Wait()
	close(results)
	executions, failures := 0, 0
	for result := range results {
		if result.execute && result.err == nil {
			executions++
		} else if result.err != nil {
			failures++
		}
	}
	if executions != 1 || failures != 1 {
		return fmt.Errorf("different-command results executions=%d failures=%d", executions, failures)
	}

	repository = factory()
	record = organiserConformanceRecord("concurrent-same", organiserBracketSelection())
	if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
		return err
	}
	results = make(chan result, 8)
	start = make(chan struct{})
	command := organiserHash("same-command")
	for range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, execute, err := repository.ReserveOrganiserOperation(ctx, record.Hash, command, now, now.Add(30*time.Second))
			results <- result{execute: execute, err: err}
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	executions, failures = 0, 0
	for result := range results {
		if result.err != nil {
			failures++
		} else if result.execute {
			executions++
		}
	}
	if executions != 1 || failures != 0 {
		return fmt.Errorf("same-command results executions=%d failures=%d", executions, failures)
	}
	return nil
}

func checkOrganiserDeepCloneActionFamily(factory OrganiserOperationHandleRepositoryFactory) error {
	ctx := context.Background()
	selections := []api4competiosapp.OrganiserOperationSelection{
		organiserQualificationSelection(), organiserRosterLockSelection(), organiserRosterCorrectionSelection(), organiserBracketSelection(), organiserLaunchSelection(),
	}
	for index, selection := range selections {
		repository := factory()
		record := organiserConformanceRecord(fmt.Sprintf("clone-%d", index), selection)
		if err := repository.CreateOrganiserOperation(ctx, record); err != nil {
			return fmt.Errorf("create action %s: %w", selection.Action, err)
		}
		mutateOrganiserSelection(*record.Selection)
		stored, err := repository.GetOrganiserOperation(ctx, record.Hash)
		if err != nil || stored.Selection == nil || stored.Selection.StateDigest != selection.StateDigest || !selectionSentinelIntact(*stored.Selection) {
			return fmt.Errorf("create alias for action %s: %+v, %v", selection.Action, stored.Selection, err)
		}
		mutateOrganiserSelection(*stored.Selection)
		again, err := repository.GetOrganiserOperation(ctx, record.Hash)
		if err != nil || again.Selection == nil || !selectionSentinelIntact(*again.Selection) {
			return fmt.Errorf("read alias for action %s: %+v, %v", selection.Action, again.Selection, err)
		}
	}
	return nil
}

func organiserConformanceRecord(id string, selection api4competiosapp.OrganiserOperationSelection) api4competiosapp.OrganiserOperationRecord {
	now := organiserConformanceNow()
	stored := selection
	return api4competiosapp.OrganiserOperationRecord{
		Hash: organiserHash("handle-" + id), BindingDigest: organiserHash("binding-" + id), ActorDigest: organiserHash("actor-" + id),
		SeriesSpace: "series-space", EditionID: "edition", Deployment: "test", Action: selection.Action, ExpectedVersion: selection.CompetitionVersion,
		Selection: &stored, IssuedAt: now, ExpiresAt: now.Add(15 * time.Minute), PrivatePayloadExpiresAt: now.Add(time.Hour), ReplayExpiresAt: now.Add(7 * 24 * time.Hour),
	}
}

func organiserConformanceNow() time.Time { return time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC) }

func organiserHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func sealOrganiserSelection(value api4competiosapp.OrganiserOperationSelection) api4competiosapp.OrganiserOperationSelection {
	value.StateDigest = ""
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	value.StateDigest = hex.EncodeToString(digest[:])
	return value
}

func organiserQualificationSelection() api4competiosapp.OrganiserOperationSelection {
	return sealOrganiserSelection(api4competiosapp.OrganiserOperationSelection{Key: "qualification", Action: api4competios.OrganiserOperationQualifyChampion, Label: "Qualify champion", CompetitionID: "competition", CompetitionVersion: 7,
		Qualification: &competios.QualificationCommand{RelationID: "relation", ChampionUserID: "champion"}})
}

func organiserRosterLockSelection() api4competiosapp.OrganiserOperationSelection {
	return sealOrganiserSelection(api4competiosapp.OrganiserOperationSelection{Key: "roster", Action: api4competios.OrganiserOperationLockQualifiedRoster, Label: "Lock qualified roster", CompetitionID: "competition", CompetitionVersion: 7,
		RosterLock: &competios.EventRosterLockCommand{Entry: competios.Entry{Roster: []competios.RosterMember{{UserID: "entry-sentinel"}}}, Roster: competios.EventRosterSnapshot{Members: []competios.EventRosterMember{{UserID: "roster-sentinel"}}, Policy: competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "policy-sentinel", ExactCount: 1}}}}}})
}

func organiserRosterCorrectionSelection() api4competiosapp.OrganiserOperationSelection {
	return sealOrganiserSelection(api4competiosapp.OrganiserOperationSelection{Key: "correction", Action: api4competios.OrganiserOperationCorrectQualifiedRoster, Label: "Correct qualified roster", CompetitionID: "competition", CompetitionVersion: 7,
		RosterCorrection: &competios.QualifiedEventRosterCorrectionCommand{ReplacementRoster: competios.EventRosterSnapshot{Members: []competios.EventRosterMember{{UserID: "correction-sentinel"}}, Policy: competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "correction-policy-sentinel", ExactCount: 1}}}}}})
}

func organiserBracketSelection() api4competiosapp.OrganiserOperationSelection {
	return sealOrganiserSelection(api4competiosapp.OrganiserOperationSelection{Key: "bracket", Action: api4competios.OrganiserOperationLockBracket, Label: "Lock tournament bracket", CompetitionID: "competition", CompetitionVersion: 7,
		Seeding: &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"seed-sentinel", "seed-two"}}})
}

func organiserLaunchSelection() api4competiosapp.OrganiserOperationSelection {
	return sealOrganiserSelection(api4competiosapp.OrganiserOperationSelection{Key: "launch", Action: api4competios.OrganiserOperationLaunchContest, Label: "Launch scheduled contest", CompetitionID: "competition", CompetitionVersion: 7, ContestID: "contest",
		Assignments: []competios.SideAssignmentInput{{EntryID: "assignment-sentinel", Side: "side-one"}}})
}

func mutateOrganiserSelection(value api4competiosapp.OrganiserOperationSelection) {
	if value.Qualification != nil {
		value.Qualification.ChampionUserID = "mutated"
	}
	if value.RosterLock != nil {
		value.RosterLock.Entry.Roster[0].UserID = "mutated"
		value.RosterLock.Roster.Members[0].UserID = "mutated"
		value.RosterLock.Roster.Policy.Roles[0].Role = "mutated"
	}
	if value.RosterCorrection != nil {
		value.RosterCorrection.ReplacementRoster.Members[0].UserID = "mutated"
		value.RosterCorrection.ReplacementRoster.Policy.Roles[0].Role = "mutated"
	}
	if value.Seeding != nil {
		value.Seeding.AdminOrder[0] = "mutated"
	}
	if len(value.Assignments) != 0 {
		value.Assignments[0].EntryID = "mutated"
	}
}

func selectionSentinelIntact(value api4competiosapp.OrganiserOperationSelection) bool {
	switch value.Action {
	case api4competios.OrganiserOperationQualifyChampion:
		return value.Qualification.ChampionUserID == "champion"
	case api4competios.OrganiserOperationLockQualifiedRoster:
		return value.RosterLock.Entry.Roster[0].UserID == "entry-sentinel" && value.RosterLock.Roster.Members[0].UserID == "roster-sentinel" && value.RosterLock.Roster.Policy.Roles[0].Role == "policy-sentinel"
	case api4competios.OrganiserOperationCorrectQualifiedRoster:
		return value.RosterCorrection.ReplacementRoster.Members[0].UserID == "correction-sentinel" && value.RosterCorrection.ReplacementRoster.Policy.Roles[0].Role == "correction-policy-sentinel"
	case api4competios.OrganiserOperationLockBracket:
		return value.Seeding.AdminOrder[0] == "seed-sentinel"
	case api4competios.OrganiserOperationLaunchContest:
		return value.Assignments[0].EntryID == "assignment-sentinel"
	default:
		return false
	}
}
