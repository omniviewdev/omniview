package grafana

import (
	"context"
	"errors"
	"net/http"
	"os"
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
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

type everyone struct{}

func (everyone) Permits(invocation.Principal, access.Key) bool { return true }

func (everyone) ApproveConfig(context.Context, hub.ConfigQuestion) error { return nil }

// unreadable is a port whose stored credential cannot be read.
type unreadable struct{ *keys }

func (u unreadable) Lease(context.Context, string, string) (credential.Lease, func(), error) {
	return credential.Lease{}, nil, errors.New("the keychain is locked")
}

// heard is the hub over the built-in as the host runs it, behind the SDK's server and client, with a subject of another
// plugin that is bound to it.
type heard struct {
	*rig
	hub  *hub.Hub
	pods int
}

// withHub runs a test against the built-in in a bubble, whose clock is the only one.
func withHub(t *testing.T, run func(t *testing.T, h *heard), port ...func(*keys) unreadable) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := &rig{keys: &keys{}, server: &prometheus{}, dir: t.TempDir()}
		r.provider = NewProvider(func() (*os.Root, error) { return os.OpenRoot(r.dir) }, r.keys)
		for _, replace := range port {
			r.provider.port = replace(r.keys)
		}
		r.provider.roundTripper = r.server
		r.save(t, datasourceAt("ds-1", fakeURL))
		served, err := serve(r.provider)
		require.NoError(t, err)
		defer func() { require.NoError(t, served.close()) }()
		subjects := hubtest.NewFake()
		expression := cpu()
		expression.Unit = unit.None
		subjects.SetCatalog(signals.Catalog{Epoch: "1", Descriptors: []signals.Descriptor{{
			ID: expression.ID, Kind: signals.KindSeries, Unit: unit.None, Recipe: &expression,
			Source:  signals.Source{PluginID: "alpha", ProviderID: "recipes"},
			Applies: signals.Applies{Targets: []signals.Target{{Provider: "alpha", Type: "*"}}},
		}}})
		made, err := hub.New(hub.Config{
			Providers: hubtest.Providers{"alpha": subjects, ID: served.client}, Policy: everyone{}, Approver: everyone{},
			Sources: func(access.Key) []access.Key { return []access.Key{{Plugin: ID, Connection: ConnectionID}} },
		})
		require.NoError(t, err)
		defer made.Close()
		run(t, &heard{rig: r, hub: made, pods: 0})
	})
}

// read reads the signal of a pod that was not read before, so that no cache answers, and answers its health.
func (h *heard) read(t *testing.T) hub.SourceHealth {
	t.Helper()
	h.pods++
	time.Sleep(time.Second)
	_, err := h.hub.Query(t.Context(), invocation.NewScope(invocation.KindHost).Principal(), hub.QueryRequest{
		Subjects: []signals.QuerySubject{thing(string(rune('a' + h.pods)))}, Signals: []string{cpu().ID},
		Window: signals.ReadWindow{Current: &signals.CurrentRead{At: at}},
	})
	// A read that is answered with more than it may fails for its reader.
	if !errors.Is(err, hub.NewError(hub.ClassTooLarge)) {
		require.NoError(t, err)
	}
	time.Sleep(time.Second)
	synctest.Wait()
	return h.health(t)
}

func (h *heard) health(t *testing.T) hub.SourceHealth {
	t.Helper()
	all, err := h.hub.SourceHealth(invocation.NewScope(invocation.KindWindow).Principal())
	require.NoError(t, err)
	if len(all) == 0 {
		return hub.SourceHealth{}
	}
	require.Len(t, all, 1)
	require.Equal(t, hub.SourceID{Provider: access.Key{Plugin: ID, Connection: ConnectionID}, ProviderID: "", Datasource: "ds-1"}, all[0].Source)
	return all[0]
}

// test tests the saved datasource as a person does.
func (h *heard) test(t *testing.T) (signals.ConfigureResponse, error) {
	t.Helper()
	response, err := h.hub.Configure(t.Context(), invocation.NewScope(invocation.KindWindow).Principal(), hub.ConfigCall{
		Plugin:  ID,
		Request: signals.ConfigureRequest{Connection: ConnectionID, Test: &signals.Datasource{ID: "ds-1"}},
		Current: func() error { return nil },
	})
	synctest.Wait()
	return response, err
}

