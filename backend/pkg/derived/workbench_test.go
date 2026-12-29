package derived

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const (
	packID  = "fixture/components"
	noRules = `{"version":2,"revision":1,"rules":[]}`
	redWeb  = `{"id":"user/fixture/components/image/web","target":{"provider":"fixture","type":"*"},"when":[{"field":"primaryImage","op":"in","values":["web","web-oss"]}],"style":{"tone":"red"},"order":7}`
)

// webRules are one product as a pack writes it: the resource, and each part by a fact of another name.
func webRules() []visuals.Rule {
	style := visuals.Style{Asset: "web", Tone: visuals.ToneOrange, Identity: "web"}
	yes := true
	return []visuals.Rule{
		{ID: "image/web", Target: target("*"), When: []visuals.Selector{in("primaryImage", "web", "web-oss")}, Style: style, Propagate: &yes, Order: 7},
		{ID: "image/web/container", Target: target("*"), Part: "container", When: []visuals.Selector{in("image", "web", "web-oss")}, Style: style, Order: 7},
		{ID: "image/web/sidecar", Target: target("*"), Part: "sidecar", When: []visuals.Selector{in("image", "web", "web-oss")}, Style: style, Order: 7},
		{ID: "image/other/container", Target: target("*"), Part: "container", When: []visuals.Selector{in("image", "other")}, Style: visuals.Style{Icon: "box"}},
	}
}

func typeStyle(typ string, style visuals.Style) visuals.TypeStyle {
	return visuals.TypeStyle{Target: target(typ), Style: style}
}

func (h *harness) document(document string, overrides ...string) {
	h.t.Helper()
	rules, issues := ParseUserRules([]byte(document))
	changes, others := ParseOverrides([]byte(strings.Join(overrides, "")))
	if len(issues)+len(others) != 0 {
		h.t.Fatalf("issues %+v %+v", issues, others)
	}
	h.engine.SetUserRules(rules.With(changes), issues)
	h.settle()
}

func container(name, image string) resourcev2.DerivedPart {
	return resourcev2.DerivedPart{Category: "container", Name: name, Facts: map[string]resourcev2.FactValue{"image": str(image)}}
}

func (h *harness) webPack(types ...visuals.TypeStyle) {
	h.packs(visuals.Pack{ID: packID, Plugin: fixtureProvider, Rules: webRules(), Types: types, Assets: []visuals.PackAsset{
		{ID: "web", File: "web.png", Mode: visuals.ModeImage}, {ID: "pod", File: "pod.svgx", Mode: visuals.ModeMask}}})
}

func (h *harness) pack() CatalogPack {
	h.t.Helper()
	packs := h.engine.Catalog().Packs
	if len(packs) != 1 {
		h.t.Fatalf("%d packs", len(packs))
	}
	return packs[0]
}

func TestTheCatalogHoldsWhatAPackHolds(t *testing.T) {
	h := newHarness(t)
	h.webPack(typeStyle("pods", visuals.Style{Asset: "pod", Tone: visuals.ToneBlue}))
	pack := h.pack()
	first := pack.Rules[0]
	if first.Propagate == nil || !*first.Propagate || first.Order != 7 || first.Style.Identity != "web" || first.Asset == "" || first.Style.Src != "/_visuals/"+first.Asset+".png" {
		t.Fatalf("the rule lost something: %+v %+v", first, first.Style)
	}
	var groups []string
	for _, rule := range pack.Rules {
		groups = append(groups, rule.Group)
	}
	base := packID + "/image/web"
	if want := []string{base, base, base, packID + "/image/other"}; fmt.Sprint(groups) != fmt.Sprint(want) {
		t.Fatalf("groups %v, want %v", groups, want)
	}
	if len(pack.Types) != 1 || pack.Types[0].Target.Type != "pods" || pack.Types[0].Style.Mode != visuals.ModeMask {
		t.Fatalf("types %+v", pack.Types)
	}
}

func TestARuleForAPartThatSaysAnotherThingIsNotOfTheGroup(t *testing.T) {
	rules := webRules()
	rules[1].Style.Tone = visuals.ToneRed
	list := []*visuals.Rule{&rules[0], &rules[1], &rules[2]}
	if got := groupsOf(list); got[0] != "image/web" || got[1] != "image/web/container" || got[2] != "image/web" {
		t.Fatalf("groups %v", got)
	}
}

