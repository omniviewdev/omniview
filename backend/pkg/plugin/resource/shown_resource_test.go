package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// askShownOne asks of one resource as a window that shows only it: a resource past what the window may ask about is an
// error.
func askShownOne(
	wrapper *ServiceWrapper, ctx context.Context, pluginID, connection, key, page string, number int, tests []LabelTest, //nolint:revive // The context follows the receiver it stands for.
) (ShownAnswers, error) {
	answers, err := wrapper.ShownResource(ctx, pluginID, connection, page, []ShownAsk{{Key: key, Number: number, Tests: tests}})
	if err != nil {
		return ShownAnswers{}, err
	}
	if answers[0] == nil {
		return ShownAnswers{}, errShownLimit()
	}
	return *answers[0], nil
}

func releaseShownOne(wrapper *ServiceWrapper, ctx context.Context, pluginID, connection, key, page string, number int) error { //nolint:revive // As askShownOne.
	return wrapper.ShownRelease(ctx, pluginID, connection, page, []ShownAsk{{Key: key, Number: number, Tests: nil}})
}

// A window is told whether the resource it shows has a label, and never what the label says. What a host may not record
// is "no", as to a check, and what it does not hold is not known.
type labelRig struct {
	*checkRig
	open    scriptedSourceOpen
	wrapper *ServiceWrapper
	window  *hintWindow
	ref     resourcev2.ResourceReference
	key     string
}

func newLabelRig(t *testing.T, declare ...func(*checkRig)) *labelRig {
	t.Helper()
	rig := newCheckRig(t)
	for _, before := range declare {
		before(rig)
	}
	loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
	rig.start(t, "p1", checkRigConnection)
	open := rig.open(t, "nodes")
	record := sourceTestRecord(open.request.Target, "one", "uid-1")
	key, err := resourcev2.AddressKey(record.Reference.Address)
	require.NoError(t, err)
	return &labelRig{
		checkRig: rig, open: open, window: &hintWindow{id: 7}, ref: record.Reference, key: key,
		wrapper: &ServiceWrapper{Ctrl: rig.ctrl, Realm: invocation.NewWindowRealm(rig.ctrl.RetireSourceOwner)},
	}
}

func (r *labelRig) node(labels map[string]string) {
	ingestSnapshot(r.open, resourcev2.EnumerationExhausted,
		ingestObservation(r.open, "one", "uid-1", map[string]resourcev2.Value{}, labels))
	r.judge()
}

// ask asks of the resource at key whether it has the label "app", as the window.
func (r *labelRig) ask(t *testing.T, window application.Window, key string) ([]LabelAnswer, error) {
	t.Helper()
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	answers, err := askShownOne(r.wrapper, ctx, "p1", checkRigConnection, key, "page", 1, []LabelTest{{Label: "app"}})
	return answers.Labels, err
}

// A manifest counts the characters of a label test, so one in another script is taken, and costs no other test its answer.
func TestALabelTestInAnyScriptIsTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		rig.node(map[string]string{"app": "web"})
		value := strings.Repeat("€", 256)
		answers, err := askShownOne(rig.wrapper, context.WithValue(t.Context(), application.WindowKey, rig.window), "p1", checkRigConnection,
			rig.key, "page", 1, []LabelTest{{Label: strings.Repeat("é", 317)}, {Label: "tier", Equals: &value}, {Label: "app"}})
		require.NoError(t, err)
		assert.Equal(t, []LabelAnswer{LabelNo, LabelNo, LabelYes}, answers.Labels)
	})
}

// Two asks of one page can arrive in another order than they were made in: the older is answered and not kept. A page that
// is loaded again counts from one and replaces what the earlier life asked.
func TestAnOlderAskThatArrivesLastReplacesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		rig.node(map[string]string{"app": "web"})
		ctx := context.WithValue(t.Context(), application.WindowKey, rig.window)
		ask := func(page string, number int) {
			t.Helper()
			answers, err := askShownOne(rig.wrapper, ctx, "p1", checkRigConnection, rig.key, page, number, []LabelTest{{Label: "app"}})
			require.NoError(t, err)
			assert.Equal(t, []LabelAnswer{LabelYes}, answers.Labels)
		}
		release := func(page string, number int) {
			require.NoError(t, releaseShownOne(rig.wrapper, ctx, "p1", checkRigConnection, rig.key, page, number))
		}
		ask("first", 5)
		ask("first", 4)
		// The older ask took nothing from the newer one: its window is still told of a change.
		told := len(rig.window.heard(&rig.window.labels))
		ingestChanged(rig.open, ingestObservation(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{}))
		rig.judge()
		assert.Len(t, rig.window.heard(&rig.window.labels), told+1)
		ingestChanged(rig.open, ingestObservation(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{"app": "web"}))
		rig.judge()
		release("first", 4)
		assert.Len(t, rig.ctrl.shownAsks.owners, 1, "the newer ask stands")
		ask("second", 1)
		release("first", 5)
		assert.Len(t, rig.ctrl.shownAsks.owners, 1, "the ask of the later page stands")
		release("second", 1)
		assert.Empty(t, rig.ctrl.shownAsks.owners)
	})
}