func TestAServerThatNeverAnswersIsRecorded(t *testing.T) {
	withHub(t, func(t *testing.T, h *heard) {
		good := h.read(t)
		require.False(t, good.LastGood.IsZero(), "%+v", good)

		h.server.hold = make(chan struct{})
		got := h.read(t)

		assert.Equal(t, hub.ClassDeadline, got.Class)
		assert.False(t, got.Since.IsZero())
		assert.Equal(t, good.LastGood, got.LastGood)
	})
}

func TestATestOfAServerThatNeverAnswersSaysWhatAReadSays(t *testing.T) {
	withHub(t, func(t *testing.T, h *heard) {
		h.server.hold = make(chan struct{})

		_, err := h.test(t)

		require.ErrorIs(t, err, hub.NewError(hub.ClassDeadline))
		assert.Equal(t, hub.ClassDeadline, h.health(t).Class)
	})
}

// A read and a test of one answer give the source one class. A query that the server refuses says nothing of the source;
// the test's query is the host's own, which a source does not refuse.
func TestWhatAServerAnswersIsWhatItsSourceIsSaidToBe(t *testing.T) {
	refusing := func(code int) func(*heard) {
		return func(h *heard) { h.server.refuses = func(string, string) int { return code } }
	}
	saying := func(body string) func(*heard) {
		return func(h *heard) { h.server.says = body }
	}
	for name, c := range map[string]struct {
		server     func(*heard)
		read, test hub.Class
	}{
		"gone":                          {refusing(http.StatusNotFound), hub.ClassFailed, hub.ClassFailed},
		"moved":                         {refusing(http.StatusFound), hub.ClassFailed, hub.ClassFailed},
		"asked too often":               {refusing(http.StatusTooManyRequests), hub.ClassFailed, hub.ClassFailed},
		"a server that failed":          {refusing(http.StatusServiceUnavailable), hub.ClassFailed, hub.ClassFailed},
		"a login page":                  {saying("<html>Sign in</html>"), hub.ClassFailed, hub.ClassFailed},
		"an error of its own":           {saying(`{"status":"error","errorType":"internal","error":"x"}`), hub.ClassFailed, hub.ClassFailed},
		"the token written back":        {saying(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"thing":"` + secret + `"},"value":[1700000000,"1"]}]}}`), hub.ClassFailed, hub.ClassFailed},
		"a refused token":               {refusing(http.StatusUnauthorized), hub.ClassDenied, hub.ClassDenied},
		"not reached":                   {func(h *heard) { h.server.down = true }, hub.ClassUnavailable, hub.ClassUnavailable},
		"plain HTTP to a port of HTTPS": {func(h *heard) {
			h.server.refuses = func(string, string) int { return http.StatusBadRequest }
			h.server.says = "Client sent an HTTP request to an HTTPS server."
		}, hub.ClassFailed, hub.ClassFailed},
		"a refused query":               {refusing(http.StatusBadRequest), "", hub.ClassFailed},
		"a query that failed":           {refusing(http.StatusUnprocessableEntity), "", hub.ClassFailed},
		"a query that it says is wrong": {saying(`{"status":"error","errorType":"bad_data","error":"x"}`), "", hub.ClassFailed},
		"more than it may answer":       {saying(string(make([]byte, signals.MaxResponseBytes+1))), "", hub.ClassFailed},
	} {
		t.Run(name, func(t *testing.T) {
			withHub(t, func(t *testing.T, h *heard) {
				good := h.read(t)
				c.server(h)

				got := h.read(t)

				assert.Equal(t, c.read, got.Class)
				assert.Zero(t, got.Unanswered, "a refused query is not a source that gives no answer")
				assert.Equal(t, good.LastGood, got.LastGood)
			})
			withHub(t, func(t *testing.T, h *heard) {
				c.server(h)

				response, err := h.test(t)

				require.NoError(t, err)
				assert.False(t, response.Test.OK)
				assert.Equal(t, c.test, h.health(t).Class)
			})
		})
	}
}

func TestAStoredSignInThatCannotBeReadIsNotOneTheServerRefused(t *testing.T) {
	broken := func(k *keys) unreadable { return unreadable{k} }
	withHub(t, func(t *testing.T, h *heard) {
		got := h.read(t)
		assert.Equal(t, hub.ClassIncomplete, got.Class)
		assert.Zero(t, h.server.used())
	}, broken)
	withHub(t, func(t *testing.T, h *heard) {
		response, err := h.test(t)

		require.NoError(t, err)
		assert.Equal(t, []signals.SettingIssue{{Field: "", Code: signals.IssueRequired}}, response.Test.Issues)
		assert.Equal(t, hub.ClassIncomplete, h.health(t).Class)
	}, broken)
}
