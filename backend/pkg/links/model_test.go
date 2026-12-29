package links

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The index is held to a model of what it says: the same frames are told to a model that keeps its answers in plain maps and sets, one thing for each thing the index is told, with none of
// its tables, and after every frame the two are asked everything that can be asked of the small world the frames are made of.

type modelKey struct{ kind, value, rel string }

type modelName struct{ scope, name string }

type modelResource struct {
	unit string
	gen  int
	keys map[modelKey]bool
}

type modelUnit struct {
	gen     int
	listing bool
}

type modelCell struct {
	session  uint64
	polled   bool
	units    map[string]*modelUnit
	members  map[modelName]*modelResource
	indexed  bool
	failed   bool
	whole    bool
	listedAt time.Time
	taken    bool
	settle   bool
}

type modelType struct{ connection, typ string }

type model struct {
	cells map[modelType]*modelCell
}

func newModel() *model { return &model{cells: make(map[modelType]*modelCell)} }

func (m *model) claim(source graphextract.KeySource, create bool, keeps func(scope string) bool) *modelCell {
	key := modelType{connection: source.Connection, typ: source.Type}
	c := m.cells[key]
	switch {
	case c != nil && c.session == source.Session:
		return c
	case c != nil && c.session > source.Session, !create:
		return nil
	case c != nil && c.indexed && keeps != nil:
		for name := range c.members {
			if !keeps(name.scope) {
				delete(c.members, name)
			}
		}
		c.suspend()
		c.session, c.polled, c.taken = source.Session, source.Polled, true
		return c
	}
	c = &modelCell{session: source.Session, polled: source.Polled, units: make(map[string]*modelUnit), members: make(map[modelName]*modelResource)}
	m.cells[key] = c
	return c
}

// sweep lets go of what was not named since the generation of its unit began.
func (c *modelCell) sweep() {
	for name, held := range c.members {
		if held.gen != c.units[held.unit].gen {
			delete(c.members, name)
		}
	}
}

func (c *modelCell) listing() bool {
	for _, u := range c.units {
		if u.listing {
			return true
		}
	}
	return false
}

func (c *modelCell) suspend() {
	for _, u := range c.units {
		if !u.listing {
			u.gen++
		}
	}
	if c.settle {
		c.sweep()
	}
	for _, u := range c.units {
		u.gen++
		u.listing = false
	}
	c.failed, c.settle, c.taken = true, false, false
	c.prune()
}

func (c *modelCell) unit(name string) *modelUnit {
	if c.units[name] == nil {
		c.units[name] = &modelUnit{}
	}
	return c.units[name]
}

// A unit has no identity of its own after its last key is gone and no listing is open.
func (c *modelCell) prune() {
	for unit, u := range c.units {
		if u.listing {
			continue
		}
		held := false
		for _, resource := range c.members {
			if resource.unit == unit {
				held = true
				break
			}
		}
		if !held {
			delete(c.units, unit)
		}
	}
}

func (c *modelCell) put(unit string, in graphextract.KeyMember) {
	defer c.prune()
	u := c.unit(unit)
	name := modelName{scope: in.Scope, name: in.Name}
	keys := make(map[modelKey]bool)
	for _, k := range in.Keys {
		keys[modelKey{kind: k.Kind, value: k.Value, rel: k.Relationship}] = true
	}
	if len(keys) == 0 {
		delete(c.members, name)
		return
	}
	if held := c.members[name]; held != nil && held.unit == unit && fmt.Sprint(held.keys) == fmt.Sprint(keys) {
		held.gen = u.gen
		return
	}
	c.members[name] = &modelResource{unit: unit, gen: u.gen, keys: keys}
}

func (m *model) follow(source graphextract.KeySource, keeps func(scope string) bool) {
	m.claim(source, true, keeps)
}

func (m *model) begin(source graphextract.KeySource, unit string) {
	if c := m.claim(source, true, nil); c != nil {
		u := c.unit(unit)
		u.gen++
		u.listing = true
	}
}

func (m *model) part(source graphextract.KeySource, unit string, members []graphextract.KeyMember) {
	if c := m.claim(source, false, nil); c != nil {
		for _, in := range members {
			c.put(unit, in)
		}
	}
}

func (m *model) end(source graphextract.KeySource, whole bool, listed time.Time) {
	c := m.claim(source, false, nil)
	if c == nil {
		return
	}
	for _, u := range c.units {
		if !u.listing {
			u.gen++
		}
		u.listing = false
	}
	if whole || c.settle {
		c.sweep()
	}
	c.indexed, c.failed, c.whole, c.listedAt, c.settle, c.taken = true, false, whole, listed, false, false
	c.prune()
}

