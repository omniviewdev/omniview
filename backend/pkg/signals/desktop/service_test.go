package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

var update = flag.Bool("update", false, "write the golden files again") //nolint:gochecknoglobals // a test flag

const (
	// subjectOne is a resource of the fixture as a page writes it.
	subjectOne = `{"pluginId":"alpha","route":{"connection":"a"},"reference":{"address":` +
		`{"provider":"alpha","authority":"authority-of-a","type":"box","scope":[],"id":"one"}}}`
	// subjectWide is the connection alone, which has no reference to admit.
	subjectWide = `{"pluginId":"alpha","route":{"connection":"a"}}`

	currentWindow = `{"current":{"at":946684800000000}}`
	rangeWindow   = `{"range":{"from":946684740000000,"to":946684800000000,"step":30000000}}`
	rowsWindow    = `{"rows":{"since":946684740000000,"until":946684800000000,"limit":2,"order":"newestFirst"}}`
)

func subjectNamed(id string) string {
	return strings.Replace(subjectOne, `"id":"one"`, `"id":"`+id+`"`, 1)
}

func catalogOf(subject string) string { return `{"subject":` + subject + `}` }

func queryOf(subjects, signalIDs, window string) string {
	return `{"subjects":[` + subjects + `],"signals":[` + signalIDs + `],"window":` + window + `}`
}

type (
	batchKey struct{}
	runKey   struct{}
)

type admission struct {
	operation, plugin, connection, id string
	batch                             any
}

type fixture struct {
	service  *desktop.Service
	hub      *hub.Hub
	windows  *accesstest.Windows
	provider *hubtest.Fake

	mu       sync.Mutex
	admitted []admission
	batches  int
	released int
	refused  map[string]error
	// run is the run of the plugin whose resources are admitted. A restart is a new one.
	run int
	// admitting is called for each admission, after it has been made.
	admitting func(id string)
	// reading stands for the catalog read of an admission, which gives up with its context.
	reading func(context.Context) error
}

type options struct {
	policy  hub.Policy
	sources func(access.Key) []access.Key
	others  hubtest.Providers
	lending hub.Lending
	// stream has the fixture's provider serve live sessions too.
	stream *hubtest.StreamFake
	// windows, retired and emit replace the one window of the fixture, its retirement and what is sent to it.
	windows desktop.Windows
	retired func(func(*invocation.Scope))
	emit    func(topic, payload string)
}

func newFixture(t *testing.T, o options) *fixture {
	t.Helper()
	f := &fixture{windows: accesstest.NewWindows(), provider: hubtest.NewFake(), refused: map[string]error{}}
	providers := hubtest.Providers{hubtest.Alpha: f.provider}
	if o.stream != nil {
		f.provider, providers[hubtest.Alpha] = o.stream.Fake, o.stream
	}
	f.provider.SetCatalog(fixtureCatalog())
	f.provider.OnQuery(answerQuery)
	for plugin, provider := range o.others {
		providers[plugin] = provider
	}
	if o.policy == nil {
		o.policy = hubtest.Policy(nil)
	}
	h, err := hub.New(hub.Config{Providers: providers, Policy: o.policy, Sources: o.sources, Lending: o.lending})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	f.hub = h
	windows, retired, emit := desktop.Windows(f.windows), o.retired, o.emit
	if o.windows != nil {
		windows = o.windows
	}
	if retired == nil {
		retired = func(func(*invocation.Scope)) {}
	}
	if emit == nil {
		emit = func(string, string) {}
	}
	f.service, err = desktop.New(desktop.Config{
		Hub: h, Windows: windows, Emit: emit, Retired: retired,
		Admit: func(
			ctx context.Context, operation, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
		) (context.Context, error) {
			f.mu.Lock()
			f.admitted = append(f.admitted, admission{operation, plugin, route.Connection, reference.Address.ID, ctx.Value(batchKey{})})
			admitted, refused, admitting := context.WithValue(ctx, runKey{}, f.run), f.refused[reference.Address.ID], f.admitting
			reading := f.reading
			f.mu.Unlock()
			if reading != nil {
				if ended := reading(ctx); ended != nil {
					return ctx, ended
				}
			}
			if admitting != nil {
				admitting(reference.Address.ID)
			}
			return admitted, refused
		},
		Current: func(admitted context.Context) error {
			// As the resource controller's check does.
			if ended := admitted.Err(); ended != nil {
				return ended
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if admitted.Value(runKey{}) != f.run {
				return resourcev2.NewError("RESET_REQUIRED", "token=plugin-secret")
			}
			return nil
		},
		Batch: func(ctx context.Context) (context.Context, func()) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.batches++
			return context.WithValue(ctx, batchKey{}, f.batches), func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.released++
			}
		},
	})
	require.NoError(t, err)
	return f
}