func TestEachRuleCountsWhatItMatches(t *testing.T) {
	h := newHarness(t)
	h.webPack(typeStyle("pods", visuals.Style{Asset: "pod"}), typeStyle("*", visuals.Style{Icon: "box"}))
	h.document(`{"version":2,"revision":1,"packs":{"disabled":[]},"rules":[
		{"id":"user/app","enabled":false,"target":{"provider":"fixture","type":"pods"},"part":"container","when":[{"field":"image","op":"eq","value":"other"}],"style":{"tone":"red"}},
		{"id":"user/conn","target":{"connection":{"plugin":"fixture"}},"when":[{"field":"name","op":"eq","value":"prod"}],"style":{"tone":"red"}}]}`)
	h.engine.SetConnections(fixtureProvider, []NamedInput{{ID: "c1", Name: "prod"}, {ID: "c2", Name: "dev"}})
	h.upsert(nil,
		item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}, parts: []resourcev2.DerivedPart{container("one", "web"), container("two", "web-oss")}},
		item{typ: "pods", id: "b", parts: []resourcev2.DerivedPart{container("one", "other"), container("two", "web")}},
		item{typ: "deployments", id: "c", facts: map[string]resourcev2.FactValue{"primaryImage": str("web-oss")}},
		item{typ: "deployments", id: "d"})
	check := func() {
		t.Helper()
		catalog := h.engine.Catalog()
		pack := catalog.Packs[0]
		// Two containers and the pod itself are one resource.
		if *pack.Rules[0].Matches != 3 || *pack.Rules[1].Matches != 3 || *pack.Rules[3].Matches != 1 {
			t.Fatalf("matches %+v", pack.Rules)
		}
		if *pack.Types[0].Matches != 2 || *pack.Types[1].Matches != 2 {
			t.Fatalf("a type style counts the resources no other names more closely: %+v", pack.Types)
		}
		if *catalog.UserMatches["user/app"] != 1 || *catalog.UserMatches["user/conn"] != 1 {
			t.Fatalf("user matches %v", catalog.UserMatches)
		}
	}
	check()
	h.engine.mu.Lock()
	h.engine.disabled = []string{packID}
	h.engine.recompilePacks()
	h.engine.unlockAndWake()
	check()
}

// The count holds no lock while it tests, so a store that changes meanwhile is neither raced nor kept waiting.
func TestTheCatalogIsReadWhileTheStoreChanges(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	var changes sync.WaitGroup
	changes.Go(func() {
		for i := range 200 {
			h.upsert(nil, item{typ: "pods", id: strconv.Itoa(i % 50), labels: map[string]string{"n": strconv.Itoa(i)}, parts: []resourcev2.DerivedPart{container("one", "web")}})
		}
	})
	for range 20 {
		h.engine.Catalog()
	}
	changes.Wait()
	if got := *h.pack().Rules[0].Matches; got != 50 {
		t.Fatalf("%d matches", got)
	}
}

func TestAnOverrideKeepsWhatItDoesNotChange(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil, item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}, parts: []resourcev2.DerivedPart{container("one", "web")}})
	src := h.style("pods", "a").Src
	h.document(`{"version":2,"revision":1,"rules":[
		{"id":"user/fixture/components/image/web","target":{"provider":"fixture","type":"*"},"when":[{"field":"primaryImage","op":"in","values":["web","web-oss"]}],"style":{"tone":"red"},"propagate":true,"order":7},
		{"id":"user/fixture/components/image/web/container","target":{"provider":"fixture","type":"*"},"part":"container","when":[{"field":"image","op":"in","values":["web","web-oss"]}],"style":{"tone":"red"},"order":7}]}`)
	want := VisualStyle{Src: src, Mode: visuals.ModeImage, Tone: visuals.ToneRed, Identity: "web"}
	expectStyle(t, h.style("pods", "a"), want)
	expectStyle(t, h.entity("pods", "a").parts[0].style, want)
}

