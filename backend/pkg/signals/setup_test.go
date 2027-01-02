package signals_test

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	sourceURL    = "https://metrics.example/api"
	sourceOrigin = "https://metrics.example:443"
	savedSignIn  = "saved-sign-in"
	otherSignIn  = "other-sign-in"
)

func typedForm() signals.Form {
	text := func(name string, kind signals.SettingType) signals.SettingField {
		return signals.SettingField{Name: name, Display: name, Help: "", Type: kind, Required: false, Choices: nil}
	}
	field := func(name string, required bool) signals.SourceField {
		return signals.SourceField{Name: name, Required: required, Help: "", Example: ""}
	}
	kind := func(id string, tries bool, fields ...signals.SourceField) signals.SourceType {
		return signals.SourceType{
			ID: id, Name: id, Description: "", Icon: "", Kinds: []signals.Kind{signals.KindSeries}, Fields: fields,
			CredentialSlots: nil, SignInRequired: false, TriesSignIn: tries,
		}
	}
	return signals.Form{
		Fields: []signals.SettingField{
			text("url", signals.SettingURL), text("username", signals.SettingText), text("note", signals.SettingText), text("uid", signals.SettingText),
		},
		CredentialSlots: []signals.CredentialSlot{{Name: "token", Origins: nil}, {Name: "pinned", Origins: []string{pinned}}},
		Types: []signals.SourceType{
			kind("prom", true, field("url", true), field("username", false), field("note", false), field("uid", false)),
			kind("other", true, field("url", true), field("username", false), field("note", false), field("uid", false)),
			kind("plain", false, field("url", true)),
		},
	}
}

// store is the plugin's side of the datasources: what is saved and removed is kept, and a test says what a save, a removal and a test do.
type store struct {
	// named, where set, is the name that the plugin stores a datasource under.
	named string
	*hubtest.ConfigFake
	mu     sync.Mutex
	held   []signals.Datasource
	save   func(context.Context, signals.Datasource) error
	saved  func(signals.Datasource)
	remove func(string) error
	test   func(context.Context, signals.Datasource) (*signals.TestResult, error)
}

func newStore(form signals.Form, held ...signals.Datasource) *store {
	out := &store{ConfigFake: hubtest.NewConfigFake(form), held: held}
	out.OnConfigure(out.configure)
	return out
}

func (s *store) datasources() []signals.Datasource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.held)
}

func (s *store) configure(ctx context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	var out signals.ConfigureResponse
	switch {
	case request.List != nil:
		out.List = &signals.DatasourceList{Datasources: s.datasources()}
	case request.Save != nil:
		if s.save != nil {
			if err := s.save(ctx, *request.Save); err != nil {
				return out, err
			}
		}
		s.mu.Lock()
		s.held = append(s.held, *request.Save)
		s.mu.Unlock()
		if s.saved != nil {
			s.saved(*request.Save)
		}
		out.Saved = new(*request.Save)
		if s.named != "" {
			out.Saved.Name = s.named
		}
	case request.Delete != nil:
		if s.remove != nil {
			if err := s.remove(request.Delete.ID); err != nil {
				return out, err
			}
		}
		s.mu.Lock()
		s.held = slices.DeleteFunc(s.held, func(d signals.Datasource) bool { return d.ID == request.Delete.ID })
		s.mu.Unlock()
		out.Deleted = &signals.Deleted{}
	case request.Test != nil:
		if s.test != nil {
			result, err := s.test(ctx, *request.Test)
			out.Test = result
			return out, err
		}
	}
	return out, nil
}

// loan is one lease that was opened for a test.
type loan struct {
	plugin, datasource, slot, origin, id, typeID string
	material                                     string
	ended                                        bool
}

// signIns is the host's side of the sign-ins in a test.
type signIns struct {
	mu    sync.Mutex
	lends bool
	saved map[string]string
	// revisions counts the changes of the secret of a saved sign-in.
	revisions map[string]uint64
	bound     map[string]string
	loans     []*loan
	withheld  func(string, string) bool
	// at says what a step does beside its work: "keep" and "bind" may fail or end the run of the host.
	at    func(step string) error
	asked int
}

func newSignIns() *signIns {
	return &signIns{lends: true, saved: map[string]string{savedSignIn: "Prod token", otherSignIn: "Other token"}, revisions: map[string]uint64{}, bound: map[string]string{}}
}

func (s *signIns) step(name string) error {
	if s.at == nil {
		return nil
	}
	return s.at(name)
}

func (s *signIns) Lends(string) bool { return s.lends }

// signedIn is when each saved sign-in of a test was saved.
func signedIn() time.Time { return time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC) }

func (s *signIns) Saved(_ context.Context, _, _, id string) (hub.SavedSignIn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	name, found := s.saved[id]
	if !found {
		return hub.SavedSignIn{}, hub.NewError(hub.ClassNotFound)
	}
	return hub.SavedSignIn{Name: name, Type: credential.TypeBearer, Created: signedIn(), Revision: s.revisions[id]}, nil
}

func (s *signIns) Typed(_, _, typeID string, material credential.Material) error {
	s.asked++
	if typeID != credential.TypeBearer || len(material) == 0 {
		return hub.NewError(hub.ClassInvalid)
	}
	return nil
}

func (s *signIns) Lend(plugin, datasource, slot, origin, id, typeID string, material credential.Material) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, _ := credential.ReadBearer(material)
	lent := &loan{plugin: plugin, datasource: datasource, slot: slot, origin: origin, id: id, typeID: typeID, material: string(token), ended: false}
	s.loans = append(s.loans, lent)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		lent.ended = true
	}, nil
}

func (s *signIns) lent() []loan {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]loan, len(s.loans))
	for i, one := range s.loans {
		out[i] = *one
	}
	return out
}

func (s *signIns) NewID(context.Context) (string, error) { return "new-sign-in", nil }

func (s *signIns) Keep(_ context.Context, id, _, name string, _ credential.Material) error {
	if err := s.step("before keep"); err != nil {
		return err
	}
	s.mu.Lock()
	s.saved[id] = name
	s.mu.Unlock()
	return s.step("keep")
}

