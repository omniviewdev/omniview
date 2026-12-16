package graphquery

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// withoutHandles takes the handles out of the JSON of an answer: they are sealed afresh for every answer, so that two answers about one world differ in them and in nothing else.
func withoutHandles(t testing.TB, text string) string {
	t.Helper()
	var value any
	require.NoError(t, json.Unmarshal([]byte(text), &value))
	var strip func(any)
	strip = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			delete(typed, "handle")
			for _, child := range typed {
				strip(child)
			}
		case []any:
			for _, child := range typed {
				strip(child)
			}
		}
	}
	strip(value)
	stripped, err := json.Marshal(value)
	require.NoError(t, err)
	return string(stripped)
}

// handlesOf is the handles of the two nodes of the answer about the anchor of the page: the anchor, which is another plugin's, and the first gadget, which is the caller's own.
func handlesOf(t *testing.T, w *anchorWorld) (Handle, Handle) {
	t.Helper()
	hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1})
	require.NoError(t, err)
	require.Len(t, hood.Nodes, 2)
	return hood.Nodes[0].Resource.Handle, hood.Nodes[1].Resource.Handle
}

func TestAHandleOpensForTheHolderItWasSealedForAndForNoOther(t *testing.T) {
	w := newAnchorWorld(t, false)
	anchor, own := handlesOf(t, w)
	elsewhere := invocation.ForWindow(nil, "", nil).Principal()
	grant := invocation.NewGrantHandle("grant-0001", "acme", "a1")
	ctx := t.Context()

	// The next call of the UI of acme in the window is a principal of its own and holds what the last one was given.
	target, err := w.hub.OpenHandle(ctx, w.ui("acme").Principal(), own)
	require.NoError(t, err)
	assert.Equal(t, w.gadget("gadget-1"), target)
	target, err = w.hub.OpenHandle(ctx, w.ui("acme").Principal(), anchor)
	require.NoError(t, err)
	assert.Equal(t, w.pod("web-0"), target, "the handle of the anchor names it, for the caller it was sealed for, though the caller was told no reference")

	refused := map[string]invocation.Principal{
		"the UI of another plugin in the same window": w.ui("zeta").Principal(),
		"the UI of the same plugin in another window": invocation.ForPluginUI("acme", elsewhere).Principal(),
		"the backend of the same plugin":              invocation.ForPlugin("acme").Principal(),
		"the window itself":                           w.page.Principal(),
		"an agent":                                    invocation.ForAgent("acme").Principal(),
		"an automation":                               invocation.ForAutomation(grant).Principal(),
		"the host":                                    invocation.NewScope(invocation.KindHost).Principal(),
		"a principal that no one issued":              {},
	}
	var words []string
	for name, principal := range refused {
		for kind, handle := range map[string]Handle{"the resource of the plugin": own, "the anchor": anchor} {
			_, err = w.hub.OpenHandle(ctx, principal, handle)
			require.Error(t, err, "%s, %s", name, kind)
			assert.Equal(t, "NOT_FOUND", codeOf(err), "%s, %s", name, kind)
			words = append(words, err.Error())
		}
	}
	for _, forged := range forgeriesOf(own) {
		_, err = w.hub.OpenHandle(ctx, w.ui("acme").Principal(), forged)
		require.Error(t, err, "%q", forged)
		words = append(words, err.Error())
	}
	other := newAnchorWorld(t, false)
	_, err = other.hub.OpenHandle(ctx, w.ui("acme").Principal(), own)
	require.Error(t, err, "a handle that another hub sealed")
	words = append(words, err.Error())
	for _, said := range words {
		assert.Equal(t, words[0], said, "whatever the reason a handle does not open, it is said in one answer")
	}
}

