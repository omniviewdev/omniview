package checks_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// world is everything a person and the adapter can change about an engine, as a plain model: what the engine holds after any
// sequence of changes is what a fresh engine fed the end state of the model holds.
type world struct {
	conn       checks.Connection
	packless   bool
	population map[string]map[string]memports.Object
	disabled   map[string]bool
	limit      int
	levels     map[string]severity.Severity
	minor      int
	suppressed string
}

func newWorld() *world {
	return &world{
		conn:       connA(),
		packless:   false,
		population: map[string]map[string]memports.Object{widgetType: {}, gadgetType: {}},
		disabled:   map[string]bool{},
		limit:      0,
		levels:     map[string]severity.Severity{},
		minor:      0,
		suppressed: "",
	}
}

const (
	checkStatus = demo + "/a.status"
	checkScore  = demo + "/b.score"
	checkTags   = demo + "/c.tags"
	checkBody   = demo + "/e.body"
	checkGadget = demo + "/d.gadget"
)

func worldChecks() []string {
	return []string{checkStatus, checkScore, checkTags, checkGadget, checkBody}
}

// parityPack is five checks over two types: a test of a fact with evidence, a comparison with a parameter, a check on the
// parts of a list, a membership test and a test of the body.
func parityPack(minor int) []check.Check {
	status := widgetCheck()
	status.ID = checkStatus
	status.Evidence = map[string]string{"status": "self.facts.status"}
	status.Message = "status is {evidence.status}"
	if minor == 1 {
		status.Version, status.Message = "1.1.0", "the status is {evidence.status}"
	}
	score := widgetCheck()
	score.ID, score.When = checkScore, `self.facts.score > params.limit`
	score.Params = map[string]check.Param{"limit": {Schema: integerSchema(), Default: json.RawMessage(`50`)}}
	tags := widgetCheck()
	tags.ID, tags.When = checkTags, `t.startsWith("bad")`
	tags.Each = &check.Each{In: "self.facts.tags", As: "t", Key: "t", Part: "tag"}
	tags.Message = "tag {t} is bad"
	gadget := gadgetCheck()
	gadget.ID, gadget.When = checkGadget, `self.facts.status in ["failed", "degraded"]`
	body := widgetCheck()
	body.ID, body.Needs, body.When = checkBody, []check.Need{check.NeedBody}, `self.body.state == "bad"`
	return []check.Check{status, score, tags, gadget, body}
}

func (w *world) randomObject(rng *rand.Rand, typ string, key string) memports.Object {
	if typ == gadgetType {
		o := object(key, []string{"ok", "failed", "degraded"}[rng.IntN(3)])
		return o
	}
	o := object(key, []string{"ok", "failed"}[rng.IntN(2)])
	o.Facts["score"] = resourcev2.NumberFact(float64(rng.IntN(101)))
	var tags []string
	for range rng.IntN(4) {
		tags = append(tags, []string{"bad-a", "good-b", "bad-c", "fine"}[rng.IntN(4)])
	}
	tags = slices.Compact(slices.Sorted(slices.Values(tags)))
	o.Facts["tags"] = resourcev2.StringsFact(tags)
	state := []string{"good", "bad"}[rng.IntN(2)]
	o.Body, o.BodyRevision = bodyOf(state), state+strconv.Itoa(rng.IntN(3))
	return o
}

// populate fills the model with n widgets and n/3 gadgets.
func (w *world) populate(rng *rand.Rand, n int) {
	for i := range n {
		key := fmt.Sprintf("w-%03d", i)
		w.population[widgetType][key] = w.randomObject(rng, widgetType, key)
	}
	for i := range n / 3 {
		key := fmt.Sprintf("g-%03d", i)
		w.population[gadgetType][key] = w.randomObject(rng, gadgetType, key)
	}
}

