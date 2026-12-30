package memports

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// batchSize is how many objects a scan of Subjects hands over at a time.
const batchSize = 64

// Object is one object of a source, as a test describes it.
type Object struct {
	// Key is the key of the object. It is unique within a type.
	Key string
	// Durable says the key is durable.
	Durable bool
	// Authority is that of the object's address, and empty for a test that reads no address.
	Authority string
	// Scope is the scope of the object's address, or nil for none.
	Scope []resourcev2.ScopeEntry
	// Facts are the facts of the object by name.
	Facts map[string]resourcev2.FactValue
	// Body is the body of the object, or nil for none.
	Body *resourcev2.Value
	// Revision is the provider's version of the object, empty for one that has none, and Read when it was taken in.
	Revision string
	Read     time.Time
	// BodyRevision changes when the body does.
	BodyRevision string
	// Sensitive says the type of the object may hold secrets.
	Sensitive bool
	// Created is when the object was made, and zero for one that does not say.
	Created time.Time
	// Incarnation tells the object from another under its name, and is empty for one that does not say.
	Incarnation string
}

// stored is an object as Inputs holds it: a copy that no call hands out, and the version of its facts.
type stored struct {
	object  Object
	version uint64
}

// population is what the source holds of one type of one connection.
type population struct {
	connection checks.Connection
	typ        string
	objects    map[string]*stored
	env        eval.Env
	envErr     error
	// partial says the source listed only part of the type.
	partial bool
}

// observation is one call of Observe that has not been stopped.
type observation struct {
	connection checks.Connection
	patterns   []string
	sink       checks.InputSink
	stopped    bool
}

type populationKey struct {
	connection, typ string
}

// Inputs is a checks.Inputs that holds the objects in memory, and the source that feeds it: a test puts, removes and
// replaces objects, and Inputs delivers what changed to the observations that want it, one call at a time, and
// each call returns when the engine has judged what it was given. Nothing is delivered on a goroutine of Inputs.
//
// What is delivered for one type of one connection is delivered in the order it happened, as a source does it: a new
// observation hears the list of a type before any change that came after the list was taken, and no change is delivered
// while another is. Different types, and different connections, are delivered at the same time.
//
// Every object that Inputs hands out is a copy, and after the engine's call returns the copy is compared with what the source
// holds, so a test finds out whether the engine changed something that is the adapter's: see Violations.
type Inputs struct {
	mu           sync.Mutex
	populations  map[populationKey]*population
	orders       map[populationKey]*sync.Mutex
	observations []*observation
	next         uint64
	violations   []string
}

var _ checks.Inputs = (*Inputs)(nil)

// NewInputs returns a source with no objects and no observations.
func NewInputs() *Inputs {
	in := new(Inputs)
	in.populations = make(map[populationKey]*population)
	in.orders = make(map[populationKey]*sync.Mutex)
	return in
}

// order returns the lock that serializes what is delivered for a type of a connection.
func (in *Inputs) order(connection string, typ string) *sync.Mutex {
	in.mu.Lock()
	defer in.mu.Unlock()
	key := populationKey{connection: connection, typ: typ}
	m := in.orders[key]
	if m == nil {
		m = new(sync.Mutex)
		in.orders[key] = m
	}
	return m
}

// Observe implements checks.Inputs. It feeds sink a Snapshot of each type the source already holds before it returns.
func (in *Inputs) Observe(_ context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink) (func(), error) {
	types := make([]string, len(wants))
	for i := range wants {
		types[i] = wants[i].Type
	}
	obs := &observation{connection: connection, patterns: types, sink: sink, stopped: false}
	in.mu.Lock()
	in.observations = append(in.observations, obs)
	var held []*population
	for _, key := range slices.SortedFunc(maps.Keys(in.populations), comparePopulations) {
		if pop := in.populations[key]; key.connection == connection.ID && matches(types, key.typ) {
			held = append(held, pop)
		}
	}
	in.mu.Unlock()
	for _, pop := range held {
		in.snapshotTo(obs, pop)
	}
	return func() {
		in.mu.Lock()
		defer in.mu.Unlock()
		obs.stopped = true
	}, nil
}

func comparePopulations(a, b populationKey) int {
	if c := strings.Compare(a.connection, b.connection); c != 0 {
		return c
	}
	return strings.Compare(a.typ, b.typ)
}

