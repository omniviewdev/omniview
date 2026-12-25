package grafana

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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
	// waits, when it is not nil, keeps a Forget until it is closed, as a keychain's dialog does.
	waits chan struct{}
	// during runs while a Forget is answered, and is told how many there have been.
	during func(forgets int)
	// held counts the leases that are not given back.
	held int
}

func (k *keys) Lease(_ context.Context, datasource, slot string, _ *url.URL) (credential.Lease, func(), error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.leases = append(k.leases, datasource+"/"+slot)
	k.held++
	return credential.Lease{Type: credential.TypeBearer, Material: credential.Bearer([]byte(secret))}, func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.held--
	}, nil
}

func (k *keys) Forget(_ context.Context, datasource string) error {
	k.mu.Lock()
	k.forgotten = append(k.forgotten, datasource)
	waits, err := k.waits, k.forgetErr
	during, forgets := k.during, len(k.forgotten)
	k.mu.Unlock()
	if during != nil {
		during(forgets)
	}
	if waits != nil {
		<-waits
	}
	return err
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
	// deaf keeps a held request although its context ended.
	deaf bool
	// refuses is the HTTP status of a request for a path and query, and zero for one that is answered.
	refuses func(path, query string) int
	// says, when it is not empty, is the body of every answer.
	says string
	// down is a server that is not reached.
	down bool
	// authorizations are the headers of the requests that carried one.
	authorizations []string
	// during runs while a request is answered.
	during func()
}