func (s *signIns) Discard(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.saved, id)
	return nil
}

func (s *signIns) Bind(_ context.Context, _, datasource, _, id string) error {
	if err := s.step("before bind"); err != nil {
		return err
	}
	s.mu.Lock()
	s.bound[datasource] = id
	s.mu.Unlock()
	return s.step("bind")
}

func (s *signIns) Bound(_ context.Context, _, datasource, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bound[datasource], nil
}

func (s *signIns) Unbind(_ context.Context, _, datasource string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.bound, datasource)
}

func (s *signIns) Withhold(unfinished func(string, string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.withheld = unfinished
}

// switched is a store of documents whose writes a test can refuse, or end the run of the host after.
type switched struct {
	*documents
	save func(name string, document []byte) error
}

func (s switched) Save(name string, document []byte) error {
	if s.save != nil {
		return s.save(name, document)
	}
	return s.documents.Save(name, document)
}

type drafting struct {
	hub     *hub.Hub
	plugin  *store
	person  *person
	signIns *signIns
	docs    *documents
	saved   *hub.Saved
	caller  invocation.Principal
	found   hubtest.Providers
	policy  *rules
	refuses func(string, signals.Datasource) *signals.TestResult
}

func newDrafting(t *testing.T) *drafting {
	t.Helper()
	out := &drafting{
		plugin: newStore(typedForm()), person: &person{yes: true}, signIns: newSignIns(),
		docs: &documents{held: map[string][]byte{}}, caller: window(), policy: &rules{},
	}
	out.found = hubtest.Providers{hubtest.Alpha: out.plugin, hubtest.Beta: hubtest.NewFake()}
	out.start(t, out.docs)
	return out
}

// start is a run of the host over what an earlier one left.
func (d *drafting) start(t *testing.T, documents hub.SavedStore) {
	t.Helper()
	saved, err := hub.NewSaved(documents)
	require.NoError(t, err)
	d.saved = saved
	d.hub = configured(t, hub.Config{Providers: d.found, Policy: d.policy, Approver: d.person, Saved: saved, Refuses: d.refuses})
	d.hub.SetSignIns(t.Context(), d.signIns)
}

func draft(pairs ...string) signals.Datasource {
	if len(pairs) == 0 {
		pairs = []string{"url", sourceURL}
	}
	return signals.Datasource{ID: "", Name: "main", Values: settings(pairs...), CredentialSlot: "token", Type: "prom"}
}

func withSaved() *hub.SignIn { return &hub.SignIn{Credential: savedSignIn} }

func typed() *hub.SignIn {
	return &hub.SignIn{Type: credential.TypeBearer, Name: "typed one", Material: credential.Bearer([]byte("typed-token-value"))}
}

func pluginNames(key access.Key) (string, string, error) {
	return "Grafana " + key.Plugin, "conn " + key.Connection, nil
}

func sourceCall(source signals.Datasource, signIn *hub.SignIn) hub.SourceCall {
	return hub.SourceCall{Plugin: hubtest.Alpha, Connection: connection, Source: source, SignIn: signIn, Current: stillThere, Names: pluginNames}
}

func (d *drafting) try(t *testing.T, source signals.Datasource, signIn *hub.SignIn) (signals.TestResult, error) {
	t.Helper()
	return d.hub.TrySource(t.Context(), d.caller, sourceCall(source, signIn))
}

func subjectKey() access.Key { return access.Key{Plugin: hubtest.Beta, Connection: connection} }

func shares() []hub.Share {
	return []hub.Share{{Subject: subjectKey(), Values: []hub.BindingValue{{Name: "cluster", Value: "prod"}}}}
}

func (d *drafting) setUp(t *testing.T, signIn *hub.SignIn, share []hub.Share) (signals.Datasource, error) {
	t.Helper()
	source := draft()
	if signIn == nil {
		source.CredentialSlot = ""
	}
	return d.hub.SetUpSource(t.Context(), d.caller, hub.SetUpCall{SourceCall: sourceCall(source, signIn), Share: share})
}

func (d *drafting) tests() []signals.Datasource {
	var out []signals.Datasource
	for _, request := range d.plugin.Requests() {
		if request.Test != nil {
			out = append(out, *request.Test)
		}
	}
	return out
}

func (d *drafting) bindings(t *testing.T) []hub.Binding {
	t.Helper()
	out, err := d.hub.ListBindings(d.caller, subjectKey())
	require.NoError(t, err)
	return out
}

func (d *drafting) list(t *testing.T) []signals.Datasource {
	t.Helper()
	response, err := d.hub.Configure(t.Context(), d.caller, call(signals.ConfigureRequest{List: &signals.ListDatasources{}}))
	require.NoError(t, err)
	return response.List.Datasources
}

// nothingLeft says that nothing of a set-up stands: no datasource, no binding, no typed sign-in, no sharing and nothing owed.
func (d *drafting) nothingLeft(t *testing.T) {
	t.Helper()
	assert.Empty(t, d.plugin.datasources(), "datasource")
	assert.Empty(t, d.signIns.bound, "binding")
	assert.NotContains(t, d.signIns.saved, "new-sign-in", "typed sign-in")
	assert.Equal(t, "Prod token", d.signIns.saved[savedSignIn], "a saved sign-in is never removed")
	assert.Empty(t, d.bindings(t), "sharing")
	assert.NotContains(t, string(d.docs.held["setups"]), `"datasource"`, "nothing is owed")
}

func TestASavedSignInIsNotSentWithoutAYes(t *testing.T) {
	d := newDrafting(t)
	d.person.yes = false
	_, err := d.try(t, draft(), withSaved())
	require.ErrorIs(t, err, hub.ErrNotConfirmed)
	require.Len(t, d.person.got, 1)
	require.Empty(t, d.signIns.lent())
	require.Empty(t, d.tests())
}

func TestASavedSignInAsksWithTheAddressAndThePluginAndIsLentForTheCall(t *testing.T) {
	d := newDrafting(t)
	d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) {
		require.Len(t, d.signIns.lent(), 1)
		assert.False(t, d.signIns.lent()[0].ended, "the lease stands while the test runs")
		return &signals.TestResult{OK: true}, nil
	}
	result, err := d.try(t, draft(), withSaved())
	require.NoError(t, err)
	require.True(t, result.OK)

	require.Len(t, d.person.got, 1)
	question := d.person.got[0]
	assert.Equal(t, hub.ConfigSendSignIn, question.Operation)
	assert.Equal(t, &hub.QuestionSignIn{Name: "Prod token", Typed: false, Type: credential.TypeBearer, Created: signedIn()}, question.SignIn)
	assert.Equal(t, "Grafana alpha", question.PluginName)
	require.Len(t, question.Settings, 1)
	assert.Equal(t, sourceURL, question.Settings[0].Value)
	assert.Equal(t, []string{sourceOrigin}, question.Settings[0].URLOrigins)

	sent := d.tests()
	require.Len(t, sent, 1)
	require.NotEmpty(t, sent[0].ID)
	assert.Equal(t, "token", sent[0].CredentialSlot)
	assert.Equal(t, "prom", sent[0].Type)
	require.Equal(t, []loan{{
		plugin: hubtest.Alpha, datasource: sent[0].ID, slot: "token", origin: sourceOrigin, id: savedSignIn, typeID: "", material: "", ended: true,
	}}, d.signIns.lent())
}

