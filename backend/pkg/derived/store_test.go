package derived

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func (h *harness) keyOf(i item) string {
	h.t.Helper()
	key, err := registry.CanonicalAddressKey(i.reference().Address)
	if err != nil {
		h.t.Fatal(err)
	}
	return key
}

// A plugin stamps a link with the authority it read the linking resource
// under, but each type of a route has its own host authority: the link names
// its controller only once bound to the controller type's authority.
func TestLinksBindToTheirTargetTypesAuthority(t *testing.T) {
	for _, bound := range []bool{false, true} {
		t.Run(fmt.Sprintf("bound=%v", bound), func(t *testing.T) {
			h := newHarness(t, Rule{ID: "owner", Target: target("deployment"), Style: Style{Identity: "owner"}})
			if bound {
				h.links = boundAuthorities{"deployment": "local:deployments"}
			}
			stamped := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: "d1", Target: resourcev2.ResourceReference{
				Address: resourcev2.ResourceAddress{Provider: fixtureProvider, Authority: "local:pods", Type: "deployment", ID: "web"},
			}}
			owner := item{typ: "deployment", id: "web", uid: "d1", authority: "local:deployments"}
			pod := item{typ: "pod", id: "web-1", authority: "local:pods", links: []resourcev2.DerivedLink{stamped}}
			h.upsert(nil, owner, pod)
			got := h.engine.Visual(ResourceKeyPrefix + h.keyOf(pod))
			if !bound {
				expectDefault(t, got)
				return
			}
			expectStyle(t, got, VisualStyle{Identity: "owner"})
		})
	}
}

// A part that goes away leaves the record even when no remaining part's style
// changes: the record would otherwise show it again after the clear.
func TestRemovedStyledPartLeavesTheRecord(t *testing.T) {
	h := newHarness(t)
	h.userRules(Rule{ID: "a", Target: target("pod"), Part: "container", When: []Selector{eq("name", StringScalar("a"))}, Style: Style{Icon: "web"}})
	container := func(name string) resourcev2.DerivedPart {
		return resourcev2.DerivedPart{Category: "container", Name: name, Facts: map[string]resourcev2.FactValue{"image": str(name)}}
	}
	pod := item{typ: "pod", id: "p", parts: []resourcev2.DerivedPart{container("a"), container("b")}}
	h.upsert(nil, pod)
	key := h.keyOf(pod)
	record := resourcev2.Record{Reference: *pod.reference(), Coverage: resourcev2.Coverage{Kind: "complete"}}
	if visuals := h.engine.VisualsOf(key, resourcev2.AccessRoute{}, &record); visuals == nil || visuals.Parts["container/a"] == nil {
		t.Fatalf("visuals %+v, want container/a styled", visuals)
	}
	pod.parts = []resourcev2.DerivedPart{container("b")}
	h.upsert(nil, pod)
	if visuals := h.engine.VisualsOf(key, resourcev2.AccessRoute{}, &record); visuals != nil && visuals.Parts["container/a"] != nil {
		t.Fatalf("the removed part is still in the record's visuals: %+v", visuals.Parts)
	}
	if h.sink.keyed(ResourceKeyPrefix+key+"#container/a") != 2 {
		t.Fatal("the removed part was not cleared once after it was set")
	}
}