func (p *prometheus) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Host != "metrics.test" {
		return http.DefaultTransport.RoundTrip(request)
	}
	p.mu.Lock()
	if authorization := request.Header.Get("Authorization"); authorization != "" {
		p.tokens++
		p.authorizations = append(p.authorizations, authorization)
	}
	hold, arrived, deaf, down, during := p.hold, p.arrived, p.deaf, p.down, p.during
	p.mu.Unlock()
	if down {
		return nil, errors.New("no route")
	}
	if during != nil {
		during()
	}
	if hold != nil {
		if arrived != nil {
			arrived <- struct{}{}
		}
		if deaf {
			<-hold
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
	if p.refuses != nil {
		query, _ := unescape(strings.TrimPrefix(body, "query="))
		if code := p.refuses(path, query); code != 0 {
			// The body is one that would be read, so that the status alone refuses it.
			if code >= http.StatusMultipleChoices && code < http.StatusBadRequest {
				w.Header().Set("Location", "http://elsewhere.test/")
			}
			w.WriteHeader(code)
			answer := `{"status":"success","data":{"resultType":"vector","result":[]}}`
			// A server of the Prometheus API says of a query that it refuses that it is an error.
			if code == http.StatusBadRequest || code == http.StatusUnprocessableEntity {
				answer = `{"status":"error","errorType":"bad_data","error":"x"}`
			}
			// And of one that it does not allow, that it is not allowed.
			if code == http.StatusForbidden {
				answer = `{"message":"permission denied"}`
			}
			if p.says != "" {
				answer = p.says
			}
			_, _ = io.WriteString(w, answer)
			return
		}
	}
	if p.says != "" {
		_, _ = io.WriteString(w, p.says)
		return
	}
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

// product is the name under which datasourceAt takes the product of the datasource, which is no setting.
const asProduct = "product"

func datasourceAt(id, url string, more ...string) signals.Datasource {
	out := signals.Datasource{ID: id, Name: "main", CredentialSlot: Slot, Type: kindPrometheus, Values: []signals.SettingValue{
		{Name: settingURL, Value: url}, {Name: settingInsecure, Value: "true"},
	}}
	for i := 0; i < len(more); i += 2 {
		if more[i] == asProduct {
			out.Type = more[i+1]
			continue
		}
		out.Values = slices.DeleteFunc(out.Values, func(v signals.SettingValue) bool { return v.Name == more[i] })
		out.Values = append(out.Values, signals.SettingValue{Name: more[i], Value: more[i+1]})
	}
	// A cloud has no plain HTTP to allow.
	if out.Type == typeCloud {
		out.Values = slices.DeleteFunc(out.Values, func(v signals.SettingValue) bool { return v.Name == settingInsecure })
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
	return r.queryOf(ctx, "ds-1")
}

func (r *rig) queryOf(ctx context.Context, datasource string) (signals.QueryResponse, error) {
	return r.provider.Query(ctx, signals.QueryRequest{
		Connection: ConnectionID, Datasource: datasource, Subjects: []signals.QuerySubject{thing("a")}, Signals: []string{"cpu.usage"},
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
			Datasource:      signals.Datasource{Name: "other", CredentialSlot: Slot, Type: kindPrometheus, Values: datasourceAt("", fakeURL).Values},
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
	_, err = r.query(t.Context())
	assert.Equal(t, signals.FailInternal, signals.ProviderErrorKindOf(err), "a redirect is a failure of the source")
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
		"a cloud over plain HTTP":          {datasourceAt("ds-1", fakeURL, asProduct, typeCloud, settingUsername, "7"), false},
		"a cloud with no username":         {datasourceAt("ds-1", "https://metrics.test", asProduct, typeCloud), false},
		"a cloud":                          {datasourceAt("ds-1", "https://metrics.test", asProduct, typeCloud, settingUsername, "7"), true},
		"a grafana with no uid":            {datasourceAt("ds-1", fakeURL, asProduct, kindGrafana), false},
		"a grafana with a path as its uid": {datasourceAt("ds-1", fakeURL, asProduct, kindGrafana, settingUID, "a/../b"), false},
		"a grafana with a username":        {datasourceAt("ds-1", fakeURL, asProduct, kindGrafana, settingUID, "p1", settingUsername, "u"), false},
		"a grafana":                        {datasourceAt("ds-1", fakeURL, asProduct, kindGrafana, settingUID, "p1"), true},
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
	require.Equal(t, []string{"ds-1", "ds-1"}, r.keys.forgotten, "a token is not sent to another place without a new binding")

	r.keys.forgetErr = errors.New("the activation ended")
	_, err := r.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
	require.Equal(t, signals.FailUnavailable, signals.ProviderErrorKindOf(err))
	list, err := r.do(t, signals.ConfigureRequest{List: &signals.ListDatasources{}})
	require.NoError(t, err)
	require.Len(t, list.List.Datasources, 1, "what was not forgotten stays")

	r.keys.forgetErr = nil
	_, err = r.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"ds-1", "ds-1", "ds-1", "ds-1", "ds-1"}, r.keys.forgotten)
}

// A token that is bound while the address is being changed was bound for the old one: it is forgotten again once the
// new address is written, and the datasource answers nothing until then.
func TestATokenBoundDuringAChangeOfAddressIsForgotten(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	var during []signals.ProviderErrorKind
	r.keys.during = func(int) {
		_, err := r.queryOf(context.Background(), "ds-1")
		during = append(during, signals.ProviderErrorKindOf(err))
	}

	r.save(t, datasourceAt("ds-1", "http://metrics.test/elsewhere"))

	assert.Equal(t, []signals.ProviderErrorKind{signals.FailUnavailable, signals.FailUnavailable}, during)
	assert.Empty(t, r.keys.leases, "no token is read while the address changes")
	_, err := r.queryOf(t.Context(), "ds-1")
	require.NoError(t, err)
}

// A password may be a word that the answers of a server hold, as a name of a job does. A read refuses only the echo of
// a bearer token; a list of label values, which is shown as it is, refuses both.
func TestAPasswordThatAReadHoldsDoesNotFailIt(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL, settingUsername, "7"))
	r.server.says = `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"thing":"a","seen":"` +
		secret + `"},"value":[1700000000,"1"]}]}}`

	assert.Equal(t, signals.StatusOK, statusOf(r.read(t)))

	r.server.says = `{"status":"success","data":["` + secret + `"]}`
	_, err := r.do(t, signals.ConfigureRequest{Discover: &signals.DiscoverRequest{
		Datasource: "ds-1", Metric: "up", Label: "job", From: at - 60_000_000, To: at, Limit: 5,
	}})
	assert.Equal(t, signals.FailUnavailable, signals.ProviderErrorKindOf(err))
}

// A server's failure passes: an answer of it would be kept and shown again, so it is no answer.
func TestAServersFailureIsNotAnAnswerThatIsKept(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	code := http.StatusBadGateway
	r.server.refuses = func(string, string) int { return code }

	_, err := r.queryOf(t.Context(), "ds-1")
	// A server that answered is not one that was not reached.
	assert.Equal(t, signals.FailInternal, signals.ProviderErrorKindOf(err))

	code = 0
	_, err = r.queryOf(t.Context(), "ds-1")
	require.NoError(t, err)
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

func TestAnUnboundDatasourceSendsNothing(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.provider.port = refusing{r.keys}

	_, err := r.query(t.Context())

	require.ErrorIs(t, err, errCredential)
	assert.Empty(t, r.server.queries)
}

// A keychain's dialog may keep a token from being forgotten for as long as a person likes: the datasource that is
// changed answers nothing meanwhile, and nothing else waits.
func TestForgettingATokenHoldsNothingElseBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.save(t, datasourceAt("ds-1", fakeURL))
		r.save(t, datasourceAt("ds-2", fakeURL))
		r.keys.waits = make(chan struct{})
		saved := make(chan error, 1)
		go func() {
			moved := datasourceAt("ds-1", "http://metrics.test/elsewhere")
			_, err := r.provider.Configure(context.Background(), signals.ConfigureRequest{Connection: ConnectionID, Save: &moved})
			saved <- err
		}()
		synctest.Wait()

		var other, changed error
		var closed bool
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, other = r.queryOf(context.Background(), "ds-2")
			_, changed = r.queryOf(context.Background(), "ds-1")
			assert.NoError(t, r.provider.Close())
			closed = true
		}()
		synctest.Wait()
		assert.True(t, closed, "nothing waits for the keychain")
		close(r.keys.waits)
		<-done

		require.NoError(t, other)
		assert.Equal(t, signals.FailUnavailable, signals.ProviderErrorKindOf(changed), "a token that is moving is not sent")
		assert.Error(t, <-saved, "nothing is written once the provider is closed")
	})
}