func TestAPreviewIsOfAllItsRulesAndSaysWhereAMatchIs(t *testing.T) {
	h := newHarness(t)
	h.webPack(typeStyle("pods", visuals.Style{Icon: "box"}))
	h.holder.On("fixture", "c1")
	h.engine.ObserveCatalog("fixture", "c1", resourcev2.Catalog{Provider: fixtureProvider, Types: []resourcev2.ResourceType{{Type: "pods", DisplayName: "Pod"}}})
	h.upsert(nil,
		item{typ: "pods", id: "a", ns: "shop", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}, parts: []resourcev2.DerivedPart{container("one", "web")}},
		item{typ: "pods", id: "b", ns: "shop", parts: []resourcev2.DerivedPart{container("one", "web")}},
		item{typ: "pods", id: "c", ns: "shop"})
	rules := webRules()[:2]
	for i := range rules {
		rules[i].ID, rules[i].Style = "user/"+rules[i].ID, visuals.Style{Icon: "star"}
	}
	got := h.engine.Preview(PreviewDraft{Rules: rules})
	if got.Matches != 2 || len(got.Items) != 2 || len(got.Issues) != 0 {
		t.Fatalf("preview %+v", got)
	}
	for i, name := range []string{"a", "b"} {
		match := got.Items[i]
		if match.Name != name || match.Kind != "Pod" || match.Plugin != "fixture" || match.Connection != "c1" || match.Key != "res:"+h.key("pods", name, "shop") {
			t.Fatalf("match %+v", match)
		}
		if match.Now.Src == "" || match.Next.Icon != "star" || match.Next.Src != "" || match.Next.Identity != "web" {
			t.Fatalf("now %+v, next %+v", match.Now, match.Next)
		}
	}
}

func TestTheStyleOfATypeStandsBelowEveryRule(t *testing.T) {
	h := newHarness(t)
	h.webPack(typeStyle("pods", visuals.Style{Asset: "pod", Tone: visuals.ToneBlue}), typeStyle("*", visuals.Style{Icon: "box", Tone: visuals.ToneBlue}))
	h.upsert(nil, item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}}, item{typ: "pods", id: "b"}, item{typ: "jobs", id: "c"})
	src := h.engine.TypeStyles()["type:fixture/pods"].Src

	draft := PreviewDraft{Types: []TypeRule{{Target: TypeTarget{Provider: "fixture", Type: "pods"}, Style: visuals.Style{Tone: visuals.ToneRed}}}}
	got := h.engine.Preview(draft)
	if got.Matches != 2 || got.Items[0].Next.Identity != "web" || got.Items[1].Now.Tone != visuals.ToneBlue || got.Items[1].Next.Tone != visuals.ToneRed || got.Items[1].Next.Src != src {
		t.Fatalf("preview %+v", got.Items)
	}

	h.document(noRules, `{"version":1,"types":[{"target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}},{"target":{"provider":"fixture","type":"*"},"style":{"tone":"teal"}}]}`)
	expectStyle(t, h.engine.TypeStyles()["type:fixture/pods"], VisualStyle{Src: src, Mode: visuals.ModeMask, Tone: visuals.ToneRed})
	expectStyle(t, h.engine.TypeStyles()["type:fixture/jobs"], VisualStyle{Icon: "box", Tone: visuals.ToneTeal})
	if got := h.style("pods", "a"); got.Identity != "web" {
		t.Fatalf("a rule of a pack goes before the style of a type: %+v", got)
	}
	h.document(`{"version":2,"revision":2,"rules":[]}`)
	expectStyle(t, h.engine.TypeStyles()["type:fixture/pods"], VisualStyle{Src: src, Mode: visuals.ModeMask, Tone: visuals.ToneBlue})
}

func TestAnInvalidOverrideIsSkippedByItself(t *testing.T) {
	overrides, issues := ParseOverrides([]byte(`{"version":1,"types":[
		{"target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}},
		{"target":{"provider":"fixture","type":"pods"},"style":{"tone":"blue"}},
		{"target":{"provider":"fixture","type":"jobs"},"style":{}}],
		"packs":[{"rule":"fixture/a","off":true},{"rule":"fixture/a","own":true},{"rule":"fixture/b"},{"rule":"fixture/c","own":true,"enabled":false}]}`))
	var at []int
	for _, issue := range issues {
		at = append(at, issue.Rule)
	}
	if len(overrides.types) != 1 || len(overrides.packs) != 2 || !overrides.packs[0].Off || fmt.Sprint(at) != "[1 2 4 5]" {
		t.Fatalf("overrides %+v, issues %+v", overrides, issues)
	}
	for _, document := range []string{`{"version":2}`, `[]`, `{"version":1,"later":1}`} {
		if _, broken := ParseOverrides([]byte(document)); len(broken) != 1 || broken[0].Rule != -1 {
			t.Fatalf("%s: %+v", document, broken)
		}
	}
}

