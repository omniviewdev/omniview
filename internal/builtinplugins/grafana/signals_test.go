package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/signalstest"
)

const (
	secret  = "s3cr3t-t0ken"
	fakeURL = "http://metrics.test"
	at      = int64(1_700_000_000_000_000)
)

// keys is the host's port of credentials: one token for every datasource's slot.
type keys struct {
	mu        sync.Mutex
	leases    []string
	forgotten []string
	forgetErr error
}

func (k *keys) Lease(_ context.Context, datasource, slot string) (credential.Lease, func(), error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.leases = append(k.leases, datasource+"/"+slot)
	return credential.Lease{Type: credential.TypeBearer, Material: credential.Bearer([]byte(secret))}, func() {}, nil
}

func (k *keys) Forget(_ context.Context, datasource string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgotten = append(k.forgotten, datasource)
	return k.forgetErr
}

// prometheus answers the requests for fakeURL in memory, and sends every other one over the network.
type prometheus struct {
	mu      sync.Mutex
	series  []signalstest.EvaluatedSeries
	queries []string
	// tokens counts the requests that carried a credential.
	tokens int
	// hold, when it is not nil, keeps a request until it is closed or the request's context ends.
	hold chan struct{}
	// arrived is told of each request that is held.
	arrived chan struct{}
}

func (p *prometheus) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Host != "metrics.test" {
		return http.DefaultTransport.RoundTrip(request)
	}
	p.mu.Lock()
	if request.Header.Get("Authorization") != "" {
		p.tokens++
	}
	hold, arrived := p.hold, p.arrived
	p.mu.Unlock()
	if hold != nil {
		if arrived != nil {
			arrived <- struct{}{}
		}
		select {
		case <-hold:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	}
	body := ""
	if request.Body != nil {
		data, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		body = string(data)
	}
	recorder := httptest.NewRecorder()
	p.answer(recorder, request.URL.Path, body)
	return recorder.Result(), nil
}

func (p *prometheus) answer(w http.ResponseWriter, path, body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.Contains(path, "/label/") {
		_, _ = io.WriteString(w, `{"status":"success","data":["api"]}`)
		return
	}
	form := make(map[string]string)
	for pair := range strings.SplitSeq(body, "&") {
		name, value, _ := strings.Cut(pair, "=")
		form[name], _ = unescape(value)
	}
	if query := form["query"]; query != "" && query != "vector(1)" {
		p.queries = append(p.queries, query)
	}
	ranged := strings.HasSuffix(path, "/query_range")
	result := make([]map[string]any, 0, len(p.series))
	for _, series := range p.series {
		labels := make(map[string]string, len(series.Labels))
		for _, label := range series.Labels {
			labels[label.Key] = label.Value
		}
		sample := []any{float64(series.At) / 1e6, strconv.FormatFloat(series.Value, 'g', -1, 64)}
		if ranged {
			result = append(result, map[string]any{"metric": labels, "values": [][]any{sample}})
		} else {
			result = append(result, map[string]any{"metric": labels, "value": sample})
		}
	}
	kind := "vector"
	if ranged {
		kind = "matrix"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": kind, "result": result}})
}

func (p *prometheus) used() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tokens
}

type rig struct {
	provider *Provider
	keys     *keys
	server   *prometheus
	dir      string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{keys: &keys{}, server: &prometheus{}, dir: t.TempDir()}
	r.provider = NewProvider(func() (*os.Root, error) { return os.OpenRoot(r.dir) }, r.keys)
	r.provider.roundTripper = r.server
	t.Cleanup(func() { require.NoError(t, r.provider.Close()) })
	return r
}

func datasourceAt(id, url string, more ...string) signals.Datasource {
	out := signals.Datasource{ID: id, Name: "main", CredentialSlot: Slot, Values: []signals.SettingValue{
		{Name: settingURL, Value: url}, {Name: settingKind, Value: kindPrometheus}, {Name: settingInsecure, Value: "true"},
	}}
	for i := 0; i < len(more); i += 2 {
		out.Values = slices.DeleteFunc(out.Values, func(v signals.SettingValue) bool { return v.Name == more[i] })
		out.Values = append(out.Values, signals.SettingValue{Name: more[i], Value: more[i+1]})
	}
	return out
}

func (r *rig) do(t *testing.T, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	t.Helper()
	request.Connection, request.Deadline = ConnectionID, 5*time.Second
	return r.provider.Configure(t.Context(), request)
}

func (r *rig) save(t *testing.T, d signals.Datasource) {
	t.Helper()
	_, err := r.do(t, signals.ConfigureRequest{Save: &d})
	require.NoError(t, err)
}

