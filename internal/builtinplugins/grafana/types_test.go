package grafana

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
)

// reply is what a product answers one path with: a status, a body and, for a redirect, where to.
type reply struct {
	status int
	body   string
}

// product is a metrics server in memory: a Prometheus, or a Grafana in front of one.
type product struct {
	mu sync.Mutex
	// answers says what a path and PromQL query are answered with; nil is down.
	answers func(path, query string) reply
	asked   []string
	sent    []string
	queries []url.Values
}

func (p *product) RoundTrip(request *http.Request) (*http.Response, error) {
	var form url.Values
	if request.Body != nil {
		data, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		if form, err = url.ParseQuery(string(data)); err != nil {
			return nil, err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, request.URL.Path)
	p.sent = append(p.sent, request.Header.Get("Authorization"))
	p.queries = append(p.queries, request.URL.Query())
	if p.answers == nil {
		return nil, io.ErrUnexpectedEOF
	}
	answer := p.answers(request.URL.Path, form.Get("query"))
	recorder := httptest.NewRecorder()
	if answer.status == http.StatusFound {
		recorder.Header().Set("Location", "https://sso.test/login")
	}
	recorder.WriteHeader(answer.status)
	_, _ = io.WriteString(recorder, answer.body)
	return recorder.Result(), nil
}

const (
	scalar = `{"status":"success","data":{"resultType":"scalar","result":[1700000000,"1"]}}`
	empty  = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	login  = `<!doctype html><title>Sign in</title>`
	listed = `[{"uid":"p1","name":"Prometheus prod","type":"prometheus"},{"uid":"l1","name":"Loki","type":"loki"},{"uid":"p2","name":"Mimir","type":"prometheus"}]`
	health = `{"database":"ok","version":"11.1.0"}`
	// promRefusal is a refusal as the servers of the Prometheus API write one.
	promRefusal = `{"status":"error","errorType":"forbidden","error":"not allowed"}`
)

// matrix is a range answer whose points are spaced by every and end now, as those of a server that is scraped are.
func matrixEvery(every time.Duration, values ...string) string {
	first := time.Now().Add(-time.Duration(len(values)-1) * every).Unix()
	points := make([]string, len(values))
	for i, value := range values {
		points[i] = point(first+int64(i)*int64(every/time.Second), value)
	}
	return matrixOf(points...)
}

func matrix(values ...string) string { return matrixEvery(time.Minute, values...) }

func point(at int64, value string) string {
	return "[" + strconv.FormatInt(at, 10) + `,"` + value + `"]`
}

func matrixOf(points ...string) string {
	return `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[` + strings.Join(points, ",") + `]}]}}`
}

// serving answers as a healthy product of either kind does, with CPU data.
func serving(path, _ string) reply {
	switch {
	case path == "/api/health":
		return reply{http.StatusOK, health}
	case path == "/api/datasources":
		return reply{http.StatusOK, listed}
	case strings.HasSuffix(path, "/query_range"):
		return reply{http.StatusOK, matrix("3.1", "NaN", "+Inf", "3.42")}
	}
	return reply{http.StatusOK, scalar}
}

func refusingAll(status int, body string) func(string, string) reply {
	return func(string, string) reply { return reply{status, body} }
}

// typed is a datasource of a product with a sign-in, as the host sends one to be tried.
func typed(kind string, more ...string) signals.Datasource {
	out := signals.Datasource{ID: "a-fresh-id", Name: "main", CredentialSlot: Slot, Type: kind, Values: []signals.SettingValue{
		{Name: settingURL, Value: "https://metrics.test"},
	}}
	switch kind {
	case "grafana":
		out.Values = append(out.Values, signals.SettingValue{Name: settingUID, Value: "p1"})
	case "grafana_cloud":
		out.Values = append(out.Values, signals.SettingValue{Name: settingUsername, Value: "7"})
	}
	for i := 0; i < len(more); i += 2 {
		out.Values = slices.DeleteFunc(out.Values, func(v signals.SettingValue) bool { return v.Name == more[i] })
		if more[i+1] != "" {
			out.Values = append(out.Values, signals.SettingValue{Name: more[i], Value: more[i+1]})
		}
	}
	return out
}

func products() []string { return []string{"prometheus", "grafana", "grafana_cloud"} }

// tried tests the datasource through the SDK's server and client, as the host does, against the product.
func tried(t *testing.T, server *product, datasource signals.Datasource) signals.TestResult {
	t.Helper()
	result := triedOver(t, server, datasource)
	assert.NotContains(t, strings.Join(server.asked, " "), secret)
	return result
}

// triedOver is tried over any way to a server.
func triedOver(t *testing.T, server http.RoundTripper, datasource signals.Datasource) signals.TestResult {
	t.Helper()
	provider := NewProvider(func() (*os.Root, error) { return os.OpenRoot(t.TempDir()) }, &keys{})
	provider.roundTripper = server
	served, err := serve(provider)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, served.close()) })
	request := signals.ConfigureRequest{Connection: ConnectionID, Deadline: 5 * time.Second, Test: &datasource}
	response, err := served.client.Configure(t.Context(), request)
	require.NoError(t, err)
	require.NoError(t, response.Validate(request))
	return *response.Test
}

