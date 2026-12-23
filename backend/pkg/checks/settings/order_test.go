package settings_test

import (
	"errors"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
)

// scripted is a settings database that holds every write until the test says whether it lands.
type scripted struct {
	database
	verdict chan bool
}

func (d *scripted) SaveCategory(category string, values map[string]any) error {
	if !<-d.verdict {
		return errWrite
	}
	return d.database.SaveCategory(category, values)
}

// modelDoc is what the model knows of a document.
type modelDoc struct {
	off    bool
	checks map[string]bool
	notes  map[string]string
}

func (d modelDoc) clone() modelDoc {
	out := modelDoc{off: d.off, checks: map[string]bool{}, notes: map[string]string{}}
	maps.Copy(out.checks, d.checks)
	maps.Copy(out.notes, d.notes)
	return out
}

func (d modelDoc) empty() bool { return !d.off && len(d.checks) == 0 && len(d.notes) == 0 }

func (d modelDoc) equal(other modelDoc) bool {
	return d.off == other.off && maps.Equal(d.checks, other.checks) && maps.Equal(d.notes, other.notes)
}

func seen(d settings.Document) modelDoc {
	out := modelDoc{off: d.Off, checks: map[string]bool{}, notes: map[string]string{}}
	for id, chosen := range d.Checks {
		out.checks[id] = *chosen.Enabled
	}
	for _, s := range d.Suppressions {
		out.notes[s.ID] = s.Note
	}
	return out
}

type modelRequest struct {
	// connections are those the request is of; erase says it forgets them.
	connections []string
	erase       bool
	narrows     bool
	apply       func(*modelDoc)
	result      chan error
}

// model is the rule: what was written, what was asked to narrow and was not, and what waits, in the order it was asked.
type model struct {
	written   map[string]modelDoc
	unwritten map[string][]*modelRequest
	queue     []*modelRequest
}

func (m *model) document(connection string, every bool) modelDoc {
	d := m.written[connection].clone()
	for _, r := range m.unwritten[connection] {
		r.apply(&d)
	}
	for _, r := range m.queue {
		if slices.Contains(r.connections, connection) && (r.narrows || every) {
			r.apply(&d)
		}
	}
	return d
}

func (m *model) holds(connections []string) bool {
	return slices.ContainsFunc(connections, func(c string) bool {
		_, written := m.written[c]
		return written || len(m.unwritten[c]) > 0
	})
}

// idle takes from the head of the queue what needs no write: an erasure of nothing.
func (m *model) idle(results map[*modelRequest]error) {
	for len(m.queue) > 0 && m.queue[0].erase && !m.holds(m.queue[0].connections) {
		results[m.queue[0]] = nil
		m.queue = m.queue[1:]
	}
}

// land is the write of the request at the head.
func (m *model) land(ok bool, results map[*modelRequest]error) {
	r := m.queue[0]
	m.queue = m.queue[1:]
	results[r] = nil
	if !ok {
		results[r] = errWrite
	}
	switch {
	case r.erase:
		if ok {
			for _, c := range r.connections {
				delete(m.written, c)
				delete(m.unwritten, c)
			}
		}
	case ok:
		c := r.connections[0]
		d := m.written[c].clone()
		for _, earlier := range m.unwritten[c] {
			earlier.apply(&d)
		}
		r.apply(&d)
		delete(m.unwritten, c)
		delete(m.written, c)
		if !d.empty() {
			m.written[c] = d
		}
	case r.narrows:
		m.unwritten[r.connections[0]] = append(m.unwritten[r.connections[0]], r)
	}
}