func thing(id string) signals.QuerySubject {
	return signals.QuerySubject{PluginID: "alpha", Subject: resourcev2.Subject{
		Route:     resourcev2.AccessRoute{Connection: ConnectionID},
		Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "alpha", Authority: "a", Type: "things", ID: id}},
	}}
}

func cpu() signals.Recipe {
	return signals.Recipe{
		ID: "cpu.usage", Evaluator: "promql", Expression: `sum by (thing) (up{thing=~"{{thing}}"})`,
		Params: []signals.RecipeParam{{Name: "thing", Value: "subject.id"}},
	}
}

func (r *rig) query(ctx context.Context) (signals.QueryResponse, error) {
	return r.provider.Query(ctx, signals.QueryRequest{
		Connection: ConnectionID, Datasource: "ds-1", Subjects: []signals.QuerySubject{thing("a")}, Signals: []string{"cpu.usage"},
		Recipes: []signals.Recipe{cpu()}, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: at}}, Deadline: 5 * time.Second,
	})
}

func (r *rig) read(t *testing.T) []signals.Frame {
	t.Helper()
	response, err := r.query(t.Context())
	require.NoError(t, err)
	return response.Frames
}

func statusOf(frames []signals.Frame) signals.Status {
	return signals.StatusFromCode(int(frames[0].Fields[2].Codes[0]))
}

func TestTheProviderKeepsTheContract(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	step := int64(15_000_000)
	signalstest.Run(t, r.provider, signalstest.Fixtures{
		Connection: ConnectionID, Subjects: []signals.QuerySubject{thing("a"), thing("b")}, At: at,
		Window: signals.Window{From: at - 4*step, To: at, Step: (15 * time.Second).Microseconds()},
		Hold: func() func() {
			release := make(chan struct{})
			r.server.mu.Lock()
			r.server.hold = release
			r.server.mu.Unlock()
			return func() {
				r.server.mu.Lock()
				r.server.hold = nil
				r.server.mu.Unlock()
				close(release)
			}
		},
		Configure: &signalstest.Configuration{
			Datasource:      signals.Datasource{Name: "other", CredentialSlot: Slot, Values: datasourceAt("", fakeURL).Values},
			CredentialSlots: []string{Slot}, CredentialUses: r.server.used,
			Discover: &signals.DiscoverRequest{Metric: "up", Label: "job", From: at - step, To: at, Limit: 5},
			Preview: &signals.PreviewRequest{Recipe: cpu(), Subject: thing("a"),
				Window: signals.ReadWindow{Current: &signals.CurrentRead{At: at}}},
		},
		Evaluation: &signalstest.Evaluation{
			Recipe: cpu(),
			Give: func(series []signalstest.EvaluatedSeries) {
				r.server.mu.Lock()
				defer r.server.mu.Unlock()
				r.server.series, r.server.queries = series, nil
			},
			Sent: func() []string {
				r.server.mu.Lock()
				defer r.server.mu.Unlock()
				return slices.Clone(r.server.queries)
			},
		},
	})
}

func TestAnUnsavedTestSendsNoToken(t *testing.T) {
	r := newRig(t)
	unsaved := datasourceAt("", fakeURL)

	response, err := r.do(t, signals.ConfigureRequest{Test: &unsaved})

	require.NoError(t, err)
	assert.True(t, response.Test.OK)
	assert.Empty(t, r.keys.leases)
	assert.Zero(t, r.server.used())
}

func TestARedirectCarriesNoToken(t *testing.T) {
	r := newRig(t)
	presented := make(chan string, 4)
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		presented <- request.Header.Get("Authorization")
	}))
	defer other.Close()
	first := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer first.Close()
	r.save(t, datasourceAt("ds-1", first.URL))

	response, err := r.do(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}})

	require.NoError(t, err)
	assert.False(t, response.Test.OK)
	assert.Equal(t, signals.StatusFailed, statusOf(r.read(t)))
	assert.Empty(t, presented, "the other server was not asked")
}

