package derived

import (
	"maps"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// These cases are the runtime resolver's (resourceVisuals/index.test.ts),
// restated for address-keyed entities, member links and type targets.

func matchesApp() []Selector { return []Selector{keyed("labels", "app", "dashboard")} }

func dashboardRule() Rule {
	return Rule{ID: "dashboard", Target: target("deployment"), When: matchesApp(),
		Style: Style{Icon: "gauge", Tone: ToneOrange, Identity: "dashboard"}}
}

func TestParityTypedSelectorsAndExactTargets(t *testing.T) {
	h := newHarness(t, dashboardRule())
	h.upsert(nil,
		item{typ: "deployment", id: "deployment", labels: map[string]string{"app": "dashboard"}},
		item{typ: "deployment", id: "typed", facts: map[string]resourcev2.FactValue{"mode": str("3")}},
		item{typ: "deployment", id: "empty-ready", labels: map[string]string{"ready": ""}},
		item{typ: "deployment", id: "no-ready", labels: map[string]string{}},
		item{typ: "deployment", id: "no-labels"},
		item{typ: "pod", id: "pod", labels: map[string]string{"app": "dashboard"}},
	)
	expectStyle(t, h.style("deployment", "deployment"), VisualStyle{Icon: "gauge", Tone: ToneOrange, Identity: "dashboard"})
	expectDefault(t, h.style("pod", "pod"))

	h.userRules(
		Rule{ID: "typed", Target: target("deployment"), When: []Selector{eq("mode", NumberScalar(3))}, Style: Style{Icon: "box"}},
		Rule{ID: "ready", Target: target("deployment"), When: []Selector{{Field: "labels", Key: "ready", Op: OpPresent}}, Style: Style{Identity: "ready"}},
	)
	expectDefault(t, h.style("deployment", "typed"))
	expectStyle(t, h.style("deployment", "empty-ready"), VisualStyle{Identity: "ready"})
	expectDefault(t, h.style("deployment", "no-ready"))
	expectDefault(t, h.style("deployment", "no-labels"))
}

func TestParityInternedStyleAndNoMatchingOnUnusedFactChurn(t *testing.T) {
	h := newHarness(t, dashboardRule())
	h.upsert(nil,
		item{typ: "deployment", id: "one", labels: map[string]string{"app": "dashboard", "debug": "old"}},
		item{typ: "deployment", id: "two", labels: map[string]string{"app": "dashboard"}},
	)
	one, two := h.style("deployment", "one"), h.style("deployment", "two")
	if one == nil || one != two {
		t.Fatalf("equal styles are not one interned value: %p %p", one, two)
	}
	h.sink.reset()
	pass := h.engine.pass
	h.upsert(nil, item{typ: "deployment", id: "one", labels: map[string]string{"app": "dashboard", "debug": "new"},
		facts: map[string]resourcev2.FactValue{"mode": str("new")}})
	if h.style("deployment", "one") != one || h.engine.pass != pass || len(h.sink.changes) != 0 {
		t.Fatalf("unused fact churn matched rules (%d passes) or notified (%d changes)", h.engine.pass-pass, len(h.sink.changes))
	}
	h.upsert(nil, item{typ: "deployment", id: "one", labels: map[string]string{"app": "other"}})
	expectDefault(t, h.style("deployment", "one"))
	if h.style("deployment", "two") != two {
		t.Fatal("an unrelated entity changed")
	}
	if got := h.sink.keyed(ResourceKeyPrefix + h.key("deployment", "one")); got != 1 {
		t.Fatalf("%d changes, want 1", got)
	}
}

func TestParityPropertiesResolveIndependentlyWithInheritanceAndTies(t *testing.T) {
	local := Rule{ID: "local", Target: target("pod"), When: []Selector{in("images", "quay.io/a/local", "registry.io/a/local")},
		Style: Style{Icon: "local", Tone: ToneRed, Identity: "local"}}
	h := newHarness(t, dashboardRule(), local)
	h.upsert(nil, item{typ: "pod", id: "pod", facts: map[string]resourcev2.FactValue{"images": resourcev2.StringsFact([]string{"registry.io/a/local"})},
		links: []resourcev2.DerivedLink{controller("deployment", "deployment", "")}, parts: []resourcev2.DerivedPart{{Category: "init", Name: "setup"}}})
	expectStyle(t, h.style("pod", "pod"), VisualStyle{Icon: "local", Tone: ToneRed, Identity: "local"})

	h.upsert(nil, item{typ: "deployment", id: "deployment", labels: map[string]string{"app": "dashboard"}})
	h.userRules(
		Rule{ID: "z", Target: target("deployment"), When: matchesApp(), Order: 1, Propagate: new(true), Style: Style{Icon: "other"}},
		Rule{ID: "a", Target: target("deployment"), When: matchesApp(), Order: 1, Propagate: new(true), Style: Style{Icon: "inherited", Tone: ToneBlue}},
		Rule{ID: "private", Target: target("deployment"), When: matchesApp(), Style: Style{Icon: "private"}},
		Rule{ID: "tone", Target: target("pod"), Style: Style{Tone: TonePurple}},
	)
	if got := h.style("deployment", "deployment"); got == nil || got.Icon != "private" {
		t.Fatalf("deployment icon %+v, want private", got)
	}
	expectStyle(t, h.style("pod", "pod"), VisualStyle{Icon: "inherited", Tone: TonePurple, Identity: "local"})
	expectDefault(t, h.engine.Visual(ResourceKeyPrefix+h.key("pod", "pod")+"#init/setup"))

	pod, deployment := h.entity("pod", "pod"), h.entity("deployment", "deployment")
	value := resolveEntity(pod.user, pod.pack, h.engine.releaseOf(pod), pod.parentInherited(), nil)
	if value.icon.rule.id != "user/a" || value.icon.origin != deployment {
		t.Fatalf("icon winner %s from %v, want user/a inherited from the deployment", value.icon.rule.id, value.icon.origin == deployment)
	}
	if value.toneFrom.rule.id != "user/tone" || value.toneFrom.origin != pod {
		t.Fatalf("tone winner %s, want user/tone on the pod", value.toneFrom.rule.id)
	}
	if value.identityFrom.rule.id != "fixture/components/local" || value.identityFrom.origin != pod {
		t.Fatalf("identity winner %s, want the pack rule on the pod", value.identityFrom.rule.id)
	}
	if handed := deployment.inherited.user; handed.icon.rule.id == "user/private" {
		t.Fatal("a rule without propagate was handed to children")
	}

	h.userRules()
	if got := h.style("pod", "pod"); got == nil || got.Icon != "local" {
		t.Fatalf("pod icon %+v after the user rules went, want local", got)
	}
}

func TestParityInheritedRuleOrderBeatsNearerController(t *testing.T) {
	h := newHarness(t)
	h.upsert(nil,
		item{typ: "deployment", id: "root", facts: map[string]resourcev2.FactValue{"mode": str("root")}},
		item{typ: "pod", id: "middle", facts: map[string]resourcev2.FactValue{"mode": str("middle")}, links: []resourcev2.DerivedLink{controller("deployment", "root", "")}},
		item{typ: "pod", id: "leaf", links: []resourcev2.DerivedLink{controller("pod", "middle", "")}},
	)
	h.userRules(
		Rule{ID: "z", Target: target("pod"), Order: 1, When: []Selector{eq("mode", StringScalar("middle"))}, Propagate: new(true), Style: Style{Tone: ToneRed}},
		Rule{ID: "a", Target: target("deployment"), Order: 1, When: []Selector{eq("mode", StringScalar("root"))}, Propagate: new(true), Style: Style{Tone: ToneBlue}},
	)
	if got := h.style("pod", "middle"); got == nil || got.Tone != ToneRed {
		t.Fatalf("middle %+v, want red", got)
	}
	if got := h.style("pod", "leaf"); got == nil || got.Tone != ToneBlue {
		t.Fatalf("leaf %+v, want blue", got)
	}
}

func TestParityReleaseMembershipDependentsAndLateParents(t *testing.T) {
	h := newHarness(t,
		Rule{ID: "root", Target: target("release"), When: []Selector{eq("chart", StringScalar("root"))}, Style: Style{Icon: "root"}},
		Rule{ID: "child-chart", Target: target("release"), When: []Selector{eq("chart", StringScalar("root/subchart"))}, Style: Style{Icon: "child-chart"}},
	)
	childKey := ResourceKeyPrefix + h.key("pod", "child")
	h.upsert(nil, item{typ: "pod", id: "child", links: []resourcev2.DerivedLink{controller("deployment", "one", "")}}, item{typ: "pod", id: "unrelated"})
	release := func(link map[string]resourcev2.FactValue) item {
		return item{typ: "release", id: "release", facts: map[string]resourcev2.FactValue{"chart": str("root")},
			links: []resourcev2.DerivedLink{member("deployment", "one", link)}}
	}
	h.upsert(nil, release(map[string]resourcev2.FactValue{"chart": str("root/subchart")}))
	h.upsert(nil, item{typ: "deployment", id: "one"})
	expectStyle(t, h.style("pod", "child"), VisualStyle{Icon: "child-chart", Identity: "root/subchart"})
	expectDefault(t, h.style("pod", "unrelated"))
	if got := h.sink.keyed(childKey); got != 1 {
		t.Fatalf("child notified %d times, want 1", got)
	}

	h.upsert(nil, release(nil)) // unknown provenance hides the release
	expectDefault(t, h.style("pod", "child"))
	if got := h.sink.keyed(childKey); got != 2 {
		t.Fatalf("child notified %d times, want 2", got)
	}

	h.upsert(nil, release(map[string]resourcev2.FactValue{"chart": str("root")}))
	expectStyle(t, h.style("pod", "child"), VisualStyle{Icon: "root", Identity: "root"})

	h.remove(nil, h.key("deployment", "one"))
	h.upsert(nil, item{typ: "deployment", id: "new-uid"})
	expectDefault(t, h.style("pod", "child"))
}

func TestParityControllerCyclesBreakAndRemovalRetracts(t *testing.T) {
	h := newHarness(t, dashboardRule())
	labels := map[string]string{"app": "dashboard"}
	h.upsert(nil,
		item{typ: "deployment", id: "a", labels: labels, links: []resourcev2.DerivedLink{controller("pod", "b", "")}},
		item{typ: "pod", id: "b", links: []resourcev2.DerivedLink{controller("deployment", "a", "")}},
		item{typ: "pod", id: "c", links: []resourcev2.DerivedLink{controller("pod", "b", "")}},
	)
	a := h.style("deployment", "a")
	expectStyle(t, a, VisualStyle{Icon: "gauge", Tone: ToneOrange, Identity: "dashboard"})
	expectDefault(t, h.style("pod", "b"))
	expectDefault(t, h.style("pod", "c"))

	h.upsert(nil, item{typ: "deployment", id: "a", labels: labels})
	if h.style("pod", "b") != a || h.style("pod", "c") != a {
		t.Fatal("breaking the cycle did not hand the controller's identity down")
	}

	keys := []string{h.key("deployment", "a"), h.key("pod", "b"), h.key("pod", "c")}
	h.sink.reset()
	h.detach(h.holder, keys...)
	if len(h.sink.changes) != 0 {
		t.Fatalf("a closed session retracted %d bindings", len(h.sink.changes))
	}
	if _, held := h.engine.Facts(keys[0]); held {
		t.Fatal("an entity no session holds stayed in the store")
	}

	h.upsert(nil, item{typ: "deployment", id: "a", labels: labels})
	h.sink.reset()
	h.remove(nil, keys[0])
	if len(h.sink.changes) != 1 || h.sink.changes[0].Style != nil {
		t.Fatalf("removal sent %+v, want one clear", h.sink.changes)
	}
}

func TestParityAssetsResolveOnlyWhenStored(t *testing.T) {
	h := newHarness(t, dashboardRule())
	h.upsert(nil, item{typ: "deployment", id: "workload", labels: map[string]string{"app": "dashboard"}})
	id := strings.Repeat("b", 64)
	personal := Rule{ID: "personal", Target: target("deployment"), When: matchesApp(), Style: Style{Asset: id}}
	h.userRules(personal)
	expectStyle(t, h.style("deployment", "workload"), VisualStyle{Icon: "gauge", Tone: ToneOrange, Identity: "dashboard"})

	h.assets.add(id)
	h.userRules(personal)
	expectStyle(t, h.style("deployment", "workload"),
		VisualStyle{Src: visualassets.URLPrefix + id + ".png", Mode: ModeImage, Tone: ToneOrange, Identity: "dashboard"})
}

func TestParityFactKindChangeDoesNotReactivateARule(t *testing.T) {
	h := newHarness(t)
	h.upsert(nil, item{typ: "deployment", id: "one", facts: map[string]resourcev2.FactValue{"mode": str("test")}})
	h.userRules(Rule{ID: "mode", Target: target("deployment"), When: []Selector{eq("mode", StringScalar("test"))}, Style: Style{Icon: "box"}})
	if got := h.style("deployment", "one"); got == nil || got.Icon != "box" {
		t.Fatalf("got %+v, want box", got)
	}
	h.packs(Pack{ID: "fixture/another", Plugin: fixtureProvider, Rules: []Rule{dashboardRule()}})
	if got := h.style("deployment", "one"); got == nil || got.Icon != "box" {
		t.Fatalf("a pack change lost the user rule: %+v", got)
	}
	h.upsert(nil, item{typ: "deployment", id: "one", facts: map[string]resourcev2.FactValue{"mode": resourcev2.BoolFact(true)}})
	expectDefault(t, h.style("deployment", "one"))
}

func TestParityLateControllersFromIndependentSessions(t *testing.T) {
	h := newHarness(t)
	other := h.engine.NewHolder("window")
	other.SetViews(1)
	h.userRules(Rule{ID: "operator-user", Target: target("custom"), When: []Selector{eq("kind", StringScalar("custom"))},
		Propagate: new(true), Style: Style{Tone: ToneTeal}})
	leafKey := ResourceKeyPrefix + h.key("pod", "leaf")
	kind := func(value string) map[string]resourcev2.FactValue {
		return map[string]resourcev2.FactValue{"kind": str(value)}
	}
	h.upsert(nil, item{typ: "pod", id: "leaf", facts: kind("pod"), links: []resourcev2.DerivedLink{controller("statefulset", "middle", "")}})
	h.upsert(nil, item{typ: "custom", id: "root", facts: kind("custom")})
	expectDefault(t, h.style("pod", "leaf"))

	h.upsert(other, item{typ: "statefulset", id: "middle", facts: kind("statefulset"), links: []resourcev2.DerivedLink{controller("custom", "root", "")}})
	expectStyle(t, h.style("pod", "leaf"), VisualStyle{Tone: ToneTeal})
	leaf := h.entity("pod", "leaf")
	value := resolveEntity(leaf.user, leaf.pack, nil, leaf.parentInherited(), nil)
	if value.toneFrom.rule.id != "user/operator-user" || value.toneFrom.origin != h.entity("custom", "root") {
		t.Fatal("the leaf's tone is not the root's inherited user rule")
	}
	if got := h.sink.keyed(leafKey); got != 1 {
		t.Fatalf("leaf notified %d times, want 1", got)
	}

	h.detach(other, h.key("statefulset", "middle"))
	expectDefault(t, h.style("pod", "leaf"))
	if got := h.sink.keyed(leafKey); got != 2 {
		t.Fatalf("leaf notified %d times, want 2", got)
	}
}

func TestParityReleaseArtworkOnlyForTheLinkedMember(t *testing.T) {
	h := newHarness(t)
	h.engine.Start()
	defer h.engine.Stop()
	icon := "https://raw.githubusercontent.com/org/charts/main/icon.png"
	h.upsert(nil, item{typ: "deployment", id: "selected"}, item{typ: "deployment", id: "sibling"})
	h.upsert(nil, item{typ: "release", id: "chart", facts: map[string]resourcev2.FactValue{"chart": str("root")},
		links: []resourcev2.DerivedLink{member("deployment", "selected", map[string]resourcev2.FactValue{"chart": str("child"), "chartIcon": str(icon)})}})
	expectStyle(t, h.style("deployment", "selected"), VisualStyle{Identity: "child"})
	expectDefault(t, h.style("deployment", "sibling"))

	art := visualassets.Asset{ID: strings.Repeat("c", 64), URL: visualassets.URLPrefix + strings.Repeat("c", 64) + ".png"}
	h.art.deliver(icon, art)
	h.settle()
	expectStyle(t, h.style("deployment", "selected"), VisualStyle{Src: art.URL, Mode: ModeImage, Identity: "child"})
	expectDefault(t, h.style("deployment", "sibling"))
}

func TestTypeTargetSpecificityBeatsOrder(t *testing.T) {
	h := newHarness(t,
		Rule{ID: "any", Target: target("*"), Style: Style{Tone: ToneNeutral}},
		Rule{ID: "group", Target: target("k8s:apps/*"), Order: -5, Style: Style{Tone: ToneGreen}},
		Rule{ID: "exact", Target: target("k8s:apps/deployments"), Order: 9, Style: Style{Tone: ToneBlue}},
	)
	h.upsert(nil,
		item{typ: "k8s:apps/deployments", id: "d"},
		item{typ: "k8s:apps/replicasets", id: "r"},
		item{typ: "k8s:apps.example.io/widgets", id: "w"},
		item{typ: "k8s:/pods", id: "p"},
	)
	for _, tc := range []struct {
		typ, id string
		tone    Tone
	}{{"k8s:apps/deployments", "d", ToneBlue}, {"k8s:apps/replicasets", "r", ToneGreen}, {"k8s:apps.example.io/widgets", "w", ToneNeutral}, {"k8s:/pods", "p", ToneNeutral}} {
		if got := h.style(tc.typ, tc.id); got == nil || got.Tone != tc.tone {
			t.Errorf("%s: %+v, want %s", tc.typ, got, tc.tone)
		}
	}
}

func TestTypeDefaultsSitBelowRulesAndBindOnlyAboveThem(t *testing.T) {
	h := newHarness(t)
	h.packs(Pack{ID: "fixture/kinds", Plugin: fixtureProvider,
		Assets: []PackAsset{{ID: "pod", File: "glyphs/pod.svg", Mode: ModeMask, Data: []byte("<svg/>")}},
		Types: []TypeStyle{
			{Target: target("pods"), Style: Style{Asset: "pod", Tone: ToneBlue}},
			{Target: target("*"), Style: Style{Icon: "box", Tone: ToneNeutral}},
		}})
	h.upsert(nil, item{typ: "pods", id: "plain"}, item{typ: "pods", id: "red", labels: map[string]string{"tone": "red"}}, item{typ: "other", id: "x"})
	h.userRules(Rule{ID: "red", Target: target("pods"), When: []Selector{keyed("labels", "tone", "red")}, Style: Style{Tone: ToneRed}})

	types := h.engine.TypeStyles()
	pods := types[TypeKeyPrefix+fixtureProvider+"/pods"]
	if pods == nil || pods.Src == "" || pods.Mode != ModeMask || pods.Tone != ToneBlue || pods.Icon != "" {
		t.Fatalf("pods type style %+v", pods)
	}
	if other := types[TypeKeyPrefix+fixtureProvider+"/other"]; other == nil || other.Icon != "box" || other.Tone != ToneNeutral {
		t.Fatalf("other type style %+v", other)
	}
	expectDefault(t, h.style("pods", "plain"))
	expectStyle(t, h.style("pods", "red"), VisualStyle{Src: pods.Src, Mode: ModeMask, Tone: ToneRed})
}

func TestPartsMatchTheirOwnFactsAndNeverInherit(t *testing.T) {
	h := newHarness(t,
		Rule{ID: "nginx", Target: target("*"), Part: "container", When: []Selector{in("image", "docker.io/library/nginx")}, Style: Style{Icon: "nginx"}},
		Rule{ID: "named", Target: target("pod"), Part: "initContainer", When: []Selector{eq("name", StringScalar("setup"))}, Style: Style{Tone: TonePink}},
		Rule{ID: "owner", Target: target("deployment"), Propagate: new(true), Style: Style{Icon: "owner", Identity: "owner"}},
	)
	image := map[string]resourcev2.FactValue{"image": str("docker.io/library/nginx")}
	h.upsert(nil, item{typ: "deployment", id: "d"}, item{typ: "pod", id: "p", links: []resourcev2.DerivedLink{controller("deployment", "d", "")},
		parts: []resourcev2.DerivedPart{{Category: "container", Name: "web", Facts: image}, {Category: "initContainer", Name: "setup", Facts: image}}})
	pod := item{typ: "pod", id: "p"}
	record := resourcev2.Record{Reference: *pod.reference(), Coverage: resourcev2.Coverage{Kind: "complete"}}
	visuals := h.engine.VisualsOf(h.keyOf(pod), resourcev2.AccessRoute{}, &record)
	if visuals == nil || visuals.Self == nil || visuals.Self.Icon != "owner" {
		t.Fatalf("pod visuals %+v", visuals)
	}
	if web := visuals.Parts["container/web"]; web == nil || web.Icon != "nginx" || web.Identity != "" {
		t.Fatalf("container part %+v, want the nginx rule only", web)
	}
	if setup := visuals.Parts["initContainer/setup"]; setup == nil || setup.Tone != TonePink || setup.Icon != "" {
		t.Fatalf("init part %+v, want the named rule only", setup)
	}
}

func TestPackRulesPropagateOnlyWithAnIdentity(t *testing.T) {
	h := newHarness(t,
		Rule{ID: "glyph", Target: target("deployment"), When: []Selector{eq("kind", StringScalar("plain"))}, Propagate: new(true), Style: Style{Icon: "plain"}},
		Rule{ID: "branded", Target: target("deployment"), When: []Selector{eq("kind", StringScalar("branded"))}, Style: Style{Icon: "brand", Identity: "brand"}},
	)
	kind := func(value string) map[string]resourcev2.FactValue {
		return map[string]resourcev2.FactValue{"kind": str(value)}
	}
	h.upsert(nil,
		item{typ: "deployment", id: "plain", facts: kind("plain")},
		item{typ: "deployment", id: "branded", facts: kind("branded")},
		item{typ: "pod", id: "of-plain", links: []resourcev2.DerivedLink{controller("deployment", "plain", "")}},
		item{typ: "pod", id: "of-branded", links: []resourcev2.DerivedLink{controller("deployment", "branded", "")}},
	)
	expectDefault(t, h.style("pod", "of-plain"))
	expectStyle(t, h.style("pod", "of-branded"), VisualStyle{Icon: "brand", Identity: "brand"})
}

func TestControllerUIDMustMatchTheParentIncarnation(t *testing.T) {
	h := newHarness(t, Rule{ID: "owner", Target: target("deployment"), Style: Style{Identity: "owner"}})
	h.upsert(nil, item{typ: "deployment", id: "d", uid: "new"}, item{typ: "pod", id: "p", links: []resourcev2.DerivedLink{controller("deployment", "d", "old")}})
	expectDefault(t, h.style("pod", "p"))
	h.upsert(nil, item{typ: "deployment", id: "d", uid: "old"})
	expectStyle(t, h.style("pod", "p"), VisualStyle{Identity: "owner"})
}

func TestRuleChangesRequeueOnlyMatchedEntities(t *testing.T) {
	h := newHarness(t)
	var items []item
	for i := range 50 {
		items = append(items, item{typ: "pod", id: "p" + string(rune('a'+i%26)) + string(rune('a'+i/26)), facts: map[string]resourcev2.FactValue{"app": str("other")}})
	}
	items = append(items, item{typ: "pod", id: "target", facts: map[string]resourcev2.FactValue{"app": str("web")}})
	h.upsert(nil, items...)
	pass := h.engine.pass
	h.userRules(Rule{ID: "web", Target: target("pod"), When: []Selector{eq("app", StringScalar("web"))}, Style: Style{Icon: "web"}})
	if got := h.engine.pass - pass; got != 1 {
		t.Fatalf("a rule change classified %d entities, want only the one it matches", got)
	}
	if got := h.style("pod", "target"); got == nil || got.Icon != "web" {
		t.Fatalf("target %+v", got)
	}
}

func TestStatusOnlyObservationAllocatesNothing(t *testing.T) {
	h := newHarness(t, dashboardRule())
	// The plugin stamps the link with the deployment's own authority; the route binds replicasets to another.
	h.links = boundAuthorities{"replicaset": "local:replicasets"}
	labels := map[string]string{"app": "dashboard", "pod-template-hash": "abc"}
	derived := &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"images": resourcev2.StringsFact([]string{"docker.io/library/nginx"})},
		Parts: []resourcev2.DerivedPart{{Category: "container", Name: "web", Facts: map[string]resourcev2.FactValue{"image": str("docker.io/library/nginx")}}},
		Links: []resourcev2.DerivedLink{controller("replicaset", "rs", "")}}
	h.upsert(nil, item{typ: "deployment", id: "d", labels: labels, facts: derived.Facts, parts: derived.Parts, links: derived.Links})
	held := h.entity("deployment", "d")
	if got := held.facts.Links()[0].Target.Authority; got != "local:replicasets" {
		t.Fatalf("the link kept authority %q", got)
	}
	ref := item{typ: "deployment", id: "d"}.reference()
	// A status update arrives as a new member: equal labels in a new map, an equal decoded Derived.
	nextLabels := maps.Clone(labels)
	nextDerived := &resourcev2.DerivedFacts{Facts: maps.Clone(derived.Facts), Parts: append([]resourcev2.DerivedPart{}, derived.Parts...),
		Links: append([]resourcev2.DerivedLink{}, derived.Links...)}
	allocs := testing.AllocsPerRun(200, func() {
		facts := held.facts
		if !facts.Same(nextDerived, h.links) {
			t.Fatal("equal facts compared unequal")
		}
		tx := h.holder.Begin()
		tx.Upsert(Observed{Key: held.key, Reference: ref, Complete: true,
			Name: "d", Labels: nextLabels, HasLabels: true, Facts: facts})
		tx.Commit()
	})
	if allocs != 0 {
		t.Fatalf("a status-only observation allocated %.1f times", allocs)
	}
}