// forgeriesOf is what a caller can make of a handle it was given, and of nothing, that is not one.
func forgeriesOf(handle Handle) []Handle {
	text := string(handle)
	flipped := []byte(text)
	flipped[len(flipped)/2] ^= 1
	forged := []Handle{
		"", "x", "AAAA", Handle(strings.Repeat("A", len(text))), Handle(strings.Repeat("A", MaxHandleBytes+1)), "////", Handle(text[:len(text)-1]), Handle(text[1:]), Handle(text + "A"),
		Handle(text + text), Handle(flipped), Handle(strings.ToUpper(text)), Handle(strings.ReplaceAll(text, "-", "+")), Handle(text[len(text)/2:] + text[:len(text)/2]),
	}
	// A change that leaves the text as it was is no forgery: a handle that has no "-" is the same with its "-" changed.
	return slices.DeleteFunc(forged, func(candidate Handle) bool { return candidate == handle })
}

// closingWindow is a native window of a realm that a test can close: it keeps the handler that the realm gave it for the window's closing.
type closingWindow struct {
	application.Window
	id      uint
	closing func(*application.WindowEvent)
}

func (w *closingWindow) ID() uint { return w.id }

func (w *closingWindow) OnWindowEvent(_ events.WindowEventType, handler func(*application.WindowEvent)) func() {
	w.closing = handler
	return func() {}
}

func TestTheHandlesOfAWindowThatClosedOpenForNobody(t *testing.T) {
	w := newAnchorWorld(t, false)
	realm := invocation.NewWindowRealm(nil)
	window := &closingWindow{Window: nil, id: 3, closing: nil}
	scope, err := realm.AdmitWindow(window)
	require.NoError(t, err)
	ui := invocation.ForPluginUI("acme", scope.Principal())
	ctx, principal := admittedAs(t, ui, OperationNeighbourhood)
	hood, err := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1})
	require.NoError(t, err)
	require.Len(t, hood.Nodes, 2)
	own := hood.Nodes[1].Resource.Handle

	_, err = w.hub.OpenHandle(t.Context(), principal, own)
	require.NoError(t, err, "the window is open")
	require.NotNil(t, window.closing)
	window.closing(nil)

	_, err = w.hub.OpenHandle(t.Context(), principal, own)
	require.Error(t, err, "the window has closed, and a handle that was sealed for it opens for nobody")
	assert.Equal(t, "NOT_FOUND", codeOf(err))
	_, err = w.hub.OpenHandle(t.Context(), invocation.ForPluginUI("acme", scope.Principal()).Principal(), own)
	require.Error(t, err, "nor does a later call of the plugin's UI in the window that was")
}

func TestAHandleDoesNotOpenInACallThatWasAdmittedForAnotherCaller(t *testing.T) {
	w := newAnchorWorld(t, false)
	_, own := handlesOf(t, w)
	caller := w.ui("acme")

	ownCtx, _ := admittedAs(t, caller, OperationNeighbourhood)
	target, err := w.hub.OpenHandle(ownCtx, caller.Principal(), own)
	require.NoError(t, err, "in a call that was admitted for the caller")
	assert.Equal(t, w.gadget("gadget-1"), target)

	otherCtx, _ := admittedAs(t, w.ui("zeta"), OperationNeighbourhood)
	_, err = w.hub.OpenHandle(otherCtx, caller.Principal(), own)
	require.Error(t, err, "in a call that was admitted for another")
	assert.Equal(t, "NOT_FOUND", codeOf(err))
}

func TestTheHandlesOfAPluginProcessDoNotOutliveItsPrincipal(t *testing.T) {
	w := newAnchorWorld(t, false)
	process := invocation.ForPlugin("acme")
	ctx, principal := admittedAs(t, process, OperationFind)
	found, err := w.hub.Find(ctx, principal, FindRequest{Target: Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "a1"}, Reference: nil}, Type: "gadgets"})
	require.NoError(t, err)
	require.Len(t, found.Matches, 2)
	handle := found.Matches[0].Resource.Handle
	require.NotEmpty(t, handle, "every match of a plugin is told a handle")

	_, err = w.hub.OpenHandle(t.Context(), principal, handle)
	require.NoError(t, err)
	restarted := invocation.ForPlugin("acme").Principal()
	_, err = w.hub.OpenHandle(t.Context(), restarted, handle)
	require.Error(t, err, "the process that starts again is another principal, and holds nothing of the one before it")
	assert.Equal(t, "NOT_FOUND", codeOf(err))
}

