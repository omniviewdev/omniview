package derived

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const logoURL = "https://icons.dev/redis.svg"

func logoAsset(letter string) visualassets.Asset {
	id := strings.Repeat(letter, 64)
	return visualassets.Asset{ID: id, URL: visualassets.URLPrefix + id + ".png"}
}

func chartFacts(name, icon string) map[string]resourcev2.FactValue {
	return map[string]resourcev2.FactValue{"chart": str(name), "chartIcon": str(icon)}
}

// started is a harness whose engine follows the artwork that arrives.
func started(t *testing.T, packRules ...visuals.Rule) *harness {
	t.Helper()
	h := newHarness(t, packRules...)
	h.engine.Start()
	t.Cleanup(h.engine.Stop)
	return h
}

func TestReleaseShowsTheLogoOfItsChart(t *testing.T) {
	h := started(t)
	h.upsert(nil, item{typ: "release", id: "cache", facts: chartFacts("redis", logoURL)})
	expectDefault(t, h.style("release", "cache"))

	first, second := logoAsset("a"), logoAsset("b")
	h.art.deliver(logoURL, first)
	h.settle()
	expectStyle(t, h.style("release", "cache"), VisualStyle{Src: first.URL, Mode: visuals.ModeImage})

	// An upgrade can bring another logo, although no rule reads its address.
	h.art.deliver("https://icons.dev/valkey.svg", second)
	h.upsert(nil, item{typ: "release", id: "cache", facts: chartFacts("redis", "https://icons.dev/valkey.svg")})
	expectStyle(t, h.style("release", "cache"), VisualStyle{Src: second.URL, Mode: visuals.ModeImage})
	h.upsert(nil, item{typ: "release", id: "cache", facts: map[string]resourcev2.FactValue{"chart": str("redis")}})
	expectDefault(t, h.style("release", "cache"))
}

// The one order: the person's rule, a pack's rule, the chart's own logo, a pack's product icon for the name, the generic one.
func TestWhichIconAChartShows(t *testing.T) {
	proven := visuals.Rule{ID: "proven", Target: target("release"), When: []visuals.Selector{eq("chart", visuals.StringScalar("redis")), in("chartSources", "https://github.com/redis/redis")}, Style: visuals.Style{Icon: "verified"}}
	named := visuals.Rule{ID: "named", Target: target("release"), When: []visuals.Selector{eq("chart", visuals.StringScalar("redis"))}, Style: visuals.Style{Icon: "product"}, Order: 1}
	own := visuals.Rule{ID: "own", Target: target("release"), When: []visuals.Selector{eq("chart", visuals.StringScalar("redis"))}, Style: visuals.Style{Icon: "mine"}}
	art := logoAsset("a")
	logo := VisualStyle{Src: art.URL, Mode: visuals.ModeImage}
	fromSource := chartFacts("redis", logoURL)
	fromSource["chartSources"] = resourcev2.StringsFact([]string{"https://github.com/redis/redis"})
	for name, test := range map[string]struct {
		facts   map[string]resourcev2.FactValue
		user    []visuals.Rule
		arrived bool
		want    VisualStyle
	}{
		"the person's rule":               {fromSource, []visuals.Rule{own}, true, VisualStyle{Icon: "mine"}},
		"a pack's rule":                   {fromSource, nil, true, VisualStyle{Icon: "verified"}},
		"the chart's own":                 {chartFacts("redis", logoURL), nil, true, logo},
		"the product until the logo came": {chartFacts("redis", logoURL), nil, false, VisualStyle{Icon: "product"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := started(t, proven, named)
			if test.user != nil {
				h.userRules(test.user...)
			}
			// A chart in a catalog and a release of it look the same, and so does what the release made.
			h.upsert(nil, item{typ: "deployment", id: "pods"}, item{typ: "release", id: "cache", facts: test.facts,
				links: []resourcev2.DerivedLink{member("deployment", "pods", test.facts)}})
			key := likeKey(t, "release", test.facts)
			h.engine.Pin([]string{key})
			if test.arrived {
				h.art.deliver(logoURL, art)
				h.settle()
			}
			expectStyle(t, h.style("release", "cache"), test.want)
			expectStyle(t, h.engine.Visual(key), test.want)
			made := test.want
			made.Identity = "redis"
			expectStyle(t, h.style("deployment", "pods"), made)
		})
	}
}