func TestAPackRuleThatIsOffStylesNothingAndComesBack(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil, item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}, parts: []resourcev2.DerivedPart{container("one", "web")}})
	drawn := *h.style("pods", "a")
	h.document(noRules, `{"version":1,"packs":[{"rule":"fixture/components/image/web/container","off":true}]}`)
	expectStyle(t, h.style("pods", "a"), drawn)
	if part := h.entity("pods", "a").parts[0]; part.style != nil {
		t.Fatalf("the part still draws %+v", part.style)
	}
	// What it matches is still counted.
	if got := *h.pack().Rules[1].Matches; got != 1 {
		t.Fatalf("%d matches", got)
	}
	h.document(noRules, `{"version":1,"packs":[{"rule":"fixture/components/image/web/container","off":true,"enabled":false}]}`)
	expectStyle(t, h.entity("pods", "a").parts[0].style, drawn)
}

func TestAPackRuleThatIsItsOwnHandsNothingDown(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil, item{typ: "deployments", id: "d", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}})
	handed := func() bool {
		user, pack, _ := h.entity("deployments", "d").inherited.parts()
		return !user.empty() || !pack.empty()
	}
	h.document(`{"version":2,"revision":1,"rules":[` + redWeb + `]}`)
	if !handed() {
		t.Fatal("the pack's rule hands its visual down unless it is changed")
	}
	h.document(`{"version":2,"revision":2,"rules":[`+redWeb+`]}`, `{"version":1,"packs":[{"rule":"fixture/components/image/web","own":true}]}`)
	if handed() {
		t.Fatal("something is still handed down")
	}
	if got := h.style("deployments", "d"); got.Tone != visuals.ToneRed || got.Src == "" {
		t.Fatalf("the resource itself keeps both: %+v", got)
	}
}

func TestSomeRulesOfAGroupCanBeCounted(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil,
		item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}, parts: []resourcev2.DerivedPart{container("one", "web")}},
		item{typ: "pods", id: "b", parts: []resourcev2.DerivedPart{container("one", "web")}},
		item{typ: "pods", id: "c", parts: []resourcev2.DerivedPart{container("one", "web")}})
	rules := h.pack().Rules
	if got := fmt.Sprint(rules[0].Hits, rules[1].Hits); got != "[{2 2} {3 1}] []" {
		t.Fatalf("hits %s", got)
	}
}

func TestNothingReadIsNotNone(t *testing.T) {
	h := newHarness(t)
	h.webPack(typeStyle("pods", visuals.Style{Icon: "box"}), typeStyle("jobs", visuals.Style{Icon: "box"}))
	jobs := PreviewDraft{Types: []TypeRule{{Target: TypeTarget{Provider: "fixture", Type: "jobs"}, Style: visuals.Style{Tone: visuals.ToneRed}}}}
	if pack := h.pack(); pack.Rules[0].Matches != nil || pack.Types[0].Matches != nil || h.engine.Preview(jobs).Read {
		t.Fatalf("a store that read nothing counts: %+v", pack)
	}
	h.holder.Read("fixture", "jobs")
	h.upsert(nil, item{typ: "pods", id: "a"})
	pack := h.pack()
	if *pack.Rules[0].Matches != 0 || *pack.Types[0].Matches != 1 || *pack.Types[1].Matches != 0 || !h.engine.Preview(jobs).Read {
		t.Fatalf("counts %+v %+v", pack.Rules, pack.Types)
	}
	h.holder.Unread()
	if pack = h.pack(); pack.Types[1].Matches != nil {
		t.Fatal("a session that reads no more still speaks for its type")
	}
}