// cores is a recipe of another signal over the same subjects.
func cores() signals.Recipe {
	out := cpu()
	out.ID, out.Expression = "memory.used", `sum by (thing) (mem{thing=~"{{thing}}"})`
	return out
}

func ranged(subjects []signals.QuerySubject, points int, recipes ...signals.Recipe) signals.QueryRequest {
	request := signals.QueryRequest{
		Connection: ConnectionID, Datasource: "ds-1", Subjects: subjects, Recipes: recipes, Deadline: 5 * time.Second,
		Window: signals.ReadWindow{Range: &signals.Window{From: at - int64(points-1)*1_000_000, To: at, Step: 1_000_000}},
	}
	for _, r := range recipes {
		request.Signals = append(request.Signals, r.ID)
	}
	return request
}

func labelled(thing string, value float64) signalstest.EvaluatedSeries {
	return signalstest.EvaluatedSeries{Labels: []signals.Label{{Key: "thing", Value: thing}}, Value: value, At: at}
}

// The host gives a frame of no data to every pair that has no answer, so signals that ended differently are asked apart.
func TestSignalsThatEndDifferentlyAreAskedApart(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.server.series = []signalstest.EvaluatedSeries{labelled("a", 1)}
	r.server.refuses = func(_, query string) int {
		if strings.Contains(query, "mem{") {
			return http.StatusUnprocessableEntity
		}
		return 0
	}
	subjects := []signals.QuerySubject{thing("a"), thing("b")}

	_, err := r.provider.Query(t.Context(), ranged(subjects, 3, cpu(), cores()))
	require.Equal(t, signals.FailTooLarge, signals.ProviderErrorKindOf(err))

	response, err := r.provider.Query(t.Context(), ranged(subjects, 3, cores()))
	require.NoError(t, err)
	require.Len(t, response.Frames, 1)
	assert.Equal(t, signals.StatusInvalidContext, response.Frames[0].Meta.Status)
}

func TestPointsThatDoNotFitAreAskedForInParts(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.server.series = []signalstest.EvaluatedSeries{labelled("a", 1), labelled("b", 2)}
	most := signals.MaxPoints*2/3 + 1
	for name, request := range map[string]signals.QueryRequest{
		"one signal of two subjects": ranged([]signals.QuerySubject{thing("a"), thing("b")}, most, cpu()),
		"two signals of one subject": ranged([]signals.QuerySubject{thing("a")}, most, cpu(), cores()),
	} {
		_, err := r.provider.Query(t.Context(), request)
		assert.Equal(t, signals.FailTooLarge, signals.ProviderErrorKindOf(err), name)
	}

	response, err := r.provider.Query(t.Context(), ranged([]signals.QuerySubject{thing("a")}, most, cpu()))
	require.NoError(t, err)
	require.Len(t, response.Frames, 1)
	assert.Equal(t, most, response.Frames[0].Rows)
}

func TestWhatIsNotAnsweredIsNotFramed(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.server.down = true

	_, err := r.queryOf(t.Context(), "ds-1")
	require.Equal(t, signals.FailUnavailable, signals.ProviderErrorKindOf(err))

	r.server.down = false
	ctx, cancel := context.WithCancel(t.Context())
	r.server.during = cancel
	_, err = r.queryOf(ctx, "ds-1")
	require.ErrorIs(t, err, context.Canceled)
}

func TestWhatAServerAnswersBecomesAStatus(t *testing.T) {
	for name, c := range map[string]struct {
		code   int
		says   string
		status signals.Status
		// failure is the kind of a read that nothing was answered of, which has no frames.
		failure signals.ProviderErrorKind
	}{
		"unauthorized":         {code: http.StatusUnauthorized, status: signals.StatusDenied},
		"forbidden":            {code: http.StatusForbidden, status: signals.StatusDenied},
		"a server's refusal":   {code: http.StatusBadRequest, status: signals.StatusInvalidContext},
		"nothing of that path": {code: http.StatusNotFound, failure: signals.FailInternal},
		"the token written back": {says: `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"thing":"a","seen":"` +
			secret + `"},"value":[1700000000,"1"]}]}}`, failure: signals.FailInternal},
		"more than a response may be": {says: strings.Repeat(" ", signals.MaxResponseBytes+1), failure: signals.FailTooLarge},
	} {
		r := newRig(t)
		r.save(t, datasourceAt("ds-1", fakeURL))
		r.server.says = c.says
		r.server.refuses = func(string, string) int { return c.code }

		response, err := r.query(t.Context())

		if c.failure != "" {
			assert.Equal(t, c.failure, signals.ProviderErrorKindOf(err), name)
		} else if assert.NoError(t, err, name) {
			assert.Equal(t, c.status, statusOf(response.Frames), name)
		}
		assert.Zero(t, r.keys.held, "the lease is given back: %s", name)
	}
}

