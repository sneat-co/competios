package competios

import "testing"

// CheckRefusedChanges lets the external tests use checkRefusedChanges.
func CheckRefusedChanges[T any](t *testing.T, fixture func() *T, validate func(*T) error, want error, changes map[string]func(*T)) {
	t.Helper()
	checkRefusedChanges(t, fixture, validate, want, changes)
}
