package signals_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const beta = "beta"

func about() access.Key { return access.Key{Plugin: hubtest.Alpha, Connection: connection} }

func told() access.Key { return access.Key{Plugin: beta, Connection: "b1"} }

func bound() hub.Binding { return hub.Binding{Subject: about(), Provider: told(), Datasource: "ds-1"} }

// wide is a binding of every datasource of the provider, which the claims of a fake that names none are of.
func wide() hub.Binding { return hub.Binding{Subject: about(), Provider: told(), Datasource: ""} }

// documents is the store of a test: what was saved, and how often.
type documents struct {
	mu     sync.Mutex
	held   map[string][]byte
	writes int
	fail   error
	// failName fails the writes of one document.
	failName string
	// gate holds the next write until it is closed, and reached says that it is held.
	gate, reached chan struct{}
}

// holdNext holds the next write until release.
func (d *documents) holdNext() (<-chan struct{}, func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	gate := make(chan struct{})
	d.gate, d.reached = gate, make(chan struct{})
	return d.reached, func() { close(gate) }
}

func newDocuments() *documents { return &documents{held: map[string][]byte{}} }

func (d *documents) Load(name string, limit int) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.held[name]) > limit {
		return nil, errors.New("too large")
	}
	return slices.Clone(d.held[name]), nil
}

func (d *documents) Save(name string, document []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if gate, reached := d.gate, d.reached; gate != nil {
		d.gate = nil
		d.mu.Unlock()
		close(reached)
		<-gate
		d.mu.Lock()
	}
	if d.fail != nil {
		return d.fail
	}
	if name == d.failName {
		return errors.New("disk")
	}
	d.writes++
	d.held[name] = slices.Clone(document)
	return nil
}

func (d *documents) all() map[string][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.held)
}

// settingsProvider is a provider that reads and holds datasource settings.
type settingsProvider struct {
	*hubtest.Fake
	*hubtest.ConfigFake
}

type routed struct {
	hub          *hub.Hub
	saved        *hub.Saved
	store        *documents
	alpha, other *hubtest.Fake
	person       *person
	policy       *rules
	names        map[access.Key][2]string
	providers    hubtest.Providers
}

// newRouted is a hub over a plugin that has the subjects, alpha, and another that can be bound to them, beta, over the store.
func newRouted(t *testing.T, store *documents) *routed {
	t.Helper()
	r := &routed{store: store, alpha: hubtest.NewFake(), other: hubtest.NewFake(), person: &person{yes: true}, policy: &rules{}}
	r.alpha.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
	r.alpha.OnQuery(echo)
	r.other.SetCatalog(catalogOf(beta, "cpu", "memory"))
	r.other.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		var response signals.QueryResponse
		for _, id := range request.Signals {
			response.Frames = append(response.Frames, numeric(hubtest.Source(beta), id, request.Subjects, time.Now().UnixMicro()))
		}
		return response, nil
	})
	var err error
	r.saved, err = hub.NewSaved(store)
	require.NoError(t, err)
	r.names = map[access.Key][2]string{about(): {"Alpha", "first"}, told(): {"Beta", "metrics"}}
	r.providers = hubtest.Providers{hubtest.Alpha: r.alpha, beta: settingsProvider{r.other, hubtest.NewConfigFake(settingsForm(), stored())}}
	r.hub = configured(t, hub.Config{Providers: r.providers, Policy: r.policy, Approver: r.person, Saved: r.saved})
	return r
}

func (r *routed) call(binding hub.Binding) hub.BindCall {
	return hub.BindCall{
		Binding: binding, Current: stillThere,
		Names: func(key access.Key) (string, string, error) {
			if name, ok := r.names[key]; ok {
				return name[0], name[1], nil
			}
			return "", "", errors.New("no such connection")
		},
	}
}

func (r *routed) bind(t *testing.T, binding hub.Binding) error {
	t.Helper()
	return r.hub.AddBinding(t.Context(), window(), r.call(binding))
}