func results(checks []signals.TestCheck) string {
	out := make([]string, len(checks))
	for i, check := range checks {
		out[i] = string(check.Step) + " " + string(check.Result)
		if check.Reason != "" {
			out[i] += " (" + string(check.Reason) + ")"
		}
	}
	return strings.Join(out, ", ")
}

func TestEachProductHasOnlyItsOwnFields(t *testing.T) {
	served := form()
	require.NoError(t, served.Validate())
	got := map[string][]string{}
	for _, kind := range served.Types {
		for _, field := range kind.Fields {
			got[kind.ID] = append(got[kind.ID], field.Name)
		}
		assert.True(t, kind.TriesSignIn, kind.ID)
		assert.Equal(t, []signals.Kind{signals.KindSeries, signals.KindNumeric}, kind.Kinds, kind.ID)
		assert.NotEmpty(t, kind.Icon, kind.ID)
		assert.NotEmpty(t, kind.Description, kind.ID)
	}
	assert.Equal(t, map[string][]string{
		"prometheus":    {settingURL, settingUsername, settingInsecure},
		"grafana":       {settingURL, settingUID, settingInsecure},
		"grafana_cloud": {settingURL, settingUsername},
	}, got)
	for _, kind := range products() {
		require.NoError(t, served.CheckSave(typed(kind)), kind)
		require.NoError(t, signalsplugin.CheckPins(served, typed(kind)), kind)
		require.NoError(t, served.CheckSignInTest(typed(kind)), kind)
	}
	unsigned := typed("grafana_cloud")
	unsigned.CredentialSlot = ""
	require.Error(t, served.CheckSave(unsigned), "a cloud is nothing without its token")
}

// A state file of an earlier build says the kind in its settings and no type. It loads as it is: each source is listed as
// its product with the values of that product, the file is not rewritten, and a rename forgets no token.
func TestWhatWasSavedBeforeTypesLoadsUnchanged(t *testing.T) {
	const state = `[{"id":"a","name":"Prod","slot":"token","settings":{"datasource_uid":"left","kind":"prometheus","url":"https://m.test","username":"u"}},` +
		`{"id":"b","name":"Graf","slot":"token","settings":{"datasource_uid":"p1","kind":"grafana","url":"http://g.test","allow_insecure_http":"true"}},` +
		`{"id":"c","name":"Cloud","slot":"token","settings":{"allow_insecure_http":"false","kind":"cloud","url":"https://c.test","username":"7"}}]`
	r := newRig(t)
	require.NoError(t, os.WriteFile(r.dir+"/"+stateFile, []byte(state), stateMode))

	response, err := r.do(t, signals.ConfigureRequest{List: &signals.ListDatasources{}})
	require.NoError(t, err)

	list := response.List.Datasources
	require.Len(t, list, 3)
	served := form()
	for i, want := range []string{"prometheus", "grafana", "grafana_cloud"} {
		assert.Equal(t, want, list[i].Type)
		require.NoError(t, served.CheckSave(list[i]), "the host holds a saved source to this before it tests it")
	}
	require.Equal(t, []signals.SettingValue{{Name: settingURL, Value: "https://m.test"}, {Name: settingUsername, Value: "u"}}, list[0].Values)
	after, err := os.ReadFile(r.dir + "/" + stateFile)
	require.NoError(t, err)
	require.True(t, bytes.Equal([]byte(state), after), "as it was, byte for byte")

	for _, saved := range list {
		saved.Name += " renamed"
		r.save(t, saved)
	}
	assert.Empty(t, r.keys.forgotten)
	after, err = os.ReadFile(r.dir + "/" + stateFile)
	require.NoError(t, err)
	assert.Contains(t, string(after), `"kind":"cloud"`, "an earlier build still reads what is saved")
}