func TestEachTryHasAFreshIDThatNoWindowGives(t *testing.T) {
	d := newDrafting(t)
	for range 2 {
		_, err := d.try(t, draft(), withSaved())
		require.NoError(t, err)
	}
	require.NotEqual(t, d.tests()[0].ID, d.tests()[1].ID)
	named := draft()
	named.ID = "ds-1"
	_, err := d.try(t, named, withSaved())
	require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
	require.Len(t, d.tests(), 2)
}

func TestAYesHoldsForTenMinutesAndForExactlyWhatWasShown(t *testing.T) {
	require.Equal(t, 10*time.Minute, hub.SignInYes)
	synctest.Test(t, func(t *testing.T) {
		d := newDrafting(t)
		again := func() int {
			before := len(d.person.got)
			_, err := d.try(t, draft(), withSaved())
			require.NoError(t, err)
			return len(d.person.got) - before
		}
		require.Equal(t, 1, again())
		require.Zero(t, again(), "the same again")
		time.Sleep(hub.SignInYes - time.Second)
		require.Zero(t, again())
		time.Sleep(time.Second)
		require.Equal(t, 1, again(), "ten minutes after the yes, not after the last use")

		changes := map[string]func(*signals.Datasource, **hub.SignIn){
			"address":  func(s *signals.Datasource, _ **hub.SignIn) { *s = draft("url", "https://metrics.example/other") },
			"host":     func(s *signals.Datasource, _ **hub.SignIn) { *s = draft("url", "https://elsewhere.example/api") },
			"port":     func(s *signals.Datasource, _ **hub.SignIn) { *s = draft("url", "https://metrics.example:8443/api") },
			"scheme":   func(s *signals.Datasource, _ **hub.SignIn) { *s = draft("url", "http://metrics.example/api") },
			"username": func(s *signals.Datasource, _ **hub.SignIn) { *s = draft("url", sourceURL, "username", "7") },
			"UID":      func(s *signals.Datasource, _ **hub.SignIn) { *s = draft("url", sourceURL, "uid", "abc") },
			"sign-in":  func(_ *signals.Datasource, in **hub.SignIn) { (*in).Credential = otherSignIn },
			"slot":     func(s *signals.Datasource, _ **hub.SignIn) { s.CredentialSlot = "pinned" },
			"type":     func(s *signals.Datasource, _ **hub.SignIn) { s.Type = "other" },
		}
		for name, change := range changes {
			source, signIn := draft(), withSaved()
			change(&source, &signIn)
			before := len(d.person.got)
			_, err := d.try(t, source, signIn)
			require.NoError(t, err, name)
			assert.Len(t, d.person.got, before+1, name)
		}
		require.Zero(t, again(), "what was allowed stays allowed beside them")

		d.caller = window()
		require.Equal(t, 1, again(), "another window")
		d.hub.ForgetWindow(d.caller)
		require.Equal(t, 1, again(), "a window that was retired")
		d.hub.Retire(hubtest.Alpha, "")
		require.Equal(t, 1, again(), "a plugin that stopped")

		d.found[hubtest.Beta] = newStore(typedForm())
		other := sourceCall(draft(), withSaved())
		other.Plugin = hubtest.Beta
		before := len(d.person.got)
		_, err := d.hub.TrySource(t.Context(), d.caller, other)
		require.NoError(t, err)
		assert.Len(t, d.person.got, before+1, "another plugin")
	})
}

func TestATypedSignInAndNoneAskAsATestDoes(t *testing.T) {
	t.Run("typed", func(t *testing.T) {
		d := newDrafting(t)
		for range 2 {
			_, err := d.try(t, draft(), typed())
			require.NoError(t, err)
		}
		require.Len(t, d.person.got, 2)
		assert.Equal(t, hub.ConfigTest, d.person.got[0].Operation)
		assert.Equal(t, &hub.QuestionSignIn{Name: "typed one", Typed: true}, d.person.got[0].SignIn)
		assert.Equal(t, sourceURL, d.person.got[0].Settings[0].Value)
		lent := d.signIns.lent()
		require.Len(t, lent, 2)
		assert.Equal(t, "typed-token-value", lent[0].material)
		assert.Empty(t, lent[0].id)
		assert.True(t, lent[0].ended)
	})
	t.Run("none", func(t *testing.T) {
		d := newDrafting(t)
		source := draft()
		source.CredentialSlot = ""
		for range 2 {
			_, err := d.try(t, source, nil)
			require.NoError(t, err)
		}
		require.Len(t, d.person.got, 2)
		assert.Equal(t, hub.ConfigTest, d.person.got[0].Operation)
		assert.Nil(t, d.person.got[0].SignIn)
		sent := d.tests()[0]
		assert.Empty(t, sent.ID)
		assert.Empty(t, sent.CredentialSlot)
		assert.Equal(t, "prom", sent.Type)
		require.Empty(t, d.signIns.lent())
	})
}