func (f *fixture) window(t *testing.T) context.Context { return f.windows.Authenticate(t.Context()) }

func (f *fixture) releasedBatches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.released
}

func (f *fixture) restart() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.run++
}

func (f *fixture) admissions() []admission {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.admitted)
}

// calls runs each of the three methods with a request that the fixture would answer.
func (f *fixture) calls(ctx context.Context, subjects string) map[string]error {
	first, _, _ := strings.Cut(subjects, `},{"pluginId"`)
	if first != subjects {
		first += "}"
	}
	_, catalog := f.service.Catalog(ctx, catalogOf(first))
	_, query := f.service.Query(ctx, queryOf(subjects, `"load"`, currentWindow))
	_, read := f.service.Read(ctx, queryOf(subjects, `"load"`, currentWindow))
	return map[string]error{"Catalog": catalog, "Query": query, "Read": read}
}

// fixtureCatalog is a provider whose load is a recipe that it evaluates itself.
func fixtureCatalog() signals.Catalog {
	applies := signals.Applies{Connection: true, Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}}
	evaluators := []signals.Evaluator{{Name: hubtest.Beta, Source: hubtest.Source(hubtest.Alpha)}}
	return signals.Catalog{Evaluators: evaluators, Descriptors: []signals.Descriptor{
		{
			ID: "load", Kind: signals.KindSeries, Unit: unit.None, Display: "Load", Applies: applies,
			Source: hubtest.Source(hubtest.Alpha), MinInterval: 30 * time.Second,
			Recipe: &signals.Recipe{
				ID: "load", Unit: unit.None, Evaluator: hubtest.Beta, Expression: "recipe-expression-marker",
				Params: []signals.RecipeParam{
					{Name: "recipe-param-marker", Value: "recipe-value-marker"}, {Name: "cluster", Value: ""},
				},
			},
		},
		{
			ID: "lines", Kind: signals.KindLogs, Display: "Lines", Applies: applies, Source: hubtest.Source(hubtest.Alpha), Stream: true,
			Dimensions: []signals.Dimension{{Key: "part", Label: "Part"}},
			Options:    []signals.LogOption{{Kind: signals.LogOptionSince, Label: "Since"}},
		},
	}}
}

// answerQuery answers every read the fixture makes of its two signals.
func answerQuery(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	source := hubtest.Source(hubtest.Alpha)
	var frames []signals.Frame
	var next string
	switch window := request.Window; {
	case window.Current != nil:
		values := make([]float64, len(request.Subjects))
		for i := range values {
			values[i] = 0.5
		}
		frames = append(frames, hubtest.NumericFrame(source, "load", request.Subjects, values, window.Current.At))
	case window.Range != nil:
		for _, subject := range request.Subjects {
			builder := signals.NewSeries(signals.SeriesSpec{
				Source: source, Signal: "load", Labels: []signals.Label{{Key: "part", Value: "main"}},
			})
			if _, err := builder.AddSubject(subject.PluginID, subject.Subject); err != nil {
				return signals.QueryResponse{}, err
			}
			builder.Window(window.Range.From, window.Range.To)
			builder.Point(window.Range.From, 1)
			builder.Gap(window.Range.From + window.Range.Step)
			builder.Point(window.Range.To, 3)
			frame, err := builder.Frame()
			if err != nil {
				return signals.QueryResponse{}, err
			}
			frames = append(frames, frame)
		}
	case window.Rows != nil:
		builder := signals.NewLogs(signals.LogsSpec{Source: source})
		subject, err := builder.AddSubject(request.Subjects[0].PluginID, request.Subjects[0].Subject)
		if err != nil {
			return signals.QueryResponse{}, err
		}
		from, err := builder.AddSource("source-1", subject, true)
		if err != nil {
			return signals.QueryResponse{}, err
		}
		line := "second page"
		if window.Rows.Cursor == "" {
			line, next = "first page", "provider-cursor"
		}
		builder.Line(signals.Line{Source: from, Time: window.Rows.Until, Body: []byte(line)})
		frame, err := builder.Frame()
		if err != nil {
			return signals.QueryResponse{}, err
		}
		frames = append(frames, frame)
	}
	return signals.QueryResponse{Frames: frames, NextCursor: next}, nil
}