// catalogued is the plugins that the catalog of the subject's connection names signals of.
func (r *routed) catalogued(t *testing.T) []string {
	t.Helper()
	catalog, err := r.hub.Catalog(t.Context(), window(), catalogRequest(connection))
	require.NoError(t, err)
	var out []string
	for _, choice := range catalog.Descriptors {
		for _, claim := range append([]hub.Claim{choice.Selected}, choice.Alternatives...) {
			if !slices.Contains(out, claim.Provider.Plugin) {
				out = append(out, claim.Provider.Plugin)
			}
		}
	}
	slices.Sort(out)
	return out
}

// selected is the plugin that serves a signal of the subject's connection.
func (r *routed) selected(t *testing.T, id string) string {
	t.Helper()
	catalog, err := r.hub.Catalog(t.Context(), window(), catalogRequest(connection))
	require.NoError(t, err)
	for _, choice := range catalog.Descriptors {
		if choice.Selected.Descriptor.ID == id {
			return choice.Selected.Provider.Plugin
		}
	}
	return ""
}

func TestNoBindingWithoutAYes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		r.person.yes = false
		require.ErrorIs(t, r.bind(t, bound()), hub.ErrNotConfirmed)
		require.Len(t, r.person.got, 1)
		question := r.person.got[0]
		assert.Equal(t, hub.ConfigBind, question.Operation)
		assert.Equal(t, beta, question.Plugin, "the holds of a page's noes are by the plugin that would be told")
		assert.Equal(t, "ds-1", question.DatasourceID)
		assert.Equal(t, "main", question.Datasource)
		assert.Equal(t, &hub.BindingQuestion{
			About: hub.NamedConnection{Plugin: hubtest.Alpha, PluginName: "Alpha", Connection: connection, ConnectionName: "first"},
			Told:  hub.NamedConnection{Plugin: beta, PluginName: "Beta", Connection: "b1", ConnectionName: "metrics"},
		}, question.Binding)
		assert.Empty(t, r.store.all())
		assert.Empty(t, r.saved.Bindings(about()))

		r.person.yes, r.person.cannot = false, hub.ErrQuestionTooLong
		require.ErrorIs(t, r.bind(t, bound()), hub.ErrQuestionTooLong)
		assert.Empty(t, r.store.all())
		assert.Equal(t, []string{hubtest.Alpha}, r.catalogued(t))
		assert.Empty(t, r.other.Describes())
	})
}

func TestABindingIsOfADatasourceAndAConnectionThatThereAre(t *testing.T) {
	r := newRouted(t, newDocuments())
	unknown := bound()
	unknown.Datasource = "ds-9"
	require.Equal(t, hub.ClassNotFound, hub.ClassOf(r.bind(t, unknown)))
	nowhere := bound()
	nowhere.Provider.Connection = "gone"
	require.Equal(t, hub.ClassNotFound, hub.ClassOf(r.bind(t, nowhere)))
	itself := bound()
	itself.Provider = about()
	require.Equal(t, hub.ClassInvalid, hub.ClassOf(r.bind(t, itself)))
	for name, bad := range map[string]string{"a control": "c\n1", "a format character": "c\u202e1", "too long": strings.Repeat("c", signals.MaxIDBytes+1), "empty": ""} {
		spoiled := bound()
		spoiled.Provider.Connection = bad
		r.names[spoiled.Provider] = [2]string{"Beta", "x"}
		err := r.bind(t, spoiled)
		require.Error(t, err, name)
		assert.Contains(t, []hub.Class{hub.ClassInvalid, hub.ClassTooLarge}, hub.ClassOf(err), name)
	}
	assert.Empty(t, r.person.got)
	none := bound()
	none.Datasource = ""
	require.NoError(t, r.bind(t, none), "the connection's own source")
	require.NoError(t, r.bind(t, none), "what is bound already is not asked again")
	require.Len(t, r.person.got, 1)
	assert.Empty(t, r.person.got[0].Datasource)
}