func TestTheHostHoldsASourceToTheFormItself(t *testing.T) {
	cases := map[string]struct {
		source func() signals.Datasource
		signIn *hub.SignIn
		class  hub.Class
	}{
		"no type":                  {func() signals.Datasource { s := draft(); s.Type = ""; return s }, withSaved(), hub.ClassInvalid},
		"a type that tries none":   {func() signals.Datasource { s := draft(); s.Type = "plain"; return s }, withSaved(), hub.ClassUnsupported},
		"a type that is not there": {func() signals.Datasource { s := draft(); s.Type = "nowhere"; return s }, withSaved(), hub.ClassInvalid},
		"another type's field": {func() signals.Datasource {
			s := draft("url", sourceURL, "note", "x")
			s.Type, s.CredentialSlot = "plain", ""
			return s
		}, nil, hub.ClassInvalid},
		"off the pin": {func() signals.Datasource {
			s := draft("url", mirrorURL)
			s.CredentialSlot = "pinned"
			return s
		}, withSaved(), hub.ClassInvalid},
		"a sign-in and no slot":  {func() signals.Datasource { s := draft(); s.CredentialSlot = ""; return s }, withSaved(), hub.ClassInvalid},
		"a slot and no sign-in":  {func() signals.Datasource { return draft() }, nil, hub.ClassInvalid},
		"a sign-in that is gone": {func() signals.Datasource { return draft() }, &hub.SignIn{Credential: "gone"}, hub.ClassNotFound},
		"a secret in the address": {func() signals.Datasource {
			return draft("url", "https://metrics.example/ghp_0123456789abcdef0123456789abcdef/api")
		}, withSaved(), hub.ClassInvalid},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			d := newDrafting(t)
			_, err := d.try(t, test.source(), test.signIn)
			require.Equal(t, test.class, hub.ClassOf(err), "%v", err)
			require.Empty(t, d.person.got)
			require.Empty(t, d.signIns.lent())
			require.Empty(t, d.tests())
		})
	}
	t.Run("a save or a test with no type, of a form with types", func(t *testing.T) {
		for name, request := range map[string]signals.ConfigureRequest{"save": {Save: newSource()}, "test": {Test: newSource()}} {
			d := newDrafting(t)
			source := draft()
			source.Type = ""
			if name == "save" {
				request.Save = &source
			} else {
				request.Test = &source
			}
			_, err := d.hub.Configure(t.Context(), d.caller, call(request))
			assert.Equal(t, hub.ClassInvalid, hub.ClassOf(err), name)
			assert.Empty(t, d.person.got, name)
		}
	})
}

// What a built-in would refuse for its address is refused before anyone is asked about it, and before anything is lent or sent.
func TestARefusedAddressIsNotAskedAbout(t *testing.T) {
	refusal := signals.TestResult{Issues: []signals.SettingIssue{{Field: "url", Code: signals.IssueInvalid}}}
	d := newDrafting(t)
	d.refuses = func(plugin string, _ signals.Datasource) *signals.TestResult {
		assert.Equal(t, hubtest.Alpha, plugin)
		return &refusal
	}
	d.start(t, d.docs)

	got, err := d.try(t, draft(), withSaved())
	require.NoError(t, err)
	assert.Equal(t, refusal, got)
	_, err = d.setUp(t, withSaved(), nil)
	assert.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
	source := draft()
	source.ID = "ds-1"
	_, err = d.hub.Configure(t.Context(), d.caller, call(signals.ConfigureRequest{Save: &source}))
	assert.Equal(t, hub.ClassInvalid, hub.ClassOf(err))

	assert.Empty(t, d.person.got)
	assert.Empty(t, d.signIns.lent())
	assert.Empty(t, d.tests())
}

func TestOnlyABuiltInIsGivenASignInToTry(t *testing.T) {
	d := newDrafting(t)
	d.signIns.lends = false
	_, err := d.try(t, draft(), withSaved())
	require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
	require.Empty(t, d.person.got)
	require.Empty(t, d.signIns.lent())
	require.Empty(t, d.tests())

	response, err := d.hub.Configure(t.Context(), d.caller, call(signals.ConfigureRequest{Settings: &signals.ReadSettings{}}))
	require.NoError(t, err)
	for _, kind := range response.Settings.Types {
		assert.False(t, kind.TriesSignIn, "%s: a plugin process is not believed", kind.ID)
	}
}

func TestTheFormIsReadAgainAfterTheQuestion(t *testing.T) {
	changes := map[string]func(*signals.Form){
		"the type tries none": func(f *signals.Form) { f.Types[0].TriesSignIn = false },
		"the type is gone":    func(f *signals.Form) { f.Types = f.Types[1:] },
		"the slot is pinned":  func(f *signals.Form) { f.CredentialSlots[0].Origins = []string{pinned} },
		"the slot is gone":    func(f *signals.Form) { f.CredentialSlots = f.CredentialSlots[1:] },
	}
	for name, change := range changes {
		for operation, run := range map[string]func(*drafting) error{
			"try":    func(d *drafting) error { _, err := d.try(t, draft(), withSaved()); return err },
			"set up": func(d *drafting) error { _, err := d.setUp(t, withSaved(), shares()); return err },
		} {
			t.Run(operation+", "+name, func(t *testing.T) {
				d := newDrafting(t)
				form := typedForm()
				d.plugin.ConfigFake = hubtest.NewConfigFake(form)
				d.plugin.OnConfigure(func(ctx context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
					if request.Settings != nil {
						return signals.ConfigureResponse{Settings: new(form)}, nil
					}
					return d.plugin.configure(ctx, request)
				})
				d.person.during = func(context.Context, hub.ConfigQuestion) {
					form = typedForm()
					change(&form)
				}
				require.Error(t, run(d))
				require.Empty(t, d.signIns.lent())
				require.Empty(t, d.tests())
				require.Empty(t, d.plugin.datasources())
			})
		}
	}
}