// snapshotTo gives a new observation the list of a type. The list is taken while the order of the type is held, so that a change
// that comes after it is delivered after it.
func (in *Inputs) snapshotTo(obs *observation, pop *population) {
	order := in.order(pop.connection.ID, pop.typ)
	order.Lock()
	defer order.Unlock()
	in.mu.Lock()
	list, partial := in.all(pop), pop.partial
	in.mu.Unlock()
	in.deliverTo(obs, pop, listOf(obs.sink, pop.typ, partial), list)
}

// listOf is how a list of a type is given to a sink.
func listOf(sink checks.InputSink, typ string, partial bool) func([]checks.Subject) {
	if partial {
		return func(subjects []checks.Subject) { sink.Partial(typ, subjects) }
	}
	return func(subjects []checks.Subject) { sink.Snapshot(typ, subjects) }
}

// matches reports whether one of the patterns covers a type.
func matches(patterns []string, typ string) bool {
	for _, pattern := range patterns {
		if pattern == "*" || pattern == typ || (strings.HasSuffix(pattern, "/*") && strings.HasPrefix(typ, strings.TrimSuffix(pattern, "*"))) {
			return true
		}
	}
	return false
}

// Subjects implements checks.Inputs.
func (in *Inputs) Subjects(_ context.Context, connection checks.Connection, typ string, visit func(batch []checks.Subject) bool) error {
	return in.visit(connection, typ, false, visit)
}

// PartSubjects implements checks.PartInputs.
func (in *Inputs) PartSubjects(_ context.Context, connection checks.Connection, typ string, visit func(batch []checks.Subject) bool) error {
	return in.visit(connection, typ, true, visit)
}

func (in *Inputs) visit(connection checks.Connection, typ string, parts bool, visit func(batch []checks.Subject) bool) error {
	in.mu.Lock()
	pop := in.populations[populationKey{connection: connection.ID, typ: typ}]
	var objects []*stored
	if pop != nil {
		if pop.partial && !parts {
			in.mu.Unlock()
			return fmt.Errorf("%s: %w", typ, checks.ErrPartial)
		}
		objects = in.all(pop)
	}
	in.mu.Unlock()
	for len(objects) > 0 {
		n := min(batchSize, len(objects))
		batch, verify := in.subjects(pop, objects[:n])
		keep := visit(batch)
		in.verify(verify)
		if !keep {
			return nil
		}
		objects = objects[n:]
	}
	return nil
}

// Schema implements checks.Inputs.
func (in *Inputs) Schema(_ context.Context, connection checks.Connection, typ string) (eval.Env, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	var env eval.Env
	var err error
	if pop := in.populations[populationKey{connection: connection.ID, typ: typ}]; pop != nil {
		env, err = pop.env, pop.envErr
	}
	return env, err
}

// all returns the objects of a population ordered by key. in.mu is held.
func (in *Inputs) all(pop *population) []*stored {
	objects := make([]*stored, 0, len(pop.objects))
	for _, key := range slices.Sorted(maps.Keys(pop.objects)) {
		objects = append(objects, pop.objects[key])
	}
	return objects
}

// population returns the population of a type of a connection, making it if there is none. in.mu is held.
func (in *Inputs) population(connection checks.Connection, typ string) *population {
	key := populationKey{connection: connection.ID, typ: typ}
	pop := in.populations[key]
	if pop == nil {
		pop = &population{connection: connection, typ: typ, objects: make(map[string]*stored), env: eval.Env{Facts: nil, Body: nil}, envErr: nil}
		in.populations[key] = pop
	}
	return pop
}

// observers returns the observations that want a type of a connection. in.mu is held.
func (in *Inputs) observers(connection checks.Connection, typ string) []*observation {
	var list []*observation
	for _, obs := range in.observations {
		if !obs.stopped && obs.connection.ID == connection.ID && matches(obs.patterns, typ) {
			list = append(list, obs)
		}
	}
	return list
}