func (w *world) keys(typ string) []string {
	keys := make([]string, 0, len(w.population[typ]))
	for key := range w.population[typ] {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (w *world) list(typ string) []memports.Object {
	objects := make([]memports.Object, 0, len(w.population[typ]))
	for _, key := range w.keys(typ) {
		objects = append(objects, w.population[typ][key])
	}
	return objects
}

// apply configures an engine's settings, packs and population to what the model says. It is how a fresh engine is made,
// and how a test brings an engine to the state of the model after a Replace of every type.
func (w *world) configure(r *rig) {
	for _, id := range worldChecks() {
		r.settings.Enable(w.conn.ID, id, !w.disabled[id])
		r.settings.SetSeverity(w.conn.ID, id, w.levels[id])
	}
	if w.limit != 0 {
		r.settings.SetParams(w.conn.ID, checkScore, map[string]json.RawMessage{"limit": json.RawMessage(strconv.Itoa(w.limit))})
	}
	if w.suppressed != "" {
		r.settings.SetSuppressions(w.conn.ID, suppression(w.suppressed))
	}
}

func suppression(subject string) checks.Suppression {
	return checks.Suppression{ID: "s", Scope: checks.SuppressBySubject, Subject: subject, Reason: checks.SuppressOther}
}

// project reads the live findings of an engine as text that holds everything a reader sees of a finding but its history.
func project(r *rig, connection string, history bool) []string {
	var out []string
	for f := range r.engine.Findings(checks.Query{State: "", Connection: connection, Check: "", Subject: "", ID: "", MinSeverity: ""}).All() {
		var evidence []string
		for _, item := range f.Evidence {
			evidence = append(evidence, item.Name+"="+string(item.Value)+string(item.Reason))
		}
		line := fmt.Sprintf("%s %s %s %s %s %s %s v%s %q %s %s %s [%s]", f.ID, f.Connection, f.Check, f.Key, partText(f.Part),
			f.Severity, f.Declared, f.Version, f.Message, f.State, f.SuppressedBy, staleText(f), strings.Join(evidence, ","))
		if history {
			var kinds []string
			for _, step := range f.Transitions {
				kinds = append(kinds, string(step.Kind))
			}
			line += fmt.Sprintf(" count=%d %s", f.Count, strings.Join(kinds, ">"))
		}
		out = append(out, line)
	}
	return out
}

func partText(part *resourcev2.Part) string {
	if part == nil {
		return "-"
	}
	return part.Kind + ":" + part.Name
}

func staleText(f *checks.Finding) string {
	if f.Stale == nil {
		return "-"
	}
	return string(f.Stale.Cause)
}

// fresh returns what an engine that was given the end state of the model holds.
func fresh(t *testing.T, w *world) []string {
	t.Helper()
	r := newBareRig(t)
	defer func() { _ = r.engine.Close() }()
	if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: parityPack(w.minor)}}); len(errs) != 0 {
		t.Fatalf("load errors: %v", errs)
	}
	w.configure(r)
	r.inputs.Replace(w.conn, widgetType, w.list(widgetType)...)
	r.inputs.Replace(w.conn, gadgetType, w.list(gadgetType)...)
	if err := r.engine.Observe(w.conn); err != nil {
		t.Fatal(err)
	}
	r.settle()
	return project(r, w.conn.ID, false)
}

// step makes one random change to the model and to the engine that follows it.
func (w *world) step(t *testing.T, r *rig, rng *rand.Rand) string {
	t.Helper()
	typ := []string{widgetType, widgetType, widgetType, gadgetType}[rng.IntN(4)]
	switch op := rng.IntN(100); {
	case op < 40:
		key := w.pickKey(rng, typ)
		o := w.randomObject(rng, typ, key)
		w.population[typ][key] = o
		r.inputs.Put(w.conn, typ, o)
		return "put " + key
	case op < 55:
		if keys := w.keys(typ); len(keys) > 0 {
			key := keys[rng.IntN(len(keys))]
			delete(w.population[typ], key)
			r.inputs.Remove(w.conn, typ, key)
			return "remove " + key
		}
	case op < 70:
		w.mutate(rng, typ)
		r.inputs.Replace(w.conn, typ, w.list(typ)...)
		return "replace " + typ
	case op < 78:
		w.mutate(rng, typ)
		r.inputs.Reset(w.conn, typ)
		r.inputs.Replace(w.conn, typ, w.list(typ)...)
		return "reset " + typ
	case op < 84:
		id := worldChecks()[rng.IntN(len(worldChecks()))]
		w.disabled[id] = !w.disabled[id]
		r.settings.Enable(w.conn.ID, id, !w.disabled[id])
		return "toggle " + id
	case op < 89:
		w.limit = []int{0, 20, 80}[rng.IntN(3)]
		params := map[string]json.RawMessage(nil)
		if w.limit != 0 {
			params = map[string]json.RawMessage{"limit": json.RawMessage(strconv.Itoa(w.limit))}
		}
		r.settings.SetParams(w.conn.ID, checkScore, params)
		return "limit"
	case op < 93:
		id := worldChecks()[rng.IntN(len(worldChecks()))]
		w.levels[id] = []severity.Severity{"", severity.Info, severity.Error, severity.Fatal}[rng.IntN(4)]
		r.settings.SetSeverity(w.conn.ID, id, w.levels[id])
		return "severity " + id
	case op < 96 && !w.packless:
		w.minor = 1 - w.minor
		if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: parityPack(w.minor)}}); len(errs) != 0 {
			t.Fatalf("load errors: %v", errs)
		}
		return "pack"
	default:
		w.suppressed = ""
		if keys := w.keys(typ); rng.IntN(2) == 0 && len(keys) > 0 {
			w.suppressed = keys[rng.IntN(len(keys))]
			r.settings.SetSuppressions(w.conn.ID, suppression(w.suppressed))
		} else {
			r.settings.SetSuppressions(w.conn.ID)
		}
		return "suppress " + w.suppressed
	}
	return "nothing"
}