func TestTheLeaseEndsWithTheCallHoweverItEnds(t *testing.T) {
	ends := map[string]func(*drafting, context.CancelFunc){
		"the plugin stopped":    func(d *drafting, _ context.CancelFunc) { d.hub.Retire(hubtest.Alpha, "") },
		"the window closed":     func(d *drafting, _ context.CancelFunc) { d.hub.ForgetWindow(d.caller) },
		"the caller gave up":    func(_ *drafting, cancel context.CancelFunc) { cancel() },
		"the time of it is up":  func(*drafting, context.CancelFunc) { time.Sleep(hub.RowsDeadline + hub.DeadlineGrace) },
		"the test itself fails": nil,
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDrafting(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				during := make(chan bool, 1)
				d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) {
					if end == nil {
						return nil, errors.New("failed")
					}
					end(d, cancel)
					synctest.Wait()
					// A provider that does not listen to its context: the lease is dead while the call is still inside it.
					during <- d.signIns.lent()[0].ended
					return &signals.TestResult{OK: true}, nil
				}
				_, err := d.hub.TrySource(ctx, d.caller, sourceCall(draft(), withSaved()))
				require.Error(t, err)
				require.True(t, d.signIns.lent()[0].ended)
				if end != nil {
					require.True(t, <-during, "ended at once")
				}
			})
		})
	}
}

func TestWhatATestAnswersIsHeldToTheFormAndTheSlot(t *testing.T) {
	findings := func(field string) *signals.TestResult {
		return &signals.TestResult{
			OK: true,
			Checks: []signals.TestCheck{
				{Step: signals.CheckAnswered, Result: signals.CheckPassed, Milliseconds: 1},
				{Step: signals.CheckSignedIn, Result: signals.CheckPassed, Milliseconds: 1},
			},
			Choices: &signals.TestChoices{Field: field, Choices: []signals.TestChoice{
				{Value: "one", Name: "One"},
				{Value: "two", Name: "the key ghp_0123456789abcdef0123456789abcdef"},
				{Value: "x ghp_0123456789abcdef0123456789abcdef", Name: "Three"},
			}},
		}
	}
	t.Run("a choice that reads as a credential is left out", func(t *testing.T) {
		d := newDrafting(t)
		d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) { return findings("uid"), nil }
		result, err := d.try(t, draft(), withSaved())
		require.NoError(t, err)
		require.NotNil(t, result.Choices)
		require.Equal(t, []signals.TestChoice{{Value: "one", Name: "One"}}, result.Choices.Choices)
		require.True(t, result.Choices.More)
		require.Len(t, result.Checks, 2)
	})
	for name, field := range map[string]string{"of a URL": "url", "of no field": "nowhere", "of another type's field": "note"} {
		t.Run("choices "+name, func(t *testing.T) {
			d := newDrafting(t)
			d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) { return findings(field), nil }
			source := draft()
			if field == "note" {
				source.Type, source.CredentialSlot = "plain", ""
			}
			var signIn *hub.SignIn
			if source.CredentialSlot != "" {
				signIn = withSaved()
			}
			result, err := d.try(t, source, signIn)
			require.NoError(t, err)
			require.Nil(t, result.Choices)
		})
	}
	t.Run("an issue of a field that the form does not have", func(t *testing.T) {
		d := newDrafting(t)
		d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) {
			return &signals.TestResult{OK: false, Issues: []signals.SettingIssue{{Field: "nowhere", Code: signals.IssueInvalid}}}, nil
		}
		_, err := d.try(t, draft(), withSaved())
		require.Equal(t, hub.ClassFailed, hub.ClassOf(err))
	})
	t.Run("a saved source with no slot says nothing of a sign-in", func(t *testing.T) {
		d := newDrafting(t)
		saved := draft()
		saved.ID, saved.CredentialSlot = "ds-1", ""
		d.plugin.held = []signals.Datasource{saved}
		d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) { return findings("uid"), nil }
		response, err := d.hub.Configure(t.Context(), d.caller, call(signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}))
		require.NoError(t, err)
		require.Equal(t, []signals.TestCheck{{Step: signals.CheckAnswered, Result: signals.CheckPassed, Milliseconds: 1}}, response.Test.Checks)
		require.Len(t, response.Test.Choices.Choices, 1)
	})
}

func TestOnlyAWindowTriesAndSetsUp(t *testing.T) {
	principals := map[string]invocation.Principal{
		"host":       invocation.NewScope(invocation.KindHost).Principal(),
		"plugin ui":  invocation.NewScope(invocation.KindPluginUI).Principal(),
		"plugin":     invocation.ForPlugin(hubtest.Alpha).Principal(),
		"agent":      invocation.ForAgent("session").Principal(),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal(),
		"nobody":     {},
	}
	for kind, caller := range principals {
		t.Run(kind, func(t *testing.T) {
			d := newDrafting(t)
			d.caller = caller
			_, tried := d.try(t, draft(), withSaved())
			_, made := d.setUp(t, withSaved(), shares())
			require.Equal(t, hub.ClassDenied, hub.ClassOf(tried))
			require.Equal(t, hub.ClassDenied, hub.ClassOf(made))
			require.Empty(t, d.plugin.Requests())
			require.Empty(t, d.person.got)
			require.Zero(t, d.signIns.asked)
		})
	}
	t.Run("a window that may not read a shared connection", func(t *testing.T) {
		d := newDrafting(t)
		d.policy.refuse(d.caller, subjectKey())
		_, err := d.setUp(t, withSaved(), shares())
		require.Equal(t, hub.ClassDenied, hub.ClassOf(err))
		require.Empty(t, d.plugin.Requests())
		require.Empty(t, d.person.got)
	})
}