func TestARefusedSignInFailsTheSecondStepAndSkipsTheThird(t *testing.T) {
	for _, kind := range products() {
		got := tried(t, &product{answers: refusingAll(http.StatusUnauthorized, `{"message":"invalid API key"}`)}, typed(kind))
		assert.False(t, got.OK, kind)
		assert.Equal(t, "answered passed, signedIn failed, hasData skipped", results(got.Checks), kind)
		assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueUnauthorized}}, got.Issues, kind)
		assert.Nil(t, got.Sample, kind)
	}
}

func TestASignInThatMayNotReadIsAcceptedAndFailsTheThirdStep(t *testing.T) {
	refusals := map[string]string{
		"prometheus": promRefusal, "grafana": `{"message":"permission denied"}`, "grafana_cloud": promRefusal,
	}
	for _, kind := range products() {
		got := tried(t, &product{answers: refusingAll(http.StatusForbidden, refusals[kind])}, typed(kind))
		assert.False(t, got.OK, kind)
		assert.Equal(t, "answered passed, signedIn passed, hasData failed (noPermission)", results(got.Checks), kind)
		assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueUnauthorized}}, got.Issues, kind)
	}
}

func TestAnAddressThatDoesNotAnswerFailsTheFirstStep(t *testing.T) {
	for _, kind := range products() {
		got := tried(t, &product{}, typed(kind))
		assert.False(t, got.OK, kind)
		assert.Equal(t, "answered failed, signedIn skipped, hasData skipped", results(got.Checks), kind)
		assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueUnreachable}}, got.Issues, kind)
	}
}

// A sign-in page, a redirect to one and a path that is not there are answers, and not those of the product.
func TestAPageInFrontOfTheServerIsSaidOfTheAddress(t *testing.T) {
	for name, answers := range map[string]func(string, string) reply{
		"a login page":  refusingAll(http.StatusOK, login),
		"a block page":  refusingAll(http.StatusForbidden, login),
		"a plain 403":   refusingAll(http.StatusForbidden, "Forbidden"),
		"a redirect":    refusingAll(http.StatusFound, ""),
		"a proxy login": refusingAll(http.StatusProxyAuthRequired, login),
		"no such path":  refusingAll(http.StatusNotFound, login),
	} {
		for _, kind := range products() {
			got := tried(t, &product{answers: answers}, typed(kind))
			assert.False(t, got.OK, "%s %s", name, kind)
			assert.Equal(t, "answered passed, signedIn skipped, hasData failed (unexpectedAnswer)", results(got.Checks), "%s %s", name, kind)
			assert.Equal(t, []signals.SettingIssue{{Field: settingURL, Code: signals.IssueFailed}}, got.Issues, "%s %s", name, kind)
		}
	}
}

// A gateway refuses with a message of its own: only a Grafana's refusal is one.
func TestABareMessageIsARefusalOfAGrafanaAlone(t *testing.T) {
	for _, kind := range []string{"prometheus", "grafana_cloud"} {
		got := tried(t, &product{answers: refusingAll(http.StatusForbidden, `{"message":"Forbidden"}`)}, typed(kind))
		assert.Equal(t, "answered passed, signedIn skipped, hasData failed (unexpectedAnswer)", results(got.Checks), kind)
		assert.Equal(t, []signals.SettingIssue{{Field: settingURL, Code: signals.IssueFailed}}, got.Issues, kind)
	}
}

// A query that is refused, as one that is too heavy is, says nothing of the data.
func TestARefusedSampleQueryAsksForAnyLabel(t *testing.T) {
	for name, c := range map[string]struct{ labels, steps string }{
		"some": {`{"status":"success","data":["job"]}`, "hasData passed"},
		"none": {`{"status":"success","data":[]}`, "hasData failed"},
	} {
		got := tried(t, &product{answers: func(path, query string) reply {
			switch {
			case path == "/api/v1/labels":
				return reply{http.StatusOK, c.labels}
			case query == "sum(up)":
				return reply{http.StatusOK, empty}
			case strings.HasSuffix(path, "/query_range"):
				return reply{http.StatusUnprocessableEntity, `{"status":"error","errorType":"execution","error":"too many samples"}`}
			}
			return serving(path, query)
		}}, typed("prometheus"))
		assert.True(t, got.OK, name)
		assert.Equal(t, "answered passed, signedIn passed, "+c.steps, results(got.Checks), name)
	}
}