func TestNothingIsAskedForWhatIsNotShown(t *testing.T) {
	h := started(t, visuals.Rule{ID: "proven", Target: target("release"), When: []visuals.Selector{{Field: "chartSources", Op: visuals.OpPresent}}, Style: visuals.Style{Icon: "verified"}})
	facts := chartFacts("redis", logoURL)
	facts["chartSources"] = resourcev2.StringsFact([]string{"https://github.com/redis/redis"})
	h.upsert(nil, item{typ: "deployment", id: "pods"}, item{typ: "release", id: "cache", facts: facts, links: []resourcev2.DerivedLink{member("deployment", "pods", facts)}})
	h.engine.Pin([]string{likeKey(t, "release", facts)})
	h.settle()
	if h.art.asked != 0 {
		t.Fatalf("asked for %d logos that no one sees", h.art.asked)
	}
}

// Nor for the person's own icon, and nor for the preview of a rule that would show a logo.
func TestNothingIsAskedForByARuleOfThePersonOrItsPreview(t *testing.T) {
	h := started(t)
	mine := visuals.Rule{ID: "user/mine", Target: target("release"), Style: visuals.Style{Icon: "mine"}}
	h.userRules(mine)
	facts := chartFacts("redis", logoURL)
	h.upsert(nil, item{typ: "deployment", id: "pods"}, item{typ: "release", id: "cache", facts: facts, links: []resourcev2.DerivedLink{member("deployment", "pods", facts)}})
	h.settle()
	h.engine.Preview(PreviewDraft{Rules: []visuals.Rule{{ID: "user/mine", Target: target("release"), Style: visuals.Style{Tone: "red"}}}})
	if h.art.asked != 0 {
		t.Fatalf("asked for %d logos", h.art.asked)
	}
}