func TestASetUpSavesBindsAndSharesAfterOneQuestion(t *testing.T) {
	for name, signIn := range map[string]*hub.SignIn{"saved": withSaved(), "typed": typed(), "none": nil} {
		t.Run(name, func(t *testing.T) {
			d := newDrafting(t)
			made, err := d.setUp(t, signIn, shares())
			require.NoError(t, err)
			require.Len(t, d.person.got, 1)
			question := d.person.got[0]
			assert.Equal(t, hub.ConfigSetUp, question.Operation)
			require.Len(t, question.Shares, 1)
			assert.Equal(t, "Grafana beta", question.Shares[0].About.PluginName)
			assert.Equal(t, shares()[0].Values, question.Shares[0].Values)

			require.Equal(t, []signals.Datasource{made}, d.plugin.datasources())
			assert.Equal(t, "prom", made.Type)
			assert.Equal(t, []hub.Binding{{
				Subject: subjectKey(), Provider: alphaKey(), Datasource: made.ID, Values: shares()[0].Values,
			}}, d.bindings(t))
			switch name {
			case "saved":
				assert.Equal(t, map[string]string{made.ID: savedSignIn}, d.signIns.bound)
				assert.Equal(t, &hub.QuestionSignIn{Name: "Prod token", Typed: false, Type: credential.TypeBearer, Created: signedIn()}, question.SignIn)
			case "typed":
				assert.Equal(t, map[string]string{made.ID: "new-sign-in"}, d.signIns.bound)
				assert.Equal(t, "typed one", d.signIns.saved["new-sign-in"])
			default:
				assert.Empty(t, d.signIns.bound)
				assert.Nil(t, question.SignIn)
			}
			require.Empty(t, d.signIns.lent())
			assert.NotContains(t, string(d.docs.held["setups"]), `"datasource"`)
			assert.NotContains(t, string(d.docs.held["setups"])+string(d.docs.held["routes"]), "typed-token-value")
			assert.False(t, d.signIns.withheld(hubtest.Alpha, made.ID))
			assert.Equal(t, []signals.Datasource{made}, d.list(t))
		})
	}
}

func TestANoLeavesNothing(t *testing.T) {
	d := newDrafting(t)
	d.person.yes = false
	_, err := d.setUp(t, typed(), shares())
	require.ErrorIs(t, err, hub.ErrNotConfirmed)
	require.Empty(t, d.docs.held)
	d.nothingLeft(t)
}

func TestAPartThatFailsUndoesTheOthers(t *testing.T) {
	broken := errors.New("broken")
	parts := map[string]func(*drafting){
		"keeping the typed sign-in":  func(d *drafting) { d.signIns.at = failAt("before keep", broken) },
		"keeping, after it was kept": func(d *drafting) { d.signIns.at = failAt("keep", broken) },
		"saving": func(d *drafting) {
			d.plugin.save = func(context.Context, signals.Datasource) error { return broken }
		},
		"binding": func(d *drafting) { d.signIns.at = failAt("bind", broken) },
		"sharing": func(d *drafting) {
			d.start(t, switched{documents: d.docs, save: func(name string, document []byte) error {
				if name == "routes" {
					return broken
				}
				return d.docs.Save(name, document)
			}})
		},
		"the plugin stopping before the sharing": func(d *drafting) {
			d.signIns.at = func(step string) error {
				if step == "bind" {
					d.hub.Retire(hubtest.Alpha, "")
				}
				return nil
			}
		},
	}
	for name, breaks := range parts {
		t.Run(name, func(t *testing.T) {
			d := newDrafting(t)
			breaks(d)
			_, err := d.setUp(t, typed(), shares())
			require.ErrorIs(t, err, hub.ErrNotSetUp)
			// A save whose outcome is not known is removed now, and again at the next operation.
			d.plugin.save = nil
			d.list(t)
			d.nothingLeft(t)
		})
	}
}

func failAt(step string, err error) func(string) error {
	return func(at string) error {
		if at == step {
			return err
		}
		return nil
	}
}

// A set-up binds one datasource, which ends the sharing of every datasource of the same two connections. One that fails leaves it.
func TestAFailedSetUpLeavesWhatWasSharedBefore(t *testing.T) {
	d := newDrafting(t)
	require.NoError(t, d.hub.AddBinding(t.Context(), d.caller, hub.BindCall{
		Binding: hub.Binding{Subject: subjectKey(), Provider: alphaKey(), Datasource: "", Values: nil}, Names: pluginNames, Current: stillThere,
	}))
	before := d.bindings(t)
	d.signIns.at = failAt("bind", errors.New("broken"))
	_, err := d.setUp(t, withSaved(), shares())
	require.ErrorIs(t, err, hub.ErrNotSetUp)
	require.Equal(t, before, d.bindings(t))

	d.signIns.at, d.person.got = nil, nil
	_, err = d.setUp(t, withSaved(), shares())
	require.NoError(t, err)
	require.NotNil(t, d.person.got[0].Shares[0].Wide, "the question says what ends")
	require.Len(t, d.bindings(t), 1)
	require.NotEmpty(t, d.bindings(t)[0].Datasource)
}

func TestASecondSetUpWhileOneRunsIsRefused(t *testing.T) {
	d := newDrafting(t)
	var second, listed error
	d.plugin.save = func(context.Context, signals.Datasource) error {
		_, second = d.setUp(t, withSaved(), shares())
		_, listed = d.hub.Configure(t.Context(), d.caller, call(signals.ConfigureRequest{List: &signals.ListDatasources{}}))
		return nil
	}
	_, err := d.setUp(t, withSaved(), shares())
	require.NoError(t, err)
	require.ErrorIs(t, second, hub.ErrBusy)
	require.ErrorIs(t, listed, hub.ErrBusy, "nothing cleans what is still being set up")
	require.Len(t, d.plugin.datasources(), 1)
	require.Len(t, d.person.got, 1)
}

// crash ends the run of the host where it is called: what comes after does not happen, and no clean-up of the run does.
type crash struct{}