// With no UID the first request is the list of the data sources, and a page that answers it is a page too.
func TestAPageThatRefusesBeforeAUIDIsNamedIsSaidOfTheAddress(t *testing.T) {
	got := tried(t, &product{answers: refusingAll(http.StatusForbidden, login)}, typed("grafana", settingUID, ""))
	assert.Equal(t, []signals.SettingIssue{{Field: settingURL, Code: signals.IssueFailed}}, got.Issues)
	assert.Equal(t, "answered passed, signedIn skipped, hasData failed (unexpectedAnswer)", results(got.Checks))
}

// What a list that is refused or fails after a UID was not found says nothing of the UID, and nothing of the address.
func TestAListThatDoesNotAnswerBlamesNeitherTheUIDNorTheAddress(t *testing.T) {
	for name, c := range map[string]struct {
		list   reply
		field  string
		reason signals.CheckReason
	}{
		"refused":   {reply{http.StatusForbidden, `{"message":"no permission"}`}, "", signals.ReasonServerError},
		"failed":    {reply{http.StatusBadGateway, ""}, "", signals.ReasonServerError},
		"a page":    {reply{http.StatusOK, login}, settingURL, signals.ReasonUnexpectedAnswer},
		"not there": {reply{http.StatusNotFound, login}, settingURL, signals.ReasonUnexpectedAnswer},
	} {
		got := tried(t, &product{answers: func(path, query string) reply {
			switch {
			case path == "/api/datasources":
				return c.list
			case strings.HasPrefix(path, "/api/datasources/proxy/"):
				return reply{http.StatusNotFound, `{"message":"Not found"}`}
			}
			return serving(path, query)
		}}, typed("grafana"))
		assert.Equal(t, []signals.SettingIssue{{Field: c.field, Code: signals.IssueFailed}}, got.Issues, name)
		assert.Equal(t, c.reason, got.Checks[2].Reason, name)
	}
}

// A server that fails, limits or cuts its answer has answered with an error.
func TestAServerThatAnswersWithAnErrorIsSaidTo(t *testing.T) {
	for name, c := range map[string]struct {
		answer reply
		reason string
	}{
		"an error":     {reply{http.StatusInternalServerError, ""}, "serverError"},
		"unavailable":  {reply{http.StatusServiceUnavailable, login}, "serverError"},
		"limited":      {reply{http.StatusTooManyRequests, ""}, "limitReached"},
		"an API error": {reply{http.StatusOK, `{"status":"error"}`}, "serverError"},
	} {
		got := tried(t, &product{answers: refusingAll(c.answer.status, c.answer.body)}, typed("prometheus"))
		assert.Equal(t, "answered passed, signedIn skipped, hasData failed ("+c.reason+")", results(got.Checks), name)
		assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueFailed}}, got.Issues, name)
	}
}

// A Grafana with no way to a data source by its UID says so of the address when it lists that UID, which an old one does, and
// of the UID when it does not list it. Grafana 9 answers the path with 404, and Grafana 8 with 400.
func TestAGrafanaThatDoesNotServeTheUIDSaysWhy(t *testing.T) {
	for name, without := range map[string]reply{
		"not found": {http.StatusNotFound, `{"message":"Not found"}`},
		"before 9":  {http.StatusBadRequest, `{"message":"id is invalid"}`},
	} {
		answers := func(path, query string) reply {
			if strings.HasPrefix(path, "/api/datasources/proxy/") {
				return without
			}
			return serving(path, query)
		}
		old := tried(t, &product{answers: answers}, typed("grafana"))
		assert.Equal(t, []signals.SettingIssue{{Field: settingURL, Code: signals.IssueFailed}}, old.Issues, name)
		assert.Equal(t, "answered passed, signedIn passed, hasData failed (notOffered)", results(old.Checks), name)

		// The UID of a data source that is not a Prometheus one is not one that Omniview can use, at any version.
		other := tried(t, &product{answers: answers}, typed("grafana", settingUID, "l1"))
		assert.Equal(t, []signals.SettingIssue{{Field: settingUID, Code: signals.IssueFailed}}, other.Issues, name)
		require.NotNil(t, other.Choices, name)

		unknown := tried(t, &product{answers: answers}, typed("grafana", settingUID, "nope"))
		assert.Equal(t, []signals.SettingIssue{{Field: settingUID, Code: signals.IssueFailed}}, unknown.Issues, name)
		require.NotNil(t, unknown.Choices, "and offers what it has")
		assert.Len(t, unknown.Choices.Choices, 2, name)
	}
}