func TestABindingNeedsBothConnectionsPermitted(t *testing.T) {
	for name, refusedKey := range map[string]access.Key{"the subject's": about(), "the provider's": told()} {
		t.Run(name, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			caller := window()
			r.policy.refused = map[invocation.Principal]map[access.Key]bool{caller: {refusedKey: true}}
			err := r.hub.AddBinding(t.Context(), caller, r.call(bound()))
			require.Equal(t, hub.ClassDenied, hub.ClassOf(err))
			assert.Empty(t, r.person.got)
		})
		t.Run(name+" while the question stands", func(t *testing.T) {
			r := newRouted(t, newDocuments())
			caller := window()
			r.person.during = func(context.Context, hub.ConfigQuestion) {
				r.policy.mu.Lock()
				defer r.policy.mu.Unlock()
				r.policy.refused = map[invocation.Principal]map[access.Key]bool{caller: {refusedKey: true}}
			}
			err := r.hub.AddBinding(t.Context(), caller, r.call(bound()))
			require.Equal(t, hub.ClassDenied, hub.ClassOf(err))
			assert.Empty(t, r.store.all())
		})
	}
	r := newRouted(t, newDocuments())
	for kind, caller := range map[string]invocation.Principal{
		"host":       invocation.NewScope(invocation.KindHost).Principal(),
		"plugin ui":  invocation.NewScope(invocation.KindPluginUI).Principal(),
		"plugin":     invocation.ForPlugin(hubtest.Alpha).Principal(),
		"agent":      invocation.ForAgent("session").Principal(),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal(),
		"nobody":     {},
	} {
		require.Equal(t, hub.ClassDenied, hub.ClassOf(r.hub.AddBinding(t.Context(), caller, r.call(bound()))), kind)
		require.Equal(t, hub.ClassDenied, hub.ClassOf(r.hub.RemoveBinding(t.Context(), caller, bound())), kind)
		_, err := r.hub.ListBindings(caller, about())
		require.Equal(t, hub.ClassDenied, hub.ClassOf(err), kind)
		require.Equal(t, hub.ClassDenied, hub.ClassOf(r.hub.SetPreference(t.Context(), caller, preferred())), kind)
		_, _, err = r.hub.ListSaved(caller)
		require.Equal(t, hub.ClassDenied, hub.ClassOf(err), kind)
	}
	assert.Empty(t, r.person.got)
}

func TestAQuestionAboutABindingIsEndedByARetirementOfEitherSide(t *testing.T) {
	for name, retired := range map[string]access.Key{"the subject's": about(), "the provider's": told()} {
		t.Run(name, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			r.person.during = func(ctx context.Context, _ hub.ConfigQuestion) {
				r.hub.Retire(retired.Plugin, retired.Connection)
				require.Error(t, ctx.Err())
			}
			require.Equal(t, hub.ClassUnavailable, hub.ClassOf(r.bind(t, bound())))
			assert.Empty(t, r.store.all())
		})
	}
	r := newRouted(t, newDocuments())
	r.person.during = func(context.Context, hub.ConfigQuestion) { require.NoError(t, r.hub.EraseSaved(hubtest.Alpha)) }
	require.Error(t, r.bind(t, bound()))
	assert.Empty(t, r.saved.Bindings(about()), "an uninstall while the question stood")
}

func TestABoundProviderIsAskedAndAnUnboundOneNever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		assert.Equal(t, []string{hubtest.Alpha}, r.catalogued(t))
		_, err := r.hub.Query(t.Context(), window(), ofThing("memory"))
		require.NoError(t, err)
		assert.Empty(t, r.other.Calls(), "an unbound provider is told nothing")

		require.NoError(t, r.bind(t, wide()))
		assert.Equal(t, []string{hubtest.Alpha, beta}, r.catalogued(t))
		_, err = r.hub.Query(t.Context(), window(), ofThing("memory"))
		require.NoError(t, err)
		require.Len(t, r.other.Queries(), 1)
		assert.Equal(t, "b1", r.other.Queries()[0].Connection)

		other := hubtest.Subject(hubtest.Alpha, "c2", "things", "a")
		before := len(r.other.Calls())
		_, err = r.hub.Query(t.Context(), window(), hub.QueryRequest{Subjects: []signals.QuerySubject{other}, Signals: []string{"memory"}, Window: ofThing("memory").Window})
		require.NoError(t, err)
		assert.Len(t, r.other.Calls(), before, "another connection is not bound")
	})
}

func ofThing(ids ...string) hub.QueryRequest {
	return hub.QueryRequest{
		Subjects: []signals.QuerySubject{thing(connection)}, Signals: ids, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: micro(0)}},
	}
}

func TestARemovedBindingStopsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		require.NoError(t, r.bind(t, bound()))
		answer, err := r.hub.Query(t.Context(), window(), ofThing("memory"))
		require.NoError(t, err)
		require.NotEmpty(t, answer.Frames)
		watch, err := r.hub.Observe(window(), hub.ObserveRequest{QueryRequest: ofThing("memory")}, func(context.Context, hub.Answer) {})
		require.NoError(t, err)
		advance(time.Second)

		require.NoError(t, r.hub.RemoveBinding(t.Context(), window(), bound()))
		synctest.Wait()
		select {
		case <-watch.Done():
		default:
			t.Fatal("the watch of the bound provider goes on")
		}
		calls := len(r.other.Calls())
		assert.Equal(t, []string{hubtest.Alpha}, r.catalogued(t))
		answer, err = r.hub.Query(t.Context(), window(), ofThing("memory"))
		require.NoError(t, err)
		require.NoError(t, respond(answer.Frames...).Validate())
		for _, frame := range answer.Frames {
			assert.NotEqual(t, beta, frame.Meta.Source.PluginID, "nothing of it is left in the cache")
		}
		assert.Len(t, r.other.Calls(), calls)
		require.NoError(t, r.hub.RemoveBinding(t.Context(), window(), bound()), "removing what is not there says nothing")

		again, err := hub.NewSaved(r.store)
		require.NoError(t, err)
		assert.Empty(t, again.Bindings(about()))
	})
}

// A binding ends what reads the subject's connection, which a window then opens again.
func TestAChangeEndsTheWatchesOfTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		watch, err := r.hub.Observe(window(), hub.ObserveRequest{QueryRequest: ofThing("cpu")}, func(context.Context, hub.Answer) {})
		require.NoError(t, err)
		advance(time.Second)
		require.NoError(t, r.bind(t, bound()))
		synctest.Wait()
		select {
		case <-watch.Done():
		default:
			t.Fatal("the watch goes on")
		}
	})
}

func TestARemovalThatCannotBeSavedStillStops(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	r.store.fail = errors.New("disk")
	require.Equal(t, hub.ClassFailed, hub.ClassOf(r.hub.RemoveBinding(t.Context(), window(), bound())))
	assert.Empty(t, r.saved.Sources(about()))
}

func TestABindingThatCannotBeSavedIsNotMade(t *testing.T) {
	r := newRouted(t, newDocuments())
	r.store.fail = errors.New("disk")
	require.Equal(t, hub.ClassFailed, hub.ClassOf(r.bind(t, bound())))
	assert.Empty(t, r.saved.Sources(about()))
}

func preferred() hub.Preference {
	return hub.Preference{Subject: about(), Signal: "cpu", Source: told(), Datasource: ""}
}

func TestAPreferenceForAnAbsentSourceFallsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		require.NoError(t, r.bind(t, wide()))
		assert.Equal(t, hubtest.Alpha, r.selected(t, "cpu"))
		require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))
		assert.Equal(t, beta, r.selected(t, "cpu"))

		absent := preferred()
		absent.Datasource = "ds-gone"
		require.NoError(t, r.hub.SetPreference(t.Context(), window(), absent))
		assert.Equal(t, hubtest.Alpha, r.selected(t, "cpu"))
		require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))
		require.NoError(t, r.hub.RemoveBinding(t.Context(), window(), wide()))
		assert.Equal(t, hubtest.Alpha, r.selected(t, "cpu"))
		require.Len(t, r.person.got, 1, "a preference adds no reach and is not asked")

		cleared := preferred()
		cleared.Source = access.Key{}
		require.NoError(t, r.hub.SetPreference(t.Context(), window(), cleared))
		_, saved, err := r.hub.ListSaved(window())
		require.NoError(t, err)
		assert.Empty(t, saved)
	})
}