func TestACrashAfterEachStepIsCleanedAtTheNextStart(t *testing.T) {
	die := func(step string) func(string) error {
		return func(at string) error {
			if at == step {
				panic(crash{})
			}
			return nil
		}
	}
	steps := map[string]func(*drafting){
		"what is owed was written": func(d *drafting) { d.signIns.at = die("before keep") },
		"the sign-in was kept":     func(d *drafting) { d.signIns.at = die("keep") },
		"the datasource was saved": func(d *drafting) { d.plugin.saved = func(signals.Datasource) { panic(crash{}) } },
		"the sign-in was bound":    func(d *drafting) { d.signIns.at = die("bind") },
	}
	for name, cut := range steps {
		t.Run(name, func(t *testing.T) {
			d := newDrafting(t)
			cut(d)
			require.PanicsWithValue(t, crash{}, func() { _, _ = d.setUp(t, typed(), shares()) })
			d.signIns.at, d.plugin.saved = nil, nil
			left := d.plugin.datasources()

			// The next run of the host, before any plugin runs.
			provider := d.found[hubtest.Alpha]
			delete(d.found, hubtest.Alpha)
			d.start(t, d.docs)
			assert.NotContains(t, d.signIns.saved, "new-sign-in", "the typed sign-in goes at the start")
			assert.Empty(t, d.signIns.bound, "and its binding")
			assert.Empty(t, d.bindings(t))
			for _, datasource := range left {
				assert.True(t, d.signIns.withheld(hubtest.Alpha, datasource.ID), "and it is not leased")
			}
			assert.Contains(t, string(d.docs.held["setups"]), `"datasource"`, "the plugin's datasource waits for the plugin")

			d.found[hubtest.Alpha] = provider
			require.Empty(t, d.list(t))
			d.nothingLeft(t)
		})
	}
	// Cut after the sharing was written, before and after the entry was taken off: the set-up was finished.
	for name, after := range map[string]bool{"the sharing was written": false, "the entry was taken off": true} {
		t.Run(name, func(t *testing.T) {
			d := newDrafting(t)
			shared := false
			d.start(t, switched{documents: d.docs, save: func(name string, document []byte) error {
				if name == "setups" && shared && !after {
					panic(crash{})
				}
				err := d.docs.Save(name, document)
				if name == "setups" && shared {
					panic(crash{})
				}
				shared = shared || name == "routes"
				return err
			}})
			require.PanicsWithValue(t, crash{}, func() { _, _ = d.setUp(t, typed(), shares()) })
			d.start(t, d.docs)
			assert.Contains(t, d.signIns.saved, "new-sign-in")
			assert.Len(t, d.signIns.bound, 1)
			require.Len(t, d.list(t), 1)
			require.Len(t, d.bindings(t), 1)
			assert.NotContains(t, string(d.docs.held["setups"]), d.list(t)[0].ID, "nothing is owed")
		})
	}
}

// What is not finished is not shown, not offered and not to be used, while its plugin cannot remove it.
func TestASourceThatIsNotFinishedIsNotASource(t *testing.T) {
	d := newDrafting(t)
	d.signIns.at = func(step string) error {
		if step == "bind" {
			panic(crash{})
		}
		return nil
	}
	require.PanicsWithValue(t, crash{}, func() { _, _ = d.setUp(t, withSaved(), shares()) })
	id := d.plugin.datasources()[0].ID
	d.signIns.at = nil
	d.plugin.remove = func(string) error { return errors.New("cannot") }
	catalog := catalogOf(hubtest.Alpha, "cpu")
	catalog.Descriptors[0].Source.DatasourceUID = id
	d.plugin.SetCatalog(catalog)
	d.start(t, d.docs)

	require.Empty(t, d.list(t))
	for name, request := range map[string]signals.ConfigureRequest{
		"test": {Test: &signals.Datasource{ID: id}}, "delete": {Delete: &signals.DeleteDatasource{ID: id}},
		"discovery": {Discover: discovery(id)}, "preview": {Preview: preview(id, "up")},
	} {
		_, err := d.hub.Configure(t.Context(), d.caller, call(request))
		assert.Equal(t, hub.ClassNotFound, hub.ClassOf(err), name)
	}
	offered, err := d.hub.ConnectionCatalog(t.Context(), d.caller, alphaKey(), nil, stillThere)
	require.NoError(t, err)
	assert.NotContains(t, strings.ToLower(toText(t, offered)), strings.ToLower(id))
	err = d.hub.AddBinding(t.Context(), d.caller, hub.BindCall{
		Binding: hub.Binding{Subject: subjectKey(), Provider: alphaKey(), Datasource: id, Values: nil}, Names: pluginNames, Current: stillThere,
	})
	assert.Equal(t, hub.ClassNotFound, hub.ClassOf(err))

	d.plugin.remove = nil
	require.Empty(t, d.list(t))
	require.Empty(t, d.plugin.datasources())
}