// certificate is one for 127.0.0.1 that signs itself and is valid until the time.
func certificate(t *testing.T, until time.Time) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "metrics"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: until.Add(-24 * time.Hour), NotAfter: until, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// A server with a certificate that is not trusted is not one that nothing is at: the step says which of three it is, and
// no token is sent.
func TestACertificateThatIsNotTrustedIsNotAServerThatDidNotAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		until   time.Time
		trusted bool
		host    string
		reason  signals.CheckReason
	}{
		"an unknown issuer": {time.Now().Add(time.Hour), false, "127.0.0.1", signals.ReasonCertificateUntrusted},
		"another name":      {time.Now().Add(time.Hour), true, "localhost", signals.ReasonCertificateWrongName},
		"expired":           {time.Now().Add(-time.Hour), true, "127.0.0.1", signals.ReasonCertificateExpired},
	} {
		asked := 0
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
		cert := certificate(t, c.until)
		server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		server.Config.ErrorLog = log.New(io.Discard, "", 0)
		server.StartTLS()
		defer server.Close()
		roots := x509.NewCertPool()
		if c.trusted {
			parsed, err := x509.ParseCertificate(cert.Certificate[0])
			require.NoError(t, err)
			roots.AddCert(parsed)
		}
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
		at := strings.Replace(server.URL, "127.0.0.1", c.host, 1)
		for _, signed := range []bool{true, false} {
			datasource := typed("prometheus", settingURL, at)
			if !signed {
				datasource.ID, datasource.CredentialSlot = "", ""
			}
			got := triedOver(t, transport, datasource)
			assert.False(t, got.OK, name)
			assert.Equal(t, "answered failed ("+string(c.reason)+"), signedIn skipped, hasData skipped", results(got.Checks), name)
			assert.Equal(t, []signals.SettingIssue{{Field: settingURL, Code: signals.IssueUnreachable}}, got.Issues,
				"%s, signed %v", name, signed)
		}
		assert.Zero(t, asked, name)
	}
}

// A server that wants a sign-in and was given none was reached, and the sign-in step says that it wants one.
func TestAServerThatWantsASignInThatWasNotGivenIsSaidToWantOne(t *testing.T) {
	unsigned := typed("prometheus")
	unsigned.ID, unsigned.CredentialSlot = "", ""
	got := tried(t, &product{answers: refusingAll(http.StatusUnauthorized, `{}`)}, unsigned)
	assert.True(t, got.OK)
	assert.Equal(t, "answered passed, signedIn skipped (signInWanted), hasData skipped", results(got.Checks))
}

// A server that does not answer in time is not one that nothing is at.
func TestAServerThatTakesTooLongIsNotOneThatNothingIsAt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := NewProvider(nil, &keys{})
		provider.roundTripper = hanging{product: &product{answers: serving}, path: "/"}
		defer func() { require.NoError(t, provider.Close()) }()
		datasource := typed("prometheus")
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()

		response, err := provider.Configure(ctx, signals.ConfigureRequest{Connection: ConnectionID, Test: &datasource})

		require.NoError(t, err)
		assert.Equal(t, "answered failed (tooSlow), signedIn skipped, hasData skipped", results(response.Test.Checks))
		assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueUnreachable}}, response.Test.Issues)
	})
}

// Why nothing answered is said where it is one of the things that a person can mend.
func TestANameThatIsNotThereAndAPortThatNothingListensOnAreSaid(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := "https://" + listener.Addr().String()
	require.NoError(t, listener.Close())
	for name, c := range map[string]struct {
		transport http.RoundTripper
		reason    signals.CheckReason
	}{
		"no such name": {failing{&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}}, signals.ReasonAddressNotFound},
		"refused":      {&http.Transport{}, signals.ReasonConnectionRefused},
		// Windows has a number of its own for it.
		"refused on Windows": {
			failing{&net.OpError{Op: "dial", Err: os.NewSyscallError("connectex", syscall.Errno(10061))}}, signals.ReasonConnectionRefused,
		},
		// A proxy of the environment that refuses says nothing of the address.
		"a proxy that refuses": {failing{&net.OpError{Op: "proxyconnect", Err: syscall.ECONNREFUSED}}, ""},
	} {
		got := triedOver(t, c.transport, typed("prometheus", settingURL, address))
		assert.Equal(t, c.reason, got.Checks[0].Reason, name)
		assert.Equal(t, signals.CheckFailed, got.Checks[0].Result, name)
		assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueUnreachable}}, got.Issues, name)
	}
}

// failing is a way to a server that fails with the error.
type failing struct{ err error }