// ask makes one random request of both, the store on a goroutine of its own.
func (m *model) ask(random *rand.Rand, store *settings.Store) *modelRequest {
	connection := []string{"one", "two"}[random.IntN(2)]
	id := []string{"a", "b"}[random.IntN(2)]
	yes := random.IntN(2) == 0
	r := &modelRequest{connections: []string{connection}, result: make(chan error, 1)}
	var call func() error
	switch random.IntN(6) {
	case 0:
		r.narrows, r.apply = yes, func(d *modelDoc) { d.off = yes }
		call = func() error { return store.SetOff("p", connection, yes) }
	case 1:
		enabled := yes
		r.narrows, r.apply = !enabled, func(d *modelDoc) { d.checks[id] = enabled }
		call = func() error { return store.SetCheck("p", connection, id, settings.Check{Enabled: &enabled}) }
	case 2:
		note := []string{"x", "y"}[random.IntN(2)]
		_, now := m.document(connection, false).notes[id]
		_, later := m.document(connection, true).notes[id]
		r.narrows, r.apply = !now && !later, func(d *modelDoc) { d.notes[id] = note }
		s := suppression(id)
		s.Note = note
		call = func() error { return store.PutSuppression("p", connection, s) }
	case 3:
		r.apply = func(d *modelDoc) { delete(d.notes, id) }
		call = func() error { return store.RemoveSuppression("p", connection, id) }
	default:
		r.erase, r.apply = true, func(d *modelDoc) { *d = modelDoc{}.clone() }
		call = func() error { return store.Erase("p", connection) }
		if yes {
			r.connections = []string{"one", "two"}
			call = func() error { return store.ErasePlugin("p") }
		}
	}
	m.queue = append(m.queue, r)
	go func() { r.result <- call() }()
	return r
}

// run is one random history of a store beside its model.
type run struct {
	t       *testing.T
	seed    uint64
	random  *rand.Rand
	db      *scripted
	store   *settings.Store
	model   *model
	results map[*modelRequest]error
	asked   []*modelRequest
}

func newRun(t *testing.T, seed uint64) *run {
	t.Helper()
	db := &scripted{verdict: make(chan bool)}
	return &run{
		t: t, seed: seed, random: rand.New(rand.NewPCG(seed, 1)), db: db, store: settings.Open(db),
		model:   &model{written: map[string]modelDoc{}, unwritten: map[string][]*modelRequest{}},
		results: map[*modelRequest]error{},
	}
}

func (r *run) land(ok bool) {
	r.model.land(ok, r.results)
	r.db.verdict <- ok
	synctest.Wait()
	r.model.idle(r.results)
}

// step lands a write, restarts the store or asks for a change.
func (r *run) step() {
	switch waiting := len(r.model.queue); {
	case waiting > 0 && (waiting > 5 || r.random.IntN(2) == 0):
		r.land(r.random.IntN(3) > 0)
	case waiting == 0 && r.random.IntN(8) == 0:
		r.store = settings.Open(r.db)
		clear(r.model.unwritten)
	default:
		r.asked = append(r.asked, r.model.ask(r.random, r.store))
		synctest.Wait()
		r.model.idle(r.results)
	}
}

func (r *run) inForce(step int) {
	for _, c := range []string{"one", "two"} {
		if got, want := seen(r.store.For("p", c)), r.model.document(c, false); !got.equal(want) {
			r.t.Fatalf("seed %d, step %d, %s: in force %+v, want %+v", r.seed, step, c, got, want)
		}
	}
}

// end lands what waits, and compares what each call returned and what a restart finds.
func (r *run) end() {
	for len(r.model.queue) > 0 {
		r.land(true)
	}
	r.inForce(-1)
	for i, asked := range r.asked {
		if got, want := <-asked.result, r.results[asked]; !errors.Is(got, want) || (want == nil) != (got == nil) {
			r.t.Fatalf("seed %d, call %d: returned %v, want %v", r.seed, i, got, want)
		}
	}
	again := settings.Open(r.db)
	for _, c := range []string{"one", "two"} {
		if got, want := seen(again.For("p", c)), r.model.written[c].clone(); !got.equal(want) {
			r.t.Fatalf("seed %d, %s after a restart: %+v, want %+v", r.seed, c, got, want)
		}
	}
}

// Calls made while writes are held, writes that fail, erasures and restarts, in random order: what is in force is what
// was written with every narrowing not yet written replayed over it in the order asked, a call returns nil only once a
// document with its change is written, and the last one asked wins, also after a restart.
func TestTheStoreKeepsTheOrderOfItsRequests(t *testing.T) {
	for seed := range uint64(300) {
		synctest.Test(t, func(t *testing.T) {
			r := newRun(t, seed)
			for step := range 60 {
				r.step()
				r.inForce(step)
			}
			r.end()
		})
		if t.Failed() {
			return
		}
	}
}
