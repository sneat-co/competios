package faultports_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faultports"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// Every method of a wrapped port must follow the script under its own name.
func TestEveryPortCallFollowsTheScript(t *testing.T) {
	t.Parallel()
	for port, wrap := range map[reflect.Type]func(*memoryrepo.Repository, *faulttest.Script) any{
		reflect.TypeFor[competios.Repository](): func(store *memoryrepo.Repository, script *faulttest.Script) any {
			return faultports.Competitions{Repository: store, Script: script}
		},
		reflect.TypeFor[faultports.EventStore](): func(store *memoryrepo.Repository, script *faulttest.Script) any {
			return faultports.Events{EventStore: store, Script: script}
		},
		reflect.TypeFor[competios.EventRegistrationRepository](): func(store *memoryrepo.Repository, script *faulttest.Script) any {
			return faultports.Registrations{EventRegistrationRepository: store, Script: script}
		},
		reflect.TypeFor[competios.EventSeriesRepository](): func(store *memoryrepo.Repository, script *faulttest.Script) any {
			return faultports.EventSeries{EventSeriesRepository: store, Script: script}
		},
		reflect.TypeFor[competios.ProvisionalDraftRepository](): func(store *memoryrepo.Repository, script *faulttest.Script) any {
			return faultports.Drafts{ProvisionalDraftRepository: store, Script: script}
		},
	} {
		for index := range port.NumMethod() {
			name := port.Method(index).Name
			calls := faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
				method := reflect.ValueOf(wrap(memoryrepo.New(), script)).MethodByName(name)
				arguments := []reflect.Value{reflect.ValueOf(context.Background())}
				for argument := 1; argument < method.Type().NumIn(); argument++ {
					arguments = append(arguments, reflect.Zero(method.Type().In(argument)))
				}
				results := method.Call(arguments)
				// The store itself refuses most calls without arguments.
				if err, _ := results[len(results)-1].Interface().(error); errors.Is(err, faulttest.ErrInjected) {
					return err
				}
				return nil
			})
			if !slices.Equal(calls, []string{name}) {
				t.Errorf("%v.%s is recorded as %q", port, name, calls)
			}
		}
	}
}
