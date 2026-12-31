package graphquery

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

const otherSerial = "sn-0002"

//nolint:gochecknoglobals // the one connection of these cases
var acmeKey = access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}

// rack is a resource of the connection of the gadget that holds a serial.
func rack(name, serial string, live bool) linktest.Resource {
	return linktest.Resource{ID: name, Plugin: "acme", Environment: acmeEnv, Type: "racks", Name: name, Keys: []linktest.Key{keyOf(serialKind, serial, "")}, Live: live}
}

func rackSource(polled bool) graphextract.KeySource {
	return graphextract.KeySource{Plugin: "acme", Connection: acmeKey.Connection, Type: "racks", Session: 1, Polled: polled}
}

// A reference that nothing holds is told by its relationship alone, with the types that are known whole: a recorded gadget and one that is walked live, a type that is recorded and one that is not.
func TestAReferenceThatNothingHoldsIsToldWithTheTypesThatAreKnownWhole(t *testing.T) {
	for name, live := range map[string]bool{"recorded": false, "live only": true} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), rack("near", otherSerial, live))
			w.src.Follow(graphextract.KeySource{Plugin: "acme", Connection: acmeKey.Connection, Type: "never-listed", Session: 1, Polled: false}, nil)

			hood := w.readHood("gadget", 1)

			require.Len(t, hood.Nodes, 1)
			assert.Equal(t, []string{"uses"}, hood.Nodes[0].Unanswered)
			assert.Equal(t, []Listed{{Plugin: "acme", Connection: acmeKey.Connection, Types: []string{"gadgets", "racks"}}}, hood.Coverage.Listed)
			assert.NotContains(t, answerJSON(t, hood), sharedKey, "the value is named to no one")
		})
	}
	t.Run("a connection that is not recorded", func(t *testing.T) {
		root := gadget()
		root.Live = true
		w := serialWorld(t, nil, root, rack("near", otherSerial, true))

		hood := w.readHood("gadget", 1)

		assert.Equal(t, []string{"uses"}, hood.Nodes[0].Unanswered)
		assert.Equal(t, []string{"gadgets", "racks"}, hood.Coverage.Listed[0].Types)
	})
}

func TestAReferenceIsNotToldAsUnansweredWhereThatIsNotKnown(t *testing.T) {
	window := func() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) }
	down := NeighbourhoodRequest{Up: 1, Down: 1}
	twice := gadget()
	twice.Keys = append(twice.Keys, keyOf(serialKind, otherSerial, "uses"))
	weak := gadget()
	weak.Keys = []linktest.Key{keyOf(hostKind, "a.example", "exposes")}
	for name, tc := range map[string]struct {
		root    linktest.Resource
		far     []linktest.Resource
		set     func(w *hubWorld)
		request NeighbourhoodRequest
		scope   func() *invocation.Scope
	}{
		"something in the connection holds it":       {gadget(), []linktest.Resource{rack("near", sharedKey, true)}, nil, down, window},
		"something in another connection holds it":   {gadget(), []linktest.Resource{widget("far", farName, true, false)}, nil, down, window},
		"what holds it may not be read":              {gadget(), []linktest.Resource{widget("far", hiddenName, true, true)}, nil, down, window},
		"a recorded one that may not be read":        {gadget(), []linktest.Resource{widget("far", hiddenName, false, true)}, nil, down, window},
		"the answer has no room for it":              {gadget(), []linktest.Resource{rack("near", sharedKey, true)}, nil, NeighbourhoodRequest{Up: 1, Down: 1, MaxNodes: 1}, window},
		"another reference of the relationship is":   {twice, []linktest.Resource{rack("near", otherSerial, true)}, nil, down, window},
		"the walk ends at the resource":              {gadget(), nil, nil, NeighbourhoodRequest{Up: 1, Down: 0}, window},
		"the read leaves the relationship out":       {gadget(), nil, nil, NeighbourhoodRequest{Up: 1, Down: 1, Relationships: []string{"exposes"}}, window},
		"the read follows no links":                  {gadget(), nil, nil, NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksOff}, window},
		"the key is a weak one":                      {weak, nil, nil, NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksAll}, window},
		"a value of the kind may have been left out": {gadget(), nil, func(w *hubWorld) { w.src.leavesOut = map[string]bool{serialKind: true} }, down, window},
		"the keys of the resource are not known": {gadget(), nil, func(w *hubWorld) {
			w.src.Suspend(graphextract.KeySource{Plugin: "acme", Connection: acmeKey.Connection, Type: "gadgets", Session: 1, Polled: false})
		}, down, window},
		"the caller is a plugin": {gadget(), nil, nil, down, func() *invocation.Scope { return invocation.ForPlugin("acme") }},
	} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, append([]linktest.Resource{tc.root}, tc.far...)...)
			if tc.set != nil {
				tc.set(w)
			}

			hood, err := w.read(tc.scope(), "gadget", tc.request)

			require.NoError(t, err)
			for _, node := range hood.Nodes {
				assert.Empty(t, node.Unanswered)
			}
			assert.Empty(t, hood.Coverage.Listed)
		})
	}
	t.Run("another instant than now", func(t *testing.T) {
		w := serialWorld(t, nil, gadget())
		hood, err := w.read(window(), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, At: Instant(w.ref.Clock())})
		require.NoError(t, err)
		assert.Empty(t, hood.Nodes[0].Unanswered)
	})
	t.Run("a rule that is not in force", func(t *testing.T) {
		w := newHubWorld(t, []linktest.Rule{exposesHostRule()}, nil, []linktest.Resource{gadget()}, 1)
		hood, err := w.read(window(), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksAll})
		require.NoError(t, err)
		assert.Empty(t, hood.Nodes[0].Unanswered)
	})
}