func (m *model) update(source graphextract.KeySource, unit string, upserts []graphextract.KeyMember, removes []graphextract.KeyGone) {
	if c := m.claim(source, false, nil); c != nil {
		for _, gone := range removes {
			delete(c.members, modelName{scope: gone.Scope, name: gone.Name})
		}
		c.prune()
		for _, in := range upserts {
			c.put(unit, in)
		}
	}
}

func (m *model) suspended(source graphextract.KeySource) {
	if c := m.claim(source, false, nil); c != nil && (c.polled || c.indexed || c.listing()) {
		c.suspend()
	}
}

func (m *model) settled(source graphextract.KeySource) {
	c := m.cells[modelType{connection: source.Connection, typ: source.Type}]
	switch {
	case c == nil:
	case c.listing():
		c.settle = true
	default:
		c.sweep()
		c.prune()
	}
}

func (m *model) forget(source graphextract.KeySource) {
	if c := m.claim(source, false, nil); c != nil {
		delete(m.cells, modelType{connection: source.Connection, typ: source.Type})
	}
}

// phase is what the model says of a type.
func (c *modelCell) phase() Phase {
	switch {
	case c.listing(), c.taken:
		return Listing
	case c.failed:
		return Failed
	case c.indexed:
		return Indexed
	}
	return Cold
}

// The world the frames are made of.
func worldConnections() []string { return []string{"c1", "c2"} }
func worldTypes() []string       { return []string{"t1", "t2"} }
func worldUnits() []string       { return []string{"", "u1"} }
func worldScopes() []string      { return []string{"", "s1"} }
func worldNames() []string       { return []string{"n1", "n2", "n3", "n4"} }
func worldKinds() []string       { return []string{"k1", "k2"} }
func worldValues() []string      { return []string{"v1", "v2", "v3"} }
func worldRels() []string        { return []string{"", "r1"} }

// chooser makes the choices of a run of frames, from a random source or from the bytes a fuzzer made.
type chooser interface {
	pick(n int) int
}

type randomChooser struct{ rng *rand.Rand }

func (c randomChooser) pick(n int) int { return c.rng.IntN(n) }

type byteChooser struct {
	data []byte
	next int
}

func (c *byteChooser) pick(n int) int {
	if c.next >= len(c.data) {
		return 0
	}
	c.next++
	return int(c.data[c.next-1]) % n
}

func pickOf[T any](c chooser, from []T) T { return from[c.pick(len(from))] }

func sourceOf(c chooser) graphextract.KeySource {
	connection, typ := pickOf(c, worldConnections()), pickOf(c, worldTypes())
	return graphextract.KeySource{Plugin: "acme", Connection: connection, Type: typ, Session: uint64(c.pick(3) + 1), Polled: typ == "t2"}
}

func membersOf(c chooser) []graphextract.KeyMember {
	members := make([]graphextract.KeyMember, c.pick(4))
	for i := range members {
		keys := make([]graphhistory.Key, c.pick(4))
		for j := range keys {
			keys[j] = graphhistory.Key{Kind: pickOf(c, worldKinds()), Value: pickOf(c, worldValues()), Relationship: pickOf(c, worldRels())}
		}
		members[i] = graphextract.KeyMember{Scope: pickOf(c, worldScopes()), Name: pickOf(c, worldNames()), Keys: keys}
	}
	return members
}

func gonesOf(c chooser) []graphextract.KeyGone {
	gones := make([]graphextract.KeyGone, c.pick(3))
	for i := range gones {
		gones[i] = graphextract.KeyGone{Scope: pickOf(c, worldScopes()), Name: pickOf(c, worldNames())}
	}
	return gones
}

// frame tells one frame, chosen by c, to the index and to the model.
func frame(c chooser, x *Index, m *model, step int) string {
	source, unit := sourceOf(c), pickOf(c, worldUnits())
	listed := epoch().Add(time.Duration(step) * time.Minute)
	switch c.pick(8) {
	case 0:
		var keeps func(scope string) bool
		if c.pick(2) == 0 {
			keeps = func(scope string) bool { return scope == "s1" }
		}
		x.Follow(source, keeps)
		m.follow(source, keeps)
		return "follow"
	case 1:
		x.Begin(source, unit)
		m.begin(source, unit)
		return "begin"
	case 2:
		members := membersOf(c)
		x.Part(source, unit, members)
		m.part(source, unit, members)
		return "part"
	case 3:
		complete := c.pick(2) == 0
		x.End(source, complete, listed)
		m.end(source, complete, listed)
		return "end"
	case 4:
		upserts, gones := membersOf(c), gonesOf(c)
		x.Update(source, unit, upserts, gones)
		m.update(source, unit, upserts, gones)
		return "update"
	case 5:
		x.Suspend(source)
		m.suspended(source)
		return "suspend"
	case 6:
		x.Settle(source.Plugin, source.Connection, source.Type)
		m.settled(source)
		return "settle"
	default:
		x.Forget(source)
		m.forget(source)
		return "forget"
	}
}