func TestAResourceThatIsGoneIsNotFoundAsAHandleThatDoesNotOpenIs(t *testing.T) {
	w := newAnchorWorld(t, false)
	principal := w.ui("acme").Principal()
	bound := handleBinding(principal)
	gone := w.gadget("gadget-9")
	handle, err := w.hub.handles.seal(&gone, &bound)
	require.NoError(t, err)

	target, err := w.hub.OpenHandle(t.Context(), principal, handle)
	require.NoError(t, err, "the handle opens: it says what it names, which is read as every target is")
	ctx, caller := admittedAs(t, w.ui("acme"), OperationHistory)
	_, readErr := w.hub.History(ctx, caller, HistoryRequest{Target: target})
	_, openErr := w.hub.OpenHandle(t.Context(), principal, "forged")

	require.Error(t, readErr)
	require.Error(t, openErr)
	assert.Equal(t, "NOT_FOUND", codeOf(readErr))
	assert.Equal(t, openErr.Error(), readErr.Error())
}

func TestTwoHandlesOfOneResourceAreNeverEqualAndHoldNothingInClear(t *testing.T) {
	w := newAnchorWorld(t, false)
	principal := w.ui("acme").Principal()
	bound := handleBinding(principal)
	target := w.gadget("gadget-1")
	seen := make(map[Handle]struct{})
	for range 2_000 {
		handle, err := w.hub.handles.seal(&target, &bound)
		require.NoError(t, err)
		seen[handle] = struct{}{}
		opened, ok := w.hub.handles.open(handle, &bound)
		require.True(t, ok)
		require.Equal(t, target, opened)
	}
	assert.Len(t, seen, 2_000)

	handle, err := w.hub.handles.seal(&target, &bound)
	require.NoError(t, err)
	raw, err := cursorEncoding.DecodeString(string(handle))
	require.NoError(t, err)
	for _, plain := range []string{"gadget-1", "gadgets", "acme", "a1", "authority-of-a1", "uid-gadget-1"} {
		assert.False(t, bytes.Contains(raw, []byte(plain)), "%q is in a handle in clear", plain)
		assert.NotContains(t, string(handle), plain)
	}
}

func TestAHandleAndACursorAreSealedWithKeysOfTheirOwn(t *testing.T) {
	w := newAnchorWorld(t, false)
	principal := w.ui("acme").Principal()
	bound := handleBinding(principal)
	target := w.gadget("gadget-1")
	handle, err := w.hub.handles.seal(&target, &bound)
	require.NoError(t, err)

	_, openedAsCursor := w.hub.cursors.open(string(handle), &bound)
	assert.False(t, openedAsCursor, "no handle is a cursor")

	cursor := w.hub.cursors.sealText("a cursor of the seam", &bound)
	_, err = w.hub.OpenHandle(t.Context(), principal, Handle(cursor))
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(err), "no cursor is a handle, though the two are bound to the same caller")
}

func TestAHandleHoldsAResourceOfTheLargestSizeAndRefusesOneThatIsLarger(t *testing.T) {
	w := newAnchorWorld(t, false)
	bound := handleBinding(w.ui("acme").Principal())
	large := func(size int) Target {
		text := strings.Repeat("x", size)
		incarnation := text
		return Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: text}, Reference: &resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{Provider: text, Authority: text, Type: text, Scope: []resourcev2.ScopeEntry{{Dimension: "d", Value: text}}, ID: text}, Incarnation: &incarnation,
		}}
	}

	largest := large(512)
	handle, err := w.hub.handles.seal(&largest, &bound)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(handle), MaxHandleBytes)
	opened, ok := w.hub.handles.open(handle, &bound)
	require.True(t, ok)
	assert.Equal(t, largest, opened)

	tooLarge := large(maxHandlePlain)
	_, err = w.hub.handles.seal(&tooLarge, &bound)
	require.Error(t, err)
	assert.Equal(t, "INTERNAL", codeOf(err))
}

