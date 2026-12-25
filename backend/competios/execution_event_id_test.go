package competios

import (
	"encoding/json"
	"testing"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func TestOrderedResultSerializesExecutionEventID(t *testing.T) {
	t.Parallel()
	encoded, err := json.Marshal(OrderedResult{
		ExecutionEventID: contract4competios.ExecutionEventID("execution-event-1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["executionEventID"]; !ok {
		t.Fatalf("execution event identifier missing from result JSON: %s", encoded)
	}
	if _, ok := fields["eventID"]; ok {
		t.Fatalf("retired lifecycle event identifier remained in result JSON: %s", encoded)
	}
}
