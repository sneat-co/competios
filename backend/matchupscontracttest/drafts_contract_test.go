package matchupscontracttest

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/sneat-co/matchups/backend/matchupscontract"
)

func TestDraftContractHelpersExposeBoundedFormatsAndDefaults(t *testing.T) {
	for _, test := range []struct {
		rounds uint8
		want   uint16
		valid  bool
	}{
		{rounds: 0, valid: false},
		{rounds: 1, want: 2, valid: true},
		{rounds: 2, want: 4, valid: true},
		{rounds: 8, want: 256, valid: true},
		{rounds: 9, valid: false},
	} {
		capacity, valid := matchupscontract.FixedKnockoutCapacity(test.rounds)
		if capacity != test.want || valid != test.valid {
			t.Errorf("FixedKnockoutCapacity(%d) = (%d, %t), want (%d, %t)", test.rounds, capacity, valid, test.want, test.valid)
		}
	}

	knockout := matchupscontract.FixedKnockoutFormatCapability()
	if len(knockout.CapacityOptions) != 8 || knockout.ParticipantCountPerContest != 2 || knockout.AdvancementCountPerContest != 1 {
		t.Fatalf("knockout capability = %+v", knockout)
	}
	if knockout.CapacityOptions[0].Capacity != 2 || knockout.CapacityOptions[7].Capacity != 256 {
		t.Fatalf("knockout capacities = %+v", knockout.CapacityOptions)
	}

	preferans := matchupscontract.Preferans9FormatCapability()
	if len(preferans.Stages) != 2 || preferans.Stages[0].ContestCount != 3 ||
		preferans.Stages[0].ParticipantCountPerContest != 3 ||
		preferans.Stages[0].AdvancementCountPerContest != 1 {
		t.Fatalf("Preferans 9 capability = %+v", preferans)
	}
	destinations := preferans.Stages[0].QualificationDestinations
	if len(destinations) != 3 {
		t.Fatalf("Preferans 9 destinations = %+v", destinations)
	}
	seen := make(map[matchupscontract.DestinationID]bool, len(destinations))
	for _, destination := range destinations {
		if seen[destination.DestinationID] || destination.TargetStageID != "final" || destination.TargetSlot == 0 {
			t.Fatalf("Preferans 9 destination = %+v", destination)
		}
		seen[destination.DestinationID] = true
	}
	generic := matchupscontract.FormatCapability{
		TemplateID:                 "n-player-fixture",
		ParticipantCountPerContest: 4,
		AdvancementCountPerContest: 2,
		Stages: []matchupscontract.FormatStageCapability{{
			StageID:                    "fixture-stage",
			ContestCount:               1,
			ParticipantCountPerContest: 4,
			AdvancementCountPerContest: 2,
			QualificationDestinations: []matchupscontract.QualificationDestination{
				{DestinationID: "fixture-slot-1", TargetStageID: "next", TargetContest: 1, TargetSlot: 1},
				{DestinationID: "fixture-slot-2", TargetStageID: "next", TargetContest: 1, TargetSlot: 2},
			},
		}},
	}
	if generic.Stages[0].AdvancementCountPerContest < 2 ||
		generic.Stages[0].QualificationDestinations[0].DestinationID == generic.Stages[0].QualificationDestinations[1].DestinationID {
		t.Fatalf("generic N-player capability = %+v", generic)
	}

	defaults := matchupscontract.DefaultChessRaidersDraftContent("current")
	if defaults.Title != "Chess Raiders Cup" || defaults.GameID != "chess-raiders" ||
		defaults.ParticipantKind != matchupscontract.ParticipantTeam ||
		defaults.Format.Parameters.Rounds != 2 || defaults.EconomicMode != matchupscontract.EconomicModeFree {
		t.Fatalf("Chess Raiders defaults = %+v", defaults)
	}
	freeOnly := matchupscontract.FreeOnlyEconomicCapabilities()
	if len(freeOnly) != 1 || freeOnly[0].Mode != matchupscontract.EconomicModeFree {
		t.Fatalf("free-only capabilities = %+v", freeOnly)
	}
}