// A long scroll through a catalog leaves places for the logos of releases, and asks for nothing that is gone.
func TestAScrollThroughACatalogLeavesPlacesForReleases(t *testing.T) {
	store, err := visualassets.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var mu sync.Mutex
	asked := map[string]int{}
	client := &http.Client{Transport: answerWith(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		asked[r.URL.Host]++
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: r}, nil
	})}
	remote, err := visualassets.NewRemote(visualassets.RemoteOptions{Store: store, Dir: t.TempDir(), Enabled: func() bool { return true }, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	h := started(t)
	h.packs(visuals.Pack{ID: "fixture/kinds", Plugin: fixtureProvider, Types: []visuals.TypeStyle{{Target: target("release"), Style: visuals.Style{Icon: "box"}}}})
	h.engine.opts.Artwork = remote
	const page = 40
	for from := 0; from < 20000; from += page {
		keys := make([]string, page)
		for i := range keys {
			keys[i] = likeKey(t, "release", chartFacts("redis", fmt.Sprintf("https://host%d.dev/a.svg", from+i)))
		}
		h.engine.Pin(keys)
		h.engine.Unpin(keys)
	}
	h.upsert(nil, item{typ: "release", id: "cache", facts: chartFacts("redis", "https://mine.dev/a.svg")})
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		mine, others, most := asked["mine.dev"], len(asked), 0
		for _, times := range asked {
			most = max(most, times)
		}
		mu.Unlock()
		if mine == 1 {
			if others < 2 || most > 1 {
				t.Fatalf("asked %d hosts, one of them %d times", others, most)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the logo of the release was not asked for, %d others were", others)
		}
		time.Sleep(time.Millisecond)
	}
}

type answerWith func(*http.Request) (*http.Response, error)

func (a answerWith) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

func likeKey(t *testing.T, typ string, facts map[string]resourcev2.FactValue) string {
	t.Helper()
	encoded, err := marshalJSON(facts)
	if err != nil {
		t.Fatal(err)
	}
	return DescribedKeyPrefix + fixtureProvider + "/" + typ + "?" + string(encoded)
}

func TestDescribedThingFollowsRulesWhileWatched(t *testing.T) {
	h := started(t)
	h.packs(visuals.Pack{ID: "fixture/kinds", Plugin: fixtureProvider, Types: []visuals.TypeStyle{{Target: target("release"), Style: visuals.Style{Icon: "box"}}}})
	key := likeKey(t, "release", chartFacts("redis", logoURL))
	h.engine.Pin([]string{key, key})
	bindings := h.engine.Bindings([]string{key})
	if len(bindings) != 1 || bindings[0].Key != key || bindings[0].Style != nil {
		t.Fatalf("bindings %+v", bindings)
	}
	if h.sink.keyed(key) != 0 {
		t.Fatal("the answer of the watch says it already")
	}
	h.userRules(visuals.Rule{ID: "mine", Target: target("release"), When: []visuals.Selector{eq("chart", visuals.StringScalar("redis"))}, Style: visuals.Style{Icon: "star"}})
	expectStyle(t, h.engine.Visual(key), VisualStyle{Icon: "star"})
	if h.sink.keyed(key) != 1 {
		t.Fatal("a watched key is told of its change")
	}

	// A rule that asks for a name or labels meets a thing that has none, and the editor counts resources alone.
	draft := visuals.Rule{ID: "user/any", Target: target("release"), Style: visuals.Style{Icon: "star"}}
	if got := h.engine.Preview(PreviewDraft{Rules: []visuals.Rule{draft}}).Matches; got != 0 {
		t.Fatalf("the preview counts %d described things", got)
	}
	h.userRules(visuals.Rule{ID: "named", Target: target("release"), When: []visuals.Selector{{Field: "name", Op: visuals.OpPresent}}, Style: visuals.Style{Icon: "star"}})
	expectDefault(t, h.engine.Visual(key))

	h.engine.Unpin([]string{key})
	if h.engine.entities[key] == nil {
		t.Fatal("another window still watches it")
	}
	h.engine.Unpin([]string{key})
	if len(h.engine.entities) != 0 || len(h.engine.logos) != 0 || len(h.engine.byType) != 0 || len(h.engine.pins) != 0 {
		t.Fatal("something is left of a thing that nobody watches")
	}
}

func TestDescribedThingOfAnUnknownProviderAsksForNoArtwork(t *testing.T) {
	h := started(t)
	key := likeKey(t, "release", chartFacts("redis", logoURL))
	art := logoAsset("a")
	h.art.deliver(logoURL, art)
	h.engine.Pin([]string{key})
	expectDefault(t, h.engine.Visual(key))
	if h.art.asked != 0 {
		t.Fatal("no plugin brought the provider")
	}
	// The plugin's packs can load after its first page asked.
	h.packs(visuals.Pack{ID: "fixture/kinds", Plugin: fixtureProvider, Types: []visuals.TypeStyle{{Target: target("release"), Style: visuals.Style{Icon: "box"}}}})
	expectStyle(t, h.engine.Visual(key), VisualStyle{Src: art.URL, Mode: visuals.ModeImage})
}

func TestDescribedKeysThatSayTooMuchAreHeldAsNothing(t *testing.T) {
	h := started(t)
	long := strings.Repeat("a", resourcev2.MaxFactTextBytes+1)
	for name, key := range map[string]string{
		"no facts":         "like:kubernetes/release",
		"no type":          `like:kubernetes?{"chart":"a"}`,
		"no JSON":          "like:kubernetes/release?chart=a",
		"a number":         `like:kubernetes/release?{"chart":1}`,
		"nothing":          `like:kubernetes/release?{"chart":null}`,
		"an object":        `like:kubernetes/release?{"chart":{"a":"b"}}`,
		"a long text":      `like:kubernetes/release?{"chart":"` + long + `"}`,
		"a long item":      `like:kubernetes/release?{"chartSources":["` + long + `"]}`,
		"many items":       `like:kubernetes/release?{"chartSources":["a"` + strings.Repeat(`,"a"`, maxDescribedItems) + `]}`,
		"many facts":       `like:kubernetes/release?{"a":"","b":"","c":"","d":"","e":"","f":"","g":"","h":"","i":""}`,
		"a nameless fact":  `like:kubernetes/release?{"":"a"}`,
		"a long fact name": `like:kubernetes/release?{"` + strings.Repeat("a", maxDescribedName+1) + `":"a"}`,
	} {
		h.engine.Pin([]string{key})
		if len(h.engine.entities) != 0 {
			t.Errorf("%s: held", name)
		}
		h.engine.Unpin([]string{key})
	}
	if len(h.engine.pins) != 0 {
		t.Fatal("pins are left")
	}
}

// Two sessions can hold one resource in two formats, and one of them says nothing of it, as an index of names. What the
// other said stays, whichever came last, until the session that said it is gone or takes it back.
func TestASessionThatSaysNothingTakesNothingAway(t *testing.T) {
	h := started(t)
	art := logoAsset("a")
	h.art.deliver(logoURL, art)
	logo := VisualStyle{Src: art.URL, Mode: visuals.ModeImage}
	full, index := h.holder, h.engine.NewHolder()
	say := func(holder *Holder, facts map[string]resourcev2.FactValue) {
		h.upsert(holder, item{typ: "release", id: "cache", facts: facts})
	}
	say(full, chartFacts("redis", logoURL))
	say(index, nil)
	expectStyle(t, h.style("release", "cache"), logo)
	say(full, nil)
	expectDefault(t, h.style("release", "cache"))

	other := h.engine.NewHolder()
	say(full, chartFacts("redis", logoURL))
	say(other, chartFacts("redis", logoURL))
	h.detach(other, h.key("release", "cache"))
	say(index, nil)
	expectStyle(t, h.style("release", "cache"), logo)
	h.detach(full, h.key("release", "cache"))
	say(index, nil)
	expectDefault(t, h.style("release", "cache"))
}

// The same for labels: a format without metadata takes away none that another session gave.
func TestASessionWithoutLabelsTakesNoneAway(t *testing.T) {
	h := started(t)
	h.userRules(visuals.Rule{ID: "app", Target: target("deployment"), When: matchesApp(), Style: visuals.Style{Identity: "dashboard"}})
	full, index := h.holder, h.engine.NewHolder()
	labelled, bare := item{typ: "deployment", id: "web", labels: map[string]string{"app": "dashboard"}}, item{typ: "deployment", id: "web"}
	h.upsert(full, labelled)
	h.upsert(index, bare)
	expectStyle(t, h.style("deployment", "web"), VisualStyle{Identity: "dashboard"})
	h.upsert(full, bare)
	expectDefault(t, h.style("deployment", "web"))

	h.upsert(full, labelled)
	h.detach(full, h.key("deployment", "web"))
	h.upsert(index, bare)
	expectDefault(t, h.style("deployment", "web"))
}

func TestDescribedThingAnswersWithItsGroupsDefaultAndFollowsThePack(t *testing.T) {
	h := started(t)
	// No facts: some object of the type. With facts it is that object, which only a rule, a logo or an owner styles.
	key := likeKey(t, "example.com/widgets", map[string]resourcev2.FactValue{})
	said := likeKey(t, "example.com/widgets", map[string]resourcev2.FactValue{"kind": resourcev2.StringFact("Widget")})
	h.engine.Pin([]string{key, said})
	expectDefault(t, h.engine.Visual(key))

	h.packs(visuals.Pack{ID: "fixture/kinds", Plugin: fixtureProvider, Types: []visuals.TypeStyle{{Target: target("example.com/*"), Style: visuals.Style{Icon: "star"}}}})
	expectStyle(t, h.engine.Visual(key), VisualStyle{Icon: "star"})
	expectDefault(t, h.engine.Visual(said))
	h.engine.SetUserRules(Rules{disabled: []string{"fixture/kinds"}}, nil)
	h.settle()
	expectDefault(t, h.engine.Visual(key))
	h.engine.SetUserRules(Rules{}, nil)
	h.settle()
	expectStyle(t, h.engine.Visual(key), VisualStyle{Icon: "star"})
}

// A window draws kinds before any cluster is connected.
func TestExactPackTypesAreStyledBeforeAnyCatalog(t *testing.T) {
	h := started(t)
	h.packs(visuals.Pack{ID: "fixture/kinds", Plugin: fixtureProvider, Types: []visuals.TypeStyle{
		{Target: target("pods"), Style: visuals.Style{Icon: "box"}},
		{Target: target("apps/*"), Style: visuals.Style{Icon: "star"}},
	}})
	pods := TypeKeyPrefix + fixtureProvider + "/pods"
	styled := h.engine.TypeStyles()
	if len(styled) != 1 {
		t.Fatalf("styled %+v", styled)
	}
	expectStyle(t, styled[pods], VisualStyle{Icon: "box"})
	expectStyle(t, h.engine.Visual(pods), VisualStyle{Icon: "box"})
	// Nobody has told of the type: it is no target of the editor.
	if targets := h.engine.Catalog().Targets; len(targets) != 0 {
		t.Fatalf("targets %+v", targets)
	}

	h.engine.SetUserRules(Rules{disabled: []string{"fixture/kinds"}}, nil)
	h.settle()
	if styled = h.engine.TypeStyles(); len(styled) != 0 || len(h.engine.known) != 0 || len(h.engine.typeKeys) != 0 {
		t.Fatalf("left of a disabled pack: %+v", styled)
	}

	h.engine.SetUserRules(Rules{}, nil)
	h.engine.ObserveCatalog("plugin", "one", resourcev2.Catalog{Provider: fixtureProvider, Revision: "1", Types: []resourcev2.ResourceType{{Type: "pods", DisplayName: "Pod"}}})
	h.settle()
	if targets := h.engine.Catalog().Targets; len(targets) != 1 {
		t.Fatalf("targets %+v", targets)
	}
	// What a catalog told of stays when its pack goes.
	h.packs()
	if len(h.engine.known) != 1 || len(h.engine.TypeStyles()) != 0 {
		t.Fatalf("known %d", len(h.engine.known))
	}
}

func TestAPackOnlyTypeThatGoesLeavesNoStyle(t *testing.T) {
	h := started(t)
	styled := visuals.Pack{ID: "fixture/kinds", Plugin: fixtureProvider, Types: []visuals.TypeStyle{{Target: target("pods"), Style: visuals.Style{Icon: "box"}}}}
	graph := visuals.Pack{ID: "fixture/graph", Plugin: fixtureProvider, Graph: &visuals.GraphHints{Types: []visuals.GraphTypeHint{{Target: target("pods")}}}}
	h.packs(styled, graph)
	key := TypeKeyPrefix + fixtureProvider + "/pods"
	before := len(h.sink.changes)
	h.engine.SetUserRules(Rules{disabled: []string{"fixture/kinds"}}, nil)
	h.settle()
	var last *Change
	for i := before; i < len(h.sink.changes); i++ {
		if h.sink.changes[i].Key == key {
			last = &h.sink.changes[i]
		}
	}
	if last == nil || last.Style != nil {
		t.Fatalf("the window was not told that the style went: %+v", last)
	}
	h.engine.SetUserRules(Rules{disabled: []string{"fixture/kinds", "fixture/graph"}}, nil)
	h.settle()
	if len(h.engine.styles.byKey) != 0 {
		t.Fatalf("%d styles held", len(h.engine.styles.byKey))
	}
}