func TestAPreviewHasThePacksRulesAsTheDraftHasThem(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil,
		item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}},
		item{typ: "pods", id: "b", parts: []resourcev2.DerivedPart{container("one", "web")}})
	h.document(`{"version":2,"revision":1,"rules":[` + redWeb + `]}`)
	whole := []PackChange{{Rule: packID + "/image/web"}, {Rule: packID + "/image/web/container"}}
	red := "user/" + packID + "/image/web"

	got := h.engine.Preview(PreviewDraft{Packs: whole, Drops: []string{red}})
	if got.Matches != 2 || got.Items[0].Now.Tone != visuals.ToneRed || got.Items[0].Next.Tone != visuals.ToneOrange || got.Items[1].Next.Tone != visuals.ToneOrange {
		t.Fatalf("as the pack has it: %+v", got.Items)
	}
	whole[0].Off = true
	if got = h.engine.Preview(PreviewDraft{Packs: whole, Drops: []string{red}}); got.Matches != 1 || got.Items[0].Name != "b" {
		t.Fatalf("a rule that is off matches nothing: %+v", got.Items)
	}
	var rule visuals.Rule
	if err := json.Unmarshal([]byte(redWeb), &rule); err != nil {
		t.Fatal(err)
	}
	if got = h.engine.Preview(PreviewDraft{Rules: []visuals.Rule{rule}, Packs: whole}); got.Matches != 2 || got.Items[0].Next.Src != "" || got.Items[0].Next.Tone != visuals.ToneRed {
		t.Fatalf("in place of the pack's: %+v", got.Items)
	}
}

// The person's rules that parts share are one group whatever their orders and not when one says another thing.
func TestTheRulesOfOneEntryAreCountedAsOne(t *testing.T) {
	h := newHarness(t)
	h.upsert(nil, item{typ: "pods", id: "a", parts: []resourcev2.DerivedPart{container("one", "web")}})
	rule := func(id, rest string) string {
		return `{"id":"` + id + `","target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}` + rest + `}`
	}
	h.document(`{"version":2,"revision":1,"rules":[` + rule("user/a", `,"label":"A","order":0`) + `,` + rule("user/a/container", `,"label":"A","part":"container","order":1`) + `,` +
		rule("user/b", `,"label":"B"`) + `,` + rule("user/b/container", `,"label":"Other","part":"container"`) + `]}`)
	got := h.engine.Catalog().UserMatches
	if len(got) != 3 || *got["user/a"] != 1 || got["user/b"] == nil || got["user/b/container"] == nil {
		t.Fatalf("matches %v", got)
	}
}

// A rule of the person's that names the image of a pack draws it as the pack does, whichever is known first.
func TestAPacksMaskIsAMaskInARuleOfThePersons(t *testing.T) {
	h := newHarness(t)
	asset, err := h.assets.Put(context.Background(), "pod.svgx", nil, visualassets.Side)
	if err != nil {
		t.Fatal(err)
	}
	h.userRules(visuals.Rule{ID: "mine", Target: target("pods"), Style: visuals.Style{Asset: asset.ID, Tone: visuals.ToneRed}})
	h.upsert(nil, item{typ: "pods", id: "a"})
	h.packs(visuals.Pack{ID: packID, Plugin: fixtureProvider, Assets: []visuals.PackAsset{{ID: "pod", File: "pod.svgx", Mode: visuals.ModeMask}}})
	if got := h.style("pods", "a"); got.Mode != visuals.ModeMask {
		t.Fatalf("drawn as %+v", got)
	}
}

// BenchmarkCatalog is one read of the catalog over 50,000 resources with two parts each and 800 pack rules.
func BenchmarkCatalog(b *testing.B) {
	t := new(testing.T)
	h := newHarness(t)
	var rules []visuals.Rule
	for i := range 200 {
		image := fmt.Sprintf("registry.example/product-%d", i)
		for _, part := range []string{"", "container", "initContainer", "ephemeralContainer"} {
			rule := visuals.Rule{ID: fmt.Sprintf("image/product-%d", i), Target: target("*"), When: []visuals.Selector{in("primaryImage", image)}, Style: visuals.Style{Icon: "box", Identity: "product"}}
			if part != "" {
				rule.ID, rule.Part, rule.When = rule.ID+"/"+part, part, []visuals.Selector{in("image", image)}
			}
			rules = append(rules, rule)
		}
	}
	h.packs(visuals.Pack{ID: packID, Plugin: fixtureProvider, Rules: rules})
	for i := range 50_000 {
		image := fmt.Sprintf("registry.example/product-%d", i%400)
		h.upsert(nil, item{typ: []string{"pods", "replicasets", "deployments", "configmaps"}[i%4], id: strconv.Itoa(i), ns: "default", facts: map[string]resourcev2.FactValue{"primaryImage": str(image)},
			parts: []resourcev2.DerivedPart{container("app", image), container("proxy", "registry.example/mesh")}})
	}
	b.ReportAllocs()
	for b.Loop() {
		h.engine.Catalog()
	}
}