func TestAResourceThatArrivesDuringTheFirstAskIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		// No catalog of the connection is held, so the ask waits for the plugin's.
		rig.ctrl.forgetPresentations("p1", checkRigConnection)
		hold := make(chan struct{})
		inner := rig.provider.CatalogFunc
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if calledBy(".shownFor") {
				<-hold
			}
			return inner(ctx, request)
		})
		answered := make(chan []LabelAnswer, 1)
		go func() {
			answers, err := rig.ask(t, rig.window, rig.key)
			assert.NoError(t, err)
			answered <- answers
		}()
		synctest.Wait()
		rig.node(map[string]string{"app": "web"})
		close(hold)
		assert.Equal(t, []LabelAnswer{LabelYes}, <-answered)
	})
}

// A list asks about every row it draws at once: one call, answered from the catalog the host holds of the connection, so
// that the plugin is asked nothing however many rows there are.
func TestTheRowsOfAListAreAskedOfInOneCallAndOfNoPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		rig.node(map[string]string{"app": "web"})
		inner := rig.provider.currentCatalog()
		var calls atomic.Int32
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			calls.Add(1)
			return inner(ctx, request)
		})
		ctx := context.WithValue(t.Context(), application.WindowKey, rig.window)
		asks := []ShownAsk{{Key: rig.key, Number: 1, Tests: []LabelTest{{Label: "app"}}}}
		for at := 1; at < 35; at++ {
			asks = append(asks, ShownAsk{Key: fmt.Sprintf("key-%d", at), Number: at + 1, Tests: nil})
		}

		answers, err := rig.wrapper.ShownResource(ctx, "p1", checkRigConnection, "page", asks)
		require.NoError(t, err)
		require.Len(t, answers, 35)
		assert.Equal(t, []LabelAnswer{LabelYes}, answers[0].Labels)
		require.NotNil(t, answers[0].Resource)
		assert.Nil(t, answers[34].Resource, "nothing is held at that key")
		assert.Zero(t, calls.Load(), "the catalog the host holds answers")

		require.NoError(t, rig.wrapper.ShownRelease(ctx, "p1", checkRigConnection, "page", asks))
		assert.Empty(t, rig.ctrl.shownAsks.owners)

		// Past what a window may ask about, the rest are not answered, and those before them are.
		filled := make([]ShownAsk, 0, maxShownResources)
		for at := range maxShownResources - 1 {
			filled = append(filled, ShownAsk{Key: fmt.Sprintf("held-%d", at), Number: at + 100, Tests: nil})
		}
		_, err = rig.wrapper.ShownResource(ctx, "p1", checkRigConnection, "page", filled)
		require.NoError(t, err)
		answers, err = rig.wrapper.ShownResource(ctx, "p1", checkRigConnection, "page", asks[:2])
		require.NoError(t, err)
		assert.NotNil(t, answers[0])
		assert.Nil(t, answers[1])
	})
}

func TestTheAsksOfAWindowAreLimitedAndEndWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		rig.node(map[string]string{"app": "web"})
		page := hintPage{rig.window}
		answers, err := rig.ask(t, page, rig.key)
		require.NoError(t, err)
		assert.Equal(t, []LabelAnswer{LabelYes}, answers)

		// A browser page sends what is emitted to every page, so it is told no names.
		ingestChanged(rig.open, ingestObservation(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{}))
		rig.judge()
		assert.Equal(t, []string{`{"pluginId":"","connectionId":"","key":""}`}, rig.window.heard(&rig.window.labels))

		ingestChanged(rig.open, ingestObservation(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{"app": "web"}))
		rig.judge()
		answers, err = rig.ask(t, page, rig.key)
		require.NoError(t, err)
		assert.Equal(t, []LabelAnswer{LabelYes}, answers)
		told := len(rig.window.heard(&rig.window.labels))
		sourceSend(rig.open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &rig.ref},
		}}})
		rig.judge()
		assert.Len(t, rig.window.heard(&rig.window.labels), told+1, "a resource that goes is told")
		answers, err = rig.ask(t, page, rig.key)
		require.NoError(t, err)
		assert.Equal(t, []LabelAnswer{LabelUnknown}, answers)

		for at := 1; at < 256; at++ {
			_, err = rig.ask(t, page, fmt.Sprintf("key-%d", at))
			require.NoError(t, err)
		}
		_, err = rig.ask(t, page, "one-too-many")
		require.Error(t, err)
		_, err = rig.ask(t, page, rig.key)
		require.NoError(t, err, "what is already asked can be asked again")

		owners := slices.Collect(maps.Keys(rig.ctrl.shownAsks.owners))
		require.Len(t, owners, 1)
		rig.ctrl.RetireSourceOwner(owners[0])
		assert.Empty(t, rig.ctrl.shownAsks.owners, "a window that closes ends its asks")
		_, err = rig.ask(t, page, rig.key)
		require.Error(t, err, "a window that is gone asks no more")
	})
}

