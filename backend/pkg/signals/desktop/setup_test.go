package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// lender is the host's side of the sign-ins in a test of the window service.
type lender struct {
	hub.SignIns
	open    int
	lent    []string
	kept    string
	bound   string
	bindErr error
}

func (l *lender) Lends(string) bool { return true }
func (l *lender) Saved(context.Context, string, string, string) (hub.SavedSignIn, error) {
	return hub.SavedSignIn{Name: "Prod token"}, nil
}
func (l *lender) Typed(string, string, string, credential.Material) error { return nil }
func (l *lender) Lend(_, _, _, origin, id, _ string, material credential.Material) (func(), error) {
	token, _ := credential.ReadBearer(material)
	l.open++
	l.lent = append(l.lent, origin+" "+id+string(token))
	return func() { l.open-- }, nil
}
func (l *lender) NewID(context.Context) (string, error) { return "new-sign-in", nil }
func (l *lender) Keep(_ context.Context, _, _, name string, material credential.Material) error {
	token, _ := credential.ReadBearer(material)
	l.kept = name + " " + string(token)
	return nil
}
func (l *lender) Discard(context.Context, string) error { return nil }
func (l *lender) Bind(_ context.Context, _, _, _, id string) error {
	l.bound = id
	return l.bindErr
}
func (l *lender) Bound(context.Context, string, string, string) (string, error) { return l.bound, nil }
func (l *lender) Unbind(context.Context, string, string)                        {}
func (l *lender) Withhold(func(string, string) bool)                            {}

type documents map[string][]byte

func (d documents) Load(name string, _ int) ([]byte, error) { return d[name], nil }
func (d documents) Save(name string, document []byte) error {
	d[name] = document
	return nil
}

type sources struct {
	service *desktop.Service
	windows *realm
	fake    *hubtest.ConfigFake
	person  *person
	lender  *lender
}

func newSources(t *testing.T) *sources {
	t.Helper()
	return newSourcesWith(t, nil, nil)
}

func newSourcesWith(t *testing.T, front func(context.Context, invocation.Principal) bool, tell func(context.Context, hub.SourceChange)) *sources {
	t.Helper()
	d := &sources{windows: newRealm(), person: &person{yes: true}, lender: &lender{}, fake: hubtest.NewConfigFake(signals.Form{
		Fields:          []signals.SettingField{{Name: "url", Display: "URL", Help: "Where", Type: signals.SettingURL}, {Name: "uid", Display: "UID", Type: signals.SettingText}},
		CredentialSlots: []signals.CredentialSlot{{Name: "token"}},
		Types: []signals.SourceType{{
			ID: "prom", Name: "Prometheus", Description: "A server.", Icon: "SiPrometheus", Kinds: []signals.Kind{signals.KindSeries},
			Fields: []signals.SourceField{{Name: "url", Required: true, Example: "https://example"}, {Name: "uid"}}, TriesSignIn: true,
		}},
	})}
	saved, err := hub.NewSaved(documents{})
	require.NoError(t, err)
	h, err := hub.New(hub.Config{
		Providers: hubtest.Providers{hubtest.Alpha: d.fake, hubtest.Beta: hubtest.NewFake()}, Policy: hubtest.Policy(nil), Approver: d.person, Saved: saved,
	})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	h.SetSignIns(t.Context(), d.lender)
	d.service, err = desktop.New(desktop.Config{
		Hub: h, Windows: d.windows,
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: d.windows.onRetire,
		Names: func(_ context.Context, plugin, connection string) (string, string, error) {
			return "Grafana " + plugin, connection, nil
		},
		Front: front, Tell: tell,
	})
	require.NoError(t, err)
	return d
}

const (
	draftSource = `"datasource":{"name":"new","type":"prom","credentialSlot":"token","settings":[{"name":"url","value":"` + savedURL + `"}]}`
	trySaved    = `{` + onConnection + `,` + draftSource + `,"signIn":{"credential":"cred-1"}}`
	setUpTyped  = `{` + onConnection + `,` + draftSource + `,"signIn":{"type":"bearer","name":"typed","material":{"token":"typed-token-value"}},` +
		`"share":[{"about":{"pluginId":"beta","connection":"a"},"values":[{"name":"cluster","value":"prod"}]}]}`
)

func answered(t *testing.T, answer any, err error) string {
	t.Helper()
	require.NoError(t, err)
	out, err := json.Marshal(answer)
	require.NoError(t, err)
	return string(out)
}