// Put adds objects to a type of a connection, or changes them, and delivers the ones that changed as one Upsert. An object
// that is the same as the one the source holds changes nothing and is not delivered.
func (in *Inputs) Put(connection checks.Connection, typ string, objects ...Object) {
	order := in.order(connection.ID, typ)
	order.Lock()
	defer order.Unlock()
	in.mu.Lock()
	pop := in.population(connection, typ)
	var changed []*stored
	for i := range objects {
		copied := deepCopy(objects[i])
		if held := pop.objects[copied.Key]; held != nil && reflect.DeepEqual(held.object, copied) {
			continue
		}
		s := &stored{object: copied, version: in.versionFor(pop.objects[copied.Key], copied)}
		pop.objects[copied.Key] = s
		changed = append(changed, s)
	}
	observers := in.observers(connection, typ)
	in.mu.Unlock()
	if len(changed) == 0 {
		return
	}
	for _, obs := range observers {
		in.deliverTo(obs, pop, func(subjects []checks.Subject) { obs.sink.Upsert(typ, subjects) }, changed)
	}
}

// versionFor returns the version of an object that replaces held: the one it had when only its body changed, because the
// version says the facts did, or when it was made, and a new one otherwise. in.mu is held.
func (in *Inputs) versionFor(held *stored, copied Object) uint64 {
	if held != nil && reflect.DeepEqual(held.object.Facts, copied.Facts) && held.object.Created.Equal(copied.Created) {
		return held.version
	}
	in.next++
	return in.next
}

// Replace makes the objects the whole population of a type of a connection, and delivers it as a Snapshot. An object that is
// the same as the one the source held keeps its version.
func (in *Inputs) Replace(connection checks.Connection, typ string, objects ...Object) {
	in.listed(connection, typ, false, objects)
}

// Partial makes the objects what the source could list of a type it cannot list whole, and delivers them as a Partial.
// Subjects errs for the type until a Replace.
func (in *Inputs) Partial(connection checks.Connection, typ string, objects ...Object) {
	in.listed(connection, typ, true, objects)
}

func (in *Inputs) listed(connection checks.Connection, typ string, partial bool, objects []Object) {
	order := in.order(connection.ID, typ)
	order.Lock()
	defer order.Unlock()
	in.mu.Lock()
	pop := in.population(connection, typ)
	next := make(map[string]*stored, len(objects))
	for i := range objects {
		copied := deepCopy(objects[i])
		if held := pop.objects[copied.Key]; held != nil && reflect.DeepEqual(held.object, copied) {
			next[copied.Key] = held
			continue
		}
		next[copied.Key] = &stored{object: copied, version: in.versionFor(pop.objects[copied.Key], copied)}
	}
	pop.objects, pop.partial = next, partial
	observers := in.observers(connection, typ)
	list := in.all(pop)
	in.mu.Unlock()
	for _, obs := range observers {
		in.deliverTo(obs, pop, listOf(obs.sink, typ, partial), list)
	}
}

// Remove deletes the objects with these keys from a type of a connection, and delivers it.
func (in *Inputs) Remove(connection checks.Connection, typ string, keys ...string) {
	order := in.order(connection.ID, typ)
	order.Lock()
	defer order.Unlock()
	in.mu.Lock()
	pop := in.population(connection, typ)
	for _, key := range keys {
		delete(pop.objects, key)
	}
	observers := in.observers(connection, typ)
	in.mu.Unlock()
	for _, obs := range observers {
		obs.sink.Remove(typ, slices.Clone(keys))
	}
}

// Reset tells the observations that want a type of a connection that the source lost its place. The objects stay: the next
// Replace says what is there now.
func (in *Inputs) Reset(connection checks.Connection, typ string) {
	order := in.order(connection.ID, typ)
	order.Lock()
	defer order.Unlock()
	in.mu.Lock()
	observers := in.observers(connection, typ)
	in.mu.Unlock()
	for _, obs := range observers {
		obs.sink.Reset(typ)
	}
}

// SetSchema sets what the CEL declarations of a type of a connection are made of, or the error that says they are not
// available, and tells the observations that want the type.
func (in *Inputs) SetSchema(connection checks.Connection, typ string, env eval.Env, err error) {
	order := in.order(connection.ID, typ)
	order.Lock()
	defer order.Unlock()
	in.mu.Lock()
	pop := in.population(connection, typ)
	pop.env, pop.envErr = env, err
	observers := in.observers(connection, typ)
	in.mu.Unlock()
	for _, obs := range observers {
		obs.sink.Schema(typ)
	}
}