// Two sessions holding one release retain equal sets apart; the store keeps
// the held set and requeues none of the release's members.
func TestEqualFactsFromAnotherSessionRequeueNothing(t *testing.T) {
	h := newHarness(t)
	h.userRules(Rule{ID: "helm", Target: target("release"), When: []Selector{eq("tier", StringScalar("gold"))}, Style: Style{Icon: "helm", Identity: "chart"}})
	links := make([]resourcev2.DerivedLink, 0, 50)
	members := make([]item, 0, 50)
	for i := range 50 {
		id := fmt.Sprintf("member-%d", i)
		links = append(links, member("pod", id, map[string]resourcev2.FactValue{"chart": str("nginx")}))
		members = append(members, item{typ: "pod", id: id})
	}
	release := item{typ: "release", id: "r", uid: "live", facts: map[string]resourcev2.FactValue{"tier": str("gold")}, links: links}
	h.upsert(nil, append(members, release)...)
	held := h.entity("release", "r")
	other := h.engine.NewHolder("other")
	equal, err := NewFactSet(&resourcev2.DerivedFacts{Facts: release.facts, Links: links}, nil)
	if err != nil {
		t.Fatal(err)
	}
	observed := h.observed(release, equal)
	observed.Representation = resourcev2.Representation{ID: "model", Revision: "r1"}
	observed.Route = resourcev2.AccessRoute{Connection: "local"}
	tx := h.holder.Begin()
	tx.Upsert(observed)
	tx.Commit()
	tx = other.Begin()
	tx.Upsert(observed)
	tx.Commit()
	h.engine.mu.RLock()
	queued, facts := len(h.engine.queue)-h.engine.head, held.facts
	h.engine.mu.RUnlock()
	if queued != 0 {
		t.Fatalf("an equal set from another session requeued %d entities", queued)
	}
	if facts == equal {
		t.Fatal("the store replaced its held set with an equal one")
	}
	h.detach(other, held.key)
	record := resourcev2.Record{Reference: *observed.Reference, Representation: observed.Representation, Coverage: resourcev2.Coverage{Kind: "complete"}}
	model := DescribeInput{AddressKey: observed.Key, Route: observed.Route, Record: &record}
	visuals := h.engine.VisualsOf(model.AddressKey, model.Route, &record)
	classified := h.engine.Describe([]DescribeInput{model})[0]
	if visuals == nil || visuals.Self == nil || visuals.Self.Icon != "helm" || classified.Identity != "chart" {
		t.Fatalf("the identical surviving model holder lost visuals or identity: %+v, %+v", visuals, classified)
	}

	// Copies in a different route or representation are not proof of that
	// lane after its sole holder leaves, even when all derived facts are equal.
	alternate := observed
	alternate.Route.Connection = "alias"
	alternate.Representation.ID = "alternate"
	tx = other.Begin()
	tx.Upsert(alternate)
	tx.Commit()
	h.detach(other, held.key)
	record.Representation = alternate.Representation
	alt := DescribeInput{AddressKey: alternate.Key, Route: alternate.Route, Record: &record}
	described := h.engine.Describe([]DescribeInput{alt})[0]
	if h.engine.VisualsOf(alt.AddressKey, alt.Route, &record) != nil || described.Identity != "" {
		t.Fatal("a remaining holder in another lane lent its provenance to the detached observation")
	}
}

func TestEqualOrdinaryRepresentationsKeepTheirOwnSidecars(t *testing.T) {
	h := newHarness(t, Rule{ID: "owner", Target: target("deployment"), Style: Style{Icon: "web", Identity: "owner"}})
	h.upsert(nil, item{typ: "deployment", id: "parent", uid: "parent-uid"})
	row := item{typ: "pod", id: "pod", uid: "pod-uid", facts: map[string]resourcev2.FactValue{"tier": str("gold")},
		links: []resourcev2.DerivedLink{controller("deployment", "parent", "parent-uid")}}
	object, model := h.observed(row, nil), h.observed(row, nil)
	object.Representation = resourcev2.Representation{ID: "object", Revision: "r1"}
	model.Representation = resourcev2.Representation{ID: "model", Revision: "r1"}
	object.Route = resourcev2.AccessRoute{Connection: "local"}
	model.Route = object.Route
	other := h.engine.NewHolder("other")
	upsert := func(holder *Holder, observation Observed) {
		tx := holder.Begin()
		tx.Upsert(observation)
		tx.Commit()
	}
	check := func(observation Observed, wantTier string) {
		t.Helper()
		record := resourcev2.Record{Reference: *observation.Reference, Representation: observation.Representation,
			Coverage: resourcev2.Coverage{Kind: "complete"}}
		input := DescribeInput{AddressKey: observation.Key, Route: observation.Route, Record: &record}
		visuals := h.engine.VisualsOf(input.AddressKey, input.Route, &record)
		facts := h.engine.Describe([]DescribeInput{input})[0]
		tier, found := facts.Facts["tier"]
		if wantTier == "" {
			if visuals != nil || facts.Identity != "" || found {
				t.Fatalf("%+v on %+v borrowed sidecars: %+v, %+v", record.Representation, input.Route, visuals, facts)
			}
		} else if visuals == nil || visuals.Self == nil || visuals.Self.Identity != "owner" || facts.Identity != "owner" || tier.text != wantTier {
			t.Fatalf("%+v on %+v lost tier %q or the inherited identity: %+v, %+v", record.Representation, input.Route, wantTier, visuals, facts)
		}
	}

	for range 2 {
		upsert(h.holder, object)
		upsert(other, model)
		check(object, "gold")
		check(model, "gold")
	}
	h.detach(other, model.Key)
	check(object, "gold")
	check(model, "")

	model.Route.Connection = "alias"
	upsert(other, model)
	check(object, "gold")
	check(model, "gold")
	crossed := model
	crossed.Representation = object.Representation
	check(crossed, "")
	crossed = object
	crossed.Representation = model.Representation
	check(crossed, "")

	incomplete := model
	incomplete.Complete = false
	upsert(other, incomplete)
	check(object, "gold")
	check(model, "")

	row.facts = map[string]resourcev2.FactValue{"tier": str("silver")}
	changed := h.observed(row, nil)
	changed.Representation, changed.Route = model.Representation, model.Route
	upsert(other, changed)
	check(object, "")
	check(changed, "silver")
	h.detach(other, changed.Key)
	check(object, "")

	upsert(h.holder, object)
	check(object, "gold")
	replaced := model
	ref := *replaced.Reference
	ref.Incarnation = new("replacement")
	replaced.Reference = &ref
	upsert(other, replaced)
	check(object, "")
	object.Reference = replaced.Reference
	check(object, "")
	check(replaced, "gold")
}