func TestATypeThatIsNotKnownWholeIsNotListed(t *testing.T) {
	relisted := func(polled, whole bool, at time.Time) func(w *hubWorld) {
		return func(w *hubWorld) {
			source := rackSource(polled)
			source.Session = 2
			w.src.Follow(source, nil)
			w.src.Begin(source, "")
			w.src.Part(source, "", []graphextract.KeyMember{{Scope: "", Name: "near", Keys: []graphhistory.Key{{Kind: serialKind, Value: otherSerial}}}})
			w.src.End(source, whole, at)
		}
	}
	for name, tc := range map[string]struct {
		live bool
		set  func(w *hubWorld)
		want bool
	}{
		"polled, and listed lately":       {true, relisted(true, true, time.Now()), true},
		"polled, and listed too long ago": {true, relisted(true, true, time.Now().Add(-links.MaxAge-time.Minute)), false},
		"listed in part":                  {true, relisted(false, false, time.Now()), false},
		"listed again now":                {true, func(w *hubWorld) { w.src.Begin(rackSource(false), "") }, false},
		"its list failed":                 {true, func(w *hubWorld) { w.src.Suspend(rackSource(false)) }, false},
		"followed in some scopes only":    {true, func(w *hubWorld) { w.src.narrowed = map[string]bool{"racks": true} }, false},
		"recorded, and followed in all":   {false, func(*hubWorld) {}, true},
		"recorded, while the history waits for it": {false, func(w *hubWorld) {
			w.hide(testOf(w), "acme", "racks")
			w.awaits(testOf(w), "acme", "racks")
		}, true},
		"recorded, and refused by the plugin":      {false, func(w *hubWorld) { w.hide(testOf(w), "acme", "racks") }, false},
		"neither recorded nor followed for a read": {true, func(w *hubWorld) { w.src.recorded[acmeKey] = append(w.src.recorded[acmeKey], "racks") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), rack("near", otherSerial, tc.live))
			tc.set(w)

			hood := w.readHood("gadget", 1)

			require.Equal(t, []string{"uses"}, hood.Nodes[0].Unanswered)
			require.Len(t, hood.Coverage.Listed, 1)
			if tc.want {
				assert.Contains(t, hood.Coverage.Listed[0].Types, "racks")
			} else {
				assert.NotContains(t, hood.Coverage.Listed[0].Types, "racks")
			}
		})
	}
}

// testOf is the test that a world was made for.
func testOf(w *hubWorld) *testing.T {
	t, ok := w.t.(*testing.T)
	if !ok {
		panic("the world was made for no test")
	}
	return t
}