func sentence(class hub.Class) string {
	for _, row := range hub.Table() {
		if row.Class == class {
			return row.Sentence
		}
	}
	return ""
}

// requireRefusal checks that err is an AppError of the code, with the sentence of the class and nothing else of a source.
func requireRefusal(t *testing.T, err error, code string, class hub.Class) {
	t.Helper()
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, code, refused.Code)
	assert.Equal(t, sentence(class), refused.Detail)
	assert.Equal(t, class, hub.ClassOf(refused.Err))
}

func TestNewRefusesAMissingPort(t *testing.T) {
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{}, Policy: hubtest.Policy(nil)})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	complete := desktop.Config{
		Hub: h, Windows: accesstest.NewWindows(),
		Admit: func(
			ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference,
		) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: func(func(*invocation.Scope)) {},
	}
	_, err = desktop.New(complete)
	require.NoError(t, err)
	for name, without := range map[string]func(*desktop.Config){
		"hub":     func(c *desktop.Config) { c.Hub = nil },
		"windows": func(c *desktop.Config) { c.Windows = nil },
		"admit":   func(c *desktop.Config) { c.Admit = nil },
		"batch":   func(c *desktop.Config) { c.Batch = nil },
		"current": func(c *desktop.Config) { c.Current = nil },
		"emit":    func(c *desktop.Config) { c.Emit = nil },
		"retired": func(c *desktop.Config) { c.Retired = nil },
	} {
		config := complete
		without(&config)
		_, err = desktop.New(config)
		assert.Error(t, err, name)
	}
}

func TestACallThatNoWindowMadeIsRefused(t *testing.T) {
	f := newFixture(t, options{})
	for caller, ctx := range map[string]context.Context{
		"no principal": t.Context(),
		"an agent":     invocation.NewScope(invocation.KindAgent).Context(t.Context()),
		"the host":     invocation.HostContext(t.Context()),
		// A principal that another call left in the context is no window of this one.
		"a window's principal without its transport": invocation.NewScope(invocation.KindWindow).Context(t.Context()),
	} {
		for method, err := range f.calls(ctx, subjectOne) {
			t.Log(caller, method)
			requireRefusal(t, err, "FORBIDDEN", hub.ClassDenied)
		}
		// Nothing of a request is decoded for a caller that is no window: a request that could not be read is refused
		// as any other.
		for method, err := range f.calls(ctx, `{"not a subject`) {
			t.Log(caller, method)
			requireRefusal(t, err, "FORBIDDEN", hub.ClassDenied)
		}
	}
	assert.Empty(t, f.provider.Calls())
	assert.Empty(t, f.admissions())
}

// denying records who the hub asked about, and refuses them.
type denying struct {
	mu    sync.Mutex
	asked []invocation.Principal
}

func (d *denying) Permits(caller invocation.Principal, _ access.Key) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, caller)
	return false
}

func TestACallIsCheckedAsTheWindowThatMadeIt(t *testing.T) {
	policy := &denying{}
	f := newFixture(t, options{policy: policy})

	for method, err := range f.calls(f.window(t), subjectOne) {
		t.Log(method)
		requireRefusal(t, err, "FORBIDDEN", hub.ClassDenied)
	}

	require.Len(t, policy.asked, 3)
	for _, caller := range policy.asked {
		assert.Equal(t, f.windows.Principal(), caller)
	}
	assert.Empty(t, f.provider.Calls())
}

func TestEveryReferenceIsAdmittedInOneBatchAndAConnectionIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, options{})

		answer, err := f.service.Query(f.window(t),
			queryOf(subjectNamed("one")+","+subjectWide+","+subjectNamed("two"), `"load"`, currentWindow))

		require.NoError(t, err)
		require.Len(t, answer.Frames, 1)
		assert.Equal(t, []admission{
			{"signals.Read", "alpha", "a", "one", 1},
			{"signals.Read", "alpha", "a", "two", 1},
		}, f.admissions())
	})
}