func (f failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

// A server that speaks plain HTTP at an https address did answer, and not as the address says.
func TestAPlainAnswerToAnHTTPSAddressIsNotNothing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	got := triedOver(t, &http.Transport{}, typed("prometheus", settingURL, strings.Replace(server.URL, "http://", "https://", 1)))
	assert.Equal(t, "answered passed, signedIn skipped, hasData failed (unexpectedAnswer)", results(got.Checks))
	assert.Equal(t, []signals.SettingIssue{{Field: settingURL, Code: signals.IssueFailed}}, got.Issues)
}

// With no sign-in there is none that was accepted: a read that is refused says that one is wanted.
func TestARefusedReadOfATestWithNoSignInSaysThatOneIsWanted(t *testing.T) {
	unsigned := typed("prometheus")
	unsigned.ID, unsigned.CredentialSlot = "", ""
	got := tried(t, &product{answers: func(path, query string) reply {
		if strings.HasSuffix(path, "/query_range") {
			return reply{http.StatusForbidden, promRefusal}
		}
		return serving(path, query)
	}}, unsigned)
	assert.True(t, got.OK)
	assert.Equal(t, "answered passed, signedIn skipped (signInWanted), hasData failed", results(got.Checks))
}

// A point of another time than the hour that was asked for is not what the source says now.
func TestAPointOutsideTheHourThatWasAskedForIsNoPoint(t *testing.T) {
	got := tried(t, &product{answers: func(path, query string) reply {
		if strings.HasSuffix(path, "/query_range") {
			now := time.Now()
			return reply{http.StatusOK, matrixOf(
				point(now.AddDate(0, 0, -400).Unix(), "1"), point(now.Add(-time.Minute).Unix(), "2"), point(now.AddDate(1, 0, 0).Unix(), "3"))}
		}
		return serving(path, query)
	}}, typed("prometheus"))
	require.NotNil(t, got.Sample)
	require.Len(t, got.Sample.Points, 1)
	assert.InDelta(t, 2, got.Sample.Value, 0)
}

func TestAGrafanaOffersItsPrometheusSources(t *testing.T) {
	want := []signals.TestChoice{{Value: "p1", Name: "Prometheus prod"}, {Value: "p2", Name: "Mimir"}}

	without := tried(t, &product{answers: serving}, typed("grafana", settingUID, ""))
	assert.False(t, without.OK)
	assert.Equal(t, []signals.SettingIssue{{Field: settingUID, Code: signals.IssueRequired}}, without.Issues)
	assert.Equal(t, "answered passed, signedIn passed, hasData skipped", results(without.Checks))
	require.NotNil(t, without.Choices)
	assert.Equal(t, settingUID, without.Choices.Field)
	assert.Equal(t, want, without.Choices.Choices)

	with := tried(t, &product{answers: serving}, typed("grafana"))
	assert.True(t, with.OK)
	require.NotNil(t, with.Choices)
	assert.Equal(t, want, with.Choices.Choices)

	// One that may not list them may still query the one that the person names.
	denied := tried(t, &product{answers: func(path, query string) reply {
		if path == "/api/datasources" {
			return reply{http.StatusForbidden, `{"message":"permission denied"}`}
		}
		return serving(path, query)
	}}, typed("grafana"))
	assert.True(t, denied.OK)
	assert.Nil(t, denied.Choices)
}

func TestATestShowsWhatTheSourceSaysNow(t *testing.T) {
	for _, kind := range products() {
		got := tried(t, &product{answers: serving}, typed(kind))
		require.True(t, got.OK, kind)
		assert.Equal(t, "answered passed, signedIn passed, hasData passed", results(got.Checks), kind)
		require.NotNil(t, got.Sample, kind)
		assert.Equal(t, "CPU in use", got.Sample.Name)
		assert.Equal(t, "cores", got.Sample.Unit)
		assert.InDelta(t, 3.42, got.Sample.Value, 0)
		require.Len(t, got.Sample.Points, 2, "a number that is no number is no point")
		assert.InDelta(t, 3.1, got.Sample.Points[0].Value, 0)
		assert.Equal(t, (3 * time.Minute).Microseconds(), got.Sample.Points[1].Time-got.Sample.Points[0].Time)
	}
}