type serviceWindow struct {
	application.Window
	id uint
}

func (w *serviceWindow) ID() uint { return w.id }
func (w *serviceWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

// Watch answers every key it follows, null for the default, with a resource's
// parts, so a window can clear what it held; keys it cannot follow are skipped
// and reported, never failing the others.
func TestWatchAnswersDefaultsAndSkipsWhatItCannotFollow(t *testing.T) {
	h := newHarness(t)
	h.userRules(Rule{ID: "a", Target: target("pod"), Part: "container", When: []Selector{eq("name", StringScalar("a"))}, Style: Style{Icon: "web"}})
	service := NewResourceVisuals(h.engine, invocation.NewWindowRealm(nil), nil)
	pod := item{typ: "pod", id: "p", parts: []resourcev2.DerivedPart{{Category: "container", Name: "a"}, {Category: "container", Name: "b"}}}
	h.upsert(nil, pod)
	key := ResourceKeyPrefix + h.keyOf(pod)
	oversize := ResourceKeyPrefix + strings.Repeat("x", maxVisualKeySize)
	keys := []string{key, ResourceKeyPrefix + "missing", oversize, ""}
	for i := range maxKeysPerCall {
		keys = append(keys, fmt.Sprintf("%sextra-%d", ResourceKeyPrefix, i))
	}
	ctx := context.WithValue(context.Background(), application.WindowKey, &serviceWindow{id: 1})
	answer, err := service.Watch(ctx, keys)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(answer.Bindings)
	if err != nil {
		t.Fatal(err)
	}
	var bindings [][2]json.RawMessage
	if err = json.Unmarshal(encoded, &bindings); err != nil {
		t.Fatal(err)
	}
	answered := map[string]string{}
	for _, binding := range bindings {
		var name string
		if err = json.Unmarshal(binding[0], &name); err != nil {
			t.Fatal(err)
		}
		answered[name] = string(binding[1])
	}
	if answered[key] != "null" || answered[key+"#container/b"] != "null" || answered[ResourceKeyPrefix+"missing"] != "null" {
		t.Fatalf("default bindings were not answered as null: %v", answered)
	}
	if !strings.Contains(answered[key+"#container/a"], `"icon":"web"`) {
		t.Fatalf("the styled part was not answered: %q", answered[key+"#container/a"])
	}
	wantSkipped := append([]string{oversize, ""}, keys[maxKeysPerCall:]...)
	if !slices.Equal(answer.Skipped, wantSkipped) {
		t.Fatalf("skipped %d keys, want the oversize, the empty and the %d past the call's bound", len(answer.Skipped), len(keys)-maxKeysPerCall)
	}
	if _, ok := answered[keys[maxKeysPerCall]]; ok {
		t.Fatal("a key past the call's bound was answered")
	}
}