func TestLabelsAreAnsweredAndNeverGiven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "nodes")
		record := sourceTestRecord(open.request.Target, "one", "uid-1")
		key, err := resourcev2.AddressKey(record.Reference.Address)
		require.NoError(t, err)

		window := &hintWindow{id: 7}
		wrapper := &ServiceWrapper{Ctrl: rig.ctrl, Realm: invocation.NewWindowRealm(rig.ctrl.RetireSourceOwner)}
		ctx := context.WithValue(t.Context(), application.WindowKey, window)
		text := func(s string) *string { return &s }
		tests := []LabelTest{
			{Label: "app"},
			{Label: "app", Equals: text("web")},
			{Label: "app", Equals: text("db")},
			{Label: "absent"},
			{Label: "api-token"},
		}
		number := 0
		ask := func() []LabelAnswer {
			t.Helper()
			number++
			answers, askErr := askShownOne(wrapper, ctx, "p1", checkRigConnection, key, "page", number, tests)
			require.NoError(t, askErr)
			return answers.Labels
		}
		unknown := []LabelAnswer{LabelUnknown, LabelUnknown, LabelUnknown, LabelUnknown, LabelUnknown}
		assert.Equal(t, unknown, ask(), "nothing is held of the resource yet")

		ingestSnapshot(open, resourcev2.EnumerationExhausted,
			ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{"app": "web", "api-token": "x"}))
		rig.judge()

		told, err := json.Marshal(ShownChange{PluginID: "p1", ConnectionID: checkRigConnection, Key: key})
		require.NoError(t, err)
		assert.Equal(t, []string{string(told)}, window.heard(&window.labels), "the window that asked is told that an answer changed")
		assert.Equal(t, []LabelAnswer{LabelYes, LabelYes, LabelNo, LabelNo, LabelNo}, ask(), "a key that names a credential is never yes")

		for _, held := range rig.ctrl.shownAsks.owners {
			for _, asked := range held {
				sensitive := *asked
				sensitive.history = &resourcev2.HistoryPolicy{Sensitive: true}
				assert.Equal(t, []LabelAnswer{LabelNo, LabelNo, LabelNo, LabelNo, LabelNo}, rig.ctrl.shownAnswers(&sensitive).Labels,
					"nothing of a sensitive type is yes")
			}
		}

		// A label that comes while the window holds the answers is told, and one that does not change them is not.
		holder := rig.ctrl.visuals.NewHolder()
		relabel := func(labels map[string]string) {
			tx := holder.Begin()
			tx.Upsert(derived.Observed{Key: key, Reference: &record.Reference, Name: "one", Labels: labels, HasLabels: true, Facts: nil, Version: "native"})
			tx.Commit()
			synctest.Wait()
		}
		relabel(map[string]string{"app": "web", "api-token": "x", "other": "y"})
		assert.Len(t, window.heard(&window.labels), 1, "the answers are the ones it has")
		relabel(map[string]string{"app": "web", "absent": "now"})
		assert.Len(t, window.heard(&window.labels), 2)
		assert.Equal(t, []LabelAnswer{LabelYes, LabelYes, LabelNo, LabelYes, LabelNo}, ask())

		require.NoError(t, releaseShownOne(wrapper, ctx, "p1", checkRigConnection, key, "page", number-1))
		relabel(map[string]string{"app": "db"})
		assert.Len(t, window.heard(&window.labels), 3, "a release of an earlier ask ends nothing")
		require.NoError(t, releaseShownOne(wrapper, ctx, "p1", checkRigConnection, key, "page", number))
		relabel(map[string]string{"app": "web"})
		assert.Len(t, window.heard(&window.labels), 3, "a released resource is told of no more")

		for _, refused := range [][]LabelTest{
			make([]LabelTest, 65), {{Label: strings.Repeat("a", 952)}}, {{Label: "app", Equals: text(strings.Repeat("a", 769))}},
		} {
			_, err = askShownOne(wrapper, ctx, "p1", checkRigConnection, key, "page", number, refused)
			require.Error(t, err)
		}

		// A resource the host holds of another provider, or of another cluster than the connection, is not known here,
		// though a type of the connection has its name.
		for name, address := range map[string]resourcev2.ResourceAddress{
			"another provider": {Provider: "p2", Authority: record.Reference.Address.Authority, Type: "nodes", ID: "theirs"},
			"another cluster":  {Provider: record.Reference.Address.Provider, Authority: "local:elsewhere", Type: "nodes", ID: "theirs"},
		} {
			other, keyErr := resourcev2.AddressKey(address)
			require.NoError(t, keyErr)
			tx := holder.Begin()
			tx.Upsert(derived.Observed{
				Key: other, Reference: &resourcev2.ResourceReference{Address: address}, Name: "theirs",
				Labels: map[string]string{"app": "web"}, HasLabels: true, Facts: nil, Version: "native",
			})
			tx.Commit()
			answers, askErr := askShownOne(wrapper, ctx, "p1", checkRigConnection, other, "page", 1, tests[:1])
			require.NoError(t, askErr)
			assert.Equal(t, []LabelAnswer{LabelUnknown}, answers.Labels, name)
		}
	})
}