func TestAReferenceTheRouteDoesNotAdmitNeverReachesAProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for code, want := range map[string]struct {
			code  string
			class hub.Class
		}{
			"FORBIDDEN":       {"FORBIDDEN", hub.ClassDenied},
			"NOT_FOUND":       {"NOT_FOUND", hub.ClassNotFound},
			"INVALID_REQUEST": {"INVALID_REQUEST", hub.ClassInvalid},
			"RESET_REQUIRED":  {"UNAVAILABLE", hub.ClassUnavailable},
			"PROVIDER_ERROR":  {"INTERNAL", hub.ClassFailed},
		} {
			f := newFixture(t, options{})
			f.refused["two"] = apperror.ForResource(resourcev2.NewError(code, "token=plugin-secret"), "request")

			for method, err := range f.calls(f.window(t), subjectNamed("two")+","+subjectNamed("one")) {
				t.Log(code, method)
				requireRefusal(t, err, want.code, want.class)
				assert.NotContains(t, err.Error(), "plugin-secret")
			}

			assert.Empty(t, f.provider.Calls(), code)
		}
	})
}

func TestASubjectThatIsNotValidIsNeverAdmitted(t *testing.T) {
	f := newFixture(t, options{})
	long := strings.Repeat("p", signals.MaxIDBytes+1)
	for subject, want := range map[string]struct {
		code  string
		class hub.Class
	}{
		strings.Replace(subjectOne, `"pluginId":"alpha"`, `"pluginId":""`, 1):            {"INVALID_REQUEST", hub.ClassInvalid},
		strings.Replace(subjectOne, `"pluginId":"alpha"`, `"pluginId":"`+long+`"`, 1):    {"RESOURCE_LIMIT", hub.ClassTooLarge},
		strings.Replace(subjectOne, `"connection":"a"`, `"connection":"`+long+`"`, 1):    {"RESOURCE_LIMIT", hub.ClassTooLarge},
		strings.TrimSuffix(subjectOne, "}") + `,"part":{"kind":"port","name":""}}`:       {"INVALID_REQUEST", hub.ClassInvalid},
		`{"pluginId":"alpha","route":{"connection":"a"},"part":{"kind":"a","name":"b"}}`: {"INVALID_REQUEST", hub.ClassInvalid},
	} {
		for method, err := range f.calls(f.window(t), subject) {
			t.Log(method)
			requireRefusal(t, err, want.code, want.class)
		}
	}
	assert.Empty(t, f.admissions())
	assert.Empty(t, f.provider.Calls())
}

// Each request here would be refused as invalid if it were decoded as far as what follows its bound, so the class says
// that the bound was checked first.
func TestARequestOverItsBoundIsRefusedBeforeDecoding(t *testing.T) {
	f := newFixture(t, options{})
	tooLong := queryOf(subjectOne, `"load"`, currentWindow) + strings.Repeat(" ", 4<<20) + "not JSON"
	subjects := strings.Repeat(subjectWide+",", signals.MaxSubjects) + `{"unknown":true}`
	ids := strings.Repeat(`"load",`, signals.MaxSignals) + `{"not":"a string"}`

	for name, request := range map[string]string{
		"bytes":    tooLong,
		"subjects": queryOf(subjects, `"load"`, currentWindow),
		"signals":  queryOf(subjectOne, ids, currentWindow),
	} {
		t.Log(name)
		_, err := f.service.Query(f.window(t), request)
		requireRefusal(t, err, "RESOURCE_LIMIT", hub.ClassTooLarge)
		_, err = f.service.Read(f.window(t), request)
		requireRefusal(t, err, "RESOURCE_LIMIT", hub.ClassTooLarge)
	}
	_, err := f.service.Catalog(f.window(t), catalogOf(subjectOne)+strings.Repeat(" ", 4<<20))
	requireRefusal(t, err, "RESOURCE_LIMIT", hub.ClassTooLarge)

	assert.Empty(t, f.admissions())
	assert.Empty(t, f.provider.Calls())
}

