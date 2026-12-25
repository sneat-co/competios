package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

var errStoreFault = errors.New("injected store fault")

// probe selects one storage call of a transaction and what goes wrong with it.
type probe struct {
	call int
	// kind is "fail", "missing" for a record that is not there, the name of the
	// field that the stored record lost, that name and "~" for a field that
	// changed, "other" for a record that has the content of another one, or that
	// and the name of a text field for a record that has only that from it.
	kind string
}

// storeProbe collects the faults that no transaction noticed.
type storeProbe struct {
	mu sync.Mutex
	// seen has the shapes of the transactions and whether one succeeded.
	seen      map[string]bool
	swapped   map[string]bool
	unnoticed map[string]bool
	// lose is the shape of the transaction whose success is not reported, as
	// when the commit fails. Such a probe does nothing else.
	lose string
}

func newStoreProbe() *storeProbe {
	return &storeProbe{seen: make(map[string]bool), swapped: make(map[string]bool), unnoticed: make(map[string]bool)}
}

// db is an in-memory database that probes each new shape of transaction before
// it runs it: every storage call fails once, every record found is missing once
// and has each of its fields lost and changed once, and once has the content of
// another record of its collection. The probes roll back, so they also prove
// that a transaction may be retried, as Firestore does under contention.
func (p *storeProbe) db() dal.DB {
	return probingDB{rollbackOnCallbackErrorDB{sneatcoretesting.NewInMemoryTestDB()}, p, new(sync.Mutex), make(map[string][]*record.Key)}
}

type probingDB struct {
	dal.DB
	probe *storeProbe
	// serial keeps the store as it is between a transaction and its probes.
	serial *sync.Mutex
	// found has the keys of the records found so far by collection.
	found map[string][]*record.Key
}

func (db probingDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	db.serial.Lock()
	defer db.serial.Unlock()
	shape := db.probe.sweep(func(tx *probedTx) error {
		return db.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, real dal.ReadwriteTransaction) error {
			tx.reads, tx.found = real, db.found
			tx.result = worker(ctx, tx)
			return errStoreFault
		}, options...)
	})
	return db.probe.outcome(shape, db.DB.RunReadwriteTransaction(ctx, worker, options...))
}

func (db probingDB) RunReadonlyTransaction(ctx context.Context, worker dal.ROTxWorker, options ...dal.TransactionOption) error {
	db.serial.Lock()
	defer db.serial.Unlock()
	shape := db.probe.sweep(func(tx *probedTx) error {
		return db.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, real dal.ReadTransaction) error {
			tx.reads, tx.found = real, db.found
			tx.result = worker(ctx, tx)
			return errStoreFault
		}, options...)
	})
	return db.probe.outcome(shape, db.DB.RunReadonlyTransaction(ctx, worker, options...))
}

func (p *storeProbe) outcome(shape string, err error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil && p.lose == shape {
		p.lose = "done"
		return errStoreFault
	}
	p.seen[shape] = p.seen[shape] || err == nil
	return err
}

func (p *storeProbe) sweep(run func(*probedTx) error) string {
	clean := new(probedTx)
	_ = run(clean)
	shape := strings.Join(clean.trace, " ")
	p.mu.Lock()
	succeeded, known := p.seen[shape]
	p.seen[shape] = succeeded
	p.mu.Unlock()
	if p.lose != "" {
		return shape
	}
	for index, probes := range clean.probes {
		for _, kind := range probes {
			if !p.pending(fmt.Sprintf("%s#%d", shape, index), kind, known) {
				continue
			}
			tx := &probedTx{fault: probe{index, kind}}
			fault := func() (fault error) {
				defer func() {
					if panicked := recover(); panicked != nil {
						fault = fmt.Errorf("panic: %v", panicked)
					}
				}()
				_ = run(tx)
				return tx.result
			}()
			noticed := fault != nil && !strings.HasPrefix(fault.Error(), "panic")
			if kind == "fail" {
				noticed = errors.Is(fault, errStoreFault)
			}
			if !noticed {
				p.mu.Lock()
				p.unnoticed[fmt.Sprintf("%s %s: %v", clean.trace[index], kind, fault)] = true
				p.mu.Unlock()
			}
		}
	}
	return shape
}

