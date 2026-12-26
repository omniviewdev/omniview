package signals_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// finder is a provider that says what a connection holds.
type finder struct {
	*hubtest.Fake
	mu    sync.Mutex
	found signals.FoundSources
	err   error
	asked []signals.FindSourcesRequest
}

func (f *finder) FindSources(_ context.Context, request signals.FindSourcesRequest) (signals.FoundSources, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, request)
	return f.found, f.err
}

type memoryStore map[string][]byte

func (m memoryStore) Load(name string, _ int) ([]byte, error) { return m[name], nil }
func (m memoryStore) Save(name string, document []byte) error {
	m[name] = append([]byte(nil), document...)
	return nil
}

func foundHub(t *testing.T, plugin *finder, store hub.SavedStore) *hub.Hub {
	t.Helper()
	saved, err := hub.NewSaved(store)
	require.NoError(t, err)
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: plugin}, Policy: hubtest.Policy(nil), Saved: saved})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	return h
}

func prometheus(where, address string) signals.FoundSource {
	return signals.FoundSource{Type: "prometheus", Name: "prometheus", Where: where, Address: address}
}

func TestAWindowIsToldWhatAConnectionHoldsAsItMayBeContacted(t *testing.T) {
	kept := []string{
		"https://prometheus.acme.io", "http://10.0.0.5:9090", "https://acme.io/prometheus", "http://[2001:db8::7]:9090", "https://grafana.corp.internal",
	}
	// The entry stays; its address is not one that a person is offered: they may type it.
	dropped := []string{
		"http://localhost:9090", "http://LOCALHOST.", "http://api.localhost", "http://127.0.0.1", "http://127.1", "http://2130706433", "http://0x7f000001",
		"http://127.0.0.01", "http://[::1]", "http://[::ffff:127.0.0.1]", "http://0.0.0.0", "http://169.254.169.254", "http://[fe80::1]", "http://[fd00:ec2::254]",
		"http://100.100.100.200", "http://metadata.google.internal", "http://metadata.goog", "http://prometheus:9090", "http://prometheus.monitoring.svc:9090",
		"http://prometheus.monitoring.svc.cluster.local", "http://prometheus.cluster.local", "http://１２７.0.0.1", "http://224.0.0.1",
	}
	for _, address := range append(append([]string{}, kept...), dropped...) {
		plugin := &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{prometheus("Service a/b", address)}}}
		ctx := context.Background()
		found, err := foundHub(t, plugin, memoryStore{}).FindSources(ctx, window(), alphaKey())
		require.NoError(t, err, address)
		require.Len(t, found, 1, address)
		want := ""
		for _, each := range kept {
			if each == address {
				want = address
			}
		}
		assert.Equal(t, want, found[0].Address, address)
		// A name of the cluster is what only the inside of it reaches: it is said as such and never offered.
		assert.Equal(t, strings.Contains(address, ".svc") || strings.Contains(address, ".cluster.local"), found[0].Inside, address)
	}
}

func TestWhatIsFoundIsTextAndHoldsNoCredential(t *testing.T) {
	plugin := &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{
		{Type: "prometheus", Name: "prom\u202eeht", Where: "Service a/bidi", Address: ""},
		{Type: "prometheus", Name: "p", Where: "Service a/see password=" + secret, Address: ""},
		{Type: "prometheus", Name: "p", Where: "Service a/path", Address: "https://acme.io/" + secret},
		{Type: "prometheus", Name: "p", Where: "Service a/user", Address: "https://admin:pass@acme.io"},
		{Type: "prometheus", Name: "p", Where: "Service a/scheme", Address: "file:///etc/passwd"},
		prometheus("Service a/good", "https://acme.io"),
	}}}

	found, err := foundHub(t, plugin, memoryStore{}).FindSources(context.Background(), window(), alphaKey())

	require.NoError(t, err)
	assert.Equal(t, []hub.FoundSource{{FoundSource: prometheus("Service a/good", "https://acme.io"), Inside: false}}, found)
}

func TestOnlyAWindowThatMayReadTheConnectionIsToldAndAnUnknownIsNotNone(t *testing.T) {
	plugin := &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{prometheus("Service a/b", "")}}}
	h := foundHub(t, plugin, memoryStore{})
	for _, caller := range []invocation.Principal{
		{}, invocation.NewScope(invocation.KindPluginUI).Principal(), invocation.ForPlugin(hubtest.Alpha).Principal(), invocation.ForAgent("session").Principal(),
	} {
		_, err := h.FindSources(context.Background(), caller, alphaKey())
		assert.Equal(t, hub.ClassDenied, hub.ClassOf(err))
		err = h.HideFound(context.Background(), caller, alphaKey(), []hub.FoundObject{{Type: "prometheus", Where: "Service a/b"}})
		assert.Equal(t, hub.ClassDenied, hub.ClassOf(err))
	}
	assert.Empty(t, plugin.asked, "the plugin was asked for a caller that may not read the connection")

	plugin.err = grpcstatus.Error(codes.Unavailable, "not read yet")
	_, err := h.FindSources(context.Background(), window(), alphaKey())
	assert.Equal(t, hub.ClassUnavailable, hub.ClassOf(err), "what is not known is an error and never an empty list")

	without, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: hubtest.NewFake()}, Policy: hubtest.Policy(nil)})
	require.NoError(t, err)
	t.Cleanup(without.Close)
	_, err = without.FindSources(context.Background(), window(), alphaKey())
	assert.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
}

func TestWhatAPersonHidStaysHiddenForItsConnectionUntilThePluginGoes(t *testing.T) {
	two := signals.FoundSources{Sources: []signals.FoundSource{prometheus("Service a/b", ""), prometheus("Service a/c", "")}}
	plugin := &finder{Fake: hubtest.NewFake(), found: two}
	store := memoryStore{}
	other := access.Key{Plugin: hubtest.Alpha, Connection: "other"}
	h := foundHub(t, plugin, store)
	ctx := context.Background()
	wheres := func(h *hub.Hub, key access.Key) []string {
		found, err := h.FindSources(ctx, window(), key)
		require.NoError(t, err)
		out := []string{}
		for _, one := range found {
			out = append(out, one.Where)
		}
		return out
	}

	require.NoError(t, h.HideFound(ctx, window(), alphaKey(), []hub.FoundObject{{Type: "prometheus", Where: "Service a/b"}}))

	assert.Equal(t, []string{"Service a/c"}, wheres(h, alphaKey()))
	assert.Equal(t, []string{"Service a/b", "Service a/c"}, wheres(h, other))
	again := foundHub(t, plugin, store)
	assert.Equal(t, []string{"Service a/c"}, wheres(again, alphaKey()), "what was hidden is remembered")
	require.NoError(t, again.EraseSaved(hubtest.Alpha))
	assert.Equal(t, []string{"Service a/b", "Service a/c"}, wheres(again, alphaKey()))
	assert.Equal(t, []string{"Service a/b", "Service a/c"}, wheres(foundHub(t, plugin, store), alphaKey()))
}