func TestWithNoCPUTheSampleIsTheTargetsThatAreUp(t *testing.T) {
	answering := func(up string) func(string, string) reply {
		return func(path, query string) reply {
			if strings.HasSuffix(path, "/query_range") {
				if query == "sum(up)" {
					return reply{http.StatusOK, up}
				}
				return reply{http.StatusOK, empty}
			}
			if path == "/api/v1/labels" {
				return reply{http.StatusOK, `{"status":"success","data":[]}`}
			}
			return serving(path, query)
		}
	}
	got := tried(t, &product{answers: answering(matrix("11", "12"))}, typed("prometheus"))
	require.True(t, got.OK)
	require.NotNil(t, got.Sample)
	assert.Equal(t, "Targets up", got.Sample.Name)
	assert.Equal(t, "count", got.Sample.Unit)
	assert.InDelta(t, 12, got.Sample.Value, 0)

	none := tried(t, &product{answers: answering(empty)}, typed("prometheus"))
	assert.True(t, none.OK, "a server with nothing yet is one that works")
	assert.Equal(t, "answered passed, signedIn passed, hasData failed", results(none.Checks))
	assert.Nil(t, none.Sample)
}

// A source that is filled by push has neither CPU of containers nor targets: its label names say that it has data.
func TestASourceWithNeitherSampleIsAskedForAnyLabel(t *testing.T) {
	for name, c := range map[string]struct {
		labels reply
		ok     bool
		steps  string
	}{
		"some":   {reply{http.StatusOK, `{"status":"success","data":["service_name"]}`}, true, "hasData passed"},
		"none":   {reply{http.StatusOK, `{"status":"success","data":[]}`}, true, "hasData failed"},
		"unread": {reply{http.StatusInternalServerError, ""}, true, "hasData skipped"},
	} {
		server := &product{answers: func(path, query string) reply {
			switch {
			case path == "/api/v1/labels":
				return c.labels
			case strings.HasSuffix(path, "/query_range"):
				return reply{http.StatusOK, empty}
			}
			return serving(path, query)
		}}
		got := tried(t, server, typed("prometheus"))
		assert.Equal(t, c.ok, got.OK, name)
		assert.Equal(t, "answered passed, signedIn passed, "+c.steps, results(got.Checks), name)
		assert.Nil(t, got.Sample, name)
		assert.Equal(t, "/api/v1/labels", server.asked[len(server.asked)-1], name)
		query := server.queries[len(server.queries)-1]
		assert.Equal(t, "1", query.Get("limit"), name)
		assert.NotEmpty(t, query.Get("start"), name)
		assert.NotEmpty(t, query.Get("end"), name)
	}
}

// The failure of the first query is not lost behind a second one that has nothing.
func TestAFailedFirstQueryIsNotASourceWithNoData(t *testing.T) {
	got := tried(t, &product{answers: func(path, query string) reply {
		switch {
		case query == "sum(up)":
			return reply{http.StatusOK, empty}
		case strings.HasSuffix(path, "/query_range"):
			return reply{http.StatusInternalServerError, ""}
		}
		return serving(path, query)
	}}, typed("prometheus"))
	assert.False(t, got.OK)
	assert.Equal(t, []signals.SettingIssue{{Code: signals.IssueFailed}}, got.Issues)
}

// A list is read one entry at a time, and no further than what can be said of it.
func TestAListIsNotReadPastWhatIsSaidOfIt(t *testing.T) {
	entries := make([]string, 0, 5_000)
	for i := range cap(entries) {
		entries = append(entries, `{"uid":"u`+strconv.Itoa(i)+`","name":"n","type":"prometheus"}`)
	}
	provider := NewProvider(nil, &keys{})
	provider.roundTripper = &product{answers: func(path, query string) reply {
		if path == "/api/datasources" {
			return reply{http.StatusOK, "[" + strings.Join(entries, ",") + "]"}
		}
		return serving(path, query)
	}}
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	datasource := typed("grafana", settingUID, "")

	response, err := provider.Configure(t.Context(), signals.ConfigureRequest{Connection: ConnectionID, Test: &datasource})

	require.NoError(t, err)
	require.NotNil(t, response.Test.Choices)
	assert.Len(t, response.Test.Choices.Choices, signals.MaxTestChoices)
	assert.True(t, response.Test.Choices.More)
}

// hanging never answers a request of the path, or, of "/", any.
type hanging struct {
	*product
	path string
}

func (h hanging) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Path == h.path || h.path == "/" {
		<-request.Context().Done()
		return nil, request.Context().Err()
	}
	return h.product.RoundTrip(request)
}