func TestPlainHTTPNeedsTheOptIn(t *testing.T) {
	for name, c := range map[string]struct {
		datasource signals.Datasource
		allowed    bool
	}{
		"plain without the opt-in":         {datasourceAt("ds-1", fakeURL, settingInsecure, "false"), false},
		"plain with it":                    {datasourceAt("ds-1", fakeURL), true},
		"upper case is plain too":          {datasourceAt("ds-1", "HTTP://metrics.test", settingInsecure, ""), false},
		"a cloud over plain HTTP":          {datasourceAt("ds-1", fakeURL, settingKind, kindCloud, settingUsername, "7"), false},
		"a cloud with no username":         {datasourceAt("ds-1", "https://metrics.test", settingKind, kindCloud), false},
		"a cloud":                          {datasourceAt("ds-1", "https://metrics.test", settingKind, kindCloud, settingUsername, "7"), true},
		"a grafana with no uid":            {datasourceAt("ds-1", fakeURL, settingKind, kindGrafana), false},
		"a grafana with a path as its uid": {datasourceAt("ds-1", fakeURL, settingKind, kindGrafana, settingUID, "a/../b"), false},
		"a grafana with a username":        {datasourceAt("ds-1", fakeURL, settingKind, kindGrafana, settingUID, "p1", settingUsername, "u"), false},
		"a grafana":                        {datasourceAt("ds-1", fakeURL, settingKind, kindGrafana, settingUID, "p1"), true},
		"a URL with a password":            {datasourceAt("ds-1", "https://u:p@metrics.test"), false},
	} {
		r := newRig(t)
		_, err := r.do(t, signals.ConfigureRequest{Save: &c.datasource})
		if c.allowed {
			require.NoError(t, err, name)
			continue
		}
		assert.Equal(t, signals.FailInvalid, signals.ProviderErrorKindOf(err), name)
	}
}

func TestNoSecretInTheStateFile(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	require.Equal(t, signals.StatusMissing, statusOf(r.read(t)))
	require.NotEmpty(t, r.keys.leases)

	data, err := os.ReadFile(r.dir + "/" + stateFile)
	require.NoError(t, err)
	assert.NotContains(t, string(data), secret)
	info, err := os.Stat(r.dir + "/" + stateFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	again := NewProvider(func() (*os.Root, error) { return os.OpenRoot(r.dir) }, r.keys)
	t.Cleanup(func() { require.NoError(t, again.Close()) })
	list, err := again.Configure(t.Context(), signals.ConfigureRequest{Connection: ConnectionID, List: &signals.ListDatasources{}})
	require.NoError(t, err)
	require.Len(t, list.List.Datasources, 1)
	assert.Equal(t, "ds-1", list.List.Datasources[0].ID)
}

func TestADeletedDatasourceForgetsItsBinding(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.save(t, datasourceAt("ds-1", fakeURL, settingInsecure, "true"))
	require.Empty(t, r.keys.forgotten, "a save that sends the token to the same place keeps the binding")

	r.save(t, datasourceAt("ds-1", "http://metrics.test/elsewhere"))
	require.Equal(t, []string{"ds-1"}, r.keys.forgotten, "a token is not sent to another place without a new binding")

	r.keys.forgetErr = errors.New("the activation ended")
	_, err := r.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
	require.Equal(t, signals.FailUnavailable, signals.ProviderErrorKindOf(err))
	list, err := r.do(t, signals.ConfigureRequest{List: &signals.ListDatasources{}})
	require.NoError(t, err)
	require.Len(t, list.List.Datasources, 1, "what was not forgotten stays")

	r.keys.forgetErr = nil
	_, err = r.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"ds-1", "ds-1", "ds-1"}, r.keys.forgotten)
}

func TestASeriesIsMatchedByItsWholeIdentity(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	series := func(thing string, value float64) signalstest.EvaluatedSeries {
		return signalstest.EvaluatedSeries{Labels: []signals.Label{{Key: "thing", Value: thing}}, Value: value, At: at}
	}

	r.server.series = []signalstest.EvaluatedSeries{series("another", 9), series("a", 2)}
	frames := r.read(t)
	require.Equal(t, signals.StatusOK, statusOf(frames))
	assert.InDelta(t, 2, frames[0].Fields[1].Numbers[0], 0)

	r.server.series = []signalstest.EvaluatedSeries{series("a", 2), series("a", 3)}
	assert.Equal(t, signals.StatusAmbiguous, statusOf(r.read(t)))
}

// A save retires the client of the datasource, so that a request of what was saved before does not answer.
func TestASaveCancelsWhatIsInFlight(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	hold := make(chan struct{})
	defer close(hold)
	r.server.hold, r.server.arrived = hold, make(chan struct{}, 1)
	answered := make(chan signals.QueryResponse, 1)
	ctx := t.Context()
	go func() {
		response, err := r.query(ctx)
		assert.NoError(t, err)
		answered <- response
	}()
	<-r.server.arrived

	r.save(t, datasourceAt("ds-1", fakeURL))

	assert.Equal(t, signals.StatusFailed, statusOf((<-answered).Frames))
}

func TestAnUnboundDatasourceIsDeniedAndSendsNothing(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.provider.port = refusing{r.keys}

	assert.Equal(t, signals.StatusDenied, statusOf(r.read(t)))
	assert.Empty(t, r.server.queries)
}

type refusing struct{ *keys }

func (refusing) Lease(context.Context, string, string) (credential.Lease, func(), error) {
	return credential.Lease{}, nil, errors.New("not configured")
}