func TestARecipeThatCannotBeCompiledIsAStatus(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	broken := cpu()
	broken.Expression = `up{thing="{{thing}}"}`

	response, err := r.provider.Query(t.Context(), signals.QueryRequest{
		Connection: ConnectionID, Datasource: "ds-1", Subjects: []signals.QuerySubject{thing("a")}, Signals: []string{broken.ID},
		Recipes: []signals.Recipe{broken}, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: at}}, Deadline: time.Second,
	})

	require.NoError(t, err)
	assert.Equal(t, signals.StatusInvalidMapping, statusOf(response.Frames))
	assert.Empty(t, r.server.queries)
}

func TestAUsernameIsSentAsBasicAuthentication(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL, settingUsername, "7"))

	r.read(t)

	require.Len(t, r.server.authorizations, 1)
	assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("7:"+secret)), r.server.authorizations[0])
}

func TestASavedDatasourceThatTheRulesRefuseIsNotAsked(t *testing.T) {
	r := newRig(t)
	require.NoError(t, os.WriteFile(r.dir+"/"+stateFile,
		[]byte(`[{"id":"ds-1","name":"n","slot":"token","settings":{"url":"http://metrics.test","kind":"prometheus"}}]`), 0o600))

	_, err := r.queryOf(t.Context(), "ds-1")

	assert.Equal(t, signals.FailInvalid, signals.ProviderErrorKindOf(err))
	assert.Empty(t, r.keys.leases)
}

func TestATestOfASavedDatasourceSendsItsTokenToAQuery(t *testing.T) {
	grafana := datasourceAt("ds-1", fakeURL, asProduct, kindGrafana, settingUID, "p1")
	for name, c := range map[string]struct {
		datasource signals.Datasource
		refuses    func(string, string) int
		says       string
		code       signals.SettingIssueCode
	}{
		"a refused token": {grafana, func(path, _ string) int {
			if path == "/api/health" {
				return 0
			}
			return http.StatusUnauthorized
		}, "", signals.IssueUnauthorized},
		"a wrong uid": {grafana, func(path, _ string) int {
			if strings.HasPrefix(path, "/api/datasources/proxy/uid/p1/") {
				return http.StatusNotFound
			}
			return 0
		}, "", signals.IssueFailed},
		"a page that is no answer": {datasourceAt("ds-1", fakeURL), nil, "<html>welcome</html>", signals.IssueFailed},
		"an answer of an error":    {datasourceAt("ds-1", fakeURL), nil, `{"status":"error"}`, signals.IssueFailed},
	} {
		r := newRig(t)
		r.save(t, c.datasource)
		r.server.refuses, r.server.says = c.refuses, c.says

		response, err := r.do(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}})

		require.NoError(t, err, name)
		require.False(t, response.Test.OK, name)
		assert.Equal(t, c.code, response.Test.Issues[0].Code, name)
	}
}

func TestCloseWaitsForWhatIsBeingRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.save(t, datasourceAt("ds-1", fakeURL))
		hold := make(chan struct{})
		r.server.hold, r.server.deaf = hold, true
		go func() { _, _ = r.queryOf(context.Background(), "ds-1") }()
		synctest.Wait()

		closed := false
		go func() {
			assert.NoError(t, r.provider.Close())
			closed = true
		}()
		synctest.Wait()
		require.False(t, closed)
		close(hold)
		synctest.Wait()
		require.True(t, closed)
	})
}

// A request whose datasource is saved again while it is answered does not answer with what was read before.
func TestAnAnswerOfARetiredClientIsNotGiven(t *testing.T) {
	r := newRig(t)
	r.save(t, datasourceAt("ds-1", fakeURL))
	r.server.series = []signalstest.EvaluatedSeries{labelled("a", 1)}
	var once sync.Once
	r.server.during = func() { once.Do(func() { r.save(t, datasourceAt("ds-1", fakeURL)) }) }

	assert.Equal(t, signals.StatusFailed, statusOf(r.read(t)))
}

type refusing struct{ *keys }

func (refusing) Lease(context.Context, string, string, *url.URL) (credential.Lease, func(), error) {
	return credential.Lease{}, nil, errors.New("not configured")
}