func TestARequestIsDecodedStrictly(t *testing.T) {
	f := newFixture(t, options{})
	good := queryOf(subjectOne, `"load"`, currentWindow)
	for name, request := range map[string]string{
		"not JSON":                   `{"subjects":`,
		"trailing text":              good + `{}`,
		"an unknown member":          strings.Replace(good, `"window"`, `"unheard-of":1,"window"`, 1),
		"a member of another method": strings.Replace(good, `"window"`, `"maxRows":1,"window"`, 1),
		"an unknown subject member":  queryOf(strings.Replace(subjectOne, `"route"`, `"unheard-of":1,"route"`, 1), `"load"`, currentWindow),
		"an unknown part member": queryOf(strings.TrimSuffix(subjectOne, "}")+`,"part":{"kind":"port","name":"a","unheard-of":1}}`,
			`"load"`, currentWindow),
		"a repeated member":         strings.Replace(good, `"signals":["load"]`, `"signals":["load"],"signals":["load"]`, 1),
		"subjects that are no list": strings.Replace(good, `"subjects":[`+subjectOne+`]`, `"subjects":{}`, 1),
		// Converted to a duration this would wrap into an age the hub accepts.
		"an age that overflows": queryOf(subjectOne, `"load"`, `{"current":{"at":1,"maxSampleAge":18446744073709552}}`),
		"an age below zero":     queryOf(subjectOne, `"load"`, `{"current":{"at":1,"maxSampleAge":-1}}`),
		"two windows":           queryOf(subjectOne, `"load"`, `{"current":{"at":1},"range":{"from":1,"to":2}}`),
		"no window":             queryOf(subjectOne, `"load"`, `{}`),
		"no subject":            queryOf("", `"load"`, currentWindow),
		// The decoder of a value matches a member name whatever its case, so another spelling is refused before it.
		"a member under another spelling": strings.Replace(good, `"window"`, `"Window"`, 1),
		"a member written under two":      strings.Replace(good, `"signals"`, `"Subjects":[`+subjectWide+`],"signals"`, 1),
		"a letter that folds to another":  strings.Replace(good, `"signals"`, `"ſignals"`, 1),
		"a subject member under another":  queryOf(strings.Replace(subjectOne, `"pluginId"`, `"PluginID"`, 1), `"load"`, currentWindow),
		"a part member under another": queryOf(strings.TrimSuffix(subjectOne, "}")+`,"part":{"kind":"port","name":"a","Name":"b"}}`,
			`"load"`, currentWindow),
	} {
		_, err := f.service.Query(f.window(t), request)
		t.Log(name)
		requireRefusal(t, err, "INVALID_REQUEST", hub.ClassInvalid)
		assert.NotContains(t, err.Error(), "unheard-of")
	}
	assert.Empty(t, f.provider.Calls())
}

// scoped is subjectOne with the given scope entries.
func scoped(entries ...string) string {
	return strings.Replace(subjectOne, `"scope":[]`, `"scope":[`+strings.Join(entries, ",")+`]`, 1)
}

func dimensions(count int) []string {
	entries := make([]string, count)
	for i := range entries {
		entries[i] = `{"dimension":"d` + strconv.Itoa(i) + `","value":"v"}`
	}
	return entries
}

// The signals bounds of one subject are checked before anything of it is decoded. Each request over a bound here would be
// refused as invalid if it were decoded as far as what follows the bound.
func TestASubjectOverTheSignalsBoundsIsRefusedBeforeDecoding(t *testing.T) {
	f := newFixture(t, options{})
	long := strings.Repeat("i", signals.MaxSubjectEntryBytes)
	for name, subject := range map[string]string{
		"scope entries": scoped(append(dimensions(signals.MaxSubjectScope), `{"unheard":"of"}`)...),
		"one long text": strings.Replace(subjectOne, `"id":"one"`, `"id":"`+long+`","dimension":{}`, 1),
		"many texts": strings.Replace(subjectOne, `"id":"one"`,
			`"id":"`+long[:len(long)/2]+`","incarnation":"`+long[:len(long)/2]+`","dimension":{}`, 1),
	} {
		for method, err := range f.calls(f.window(t), subject) {
			t.Log(name, method)
			requireRefusal(t, err, "RESOURCE_LIMIT", hub.ClassTooLarge)
		}
	}
	assert.Empty(t, f.admissions())
	assert.Empty(t, f.provider.Calls())
}

// A string over its bound is refused before the decoder builds it. Each literal here is not ended, which the decoder would
// refuse as invalid if it read it: the class says that the host did not ask it to.
func TestAStringOverItsBoundIsNeverRead(t *testing.T) {
	f := newFixture(t, options{})
	// One byte of a text is written as six of JSON at most.
	over := func(bound int) string { return `"` + strings.Repeat("a", 6*bound+1) }
	for name, request := range map[string]string{
		"a signal id":     `{"signals":[` + over(signals.MaxNameBytes),
		"a plugin id":     `{"subjects":[{"pluginId":` + over(signals.MaxIDBytes),
		"a subject text":  `{"subjects":[{"route":{"connection":` + over(signals.MaxSubjectEntryBytes),
		"any other value": `{"cursor":` + over(signals.MaxSubjectEntryBytes),
	} {
		_, err := f.service.Read(f.window(t), request)
		t.Log(name)
		requireRefusal(t, err, "RESOURCE_LIMIT", hub.ClassTooLarge)
	}
	_, err := f.service.Read(f.window(t), `{`+over(signals.MaxNameBytes))
	requireRefusal(t, err, "INVALID_REQUEST", hub.ClassInvalid)

	// A string that is within the literal bound and over the bound of its text is refused as well.
	long := strings.Repeat("a", signals.MaxNameBytes+1)
	_, err = f.service.Query(f.window(t), queryOf(subjectOne, `"`+long+`"`, currentWindow)+"not JSON")
	requireRefusal(t, err, "RESOURCE_LIMIT", hub.ClassTooLarge)
	assert.Empty(t, f.admissions())
}