// pending reports whether a call still needs a probe of this kind. Another
// record may turn up only after the shape was first seen.
func (p *storeProbe) pending(call, kind string, known bool) bool {
	if !strings.HasPrefix(kind, "other") {
		return !known
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	done := p.swapped[call+kind]
	p.swapped[call+kind] = true
	return !done
}

// probedTx runs a transaction with at most one fault and without writes. The
// repositories use no method of the embedded nil transaction.
type probedTx struct {
	dal.ReadwriteTransaction
	reads  dal.ReadTransaction
	found  map[string][]*record.Key
	fault  probe
	trace  []string
	probes [][]string
	result error
}

// call notes one storage call and returns the fault to apply to it, if any.
func (tx *probedTx) call(name string, kinds ...string) string {
	tx.trace = append(tx.trace, name)
	tx.probes = append(tx.probes, append(kinds, "fail"))
	if tx.fault.kind != "" && tx.fault.call == len(tx.trace)-1 {
		return tx.fault.kind
	}
	return ""
}

func (tx *probedTx) Get(ctx context.Context, value record.Record) error {
	name := "get " + collectionOf(value.Key())
	err := tx.reads.Get(ctx, value)
	if err != nil {
		if tx.call(name+"?") != "" {
			return errStoreFault
		}
		return err
	}
	data := reflect.Indirect(reflect.ValueOf(value.Data()))
	kinds, others := tx.faults(ctx, value.Key(), data)
	switch kind := tx.call(name, append(kinds, "missing")...); kind {
	case "":
	case "fail":
		return errStoreFault
	case "missing":
		data.SetZero()
		return fmt.Errorf("%w: %s", record.ErrRecordNotFound, name)
	default:
		spoil(data, kind, others[kind])
	}
	return nil
}

// faults returns what can go wrong with the content of a record that was found,
// and the content of other records of its collection if there are any.
func (tx *probedTx) faults(ctx context.Context, key *record.Key, data reflect.Value) (kinds []string, others map[string]reflect.Value) {
	kinds = presentFields(data)
	collection := collectionOf(key)
	found := tx.found[collection]
	if !slices.ContainsFunc(found, key.Equal) {
		tx.found[collection] = append(found, key)
	}
	others = make(map[string]reflect.Value)
	add := func(kind string, value reflect.Value) {
		if _, known := others[kind]; !known {
			others[kind] = value
			kinds = append(kinds, kind)
		}
	}
	for _, other := range found[:min(len(found), 6)] {
		value := reflect.New(data.Type())
		if other.Equal(key) || tx.reads.Get(ctx, record.NewRecordWithData(other, value.Interface())) != nil {
			continue
		}
		for index := range data.NumField() {
			field, text := data.Type().Field(index), value.Elem().Field(index)
			if field.IsExported() && field.Type.Kind() == reflect.String && !text.IsZero() && data.Field(index).String() != text.String() {
				add("other", value.Elem())
				add("other "+field.Name, value.Elem())
			}
		}
	}
	return kinds, others
}

func (tx *probedTx) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if tx.call("query") != "" {
		return nil, errStoreFault
	}
	reader, err := tx.reads.ExecuteQueryToRecordsReader(ctx, query)
	return probedReader{reader, tx, ctx}, err
}

type probedReader struct {
	dal.RecordsReader
	tx  *probedTx
	ctx context.Context
}

func (r probedReader) Next() (record.Record, error) {
	value, err := r.RecordsReader.Next()
	if err == nil {
		data := reflect.Indirect(reflect.ValueOf(value.Data()))
		kinds, others := r.tx.faults(r.ctx, value.Key(), data)
		switch kind := r.tx.call("next "+collectionOf(value.Key()), kinds...); kind {
		case "":
		case "fail":
			return nil, errStoreFault
		default:
			spoil(data, kind, others[kind])
		}
	}
	return value, err
}

func (tx *probedTx) Set(_ context.Context, value record.Record) error {
	return tx.write("set", value.Key())
}
func (tx *probedTx) Insert(_ context.Context, value record.Record, _ ...dal.InsertOption) error {
	return tx.write("insert", value.Key())
}
func (tx *probedTx) Delete(_ context.Context, key *record.Key) error { return tx.write("delete", key) }

func (tx *probedTx) write(name string, key *record.Key) error {
	if tx.call(name+" "+collectionOf(key)) != "" {
		return errStoreFault
	}
	return nil
}

func presentFields(data reflect.Value) (names []string) {
	for index := range data.NumField() {
		field := data.Type().Field(index)
		if field.IsExported() && !data.Field(index).IsZero() {
			names = append(names, field.Name)
			if changed(data.Field(index)).IsValid() {
				names = append(names, field.Name+"~")
			}
		}
	}
	return names
}

func collectionOf(key *record.Key) string {
	var path []string
	for ; key != nil; key = key.Parent() {
		path = append(path, key.Collection())
	}
	slices.Reverse(path)
	return strings.Join(path[1:], "/")
}

func spoil(data reflect.Value, kind string, other reflect.Value) {
	if name, swap := strings.CutPrefix(kind, "other"); swap {
		if name == "" {
			data.Set(other)
		} else {
			name = strings.TrimSpace(name)
			data.FieldByName(name).Set(other.FieldByName(name))
		}
		return
	}
	name, change := strings.CutSuffix(kind, "~")
	if field := data.FieldByName(name); change {
		field.Set(changed(field))
	} else {
		field.SetZero()
	}
}

// changed returns another value of the same type, or none for a type that the
// probes only empty.
func changed(value reflect.Value) reflect.Value {
	result := reflect.New(value.Type()).Elem()
	switch value.Kind() {
	case reflect.Int, reflect.Int64:
		result.SetInt(value.Int() + 1)
	case reflect.String:
		result.SetString(value.String() + "0")
	case reflect.Slice:
		result = reflect.AppendSlice(result, value.Slice(1, value.Len()))
	case reflect.Struct:
		at, ok := value.Interface().(time.Time)
		if !ok {
			return reflect.Value{}
		}
		result.Set(reflect.ValueOf(at.Add(time.Second)))
	default:
		return reflect.Value{}
	}
	return result
}
