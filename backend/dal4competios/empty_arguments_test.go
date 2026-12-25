package dal4competios

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// No port may read or write anything for an empty command, and none may panic
// when its adapter was never configured.
func TestEveryPortRefusesEmptyArguments(t *testing.T) {
	t.Parallel()
	context0 := reflect.ValueOf(context.Background())
	// These ask for everything there is, which is nothing in an empty store.
	valid := []string{
		"Repository.ListSeries", "Repository.ListSeriesPage", "SeriesRepository.List", "Repository.ListPublishedEvents",
		"Repository.ListPendingAttendanceProjections",
	}
	for state, db := range map[string]dal.DB{"no database": nil, "empty": sneatcoretesting.NewInMemoryTestDB()} {
		clock := func() time.Time { return storeSuiteTime }
		for _, port := range []any{
			New(db), NewSeriesRepository(New(db)), NewOrganiserOperationPlanRepository(db), NewOrganiserOperationsRepository(db),
			NewSeriesInteractionRepository(db, clock), &RateLimiter{db: db, now: clock},
			(*Repository)(nil), (*SeriesRepository)(nil), (*OrganiserOperationPlanRepository)(nil), (*OrganiserOperationsRepository)(nil),
			(*SeriesInteractionRepository)(nil), (*RateLimiter)(nil),
		} {
			value := reflect.ValueOf(port)
			for index := range value.NumMethod() {
				method := value.Type().Method(index)
				name := value.Type().Elem().Name() + "." + method.Name
				if state == "empty" && !value.IsNil() && slices.Contains(valid, name) {
					continue
				}
				t.Run(state+"/"+name, func(t *testing.T) {
					defer func() {
						if panicked := recover(); panicked != nil {
							t.Errorf("panic: %v", panicked)
						}
					}()
					args := []reflect.Value{context0}
					for in := 2; in < method.Type.NumIn(); in++ {
						args = append(args, reflect.Zero(method.Type.In(in)))
					}
					results := value.Method(index).Call(args)
					last := len(results) - 1
					if results[last].IsNil() {
						t.Error("accepted")
					}
					for _, result := range results[:last] {
						if !result.IsZero() {
							t.Errorf("returned %+v with the error %v", result, results[last])
						}
					}
				})
			}
		}
	}
}