// A release that knows only the rules can delete a rule, or turn it off, and leaves the change that was made for it.
func TestAChangeOfAPackIsInForceOnlyWithTheRuleItWasMadeFor(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil, item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}})
	drawn := *h.style("pods", "a")
	const changes = `{"version":1,"packs":[{"rule":"fixture/components/image/web","off":true,"by":"user/mine"}]}`
	rule := func(more string) string {
		return `{"version":2,"revision":1,"rules":[{"id":"user/mine","target":{"provider":"fixture","type":"pods"},"when":[{"field":"primaryImage","op":"eq","value":"web"}],"style":{"icon":"star"}` + more + `}]}`
	}
	h.document(rule(""), changes)
	expectStyle(t, h.style("pods", "a"), VisualStyle{Icon: "star"})
	h.document(rule(`,"enabled":false`), changes)
	expectStyle(t, h.style("pods", "a"), drawn)
	h.document(rule(""), changes)
	expectStyle(t, h.style("pods", "a"), VisualStyle{Icon: "star"})
	h.document(noRules, changes)
	expectStyle(t, h.style("pods", "a"), drawn)
}

func TestTheCatalogTellsWhatIsWrongWithTheOverrides(t *testing.T) {
	h := newHarness(t)
	h.engine.ApplySettings(noRules, `{"version":1,"packs":[{"rule":"fixture/a"}]}`, false)
	if got := h.engine.Catalog(); len(got.OverrideIssues) != 1 || got.OverrideIssues[0].Rule != 0 || got.OverrideIssues[0].ID != "fixture/a" || len(got.UserIssues) != 0 {
		t.Fatalf("issues %+v, of rules %+v", got.OverrideIssues, got.UserIssues)
	}
	h.engine.ApplySettings(noRules, `{`, false)
	if got := h.engine.Catalog().OverrideIssues; len(got) != 1 || got[0].Rule != -1 {
		t.Fatalf("issues %+v", got)
	}
}

// What the engine refuses draws nothing, so the change that was made for it does nothing either.
func TestAChangeForARuleThatIsRefusedLeavesThePackToDraw(t *testing.T) {
	h := newHarness(t)
	h.webPack()
	h.upsert(nil, item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"primaryImage": str("web")}})
	drawn := *h.style("pods", "a")
	h.engine.ApplySettings(`{"version":2,"revision":1,"rules":[{"id":"user/mine","target":{"provider":"fixture","type":"pods"},"style":{"tone":"no such"}}]}`,
		`{"version":1,"packs":[{"rule":"fixture/components/image/web","off":true,"by":"user/mine"}]}`, false)
	h.settle()
	expectStyle(t, h.style("pods", "a"), drawn)

	// One of more rules than a target takes is valid, and draws nothing.
	rules := make([]string, 0, maxBroadRules+1)
	for i := range maxBroadRules + 1 {
		rules = append(rules, fmt.Sprintf(`{"id":"user/%d","target":{"provider":"fixture","type":"pods"},"when":[{"field":"no","op":"present"}],"style":{"icon":"star"}}`, i))
	}
	h.engine.ApplySettings(`{"version":2,"revision":2,"rules":[`+strings.Join(rules, ",")+`]}`,
		fmt.Sprintf(`{"version":1,"packs":[{"rule":"fixture/components/image/web","off":true,"by":"user/%d"}]}`, maxBroadRules), false)
	h.settle()
	if len(h.engine.Catalog().UserIssues) != 1 {
		t.Fatalf("issues %+v", h.engine.Catalog().UserIssues)
	}
	expectStyle(t, h.style("pods", "a"), drawn)
}

func TestAnEntryThatDoesNotDecodeIsToldInWordsForAPerson(t *testing.T) {
	_, issues := ParseOverrides([]byte(`{"version":1,"types":[{"target":7}],"packs":[{"rule":7}]}`))
	for _, issue := range issues {
		if issue.Message != "This entry cannot be read." {
			t.Fatalf("issue %+v", issue)
		}
	}
	if len(issues) != 2 {
		t.Fatalf("issues %+v", issues)
	}
}