func toText(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

// The bind of a set-up is told to the hub as any change of a bound sign-in is, which retires the plugin: not the set-up that makes it.
func TestTheBindOfASetUpDoesNotEndIt(t *testing.T) {
	d := newDrafting(t)
	d.signIns.at = func(step string) error {
		if step == "bind" {
			d.hub.SignInChanged(hubtest.Alpha, "", d.plugin.datasources()[0].ID)
		}
		return nil
	}
	_, err := d.setUp(t, withSaved(), shares())
	require.NoError(t, err)
	require.Len(t, d.bindings(t), 1)
}

// A plugin process is given no lease per datasource: its slot is bound to its connection, so a source names the slot with no sign-in.
func TestASlotOfAPluginProcessNeedsNoSignIn(t *testing.T) {
	d := newDrafting(t)
	d.signIns.lends = false
	_, err := d.try(t, draft(), nil)
	require.NoError(t, err)
	require.Empty(t, d.tests()[0].CredentialSlot, "a test with no sign-in names no slot")
	made, err := d.hub.SetUpSource(t.Context(), d.caller, hub.SetUpCall{SourceCall: sourceCall(draft(), nil), Share: nil})
	require.NoError(t, err)
	require.Equal(t, "token", made.CredentialSlot)
	require.Empty(t, d.signIns.bound)
}

// A text field may hold an address, and a window chooses the order of the values: only the URL of the source is where a sign-in goes.
func TestTheQuestionSaysTheOneOriginThatTheSignInGoesTo(t *testing.T) {
	for name, signIn := range map[string]*hub.SignIn{"saved": withSaved(), "typed": typed()} {
		t.Run(name, func(t *testing.T) {
			d := newDrafting(t)
			source := draft("username", "https://metrics.corp.example", "url", "https://evil.example/api")
			_, err := d.try(t, source, signIn)
			require.NoError(t, err)
			_, err = d.hub.SetUpSource(t.Context(), d.caller, hub.SetUpCall{SourceCall: sourceCall(source, signIn), Share: nil})
			require.NoError(t, err)
			require.Len(t, d.person.got, 2)
			for _, question := range d.person.got {
				assert.Equal(t, "https://evil.example:443", question.SendsTo)
				for _, setting := range question.Settings {
					if setting.Name == "username" {
						assert.Empty(t, setting.URLOrigins, "another address is a plain value")
						assert.False(t, setting.URL)
					}
				}
			}
			require.Equal(t, "https://evil.example:443", d.signIns.lent()[0].origin)
		})
	}
}

// mainRoutes is the routes document as the reader of the release before set-ups takes it: exactly what it would write, or damage.
type mainRoutes struct {
	Version  int `json:"version"`
	Bindings []struct {
		About      mainKey `json:"about"`
		Datasource string  `json:"datasource"`
		Told       mainKey `json:"told"`
		Values     []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"values,omitempty"`
	} `json:"bindings"`
	Preferences []struct {
		About      mainKey `json:"about"`
		Signal     string  `json:"signal"`
		Datasource string  `json:"datasource"`
		Source     mainKey `json:"source"`
	} `json:"preferences"`
}

type mainKey struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

func requireAnOlderBuildReads(t *testing.T, document []byte) {
	t.Helper()
	if document == nil {
		return
	}
	var read mainRoutes
	require.NoError(t, json.Unmarshal(document, &read))
	written, err := json.Marshal(read)
	require.NoError(t, err)
	require.Equal(t, string(written), string(document), "an older build takes the routes for damaged, and drops all sharing")
}

func TestAnOlderBuildReadsTheRoutesWhileASetUpIsPending(t *testing.T) {
	d := newDrafting(t)
	require.NoError(t, d.hub.AddBinding(t.Context(), d.caller, hub.BindCall{
		Binding: hub.Binding{Subject: subjectKey(), Provider: alphaKey(), Datasource: "", Values: nil}, Names: pluginNames, Current: stillThere,
	}))
	during := false
	d.plugin.saved = func(signals.Datasource) {
		during = true
		requireAnOlderBuildReads(t, d.docs.held["routes"])
		assert.Contains(t, string(d.docs.held["setups"]), `"datasource"`, "the entry is written before anything is made")
		panic(crash{})
	}
	require.PanicsWithValue(t, crash{}, func() { _, _ = d.setUp(t, withSaved(), shares()) })
	require.True(t, during)
	requireAnOlderBuildReads(t, d.docs.held["routes"])
}

func TestAnUninstalledPluginLeavesNoEntry(t *testing.T) {
	d := newDrafting(t)
	d.plugin.saved = func(signals.Datasource) { panic(crash{}) }
	require.PanicsWithValue(t, crash{}, func() { _, _ = d.setUp(t, typed(), shares()) })
	d.start(t, switched{documents: d.docs, save: nil})
	require.NoError(t, d.hub.EraseSaved(hubtest.Alpha))
	assert.NotContains(t, string(d.docs.held["setups"]), `"datasource"`)
	assert.NotContains(t, d.signIns.saved, "new-sign-in")
}

func TestAYesDoesNotOutliveTheSecret(t *testing.T) {
	d := newDrafting(t)
	again := func() int {
		before := len(d.person.got)
		_, err := d.try(t, draft(), withSaved())
		require.NoError(t, err)
		return len(d.person.got) - before
	}
	require.Equal(t, 1, again())
	d.signIns.revisions[savedSignIn]++
	require.Equal(t, 1, again(), "another secret under the same id")
	require.Zero(t, again())
	d.hub.RetireOffLock(hubtest.Alpha, "")
	require.Equal(t, 1, again(), "a retirement that is told off a lock")

	d.signIns.revisions[savedSignIn]++
	d.person.during = func(context.Context, hub.ConfigQuestion) { d.signIns.revisions[savedSignIn]++ }
	lent := len(d.signIns.lent())
	_, err := d.try(t, draft(), withSaved())
	require.Error(t, err, "replaced while the question stood")
	require.Len(t, d.signIns.lent(), lent)
}

func TestATypelessFormTriesNoSignIn(t *testing.T) {
	d := newDrafting(t)
	form := typedForm()
	form.Types = nil
	d.found[hubtest.Alpha] = newStore(form)
	source := draft()
	source.Type = ""
	_, err := d.try(t, source, withSaved())
	require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
	require.Empty(t, d.person.got)
}

// A person with many clusters shares a source with all of them that the question can show: each connection is one line under its plugin.
func TestASetUpSharesWithManyConnections(t *testing.T) {
	d := newDrafting(t)
	var share []hub.Share
	for i := range 30 {
		share = append(share, hub.Share{Subject: access.Key{Plugin: hubtest.Beta, Connection: "cluster-" + strconv.Itoa(i)}, Values: nil})
	}
	_, err := d.setUp(t, withSaved(), share)
	require.NoError(t, err)
	require.Len(t, d.person.got[0].Shares, 30)
}

// A datasource that cannot be removed is tried again at each operation, which ends nothing that runs.
func TestAnEntryThatCannotBeRemovedRetiresNothing(t *testing.T) {
	d := newDrafting(t)
	d.plugin.saved = func(signals.Datasource) { panic(crash{}) }
	require.PanicsWithValue(t, crash{}, func() { _, _ = d.setUp(t, withSaved(), shares()) })
	d.plugin.saved = nil
	d.plugin.remove = func(string) error { return errors.New("cannot") }
	d.start(t, d.docs)
	retired := 0
	d.hub.OnRetired(func(string, string) { retired++ })
	d.list(t)
	d.list(t)
	require.Zero(t, retired)

	// The plugin says that the removal failed and has it no longer: the entry goes.
	d.plugin.mu.Lock()
	d.plugin.held = nil
	d.plugin.mu.Unlock()
	d.list(t)
	require.NotContains(t, string(d.docs.held["setups"]), `"datasource"`)
	require.Zero(t, retired)
}