// What a contributor to a resource's page is told of it is the host's own reading of it, never what a page says: the
// reference, the name and the version of the record the host holds at the key, in the admitted connection, and nothing
// for a key it holds nothing of. The window is told when the object at the key is another one, and when it goes.
func TestTheHostSaysWhatItHoldsOfAResourceAWindowShows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		rig.node(map[string]string{"app": "web"})
		ctx := context.WithValue(t.Context(), application.WindowKey, rig.window)
		number := 0
		read := func(key string) *ShownResource {
			t.Helper()
			number++
			answers, err := askShownOne(rig.wrapper, ctx, "p1", checkRigConnection, key, "page", number, nil)
			require.NoError(t, err)
			assert.Empty(t, answers.Labels)
			return answers.Resource
		}

		shown := read(rig.key)
		require.NotNil(t, shown)
		assert.Equal(t, rig.ref, shown.Reference, "the address and the incarnation are the host's")
		assert.Equal(t, "one", shown.Name)
		assert.Equal(t, "native", shown.Version, "the representation it was served in")
		assert.Equal(t, []string{}, shown.Scope, "a type with no dimension has an empty scope")

		other := rig.ref.Address
		other.Authority += "-other"
		otherKey, err := resourcev2.AddressKey(other)
		require.NoError(t, err)
		assert.Nil(t, read(otherKey), "a key of another cluster is nothing the host holds here")
		assert.Nil(t, read("a key a page made up"))

		read(rig.key)
		told := len(rig.window.heard(&rig.window.labels))
		ingestChanged(rig.open, ingestObservation(rig.open, "one", "uid-2", map[string]resourcev2.Value{}, map[string]string{"app": "web"}))
		rig.judge()
		assert.Len(t, rig.window.heard(&rig.window.labels), told+1, "another object at the key is told, with the same labels")
		shown = read(rig.key)
		require.NotNil(t, shown)
		require.NotNil(t, shown.Reference.Incarnation)
		assert.Equal(t, "uid-2", *shown.Reference.Incarnation)

		told = len(rig.window.heard(&rig.window.labels))
		sourceSend(rig.open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &shown.Reference},
		}}})
		rig.judge()
		assert.Len(t, rig.window.heard(&rig.window.labels), told+1)
		assert.Nil(t, read(rig.key), "a resource that went has no reading")
	})
}

// The scope fact is in the order of the type's identity dimensions, and is left out where a command could not carry it.
func TestTheScopeOfAShownResourceFollowsTheTypesDimensions(t *testing.T) {
	held := []resourcev2.ScopeEntry{{Dimension: "account", Value: "a1"}, {Dimension: "region", Value: "north"}}
	dimensions := []resourcev2.Dimension{{Name: "region"}, {Name: "account"}}
	assert.Equal(t, []string{"region=north", "account=a1"}, shownScope(dimensions, held))
	assert.Nil(t, shownScope(dimensions, []resourcev2.ScopeEntry{{Dimension: "region", Value: strings.Repeat("x", 300)}}))
}