func TestEveryKindThatIsToldHandlesIsNamedAndNoOtherIs(t *testing.T) {
	for kind, told := range map[invocation.Kind]bool{
		invocation.KindPluginUI: true, invocation.KindPlugin: true, invocation.KindWindow: false,
		invocation.KindHost: false, invocation.KindAgent: false, invocation.KindAutomation: false,
	} {
		assert.Equal(t, told, handlesFor(kind), kind)
	}
	assert.False(t, handlesFor(""))
	for _, kind := range []invocation.Kind{invocation.KindPluginUI, invocation.KindPlugin, invocation.KindWindow, invocation.KindHost, invocation.KindAgent, invocation.KindAutomation} {
		if access.Anchors(kind) {
			assert.True(t, handlesFor(kind), "a caller that names an anchor is told a handle for it: %s", kind)
		}
	}
}

func FuzzParseTarget(f *testing.F) {
	address := resourcev2.ResourceAddress{Provider: "acme", Authority: "a", Type: "gadgets", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: "gadget-1"}
	incarnation := "uid"
	for _, reference := range []resourcev2.ResourceReference{{Address: address, Incarnation: nil}, {Address: address, Incarnation: &incarnation}} {
		target := Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "a1"}, Reference: &reference}
		f.Add(appendTarget(nil, &target))
	}
	f.Add([]byte{})
	f.Add([]byte{handleVersion})
	f.Add([]byte{handleVersion, 0xff, 0xff, 0xff, 0xff, 0x0f})
	f.Fuzz(func(t *testing.T, data []byte) {
		target, ok := parseTarget(data)
		if !ok {
			return
		}
		again, ok := parseTarget(appendTarget(nil, &target))
		require.True(t, ok, "what a handle was read as is written and read again")
		require.Equal(t, target, again)
	})
}

func FuzzOpenHandle(f *testing.F) {
	hub, _ := New(Config{Reader: nil, Policy: access.New(accesstest.NewSources()), Admit: nil, Gate: &scriptedGate{}, Depth: func() int { return 2 }, Report: &recordedFailures{}})
	window := invocation.ForWindow(nil, "", nil).Principal()
	principal := invocation.ForPluginUI("acme", window).Principal()
	bound := handleBinding(principal)
	target := Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "a1"}, Reference: &resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: "acme", Authority: "a", Type: "gadgets", Scope: []resourcev2.ScopeEntry{}, ID: "gadget-1"}, Incarnation: nil,
	}}
	sealed, err := hub.handles.seal(&target, &bound)
	require.NoError(f, err)
	for _, seed := range forgeriesOf(sealed) {
		f.Add(string(seed))
	}
	f.Fuzz(func(t *testing.T, text string) {
		if text == string(sealed) {
			return
		}
		_, openErr := hub.OpenHandle(t.Context(), principal, Handle(text))
		require.Error(t, openErr, "no text but a handle the hub sealed opens")
	})
}

// BenchmarkHandles measures what a handle costs: sealing the resource of a node of an answer, and opening the handle that is given back. The size of a handle is what each node of an answer to a plugin
// carries beyond the reference.
func BenchmarkHandles(b *testing.B) {
	hub, _ := New(Config{Reader: nil, Policy: access.New(accesstest.NewSources()), Admit: nil, Gate: &scriptedGate{}, Depth: func() int { return 2 }, Report: &recordedFailures{}})
	principal := invocation.ForPlugin("acme").Principal()
	bound := handleBinding(principal)
	incarnation := "7f1c2a9e-5a4b-4e0a-9c1d-3b6e8f2a4d10"
	target := Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "a1"}, Reference: &resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: "acme", Authority: "authority-of-a1", Type: "gadgets", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: "gadget-with-a-name-of-some-length-1",
		},
		Incarnation: &incarnation,
	}}
	sample, err := hub.handles.seal(&target, &bound)
	require.NoError(b, err)

	b.Run("seal", func(b *testing.B) {
		b.ReportAllocs()
		b.ReportMetric(float64(len(sample)), "chars/handle")
		for range b.N {
			if _, sealErr := hub.handles.seal(&target, &bound); sealErr != nil {
				b.Fatal(sealErr)
			}
		}
	})
	b.Run("open", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, opened := hub.handles.open(sample, &bound); !opened {
				b.Fatal("a handle did not open")
			}
		}
	})
}