func TestAListHoldsOnlyWhatItsCallerMayRead(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))
	caller := window()
	bindings, err := r.hub.ListBindings(caller, about())
	require.NoError(t, err)
	assert.Equal(t, []hub.Binding{bound()}, bindings)
	all, preferences, err := r.hub.ListSaved(caller)
	require.NoError(t, err)
	assert.Equal(t, []hub.Binding{bound()}, all)
	assert.Equal(t, []hub.Preference{preferred()}, preferences)

	r.policy.refused = map[invocation.Principal]map[access.Key]bool{caller: {told(): true}}
	bindings, err = r.hub.ListBindings(caller, about())
	require.NoError(t, err)
	assert.Empty(t, bindings)
	all, preferences, err = r.hub.ListSaved(caller)
	require.NoError(t, err)
	assert.Empty(t, all)
	assert.Empty(t, preferences)
	r.policy.refused = map[invocation.Principal]map[access.Key]bool{caller: {about(): true}}
	_, err = r.hub.ListBindings(caller, about())
	assert.Equal(t, hub.ClassDenied, hub.ClassOf(err))
	// A connection that may not be read is left out of the list of all of them.
	all, preferences, err = r.hub.ListSaved(caller)
	require.NoError(t, err)
	assert.Empty(t, all)
	assert.Empty(t, preferences)
	// And nothing of the store was changed by what was left out.
	all, preferences, err = r.hub.ListSaved(window())
	require.NoError(t, err)
	assert.Len(t, all, 1)
	assert.Len(t, preferences, 1)
}

func TestUninstallErasesBothSides(t *testing.T) {
	r := newRouted(t, newDocuments())
	third := access.Key{Plugin: "gamma", Connection: "g1"}
	back := hub.Binding{Subject: told(), Provider: about(), Datasource: ""}
	r.names[third] = [2]string{"Gamma", "g"}
	require.NoError(t, r.bind(t, bound()))
	require.NoError(t, r.bind(t, back))
	require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))
	require.NoError(t, r.hub.SetPreference(t.Context(), window(), hub.Preference{Subject: third, Signal: "cpu", Source: third, Datasource: ""}))

	require.NoError(t, r.hub.EraseSaved(beta))
	again, err := hub.NewSaved(r.store)
	require.NoError(t, err)
	for _, saved := range []*hub.Saved{r.saved, again} {
		assert.Empty(t, saved.Bindings(about()), "named as the provider")
		assert.Empty(t, saved.Bindings(told()), "named as the subject")
		assert.Equal(t, -1, saved.Prefer(about(), "cpu", []signals.Source{{PluginID: beta, ConnectionID: "b1"}}))
		assert.Equal(t, 0, saved.Prefer(third, "cpu", []signals.Source{{PluginID: "gamma", ConnectionID: "g1"}}), "what does not name it stays")
	}
	r.store.fail = errors.New("disk")
	require.Error(t, r.hub.EraseSaved("gamma"), "an erasure that was not saved is tried again by the manager")
}

func TestTheCapsHold(t *testing.T) {
	r := newRouted(t, newDocuments())
	bind := func(subject, connectionID string) error {
		binding := hub.Binding{Subject: access.Key{Plugin: hubtest.Alpha, Connection: subject}, Provider: access.Key{Plugin: beta, Connection: connectionID}}
		r.names[binding.Subject], r.names[binding.Provider] = [2]string{"Alpha", subject}, [2]string{"Beta", connectionID}
		return r.bind(t, binding)
	}
	for i := range hub.MaxBindingsPerConnection {
		require.NoError(t, bind("s0", strconv.Itoa(i)))
	}
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(bind("s0", "more")))
	for i := hub.MaxBindingsPerConnection; i < hub.MaxBindings; i++ {
		require.NoError(t, bind("s"+strconv.Itoa(i/hub.MaxBindingsPerConnection), strconv.Itoa(i)))
	}
	asked := len(r.person.got)
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(bind("last", "x")))
	assert.Len(t, r.person.got, asked, "a person is not asked for what is refused")

	prefer := func(i int) error {
		return r.hub.SetPreference(t.Context(), window(), hub.Preference{Subject: about(), Signal: "s" + strconv.Itoa(i), Source: told(), Datasource: ""})
	}
	for i := range hub.MaxPreferences {
		require.NoError(t, prefer(i))
	}
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(prefer(hub.MaxPreferences)))
	require.NoError(t, prefer(0), "one that is there can be set again")

	// Long ids fill the document before the counts do.
	large := newRouted(t, newDocuments())
	long := strings.Repeat("c", signals.MaxIDBytes-8)
	var err error
	for i := 0; err == nil && i < hub.MaxPreferences; i++ {
		key := access.Key{Plugin: hubtest.Alpha, Connection: long + strconv.Itoa(i)}
		err = large.hub.SetPreference(t.Context(), window(), hub.Preference{Subject: key, Signal: "cpu", Source: key, Datasource: ""})
	}
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(err))
	assert.LessOrEqual(t, len(large.store.all()["routes"]), hub.MaxSavedBytes)
	_, err = hub.NewSaved(large.store)
	require.NoError(t, err)
}