// Two connections to one cluster have authorities of their own: nothing is answered to one of what only the other read.
func TestNothingIsAnsweredToAConnectionOfWhatAnotherRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t)
		rig.node(map[string]string{"app": "web"})
		rig.start(t, "p1", "conn-2")
		ctx := context.WithValue(t.Context(), application.WindowKey, rig.window)
		ask := func(connection string) ShownAnswers {
			t.Helper()
			answers, err := askShownOne(rig.wrapper, ctx, "p1", connection, rig.key, "page", 1, []LabelTest{{Label: "app"}})
			require.NoError(t, err)
			return answers
		}
		assert.NotNil(t, ask(checkRigConnection).Resource)
		other := ask("conn-2")
		assert.Nil(t, other.Resource)
		assert.Equal(t, []LabelAnswer{LabelUnknown}, other.Labels)
	})
}

// The facts of a resource that a window names are told from what the host holds of it: those the type declares and the
// object has, of the kinds a condition can test, and a change of one is told.
func TestTheHostTellsTheFactsOfAResourceThatAWindowNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t, func(rig *checkRig) {
			rig.provider.declare("nodes", []resourcev2.FactField{
				{Name: "phase", Kind: resourcev2.FactKindString}, {Name: "restarts", Kind: resourcev2.FactKindNumber},
				{Name: "zones", Kind: resourcev2.FactKindStrings}, {Name: "ready", Kind: resourcev2.FactKindBool},
			}, nil)
		})
		facts := func(phase string, restarts float64) map[string]resourcev2.FactValue {
			return map[string]resourcev2.FactValue{
				"phase": resourcev2.StringFact(phase), "restarts": resourcev2.NumberFact(restarts),
				"zones": resourcev2.StringsFact([]string{"a"}), "ready": resourcev2.BoolFact(true),
			}
		}
		ingestSnapshot(rig.open, resourcev2.EnumerationExhausted,
			ingestObservationFacts(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, nil, facts("Running", 3)))
		rig.judge()
		ctx := context.WithValue(t.Context(), application.WindowKey, rig.window)
		number := 0
		read := func(names ...string) map[string]any {
			t.Helper()
			number++
			answers, err := rig.wrapper.ShownResource(ctx, "p1", checkRigConnection, "page", []ShownAsk{{Key: rig.key, Number: number, Tests: nil, Facts: names}})
			require.NoError(t, err)
			require.NotNil(t, answers[0].Resource)
			return answers[0].Resource.Facts
		}

		assert.Empty(t, read(), "nothing is told of a fact that was not named")
		assert.Equal(t, map[string]any{"phase": "Running", "restarts": float64(3), "zones": []any{"a"}},
			read("phase", "restarts", "zones", "ready", "ghost", "name"), "a flag, a fact that the object has none of and the host's own names are not told")

		read("phase")
		told := len(rig.window.heard(&rig.window.labels))
		ingestChanged(rig.open, ingestObservationFacts(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, nil, facts("Running", 4)))
		rig.judge()
		assert.Len(t, rig.window.heard(&rig.window.labels), told, "a fact that was not named changes nothing")
		ingestChanged(rig.open, ingestObservationFacts(rig.open, "one", "uid-1", map[string]resourcev2.Value{}, nil, facts("Failed", 4)))
		rig.judge()
		assert.Len(t, rig.window.heard(&rig.window.labels), told+1, "a named fact that changes is told")
		assert.Equal(t, map[string]any{"phase": "Failed"}, read("phase"))

		_, err := rig.wrapper.ShownResource(ctx, "p1", checkRigConnection, "page", []ShownAsk{{Key: rig.key, Number: 99, Tests: nil, Facts: make([]string, 65)}})
		assert.Error(t, err, "more facts than a type declares are not asked for")
	})
}

// No fact of a sensitive type is told.
func TestNoFactOfASensitiveTypeIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLabelRig(t, func(rig *checkRig) {
			rig.provider.declare("nodes", []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString}}, &resourcev2.HistoryPolicy{Sensitive: true})
		})
		rig.node(nil)
		ctx := context.WithValue(t.Context(), application.WindowKey, rig.window)
		answers, err := rig.wrapper.ShownResource(ctx, "p1", checkRigConnection, "page", []ShownAsk{{Key: rig.key, Number: 1, Tests: nil, Facts: []string{"phase"}}})
		require.NoError(t, err)
		require.NotNil(t, answers[0].Resource)
		assert.Empty(t, answers[0].Resource.Facts)
	})
}