// agree fails when the index says anything of the world that the model does not.
func agree(t *testing.T, x *Index, m *model, after string) {
	t.Helper()
	for _, connection := range worldConnections() {
		for _, typ := range worldTypes() {
			cell := m.cells[modelType{connection: connection, typ: typ}]
			state, known := x.State("acme", connection, typ)
			require.Equal(t, cell != nil, known, "%s: the type %s of %s is followed", after, typ, connection)
			if cell == nil {
				continue
			}
			assert.Equal(t, cell.phase(), state.Phase, "%s: the phase of %s of %s", after, typ, connection)
			assert.Equal(t, cell.listedAt, state.ListedAt, "%s: when %s of %s was listed", after, typ, connection)
			assert.Equal(t, cell.whole, state.Whole, "%s: whether the list of %s of %s was whole", after, typ, connection)
			assert.Equal(t, cell.polled, state.Polled)
			assert.Equal(t, len(cell.members), state.Resources, "%s: the resources of %s of %s", after, typ, connection)
			assert.Zero(t, state.Dropped)
			for _, scope := range worldScopes() {
				for _, name := range worldNames() {
					agreeKeys(t, x, cell, Resource{Plugin: "acme", Connection: connection, Type: typ, Scope: scope, Name: name}, after)
				}
			}
		}
	}
	for _, kind := range worldKinds() {
		for _, value := range worldValues() {
			agreeHits(t, x, m, kind, value, after)
		}
	}
	checkInvariants(t, x)
}

func agreeKeys(t *testing.T, x *Index, cell *modelCell, resource Resource, after string) {
	t.Helper()
	held := cell.members[modelName{scope: resource.Scope, name: resource.Name}]
	keys, known := keysOf(x, resource)
	require.Equal(t, held != nil, known, "%s: %v is held", after, resource)
	if held == nil {
		return
	}
	var want []Key
	for k := range held.keys {
		want = append(want, Key{Kind: k.kind, Digest: DigestOf(k.kind, k.value), Relationship: k.rel})
	}
	assert.Equal(t, sortedKeys(want...), keys, "%s: the keys of %v", after, resource)
}

func agreeHits(t *testing.T, x *Index, m *model, kind, value, after string) {
	t.Helper()
	var want []Hit
	for key, cell := range m.cells {
		for name, held := range cell.members {
			for k := range held.keys {
				if k.kind == kind && k.value == value {
					want = append(want, Hit{Resource: Resource{Plugin: "acme", Connection: key.connection, Type: key.typ, Scope: name.scope, Name: name.name}, Relationship: k.rel})
				}
			}
		}
	}
	slices.SortFunc(want, compareHits)
	assert.Equal(t, want, hits(x, kind, value), "%s: who carries %s %s", after, kind, value)
}

func runFrames(t *testing.T, c chooser, frames int) {
	t.Helper()
	x, m := New(open()), newModel()
	for step := range frames {
		after := fmt.Sprintf("after %d frames, the last a %s", step+1, frame(c, x, m, step))
		agree(t, x, m, after)
		if t.Failed() {
			return
		}
	}
}

func TestTheIndexSaysWhatAModelOfItSaysOverRandomFrames(t *testing.T) {
	for seed := range uint64(60) {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runFrames(t, randomChooser{rng: rand.New(rand.NewPCG(seed, seed+1))}, 150)
		})
	}
}

func FuzzTheIndexSaysWhatAModelOfItSays(f *testing.F) {
	f.Add([]byte{0, 1, 0, 1, 2, 0, 3, 0, 1, 1, 3, 1, 0, 0, 2, 0, 1, 1, 1, 0, 1, 2, 1, 1, 0, 3, 0, 4, 0, 0, 0, 1, 5, 0})
	f.Add([]byte{1, 0, 1, 0, 0, 2, 2, 3, 1, 1, 1, 0, 1, 2, 2, 1, 3, 3, 0, 1, 1, 1, 4, 5, 6, 0, 1, 0, 2, 3, 0, 1, 0, 1, 1, 6, 0, 0})
	f.Add([]byte{6, 0, 0, 0, 0, 0, 0, 5, 1, 1, 1, 2, 0, 2, 0, 0, 1, 1, 1, 2, 2, 1, 3, 3, 1, 0, 3, 0, 0, 1, 4, 1, 1, 2, 0, 2, 2, 5, 2, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		runFrames(t, &byteChooser{data: data, next: 0}, 120)
	})
}