func BenchmarkStatusOnlyObservation(b *testing.B) {
	t := &testing.T{}
	h := newHarness(t, dashboardRule())
	labels := map[string]string{"app": "dashboard"}
	h.upsert(nil, item{typ: "deployment", id: "d", labels: labels, facts: map[string]resourcev2.FactValue{"mode": str("x")}})
	held := h.entity("deployment", "d")
	ref := item{typ: "deployment", id: "d"}.reference()
	derived := &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"mode": str("x")}}
	next := maps.Clone(labels)
	b.ReportAllocs()
	for b.Loop() {
		facts := held.facts
		if !facts.Same(derived, nil) {
			b.Fatal("equal facts compared unequal")
		}
		tx := h.holder.Begin()
		tx.Upsert(Observed{Key: held.key, Reference: ref, Complete: true,
			Name: "d", Labels: next, HasLabels: true, Facts: facts})
		tx.Commit()
	}
}

func BenchmarkHeldRecordVisuals(b *testing.B) {
	h := newHarness(&testing.T{}, dashboardRule())
	o := h.observed(item{typ: "deployment", id: "dashboard", uid: "live", labels: map[string]string{"app": "dashboard"}}, nil)
	o.Route = resourcev2.AccessRoute{Connection: "local"}
	o.Representation = resourcev2.Representation{ID: "model", Revision: "r1"}
	initial := h.holder.Begin()
	initial.Upsert(o)
	initial.Commit()
	record := resourcev2.Record{
		Reference: *o.Reference, Representation: o.Representation, Coverage: resourcev2.Coverage{Kind: "complete"},
	}
	key := ResourceKeyPrefix + o.Key
	if h.engine.VisualsOf(o.Key, o.Route, &record) == nil {
		b.Fatal("the warm record must have visual bindings")
	}
	b.Run("AddressWatch", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = h.engine.Visual(key)
		}
	})
	b.Run("AdmittedRecord", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = h.engine.VisualsOf(o.Key, o.Route, &record)
		}
	})
	b.Run("AlternatingHolders", func(b *testing.B) {
		other := h.engine.NewHolder("other")
		alternate := o
		alternate.Representation.ID = "object"
		tx := other.Begin()
		tx.Upsert(alternate)
		tx.Commit()
		b.ReportAllocs()
		for b.Loop() {
			tx = h.holder.Begin()
			tx.Upsert(o)
			tx.Commit()
			tx = other.Begin()
			tx.Upsert(alternate)
			tx.Commit()
			_ = h.engine.VisualsOf(o.Key, o.Route, &record)
		}
	})
}
