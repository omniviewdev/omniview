package derived

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const fixtureProvider = "fixture"

type recorder struct {
	mu      sync.Mutex
	changes []Change
}

func (r *recorder) Changed(change Change) {
	r.mu.Lock()
	r.changes = append(r.changes, change)
	r.mu.Unlock()
}

// keyed counts the changes of one visual key.
func (r *recorder) keyed(key string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, change := range r.changes {
		if change.Key == key {
			count++
		}
	}
	return count
}

func (r *recorder) reset() {
	r.mu.Lock()
	r.changes = nil
	r.mu.Unlock()
}

// fakeAssets is an in-memory Store keyed by name.
type fakeAssets struct {
	mu       sync.Mutex
	stored   map[string]visualassets.Asset
	retained map[string][]string
}

func (f *fakeAssets) Put(_ context.Context, name string, _ []byte, _ int) (visualassets.Asset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.Repeat("a", 64-len(name)%8) + strings.Repeat("0", len(name)%8)
	asset := visualassets.Asset{ID: id, URL: visualassets.URLPrefix + id + ".png"}
	if f.stored == nil {
		f.stored = map[string]visualassets.Asset{}
	}
	f.stored[id] = asset
	return asset, nil
}

func (f *fakeAssets) add(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stored == nil {
		f.stored = map[string]visualassets.Asset{}
	}
	f.stored[id] = visualassets.Asset{ID: id, URL: visualassets.URLPrefix + id + ".png"}
}

func (f *fakeAssets) Lookup(id string) (visualassets.Asset, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	asset, ok := f.stored[id]
	return asset, ok
}

func (f *fakeAssets) Retain(root string, ids []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.retained == nil {
		f.retained = map[string][]string{}
	}
	f.retained[root] = ids
}

// fakeArtwork answers the URLs it holds; deliver makes one arrive.
type fakeArtwork struct {
	mu        sync.Mutex
	assets    map[string]visualassets.Asset
	listeners []func(string, visualassets.Asset)
	asked     int
}

func (f *fakeArtwork) Resolve(_ context.Context, url string) (visualassets.Asset, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	asset, ok := f.assets[url]
	return asset, ok
}

func (f *fakeArtwork) Borrow(ctx context.Context, url string) (visualassets.Asset, bool) {
	return f.Resolve(ctx, url)
}

func (f *fakeArtwork) Return(string) {}

func (f *fakeArtwork) Subscribe(fn func(string, visualassets.Asset)) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listeners = append(f.listeners, fn)
	return func() {}
}

func (f *fakeArtwork) deliver(url string, asset visualassets.Asset) {
	f.mu.Lock()
	if f.assets == nil {
		f.assets = map[string]visualassets.Asset{}
	}
	f.assets[url] = asset
	listeners := append([]func(string, visualassets.Asset){}, f.listeners...)
	f.mu.Unlock()
	for _, listener := range listeners {
		listener(url, asset)
	}
}

type harness struct {
	t      *testing.T
	engine *Engine
	sink   *recorder
	holder *Holder
	assets *fakeAssets
	art    *fakeArtwork
	// links binds observed links as a route's authority bindings do (nil: as given).
	links LinkAuthorities
}

// boundAuthorities binds link targets like a route whose types each have their
// own host authority.
type boundAuthorities map[string]string

func (b boundAuthorities) LinkAuthority(provider, typ string) (string, bool) {
	if provider != fixtureProvider {
		return "", false
	}
	authority, ok := b[typ]
	return authority, ok
}

func newHarness(t *testing.T, packRules ...visuals.Rule) *harness {
	t.Helper()
	h := &harness{t: t, sink: &recorder{}, assets: &fakeAssets{}, art: &fakeArtwork{}}
	h.engine = NewEngine(Options{Assets: h.assets, Artwork: h.art})
	h.engine.SetSink(h.sink)
	h.holder = h.engine.NewHolder()
	h.holder.SetOwners([]string{"window"})
	if len(packRules) != 0 {
		h.packs(visuals.Pack{ID: "fixture/components", Plugin: fixtureProvider, Rules: packRules})
	}
	return h
}

func (h *harness) packs(packs ...visuals.Pack) {
	h.t.Helper()
	for i := range packs {
		for j := range packs[i].Rules {
			rule := &packs[i].Rules[j]
			if !strings.HasPrefix(rule.ID, packs[i].ID+"/") {
				rule.ID = packs[i].ID + "/" + rule.ID
			}
			if err := visuals.ValidateRule(*rule, visuals.RuleContext{Assets: assetModes(packs[i].Assets)}); err != nil {
				h.t.Fatalf("pack rule %s: %v", rule.ID, err)
			}
		}
	}
	h.engine.SetPluginPacks(context.Background(), fixtureProvider, packs, nil)
	h.settle()
}

func assetModes(assets []visuals.PackAsset) map[string]visuals.Mode {
	out := map[string]visuals.Mode{}
	for _, asset := range assets {
		out[asset.ID] = asset.Mode
	}
	return out
}

func (h *harness) userRules(rules ...visuals.Rule) {
	h.t.Helper()
	for i := range rules {
		if !strings.HasPrefix(rules[i].ID, "user/") {
			rules[i].ID = "user/" + rules[i].ID
		}
		if err := visuals.ValidateRule(rules[i], visuals.RuleContext{User: true}); err != nil {
			h.t.Fatalf("user rule %s: %v", rules[i].ID, err)
		}
	}
	h.engine.SetUserRules(Rules{rules: rules}, nil)
	h.settle()
}