func TestAWindowTriesASourceAndReadsWhatTheTestFound(t *testing.T) {
	d := newSources(t)
	ctx, _ := d.windows.window(t)
	d.fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Test == nil {
			return signals.ConfigureResponse{}, nil
		}
		return signals.ConfigureResponse{Test: &signals.TestResult{
			OK:      true,
			Checks:  []signals.TestCheck{{Step: signals.CheckAnswered, Result: signals.CheckPassed, Milliseconds: 34, Reason: signals.ReasonTooSlow}},
			Sample:  &signals.TestSample{Name: "CPU", Unit: "percent", Value: 2.5, Points: []signals.SamplePoint{{Time: 1, Value: 2}}},
			Choices: &signals.TestChoices{Field: "uid", Choices: []signals.TestChoice{{Value: "abc", Name: "Main"}}},
		}}, nil
	})
	answer, err := d.service.TrySource(ctx, trySaved)
	assert.JSONEq(t, `{"ok":true,"issues":[],"checks":[{"step":"answered","result":"passed","milliseconds":34,"reason":"tooSlow"}],`+
		`"sample":{"name":"CPU","unit":"percent","value":2.5,"points":[{"time":1,"value":2}]},`+
		`"choices":{"field":"uid","choices":[{"value":"abc","name":"Main"}],"more":false}}`, answered(t, answer, err))
	require.Len(t, d.person.asked, 1)
	assert.Equal(t, hub.ConfigSendSignIn, d.person.asked[0].Operation)
	assert.Equal(t, []string{"https://metrics.example:443 cred-1"}, d.lender.lent)
	assert.Zero(t, d.lender.open)

	settings, err := d.service.Settings(ctx, `{`+onConnection+`}`)
	assert.Contains(t, answered(t, settings, err), `"types":[{"id":"prom","name":"Prometheus","description":"A server.","icon":"SiPrometheus","kinds":["series"],`+
		`"fields":[{"name":"url","required":true,"help":"","example":"https://example"},{"name":"uid","required":false,"help":"","example":""}],`+
		`"credentialSlots":[],"signInRequired":false,"triesSignIn":true}]`)
}

func TestAWindowSetsUpASource(t *testing.T) {
	d := newSources(t)
	ctx, _ := d.windows.window(t)
	answer, err := d.service.SetUpSource(ctx, setUpTyped)
	got := answered(t, answer, err)
	assert.Regexp(t, `^\{"datasource":\{"id":"[0-9a-f-]{36}","name":"new","credentialSlot":"token",.*"type":"prom"\}\}$`, got)
	assert.NotContains(t, got, "typed-token-value")
	assert.Equal(t, "typed typed-token-value", d.lender.kept)
	assert.Equal(t, "new-sign-in", d.lender.bound)
	require.Len(t, d.person.asked, 1)
	bindings, err := d.service.ListBindings(ctx, `{"about":{"pluginId":"beta","connection":"a"}}`)
	require.NoError(t, err)
	require.Len(t, bindings.Bindings, 1)
}

func TestAFailedSetUpIsToldInTheHostsWords(t *testing.T) {
	d := newSources(t)
	ctx, _ := d.windows.window(t)
	d.lender.bindErr = errors.New("a text of a store")
	_, err := d.service.SetUpSource(ctx, setUpTyped)
	_, detail := problem(t, err)
	assert.Equal(t, "The source was not set up. Anything that was begun of it is removed, now or when the plugin next answers.", detail)
}

func TestOnlyAWindowTriesASourceAndNoWindowNamesIt(t *testing.T) {
	d := newSources(t)
	for _, call := range []func(context.Context, string) (any, error){
		func(ctx context.Context, request string) (any, error) { return d.service.TrySource(ctx, request) },
		func(ctx context.Context, request string) (any, error) { return d.service.SetUpSource(ctx, request) },
	} {
		_, err := call(t.Context(), setUpTyped)
		code, _ := problem(t, err)
		assert.Equal(t, "FORBIDDEN", code)
	}
	ctx, _ := d.windows.window(t)
	_, err := d.service.TrySource(ctx, `{`+onConnection+`,"datasource":{"id":"ds-1","name":"new","type":"prom","credentialSlot":"token","settings":[]},"signIn":{"credential":"c"}}`)
	code, _ := problem(t, err)
	assert.Equal(t, "INVALID_REQUEST", code)
	assert.Empty(t, d.fake.Requests())
	assert.Empty(t, d.person.asked)
}

func TestAWindowThatClosesDuringATestEndsItsLease(t *testing.T) {
	d := newSources(t)
	ctx, scope := d.windows.window(t)
	d.fake.OnConfigure(func(testing context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Test == nil {
			return signals.ConfigureResponse{}, nil
		}
		d.windows.retire(scope)
		<-testing.Done()
		return signals.ConfigureResponse{}, testing.Err()
	})
	_, err := d.service.TrySource(ctx, trySaved)
	require.Error(t, err)
	assert.Zero(t, d.lender.open)
}

func TestASetUpTooLongToShowSaysWhatToDo(t *testing.T) {
	d := newSources(t)
	ctx, _ := d.windows.window(t)
	d.person.cannot = hub.ErrQuestionTooLong
	var share []string
	for i := range 30 {
		share = append(share, `{"about":{"pluginId":"beta","connection":"cluster-`+strconv.Itoa(i)+`"},"values":[]}`)
	}
	_, err := d.service.SetUpSource(ctx, strings.Replace(setUpTyped, `"share":[`, `"share":[`+strings.Join(share, ",")+",", 1))
	code, detail := problem(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", code)
	assert.Contains(t, detail, "Set it up with fewer connections, then share it with the others one at a time.")
}
