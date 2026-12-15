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
	gen      int
	listing  bool
	indexed  bool
	failed   bool
	whole    bool
	listedAt time.Time
}

type modelCell struct {
	session uint64
	polled  bool
	units   map[string]*modelUnit
	members map[modelName]*modelResource
	last    modelUnit
}

type modelType struct{ connection, typ string }

type model struct {
	cells map[modelType]*modelCell
}

func newModel() *model { return &model{cells: make(map[modelType]*modelCell)} }

func (m *model) claim(source graphextract.KeySource, create bool) *modelCell {
	key := modelType{connection: source.Connection, typ: source.Type}
	c := m.cells[key]
	switch {
	case c != nil && c.session == source.Session:
		return c
	case c != nil && c.session > source.Session, !create:
		return nil
	}
	c = &modelCell{session: source.Session, polled: source.Polled, units: make(map[string]*modelUnit), members: make(map[modelName]*modelResource)}
	m.cells[key] = c
	return c
}

func (c *modelCell) unit(name string) *modelUnit {
	if c.units[name] == nil {
		c.units[name] = &modelUnit{}
	}
	return c.units[name]
}

// A unit has no identity of its own after its last key is gone and no listing is open. The result of the last list belongs to the type.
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

func (m *model) follow(source graphextract.KeySource) { m.claim(source, true) }

func (m *model) begin(source graphextract.KeySource, unit string) {
	if c := m.claim(source, true); c != nil {
		u := c.unit(unit)
		u.gen++
		u.listing = true
	}
}

func (m *model) part(source graphextract.KeySource, unit string, members []graphextract.KeyMember) {
	if c := m.claim(source, false); c != nil {
		for _, in := range members {
			c.put(unit, in)
		}
	}
}

func (m *model) end(source graphextract.KeySource, unit string, complete bool, listed time.Time) {
	c := m.claim(source, false)
	if c == nil || c.units[unit] == nil {
		return
	}
	u := c.units[unit]
	if complete {
		for name, held := range c.members {
			if held.unit == unit && held.gen != u.gen {
				delete(c.members, name)
			}
		}
	}
	u.listing, u.indexed, u.failed, u.whole, u.listedAt = false, true, false, complete, listed
	c.last = *u
	c.prune()
}

func (m *model) update(source graphextract.KeySource, unit string, upserts []graphextract.KeyMember, removes []graphextract.KeyGone) {
	if c := m.claim(source, false); c != nil {
		for _, in := range upserts {
			c.put(unit, in)
		}
		for _, gone := range removes {
			delete(c.members, modelName{scope: gone.Scope, name: gone.Name})
		}
		c.prune()
	}
}

func (m *model) reset(source graphextract.KeySource, unit string, reason graphhistory.ResetReason) {
	c := m.claim(source, false)
	if c == nil {
		return
	}
	u := c.units[unit]
	if u == nil {
		if c.last.indexed && reason != graphhistory.ResetStopped {
			c.last.failed = true
		}
		return
	}
	if u.listing || (u.indexed && !u.failed && reason != graphhistory.ResetStopped) {
		u.listing, u.failed, c.last.failed = false, true, true
	}
	c.prune()
}

func (m *model) forget(source graphextract.KeySource) {
	if c := m.claim(source, false); c != nil {
		delete(m.cells, modelType{connection: source.Connection, typ: source.Type})
	}
}

// state is what the model says of a type.
func (c *modelCell) state() (Phase, time.Time, bool) {
	listing, failed, indexed, whole := false, c.last.failed, c.last.indexed, c.last.whole
	listedAt := c.last.listedAt
	for _, u := range c.units {
		listing, failed = listing || u.listing, failed || u.failed
		if u.indexed {
			indexed, whole = true, whole && u.whole
			if listedAt.IsZero() || u.listedAt.Before(listedAt) {
				listedAt = u.listedAt
			}
		}
	}
	switch {
	case listing:
		return Listing, listedAt, whole && indexed
	case failed:
		return Failed, listedAt, whole && indexed
	case indexed:
		return Indexed, listedAt, whole
	}
	return Cold, listedAt, false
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

func worldReasons() []graphhistory.ResetReason {
	return []graphhistory.ResetReason{graphhistory.ResetStopped, graphhistory.ResetContinuityLost, graphhistory.ResetOverflow}
}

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
	switch c.pick(7) {
	case 0:
		x.Follow(source)
		m.follow(source)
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
		x.End(source, unit, complete, listed)
		m.end(source, unit, complete, listed)
		return "end"
	case 4:
		upserts, gones := membersOf(c), gonesOf(c)
		x.Update(source, unit, upserts, gones)
		m.update(source, unit, upserts, gones)
		return "update"
	case 5:
		reason := pickOf(c, worldReasons())
		x.Reset(source, unit, reason)
		m.reset(source, unit, reason)
		return "reset"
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
			phase, listedAt, whole := cell.state()
			assert.Equal(t, phase, state.Phase, "%s: the phase of %s of %s", after, typ, connection)
			assert.Equal(t, listedAt, state.ListedAt, "%s: when %s of %s was listed", after, typ, connection)
			assert.Equal(t, whole, state.Whole, "%s: whether the list of %s of %s was whole", after, typ, connection)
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