// Violations returns what the engine changed that was not its to change: one line for each object whose copy differed from
// the source's after a call.
func (in *Inputs) Violations() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.violations)
}

// deliverTo hands objects of a population to one observation by calling send, and checks afterwards that the engine left them
// as they were.
func (in *Inputs) deliverTo(_ *observation, pop *population, send func(subjects []checks.Subject), objects []*stored) {
	subjects, verify := in.subjects(pop, objects)
	send(subjects)
	in.verify(verify)
}

// delivered is an object that was handed out, with the copy that the engine was given.
type delivered struct {
	held *stored
	copy Object
}

// subjects builds the subjects of objects as a copy of each, and what verify needs to compare the copies afterwards.
func (in *Inputs) subjects(pop *population, objects []*stored) ([]checks.Subject, []delivered) {
	subjects := make([]checks.Subject, len(objects))
	handed := make([]delivered, len(objects))
	for i, held := range objects {
		handed[i] = delivered{held: held, copy: deepCopy(held.object)}
		subjects[i] = in.subject(pop, held, &handed[i].copy)
	}
	return subjects, handed
}

func (*Inputs) subject(pop *population, held *stored, copied *Object) checks.Subject {
	subject := checks.Subject{
		Connection: pop.connection.ID,
		Provider:   pop.connection.Provider,
		Type:       pop.typ,
		Key:        copied.Key,
		Durable:    copied.Durable,
		Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: pop.connection.Provider, Authority: copied.Authority, Type: pop.typ, Scope: slices.Clone(copied.Scope), ID: copied.Key,
			},
			Incarnation: nil,
		},
		Version:      held.version,
		Revision:     copied.Revision,
		Read:         copied.Read,
		BodyRevision: copied.BodyRevision,
		Sensitive:    copied.Sensitive,
		Created:      copied.Created,
		Facts:        factReader(copied.Facts),
		Body:         nil,
	}
	if copied.Incarnation != "" {
		incarnation := copied.Incarnation
		subject.Reference.Incarnation = &incarnation
	}
	if copied.Body != nil {
		body := copied.Body
		subject.Body = func(context.Context) (resourcev2.Value, error) { return *body, nil }
	}
	return subject
}

// verify compares what was handed out with what the source holds.
func (in *Inputs) verify(handed []delivered) {
	for i := range handed {
		if !reflect.DeepEqual(handed[i].copy, handed[i].held.object) {
			in.mu.Lock()
			in.violations = append(in.violations, fmt.Sprintf("the engine changed the object %q", handed[i].held.object.Key))
			in.mu.Unlock()
		}
	}
}

// factReader reads the facts of one object.
type factReader map[string]resourcev2.FactValue

// Lookup implements checks.FactReader.
func (f factReader) Lookup(name string) (resourcev2.FactValue, bool) {
	value, ok := f[name]
	return value, ok
}

// deepCopy returns a copy of v that shares no memory with it.
func deepCopy[T any](v T) T {
	copied, _ := copyValue(reflect.ValueOf(&v).Elem()).Interface().(T)
	return copied
}

func copyValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		copied := reflect.New(v.Type().Elem())
		copied.Elem().Set(copyValue(v.Elem()))
		return copied
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		copied := reflect.MakeMapWithSize(v.Type(), v.Len())
		for iter := v.MapRange(); iter.Next(); {
			copied.SetMapIndex(copyValue(iter.Key()), copyValue(iter.Value()))
		}
		return copied
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		copied := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := range v.Len() {
			copied.Index(i).Set(copyValue(v.Index(i)))
		}
		return copied
	case reflect.Struct:
		// A time is a value, and its members are not for a caller to set.
		if v.Type() == reflect.TypeFor[time.Time]() {
			return v
		}
		copied := reflect.New(v.Type()).Elem()
		for i := range v.NumField() {
			if copied.Field(i).CanSet() {
				copied.Field(i).Set(copyValue(v.Field(i)))
			}
		}
		return copied
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		copied := reflect.New(v.Type()).Elem()
		copied.Set(copyValue(v.Elem()))
		return copied
	case reflect.Invalid, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.Array, reflect.Chan,
		reflect.Func, reflect.String, reflect.UnsafePointer:
		return v
	}
	return v
}