func TestDraftContractCarriesDistinctProjectionVersions(t *testing.T) {
	draft := matchupscontract.DraftProjection{
		DraftID:          "draft-1",
		AggregateVersion: matchupscontract.AggregateVersion("aggregate-7"),
		ContentRevision:  matchupscontract.ContentRevision("content-12"),
		State:            matchupscontract.DraftActive,
	}
	encoded, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	payload := string(encoded)
	for _, field := range []string{`"aggregateVersion":"aggregate-7"`, `"contentRevision":"content-12"`} {
		if !strings.Contains(payload, field) {
			t.Fatalf("draft JSON %q does not contain %s", payload, field)
		}
	}

	metadata := matchupscontract.CommandMetadata{
		CommandID:                "command-1",
		ExpectedAggregateVersion: "aggregate-7",
	}
	if metadata.CommandID == "" || metadata.ExpectedAggregateVersion != draft.AggregateVersion {
		t.Fatalf("command metadata = %+v", metadata)
	}
	update := matchupscontract.UpdateDraftCommand{
		Caller:   matchupscontract.CallerContext{Principal: matchupscontract.NewAuthenticatedPrincipal("actor")},
		Metadata: metadata,
		DraftID:  "draft-1",
		Patch:    matchupscontract.DraftPatch{Title: stringPointer("New title")},
	}
	encoded, err = json.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"commandID":"command-1"`, `"expectedAggregateVersion":"aggregate-7"`, `"draftID":"draft-1"`, `"title":"New title"`} {
		if !strings.Contains(string(encoded), field) {
			t.Fatalf("update JSON %q does not contain %s", encoded, field)
		}
	}
}

func stringPointer(value string) *string { return &value }

func TestDraftContractPrincipalAndCommandShapesDoNotExposeSurfaceAuthority(t *testing.T) {
	provisional := matchupscontract.NewProvisionalTelegramPrincipal("bot", "validated-user")
	if provisional.Kind != matchupscontract.PrincipalProvisional || provisional.Provisional == nil {
		t.Fatalf("provisional principal = %+v", provisional)
	}
	if anonymous := matchupscontract.NewAnonymousPrincipal(); anonymous.Kind != matchupscontract.PrincipalAnonymous || anonymous.ActorID != "" {
		t.Fatalf("anonymous principal = %+v", anonymous)
	}

	types := []reflect.Type{
		reflect.TypeOf(matchupscontract.PrincipalRef{}),
		reflect.TypeOf(matchupscontract.CallerContext{}),
		reflect.TypeOf(matchupscontract.CommandMetadata{}),
		reflect.TypeOf(matchupscontract.StartOrResumeDraftCommand{}),
		reflect.TypeOf(matchupscontract.UpdateDraftCommand{}),
		reflect.TypeOf(matchupscontract.ClaimAndSubmitDraftCommand{}),
		reflect.TypeOf(matchupscontract.InviteEntryCommand{}),
		reflect.TypeOf(matchupscontract.RequestEntryCommand{}),
		reflect.TypeOf(matchupscontract.SeedCompetitionCommand{}),
		reflect.TypeOf(matchupscontract.DraftOutcome{}),
		reflect.TypeOf(matchupscontract.CompetitionProjection{}),
	}
	for _, typ := range types {
		assertNoForbiddenFields(t, typ, map[reflect.Type]bool{})
	}
}

func assertNoForbiddenFields(t *testing.T, typ reflect.Type, visited map[reflect.Type]bool) {
	t.Helper()
	if typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		assertNoForbiddenFields(t, typ.Elem(), visited)
		return
	}
	if typ.Kind() != reflect.Struct || visited[typ] {
		return
	}
	visited[typ] = true
	for index := 0; index < typ.NumField(); index++ {
		field := typ.Field(index)
		name := strings.ToLower(field.Name)
		for _, forbidden := range []string{"chat", "role", "evidence", "wallet", "receipt"} {
			if strings.Contains(name, forbidden) {
				t.Fatalf("%s exposes forbidden field %q", typ, field.Name)
			}
		}
		assertNoForbiddenFields(t, field.Type, visited)
	}
}

func TestDraftApplicationDeclaresAllFirstSliceAndLifecycleOperations(t *testing.T) {
	typeName := reflect.TypeOf((*matchupscontract.DraftApplication)(nil)).Elem()
	want := []string{
		"GetCapabilities", "StartOrResumeDraft", "CreateAdditionalDraft", "MakePrimaryDraft",
		"GetDraft", "ListDrafts", "UpdateDraft", "AbandonDraft", "SubmitDraft", "ClaimAndSubmitDraft",
		"GetCompetition", "ListEntries", "GetEntry", "InviteEntry", "RequestEntry", "AcceptEntry",
		"ApproveEntry", "RejectEntry", "RevokeInvitation", "WithdrawEntry", "LockEnrolment", "SeedCompetition",
	}
	methods := make(map[string]bool, typeName.NumMethod())
	for index := 0; index < typeName.NumMethod(); index++ {
		methods[typeName.Method(index).Name] = true
	}
	for _, method := range want {
		if !methods[method] {
			t.Errorf("DraftApplication is missing %s", method)
		}
	}
}