// pickKey returns the key of an object of a type that exists, mostly, and a new one now and then.
func (w *world) pickKey(rng *rand.Rand, typ string) string {
	if keys := w.keys(typ); len(keys) > 0 && rng.IntN(10) != 0 {
		return keys[rng.IntN(len(keys))]
	}
	return fmt.Sprintf("%s-new-%d", typ[:1], rng.IntN(1000))
}

// mutate changes the population of a type as a source that listed it again would show it: some objects changed, some gone,
// some new.
func (w *world) mutate(rng *rand.Rand, typ string) {
	for _, key := range w.keys(typ) {
		switch rng.IntN(10) {
		case 0:
			delete(w.population[typ], key)
		case 1, 2:
			w.population[typ][key] = w.randomObject(rng, typ, key)
		}
	}
	for range rng.IntN(3) {
		key := fmt.Sprintf("%s-new-%d", typ[:1], rng.IntN(1000))
		w.population[typ][key] = w.randomObject(rng, typ, key)
	}
}

// runParity follows a model with an engine through steps random changes, and after each one compares the engine with a fresh
// one that was given the end state.
func runParity(t *testing.T, seed uint64, subjects, steps int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
		w := newWorld()
		w.populate(rng, subjects)
		r := newRig(t, checks.Options{})
		if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: parityPack(0)}}); len(errs) != 0 {
			t.Fatalf("load errors: %v", errs)
		}
		r.inputs.Replace(w.conn, widgetType, w.list(widgetType)...)
		r.inputs.Replace(w.conn, gadgetType, w.list(gadgetType)...)
		r.observe(t, connA())
		history := []string{"start"}
		held := 0
		for i := range steps {
			history = append(history, w.step(t, r, rng))
			r.settle()
			got, want := project(r, "", false), fresh(t, w)
			if !slices.Equal(got, want) {
				t.Fatalf("seed %d, after step %d (%s): the engine and a fresh engine disagree\nsteps: %v\n%s", seed, i, history[len(history)-1],
					history, difference(got, want))
			}
			if len(got) > 0 {
				held++
			}
		}
		if held < steps/2 {
			t.Fatalf("seed %d: the engine held findings after %d of %d steps, so the comparison says little", seed, held, steps)
		}
	})
}

// difference names the first line that the two sides do not share.
func difference(got, want []string) string {
	for _, line := range got {
		if !slices.Contains(want, line) {
			return "only the engine has:\n  " + line
		}
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			return "only the fresh engine has:\n  " + line
		}
	}
	return "the same lines, in another order"
}

// What the engine holds after any sequence of changes is what a fresh engine fed the end state holds. This is the size that runs
// everywhere.
func TestParityIncrementalEqualsFull(t *testing.T) {
	for seed := range uint64(6) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) { runParity(t, seed, 60, 30) })
	}
}

// The same over 100 seeds of 150 steps and 200 subjects, fewer under the race detector (paritySeeds).
func TestParityIncrementalEqualsFullLong(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: 15,000 steps, each builds a fresh engine")
	}
	for seed := range uint64(paritySeeds) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) { runParity(t, seed, 150, 200) })
	}
}

// The findings do not depend on the order the objects arrive in, or on how many workers judge them, or on whether the types are
// fed one after another or at the same time.
func TestDeterminismUnderShuffledInputAndWorkers(t *testing.T) {
	var baseline []string
	for _, workers := range []int{1, 2, 4} {
		for _, seed := range []uint64{0, 1, 2} {
			t.Run(fmt.Sprintf("workers=%d/shuffle=%d", workers, seed), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld()
					w.populate(rand.New(rand.NewPCG(7, 7)), 120)
					r := newRig(t, checks.Options{Workers: workers, Turn: 16})
					if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: parityPack(0)}}); len(errs) != 0 {
						t.Fatal(errs)
					}
					r.observe(t, connA())
					feedShuffled(r, w, seed, seed%2 == 1)
					r.settle()
					got := project(r, "", true)
					if baseline == nil {
						baseline = got
						return
					}
					if !slices.Equal(got, baseline) {
						t.Fatalf("the findings differ from the first run's\n%s", difference(got, baseline))
					}
				})
			})
		}
	}
}

// feedShuffled gives the engine the objects of the model in batches, in an order that the generator picks.
func feedShuffled(r *rig, w *world, seed uint64, concurrent bool) {
	feedType := func(typ string) {
		rng := rand.New(rand.NewPCG(seed, uint64(len(typ))))
		objects := w.list(typ)
		rng.Shuffle(len(objects), func(i, j int) { objects[i], objects[j] = objects[j], objects[i] })
		for len(objects) > 0 {
			n := min(len(objects), 1+rng.IntN(17))
			r.inputs.Put(connA(), typ, objects[:n]...)
			objects = objects[n:]
		}
	}
	if !concurrent {
		feedType(widgetType)
		feedType(gadgetType)
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		feedType(gadgetType)
	}()
	feedType(widgetType)
	<-done
}