// settle runs the worker's queue to completion synchronously.
func (h *harness) settle() {
	h.engine.mu.Lock()
	for h.engine.head < len(h.engine.queue) {
		h.engine.drain(workerBudget)
	}
	h.engine.mu.Unlock()
}

type item struct {
	typ       string
	id        string
	ns        string
	uid       string
	authority string // "authority" when empty
	labels    map[string]string
	facts     map[string]resourcev2.FactValue
	parts     []resourcev2.DerivedPart
	links     []resourcev2.DerivedLink
}

func (i item) reference() *resourcev2.ResourceReference {
	authority := i.authority
	if authority == "" {
		authority = "authority"
	}
	address := resourcev2.ResourceAddress{Provider: fixtureProvider, Authority: authority, Type: i.typ, ID: i.id}
	if i.ns != "" {
		address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: i.ns}}
	}
	ref := &resourcev2.ResourceReference{Address: address}
	if i.uid != "" {
		uid := i.uid
		ref.Incarnation = &uid
	}
	return ref
}

func (h *harness) key(typ, id string, ns ...string) string {
	h.t.Helper()
	i := item{typ: typ, id: id}
	if len(ns) != 0 {
		i.ns = ns[0]
	}
	key, err := resourcev2.AddressKey(i.reference().Address)
	if err != nil {
		h.t.Fatal(err)
	}
	return key
}

func (h *harness) observed(i item, previous *FactSet) Observed {
	h.t.Helper()
	ref := i.reference()
	key, err := resourcev2.AddressKey(ref.Address)
	if err != nil {
		h.t.Fatal(err)
	}
	derived := &resourcev2.DerivedFacts{Facts: i.facts, Parts: i.parts, Links: i.links}
	facts := previous
	if !previous.Same(derived, h.links) {
		if facts, err = NewFactSet(derived, h.links); err != nil {
			h.t.Fatal(err)
		}
	}
	return Observed{Key: key, Reference: ref, Name: i.id, Labels: i.labels, HasLabels: i.labels != nil, Facts: facts}
}

// upsert observes items through holder (the harness's own when nil) and settles.
func (h *harness) upsert(holder *Holder, items ...item) {
	h.t.Helper()
	if holder == nil {
		holder = h.holder
	}
	tx := holder.Begin()
	for _, i := range items {
		var previous *FactSet
		if n := h.engine.entities[h.key(i.typ, i.id, i.ns)]; n != nil {
			previous = n.facts
		}
		tx.Upsert(h.observed(i, previous))
	}
	tx.Commit()
	h.settle()
}

func (h *harness) remove(holder *Holder, keys ...string) {
	if holder == nil {
		holder = h.holder
	}
	tx := holder.Begin()
	for _, key := range keys {
		tx.Remove(key)
	}
	tx.Commit()
	h.settle()
}

func (h *harness) detach(holder *Holder, keys ...string) {
	tx := holder.Begin()
	for _, key := range keys {
		tx.Detach(key)
	}
	tx.Commit()
	h.settle()
}

// style is an entity's binding by type and id.
func (h *harness) style(typ, id string) *VisualStyle {
	return h.engine.Visual(ResourceKeyPrefix + h.key(typ, id))
}

func (h *harness) entity(typ, id string) *entity {
	h.engine.mu.RLock()
	defer h.engine.mu.RUnlock()
	return h.engine.entities[h.key(typ, id)]
}

func controller(typ, id, uid string) resourcev2.DerivedLink {
	return resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: uid,
		Target: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: fixtureProvider, Authority: "authority", Type: typ, ID: id}}}
}

func member(typ, id string, facts map[string]resourcev2.FactValue) resourcev2.DerivedLink {
	return resourcev2.DerivedLink{Relation: resourcev2.LinkRelationMemberOf, Direction: resourcev2.EdgeIncoming, Facts: facts,
		Target: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: fixtureProvider, Authority: "authority", Type: typ, ID: id}}}
}

func str(value string) resourcev2.FactValue { return resourcev2.StringFact(value) }

func eq(field string, value visuals.Scalar) visuals.Selector {
	return visuals.Selector{Field: field, Op: visuals.OpEq, Value: &value}
}

func keyed(field, key string, value string) visuals.Selector {
	scalar := visuals.StringScalar(value)
	return visuals.Selector{Field: field, Key: key, Op: visuals.OpEq, Value: &scalar}
}

func in(field string, values ...string) visuals.Selector {
	out := visuals.Selector{Field: field, Op: visuals.OpIn}
	for _, value := range values {
		out.Values = append(out.Values, visuals.StringScalar(value))
	}
	return out
}

func target(typ string) visuals.Target { return visuals.Target{Provider: fixtureProvider, Type: typ} }

func expectStyle(t *testing.T, got *VisualStyle, want VisualStyle) {
	t.Helper()
	if got == nil {
		t.Fatalf("binding is default, want %+v", want)
	}
	want.ID = got.ID
	if *got != want {
		t.Fatalf("binding %+v, want %+v", *got, want)
	}
}

func expectDefault(t *testing.T, got *VisualStyle) {
	t.Helper()
	if got != nil {
		t.Fatalf("binding %+v, want default", *got)
	}
}