// Every member that a request may hold, and a subject at its scope bound, are accepted.
func TestEveryMemberOfARequestIsAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, options{})
		subject := strings.TrimSuffix(scoped(dimensions(signals.MaxSubjectScope)...), "}}}") +
			`},"incarnation":"first"},"part":{"kind":"port","name":"http"}}`

		for _, request := range []string{
			// Written with every byte escaped, a text is six times as long as it is and within its bound.
			queryOf(subject, `"`+strings.Repeat(`\u0061`, signals.MaxNameBytes)+`"`, `{"current":{"at":1,"maxSampleAge":1}}`),
			queryOf(subject, `"load"`, `{"current":{"at":1,"maxSampleAge":1}}`),
			queryOf(subject, `"load"`, rangeWindow),
			strings.TrimSuffix(queryOf(subject, `"lines"`, rowsWindow), "}") + `,"maxRows":1,"cursor":"","mode":""}`,
		} {
			_, err := f.service.Read(f.window(t), request)
			require.NoError(t, err, request)
		}
		assert.Len(t, f.admissions(), 4)
	})
}

// A reference is admitted against one run of its plugin. What replaces that run, while the references of the call are
// still being admitted or after, is told nothing of them.
func TestAPluginRestartedDuringAdmissionReachesNoReplacement(t *testing.T) {
	for name, during := range map[string]string{"between two admissions": "one", "after the last": "two"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, options{})
				f.admitting = func(id string) {
					if id == during {
						f.restart()
					}
				}
				subjects := subjectNamed("one") + "," + subjectNamed("two")

				for method, err := range f.calls(f.window(t), subjects) {
					if method == "Catalog" && during == "two" {
						continue // It admits the first subject alone.
					}
					t.Log(method)
					requireRefusal(t, err, "UNAVAILABLE", hub.ClassUnavailable)
					assert.NotContains(t, err.Error(), "plugin-secret")
				}

				assert.Empty(t, f.provider.Queries())
			})
		})
	}
}

func TestAProviderErrorReachesTheWindowAsTheHostsSentence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		secret := status.Error(codes.PermissionDenied, "token=plugin-secret")

		describe := newFixture(t, options{})
		describe.provider.FailDescribe(secret)
		catalog, err := describe.service.Catalog(describe.window(t), catalogOf(subjectOne))
		require.NoError(t, err)
		require.Len(t, catalog.Failures, 1)
		assert.Equal(t, sentence(hub.ClassDenied), catalog.Failures[0].Message)
		assert.Equal(t, "denied", catalog.Failures[0].Class)

		query := newFixture(t, options{})
		query.provider.FailQuery(secret)
		answer, err := query.service.Query(query.window(t), queryOf(subjectOne, `"load"`, currentWindow))
		require.NoError(t, err)
		require.Len(t, answer.NoData, 1)

		// A frame of no data carries the provider's own message, which admission replaces.
		framed := newFixture(t, options{})
		framed.provider.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			frame := signals.NoData(signals.KindNumeric, signals.StatusFailed, "token=plugin-secret")
			return signals.QueryResponse{Frames: []signals.Frame{frame}}, nil
		})
		read, err := framed.service.Read(framed.window(t), queryOf(subjectOne, `"load"`, currentWindow))
		require.NoError(t, err)

		encoded, err := json.Marshal([]any{catalog, answer, read})
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), "plugin-secret")

		gone := newFixture(t, options{})
		_, err = gone.service.Query(gone.window(t),
			queryOf(strings.ReplaceAll(subjectOne, `"pluginId":"alpha"`, `"pluginId":"nobody"`), `"load"`, currentWindow))
		requireRefusal(t, err, "UNAVAILABLE", hub.ClassUnavailable)
	})
}

func TestACancelledCallSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, options{})
		release := f.provider.Hold()
		defer release()
		ctx, cancel := context.WithCancel(f.window(t))
		done := make(chan error, 1)
		go func() {
			_, err := f.service.Query(ctx, queryOf(subjectOne, `"load"`, currentWindow))
			done <- err
		}()
		synctest.Wait()
		cancel()

		var refused *apperror.AppError
		require.ErrorAs(t, <-done, &refused)
		assert.Equal(t, "CANCELLED", refused.Code)
	})
}

func TestACatalogSaysWhatAClaimTakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, options{})

		catalog, err := f.service.Catalog(f.window(t), catalogOf(subjectOne))

		require.NoError(t, err)
		encoded, err := json.Marshal(catalog)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"inputs":["cluster"],"dimensions":[],"options":[]`)
		assert.Contains(t, string(encoded), `"inputs":[],"dimensions":[{"key":"part","label":"Part"}],"options":[{"kind":"since","label":"Since"}]`)
	})
}

// lentToGamma lends every type of Alpha to one plugin.
type lentToGamma struct{}

func (lentToGamma) Borrowers(string) []string { return []string{"gamma"} }

func (lentToGamma) MayRead(context.Context, invocation.Principal, access.Key, string, string) access.Lending {
	return access.Lending{State: access.Lent}
}

func TestACatalogSaysWhoseDefinitionASignalIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gamma := hubtest.NewFake()
		gamma.SetCatalog(signals.Catalog{Epoch: "1", Descriptors: []signals.Descriptor{{
			ID: "gamma.load", Kind: signals.KindSeries, Unit: unit.None,
			Source:  signals.Source{PluginID: "gamma", ProviderID: "recipes"},
			Applies: signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
			Recipe:  &signals.Recipe{ID: "gamma.load", Unit: unit.None, Evaluator: "eval", Expression: "of-gamma"},
		}}})
		f := newFixture(t, options{lending: lentToGamma{}, others: hubtest.Providers{"gamma": gamma}})

		catalog, err := f.service.Catalog(f.window(t), catalogOf(subjectOne))

		require.NoError(t, err)
		encoded, err := json.Marshal(catalog)
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(string(encoded), `"by":"gamma"`), "only what the other plugin defines says so")
		assert.Contains(t, string(encoded), `"id":"gamma.load"`)
		assert.NotContains(t, string(encoded), "of-gamma")
	})
}

func TestNoAnswerHoldsARecipe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, options{})
		catalog, err := f.service.Catalog(f.window(t), catalogOf(subjectOne))
		require.NoError(t, err)
		require.Len(t, catalog.Signals, 2)
		query, err := f.service.Query(f.window(t), queryOf(subjectOne, `"load"`, rangeWindow))
		require.NoError(t, err)
		require.Len(t, query.Frames, 1)
		read, err := f.service.Read(f.window(t),
			strings.TrimSuffix(queryOf(subjectOne, `"load"`, rangeWindow), "}")+`,"mode":"summary"}`)
		require.NoError(t, err)
		require.Len(t, read.Summaries, 1)

		require.NotEmpty(t, f.provider.Queries()[0].Recipes, "the recipe went to its evaluator")
		encoded, err := json.Marshal([]any{catalog, query, read})
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), "recipe-")
		assert.NotContains(t, string(encoded), "owner-load")
	})
}

// A provider also has the SDK's Configure and Streamer. No method that Wails binds may answer with a value that a page
// could reach them through: not the provider, and no interface that could hold one.
func TestNoBoundMethodReturnsAProvider(t *testing.T) {
	ports := []reflect.Type{
		reflect.TypeFor[signals.Provider](), reflect.TypeFor[signals.Configurer](), reflect.TypeFor[signals.Streamer](),
	}
	service := reflect.TypeFor[*desktop.Service]()
	var bound []string
	seen := map[reflect.Type]bool{}
	var walk func(path string, kind reflect.Type)
	walk = func(path string, kind reflect.Type) {
		if seen[kind] {
			return
		}
		seen[kind] = true
		for _, port := range ports {
			assert.False(t, kind.Implements(port) || reflect.PointerTo(kind).Implements(port), "%s is a %s", path, port)
		}
		switch kind.Kind() { //nolint:exhaustive // every other kind holds no value of another type
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			assert.Fail(t, "a result can hold anything", "%s is %s", path, kind)
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(path+"[]", kind.Elem())
		case reflect.Map:
			walk(path+"[key]", kind.Key())
			walk(path+"[]", kind.Elem())
		case reflect.Struct:
			for i := range kind.NumField() {
				walk(path+"."+kind.Field(i).Name, kind.Field(i).Type)
			}
		}
	}
	for i := range service.NumMethod() {
		method := service.Method(i)
		bound = append(bound, method.Name)
		for j := range method.Type.NumOut() {
			out := method.Type.Out(j)
			if out != reflect.TypeFor[error]() {
				walk(method.Name, out)
			}
		}
	}
	assert.Equal(t, []string{
		"Ack", "AddBinding", "Catalog", "Close", "ConnectionCatalog", "CountLines", "DeleteDatasource", "DiscoverLabels", "FoundSources", "HideFound", "LinesBefore", "ListBindings", "ListDatasources", "ListFacetValues",
		"ListSaved", "ListSessions", "ListSources", "Open", "OpenLog", "PreviewRecipe", "Providers", "Query", "Read", "ReadLine", "Refusal", "RemoveBinding", "SaveDatasource", "ServiceShutdown", "SetPreference", "SetShown", "SetUpSource", "Settings",
		"ShowFound", "SourceHealth", "TestDatasource", "TrySource", "UpdateSelection", "Watch",
	}, bound)
}

// golden compares the JSON of answer with its file, which is what a window's codec is written from.
func golden(t *testing.T, name string, answer any) {
	t.Helper()
	encoded, err := json.MarshalIndent(answer, "", "  ")
	require.NoError(t, err)
	encoded = append(encoded, '\n')
	path := filepath.Join("testdata", name)
	if *update {
		require.NoError(t, os.WriteFile(path, encoded, 0o600))
	}
	want, err := os.ReadFile(path)
	require.True(t, err == nil || errors.Is(err, os.ErrNotExist), "%v", err)
	assert.Equal(t, string(want), string(encoded), name)
}

// Every frame of an answer is one that a window's decoder reads.
func requireFrames(t *testing.T, frames []json.RawMessage) {
	t.Helper()
	for _, encoded := range frames {
		_, err := signals.FromJSON(encoded)
		require.NoError(t, err)
	}
}

func TestTheAnswersMatchTheirGoldens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := hubtest.NewFake()
		claim := fixtureCatalog().Descriptors[0]
		claim.Recipe, claim.MinInterval = nil, 0
		claim.Source = signals.Source{
			PluginID: hubtest.Beta, ProviderID: hubtest.Beta, DatasourceUID: "source-7", DatasourceKind: "fixture",
		}
		other.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{claim}})
		broken := hubtest.NewFake()
		broken.FailDescribe(status.Error(codes.Unavailable, "unreachable"))
		f := newFixture(t, options{
			others: hubtest.Providers{hubtest.Beta: other, "gamma": broken},
			sources: func(access.Key) []access.Key {
				return []access.Key{{Plugin: hubtest.Beta, Connection: "b"}, {Plugin: "gamma", Connection: "c"}}
			},
		})

		catalog, err := f.service.Catalog(f.window(t), catalogOf(subjectOne))
		require.NoError(t, err)
		golden(t, "catalog.json", catalog)

		query, err := f.service.Query(f.window(t), queryOf(subjectOne, `"load","absent"`, currentWindow))
		require.NoError(t, err)
		requireFrames(t, query.Frames)
		golden(t, "query.json", query)

		request := queryOf(subjectOne, `"load"`, rangeWindow)
		summary, err := f.service.Read(f.window(t), strings.TrimSuffix(request, "}")+`,"mode":"summary"}`)
		require.NoError(t, err)
		require.Len(t, summary.Summaries, 1)
		requireFrames(t, []json.RawMessage{summary.Summaries[0].Header})
		golden(t, "read_summary.json", summary)

		page := strings.TrimSuffix(queryOf(subjectOne, `"lines"`, rowsWindow), "}")
		first, err := f.service.Read(f.window(t), page+`,"maxRows":10}`)
		require.NoError(t, err)
		require.NotEmpty(t, first.NextCursor)
		requireFrames(t, first.Frames)
		cursor := first.NextCursor
		// The cursor is sealed with a key of the process.
		first.NextCursor = "<sealed>"
		golden(t, "read_page.json", first)

		second, err := f.service.Read(f.window(t), page+`,"maxRows":10,"cursor":"`+cursor+`"}`)
		require.NoError(t, err)
		assert.Empty(t, second.NextCursor)
		require.Len(t, second.Frames, 1)
		frame, err := signals.FromJSON(second.Frames[0])
		require.NoError(t, err)
		assert.Equal(t, 1, frame.Rows)
		last := f.provider.Queries()[len(f.provider.Queries())-1]
		assert.Equal(t, "provider-cursor", last.Window.Rows.Cursor)
	})
}