// The list that a test offers has a share of the time that is left, so that one that hangs costs the list and not the
// test.
func TestAListThatHangsCostsNeitherTheSampleNorTheTest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := NewProvider(nil, &keys{})
		provider.roundTripper = hanging{product: &product{answers: serving}, path: "/api/datasources"}
		defer func() { require.NoError(t, provider.Close()) }()
		datasource := typed("grafana")
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		started := time.Now()

		response, err := provider.Configure(ctx, signals.ConfigureRequest{Connection: ConnectionID, Test: &datasource})

		require.NoError(t, err)
		assert.True(t, response.Test.OK)
		require.NotNil(t, response.Test.Sample)
		assert.Nil(t, response.Test.Choices)
		assert.Less(t, time.Since(started), 20*time.Second)
	})
}

func TestASampleIsAtMostAnHourOfPoints(t *testing.T) {
	many := make([]string, signals.MaxSamplePoints+5)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	got := tried(t, &product{answers: func(path, query string) reply {
		if strings.HasSuffix(path, "/query_range") {
			return reply{http.StatusOK, matrixEvery(30*time.Second, many...)}
		}
		return serving(path, query)
	}}, typed("prometheus"))
	require.NotNil(t, got.Sample)
	assert.Len(t, got.Sample.Points, signals.MaxSamplePoints)
	assert.InDelta(t, float64(len(many)-1), got.Sample.Value, 0, "the newest are kept")
}

// With no sign-in no step says one was accepted or refused, and a server that wants one was reached.
func TestATestWithNoSignInSendsNoneToAProductOfAnyKind(t *testing.T) {
	for _, kind := range products() {
		unsigned := typed(kind)
		unsigned.ID, unsigned.CredentialSlot = "", ""
		server := &product{answers: refusingAll(http.StatusUnauthorized, `{}`)}
		got := tried(t, server, unsigned)
		assert.True(t, got.OK, kind)
		assert.Equal(t, "answered passed, signedIn skipped (signInWanted), hasData skipped", results(got.Checks), kind)
		assert.Equal(t, []string{""}, slices.Compact(server.sent), kind)
	}
}

// What a server writes back of the token reaches nobody.
func TestASourceThatEchoesTheTokenOffersAndShowsNothingOfIt(t *testing.T) {
	got := tried(t, &product{answers: func(path, query string) reply {
		if path == "/api/datasources" {
			return reply{http.StatusOK, `[{"uid":"p1","name":"` + secret + `","type":"prometheus"}]`}
		}
		return serving(path, query)
	}}, typed("grafana"))
	assert.Nil(t, got.Choices)
	assert.True(t, got.OK)
}

// A token that may neither list the data sources nor has one named: nothing was asked for data.
func TestWithNoUIDAndNoRightToListNothingIsSaidOfTheData(t *testing.T) {
	got := tried(t, &product{answers: refusingAll(http.StatusForbidden, `{"message":"permission denied"}`)}, typed("grafana", settingUID, ""))
	assert.Equal(t, []signals.SettingIssue{{Field: settingUID, Code: signals.IssueRequired}}, got.Issues)
	assert.Equal(t, "answered passed, signedIn passed, hasData skipped", results(got.Checks))
}

// Settings that are refused before anything is sent name the address, so that a page can say at its field what is wrong, and plain HTTP without the opt-in names the
// switch that allows it where the product has one.
func TestARefusedAddressIsNamed(t *testing.T) {
	refused := func(kind string, more ...string) []signals.SettingIssue {
		return triedOver(t, &http.Transport{}, typed(kind, more...)).Issues
	}
	address := signals.SettingIssue{Field: settingURL, Code: signals.IssueInvalid}
	for _, kind := range []string{"prometheus", "grafana"} {
		assert.Equal(t, []signals.SettingIssue{address, {Field: settingInsecure, Code: signals.IssueInvalid}}, refused(kind, settingURL, "http://metrics.test"), kind)
	}
	assert.Equal(t, []signals.SettingIssue{address}, refused("grafana_cloud", settingURL, "http://metrics.test"))
	assert.Equal(t, []signals.SettingIssue{{Field: "", Code: signals.IssueInvalid}}, refused("grafana", settingUID, "not a uid"), "a refusal of no address names none")
}

// The host asks this before it asks a person: it refuses the addresses that a test would refuse, and nothing else.
func TestRefusesAnswersForAnAddressAlone(t *testing.T) {
	plain := typed("prometheus", settingURL, "http://metrics.test")
	got := Refuses(plain)
	require.NotNil(t, got)
	assert.Equal(t, triedOver(t, &http.Transport{}, plain).Issues, got.Issues)
	assert.Nil(t, Refuses(typed("prometheus", settingURL, "http://metrics.test", settingInsecure, "true")))
	assert.Nil(t, Refuses(typed("grafana", settingUID, "not a uid")))
}