// The pictures that a document of the person's names stay while it cannot be read: it is kept, and can be repaired.
// The same holds for each of the two documents.
func TestPicturesStayWhileTheirDocumentCannotBeRead(t *testing.T) {
	picture := func(letter string) string { return strings.Repeat(letter, 64) }
	typed := func(letter string) string {
		return `{"version":1,"types":[{"target":{"provider":"fixture","type":"pods"},"style":{"asset":"` + picture(letter) + `"}}]}`
	}
	ruled := func(letter string) string {
		return `{"version":2,"revision":1,"rules":[{"id":"user/a","target":{"provider":"fixture","type":"pods"},"style":{"asset":"` + picture(letter) + `"}}]}`
	}
	const noTypes = `{"version":1}`
	kept := func(h *harness) string {
		h.assets.mu.Lock()
		defer h.assets.mu.Unlock()
		ids, told := h.assets.retained[visualassets.UserRoot]
		if !told {
			return "not told"
		}
		letters := make([]byte, 0, len(ids))
		for _, id := range slices.Sorted(slices.Values(ids)) {
			letters = append(letters, id[0])
		}
		return string(letters)
	}
	for _, document := range []struct {
		name   string
		broken []string
		empty  string
		names  func(letter string) string
		// apply applies the document beside another one, that names the picture f or none.
		apply func(h *harness, text string, beside bool)
		// refused has two entries that are left out, which name d and e.
		refused string
	}{
		{
			name: "rules", broken: []string{`{"version":2,"rules":[{"id`, `{"version":3,"rules":[]}`, `{"version":2,"rules":{}}`}, empty: noRules, names: ruled,
			apply: func(h *harness, text string, beside bool) {
				other := noTypes
				if beside {
					other = typed("f")
				}
				h.engine.ApplySettings(text, other, false)
			},
			refused: `{"version":2,"revision":1,"rules":[{"id":"no prefix","target":7,"style":{"asset":"` + picture("d") + `"}},` +
				`{"id":"user/b","target":{"provider":"fixture","type":"pods"},"style":{"asset":"` + picture("e") + `","tone":"no such"}}]}`,
		},
		{
			name: "overrides", broken: []string{`{"version":1,"types":[{"tar`, `{"version":2}`}, empty: noTypes, names: typed,
			apply: func(h *harness, text string, beside bool) {
				other := noRules
				if beside {
					other = ruled("f")
				}
				h.engine.ApplySettings(other, text, false)
			},
			refused: `{"version":1,"types":[{"target":7,"style":{"asset":"` + picture("d") + `"}},` +
				`{"target":{"provider":"fixture","type":"pods"},"style":{"asset":"` + picture("e") + `","tone":"no such"}}]}`,
		},
	} {
		t.Run(document.name, func(t *testing.T) {
			h := newHarness(t)
			expect := func(text string, beside bool, want string) {
				t.Helper()
				document.apply(h, text, beside)
				if got := kept(h); got != want {
					t.Fatalf("%q: kept %q, want %q", text, got, want)
				}
			}
			for _, broken := range document.broken {
				// Damaged while it runs, also under a change of the other document, then repaired, then replaced.
				h = newHarness(t)
				expect(document.names("a"), false, "a")
				expect(broken, false, "a")
				expect(broken, true, "af")
				expect(broken+" ", false, "a")
				expect(document.names("a"), false, "a")
				expect(broken, false, "a")
				expect(document.names("b"), false, "b")
				expect(document.empty, false, "")

				// Damaged from the start: nobody knows what it names, so the store is not told, and collects nothing.
				h = newHarness(t)
				expect(broken, false, "not told")
				expect(broken, true, "not told")
				expect(document.names("a"), true, "af")
				h = newHarness(t)
				expect(broken, false, "not told")
				expect(document.empty, false, "")
			}
			// An entry that is left out stays in the document, and what it names is read from it.
			h = newHarness(t)
			expect(document.refused, false, "de")
		})
	}
}

// Settings that could not be read are known only as their defaults, so the engine is told.
func TestNoPictureIsLetGoWhileTheSettingsAreUnread(t *testing.T) {
	h := newHarness(t)
	told := func() bool {
		h.assets.mu.Lock()
		defer h.assets.mu.Unlock()
		_, ok := h.assets.retained[visualassets.UserRoot]
		return ok
	}
	h.engine.SettingsUnread(true)
	h.engine.ApplySettings(noRules, "", false)
	if told() {
		t.Fatal("the store was told what the defaults name")
	}
	h.engine.SettingsUnread(false) // the person saved what the default says
	h.engine.ApplySettings(noRules, "", false)
	if !told() {
		t.Fatal("the store still waits after the settings are known")
	}
}