func TestADamagedDocumentIsNotOverwritten(t *testing.T) {
	good := newRouted(t, newDocuments())
	require.NoError(t, good.bind(t, bound()))
	written := string(good.store.all()["routes"])
	for name, damaged := range map[string]string{
		"not JSON":           "{",
		"a member unknown":   strings.Replace(written, "{", `{"later":1,`, 1),
		"a member twice":     strings.Replace(written, `"bindings"`, `"bindings":[],"bindings"`, 1),
		"text after it":      written + "{}",
		"too large":          strings.Repeat(" ", hub.MaxSavedBytes) + written,
		"a control in an id": strings.Replace(written, `"b1"`, "\"b\\n1\"", 1),
		"a format in an id":  strings.Replace(written, `"b1"`, "\"b\u202e1\"", 1),
		"more than the cap":  over(written),
		"another version":    strings.Replace(written, `"version":1`, `"version":2`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			require.NotEqual(t, written, damaged)
			store := newDocuments()
			store.held["routes"] = []byte(damaged)
			saved, err := hub.NewSaved(store)
			require.Error(t, err, "it is reported")
			require.NotNil(t, saved)
			assert.Empty(t, saved.Sources(about()))

			r := newRouted(t, newDocuments())
			broken := configured(t, hub.Config{Providers: hubtest.Providers{}, Policy: r.policy, Approver: r.person, Saved: saved})
			assert.Equal(t, hub.ClassFailed, hub.ClassOf(broken.AddBinding(t.Context(), window(), r.call(bound()))))
			assert.Equal(t, hub.ClassFailed, hub.ClassOf(broken.RemoveBinding(t.Context(), window(), bound())))
			assert.Equal(t, hub.ClassFailed, hub.ClassOf(broken.SetPreference(t.Context(), window(), preferred())))
			_, err = broken.ListBindings(window(), about())
			assert.Equal(t, hub.ClassFailed, hub.ClassOf(err))
			assert.Empty(t, r.person.got)
			assert.Equal(t, damaged, string(store.all()["routes"]))
		})
	}
}

// over is the written document with its one binding repeated past the cap of a connection.
func over(written string) string {
	start, end := strings.Index(written, `"bindings":[`)+len(`"bindings":[`), strings.Index(written, `}}]`)+len(`}}`)
	one := written[start:end]
	many := make([]string, hub.MaxBindingsPerConnection+1)
	for i := range many {
		many[i] = strings.Replace(one, `"b1"`, `"b`+strconv.Itoa(i)+`"`, 1)
	}
	return written[:start] + strings.Join(many, ",") + written[end:]
}

// A plugin that is removed while the document cannot be read is erased from it when it can, before anything of it is used.
func TestAnErasureOfADamagedDocumentIsOwed(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	written := r.store.all()["routes"]
	r.store.held["routes"] = []byte("{")
	saved, err := hub.NewSaved(r.store)
	require.Error(t, err)
	broken := configured(t, hub.Config{Providers: hubtest.Providers{}, Policy: r.policy, Saved: saved})
	require.NoError(t, broken.EraseSaved(beta))
	assert.Equal(t, "{", string(r.store.all()["routes"]))

	r.store.held["routes"] = written // A later host reads it again.
	saved, err = hub.NewSaved(r.store)
	require.NoError(t, err)
	assert.Empty(t, saved.Bindings(about()), "a new plugin under the id inherits nothing")
	saved, err = hub.NewSaved(r.store)
	require.NoError(t, err)
	assert.Empty(t, saved.Bindings(about()))
}

func TestSavedRoutesSurviveARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newDocuments()
		first := newRouted(t, store)
		require.NoError(t, first.bind(t, wide()))
		require.NoError(t, first.hub.SetPreference(t.Context(), window(), preferred()))
		second := newRouted(t, store)
		assert.Equal(t, []hub.Binding{wide()}, second.saved.Bindings(about()))
		assert.Equal(t, beta, second.selected(t, "cpu"))
		assert.Empty(t, second.person.got)
	})
}

// A binding names connections by their ids, as the access rules do: a connection that is renamed keeps it, and one that is made again under the same id has it.
func TestARenamedConnectionKeepsItsBindingAndANewIDHasNone(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	r.names[about()] = [2]string{"Alpha", "renamed"}
	r.hub.Retire(about().Plugin, about().Connection)
	assert.Equal(t, []access.Key{told()}, r.saved.Sources(about()))
	assert.Empty(t, r.saved.Sources(access.Key{Plugin: hubtest.Alpha, Connection: "c1-renamed"}))
	require.NoError(t, r.bind(t, bound()))
	assert.Len(t, r.person.got, 1)
}

// Sources and Prefer are asked on every read, so neither reads or writes the store, even while a change is being written.
func TestReadsDoNoIO(t *testing.T) {
	store := &held{documents: newDocuments(), entered: make(chan struct{}), release: make(chan struct{})}
	saved, err := hub.NewSaved(store)
	require.NoError(t, err)
	h := configured(t, hub.Config{Providers: hubtest.Providers{}, Policy: &rules{}, Saved: saved})
	done := make(chan error, 1)
	go func() { done <- h.SetPreference(context.Background(), window(), preferred()) }()
	<-store.entered
	saved.Sources(about())
	saved.Prefer(about(), "cpu", []signals.Source{{PluginID: beta}, {PluginID: hubtest.Alpha}})
	close(store.release)
	require.NoError(t, <-done)
}

type held struct {
	*documents
	entered, release chan struct{}
}

func (h *held) Save(name string, document []byte) error {
	h.entered <- struct{}{}
	<-h.release
	return h.documents.Save(name, document)
}

// A deleted source takes what named it, and only that: what a list after the delete happens not to name stays, so that a plugin that lists wrongly loses nothing.
func TestADeletedSourceTakesItsOwnBindingsAndChoicesAlone(t *testing.T) {
	second := stored()
	second.ID, second.Name = "ds-2", "second"
	for name, listedAfter := range map[string][]signals.Datasource{"an empty list": nil, "a list without a live source": {stored()}} {
		t.Run(name, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			fake := hubtest.NewConfigFake(settingsForm(), stored(), second)
			r.providers[beta] = settingsProvider{r.other, fake}
			other, third := access.Key{Plugin: hubtest.Alpha, Connection: "other"}, access.Key{Plugin: hubtest.Alpha, Connection: "third"}
			r.names[other], r.names[third] = [2]string{"Alpha", "other"}, [2]string{"Alpha", "third"}
			require.NoError(t, r.bind(t, bound()))
			live := hub.Binding{Subject: other, Provider: told(), Datasource: "ds-2"}
			require.NoError(t, r.bind(t, live))
			every := hub.Binding{Subject: third, Provider: told(), Datasource: ""}
			require.NoError(t, r.bind(t, every))
			require.NoError(t, r.hub.SetPreference(t.Context(), window(), hub.Preference{Subject: about(), Signal: "cpu", Source: told(), Datasource: "ds-1"}))
			// The host reads the list before the delete, to name what it asks about: the list goes wrong with the delete.
			fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				var unscripted signals.ConfigureResponse
				if request.Delete != nil {
					fake.Datasources(listedAfter...)
				}
				return unscripted, nil
			})

			_, err := r.hub.Configure(t.Context(), window(), hub.ConfigCall{
				Plugin: beta, Request: signals.ConfigureRequest{Connection: "b1", Delete: &signals.DeleteDatasource{ID: "ds-1"}}, Current: stillThere,
			})
			require.NoError(t, err)

			bindings, preferences, err := r.hub.ListSaved(window())
			require.NoError(t, err)
			assert.ElementsMatch(t, []hub.Binding{live, every}, bindings)
			assert.Empty(t, preferences)
		})
	}
}
