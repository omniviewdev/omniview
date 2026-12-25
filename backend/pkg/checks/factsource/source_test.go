package factsource_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/factsource"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	plugin     = "demo"
	connection = "c1"
	engineID   = "engine-c1"
)

type host struct {
	engine *checks.Engine
	mu     sync.Mutex
	off    bool
}

func (h *host) Findings(p, c string, query checks.Query) checks.Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.off || p != plugin || c != connection {
		return checks.Snapshot{}
	}
	query.Connection = engineID
	return h.engine.Findings(query)
}

type store struct {
	mu   sync.Mutex
	said []map[string][]derived.CheckFinding
}

func (s *store) SetCheckFacts(p, c string, byAddressKey map[string][]derived.CheckFinding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p == plugin && c == connection {
		s.said = append(s.said, byAddressKey)
	}
}

func (s *store) told() []map[string][]derived.CheckFinding {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.said)
}

type rig struct {
	settings *memports.Settings
	engine   *checks.Engine
	inputs   *memports.Inputs
	host     *host
	store    *store
	source   *factsource.Source
}

func observed() checks.Connection { return checks.Connection{ID: engineID, Provider: plugin} }

func failed(key, status string) memports.Object {
	return memports.Object{Key: key, Durable: true, Authority: "authority-1", Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact(status)}}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{inputs: memports.NewInputs(), store: new(store), settings: memports.NewSettings()}
	r.engine = checks.New(context.Background(), checks.Ports{
		Inputs: r.inputs, Settings: r.settings, Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: memports.NewRedactor(),
	}, checks.Options{Workers: 1})
	t.Cleanup(func() { require.NoError(t, r.engine.Close()) })
	of := func(id string, grade severity.Severity) check.Check {
		return check.Check{
			ID: plugin + "/" + id, Version: "1.0.0", Title: id, Category: check.CategoryReliability, Severity: grade,
			Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
			When: `self.facts.status == "failed"`, Message: "failed",
		}
	}
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
		of("bad", severity.Error), of("odd", severity.Warning),
	}}}))
	require.NoError(t, r.engine.Observe(observed()))
	r.host = &host{engine: r.engine}
	r.source = factsource.New(r.host, r.store)
	t.Cleanup(r.source.Close)
	return r
}

func (r *rig) put(objects ...memports.Object) {
	r.inputs.Replace(observed(), "widget", objects...)
	r.engine.Flush()
	synctest.Wait()
	r.engine.Flush()
}

func (r *rig) changed() {
	r.source.Changed(plugin, connection)
	time.Sleep(time.Second)
	synctest.Wait()
}

// last is what was last said, as the grades of the findings on each object.
func (r *rig) last(t *testing.T) map[string][]severity.Severity {
	t.Helper()
	told := r.store.told()
	require.NotEmpty(t, told)
	out := map[string][]severity.Severity{}
	for key, held := range told[len(told)-1] {
		for _, one := range held {
			require.NotEmpty(t, one.ID)
			out[key] = append(out[key], one.Severity)
		}
		slices.Sort(out[key])
	}
	return out
}

func (r *rig) keyOf(t *testing.T, id string) string {
	t.Helper()
	for f := range r.host.Findings(plugin, connection, checks.Query{}).All() {
		if f.Reference.Address.ID == id {
			key, err := resourcev2.AddressKey(f.Reference.Address)
			require.NoError(t, err)
			return key
		}
	}
	require.Fail(t, "no finding on "+id)
	return ""
}

func TestTheOpenFindingsOfAConnectionAreSaidByTheKeyOfTheirObjectsAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"), failed("two", "ok"))
		r.changed()

		assert.Equal(t, map[string][]severity.Severity{r.keyOf(t, "one"): {severity.Error, severity.Warning}}, r.last(t))
	})
}

func TestWhatIsNotOpenAndConfirmedIsNotSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))
		r.changed()
		require.NotEmpty(t, r.last(t))

		// A type that is listed again is not confirmed until it is judged.
		r.inputs.Reset(observed(), "widget")
		r.engine.Flush()
		var live checks.Query
		for f := range r.host.Findings(plugin, connection, live).All() {
			require.NotNil(t, f.Stale)
		}
		r.changed()
		assert.Empty(t, r.last(t))
	})
}

func TestAConnectionThatIsNotServedSaysNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))
		r.changed()
		require.NotEmpty(t, r.last(t))

		r.host.mu.Lock()
		r.host.off = true
		r.host.mu.Unlock()
		r.changed()

		assert.Empty(t, r.last(t))
	})
}

func TestChangesAreSaidOnceInAWhileAndAnIdleSourceHasNoTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))

		for range 1000 {
			r.source.Changed(plugin, connection)
		}
		// What is of no connection is nothing to say.
		r.source.Changed(plugin, "")
		assert.Empty(t, r.store.told(), "nothing is rebuilt at once")
		time.Sleep(time.Second)
		synctest.Wait()

		require.Len(t, r.store.told(), 1)
		r.source.Close()
		r.source.Changed(plugin, connection)
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Len(t, r.store.told(), 1, "a closed source says nothing")
	})
}

func TestASuppressedFindingIsNotSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))
		r.changed()

		r.settings.SetSuppressions(engineID, checks.Suppression{ID: "s1", Scope: checks.SuppressByCheck, Check: plugin + "/bad"})
		synctest.Wait()
		r.engine.Flush()
		r.changed()

		assert.Equal(t, map[string][]severity.Severity{r.keyOf(t, "one"): {severity.Warning}}, r.last(t))
	})
}
