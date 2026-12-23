package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdksignals "github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// lockedSink is a sink whose end needs the lock that the profile path of the resource controller holds.
type lockedSink struct {
	profile chan struct{}
	ends    chan hubsignals.EndCause
}

func (lockedSink) Frame(sdksignals.Frame)         {}
func (lockedSink) Report(sdksignals.SessionEvent) {}

func (s lockedSink) End(cause hubsignals.EndCause) {
	s.profile <- struct{}{}
	<-s.profile
	s.ends <- cause
}

// The controller tells a connection change under its profile lock, so nothing that the hook does may wait for a sink.
func TestAConnectionChangeRunsNoSinkUnderTheProfileLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := accesstest.NewWindows()
		signals, err := newHostSignals(logging.NewNop(), hubtest.Policy(nil), windows,
			func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
				return ctx, nil
			},
			func(context.Context) error { return nil }, func(string, string) {}, func(func(*invocation.Scope)) {}, nil, signalDocuments{}, nil, nil)
		require.NoError(t, err)
		defer signals.close()
		provider := hubtest.NewStreamFake()
		provider.SetCatalog(sdksignals.Catalog{Descriptors: []sdksignals.Descriptor{{
			ID: "lines", Kind: sdksignals.KindLogs, Source: hubtest.Source(hubtest.Alpha), Stream: true,
			Applies: sdksignals.Applies{Targets: []sdksignals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
		}}})
		require.NoError(t, signals.controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, signalsBackend{provider: provider}))
		resources := &toldConnections{}
		signals.retireOnConnectionChanges(resources, func(string, string) func() { return nil })

		sink := lockedSink{profile: make(chan struct{}, 1), ends: make(chan hubsignals.EndCause, 1)}
		_, err = signals.hub.Open(t.Context(), windows.Principal(), hubsignals.LiveRequest{
			Origin: hubtest.Subject(hubtest.Alpha, "a", "box", "one"), Signal: "lines",
			Selection: sdksignals.DefaultSelection(), Follow: true,
		}, sink)
		require.NoError(t, err)
		session := provider.Sessions()[0]

		sink.profile <- struct{}{} // The controller takes its profile lock.
		changed := make(chan struct{})
		go func() {
			defer close(changed)
			resources.begin(hubtest.Alpha, "a")()
		}()
		synctest.Wait()
		select {
		case <-changed:
		default:
			t.Error("the change waits for a sink that waits for the lock of the change")
		}
		assert.Empty(t, sink.ends)
		frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), session.Sink.Next(), session.Request.Origin, "source-1", "after")
		require.ErrorIs(t, session.Sink.Send(t.Context(), frame), sdksignals.ErrSessionEnded)
		<-sink.profile
		assert.Equal(t, hubsignals.EndReconfigured, <-sink.ends)
		<-changed
	})
}

// toldConnections keeps what the host registers with the resource controller, to say what the controller says.
type toldConnections struct {
	begin   func(string, string) func()
	retired func(string, string)
	removed func(string, string) func() error
	stopped int
}

func (c *toldConnections) SetConnectionChangeHook(begin func(string, string) func()) {
	c.begin = begin
}

func (c *toldConnections) OnConnectionRemoved(removed func(string, string) func() error) {
	c.removed = removed
}

func (c *toldConnections) OnCatalogRetired(retired func(string, string)) func() {
	c.retired = retired
	return func() { c.stopped++ }
}

type signalsBackend struct {
	plugintypes.PluginBackend

	provider sdksignals.Provider
}

func (b signalsBackend) Dispense(string) (any, error) { return b.provider, nil }

// keptDocuments is a settings store of a test.
type keptDocuments struct {
	held map[string][]byte
	fail error
}

func (d *keptDocuments) LoadSignalDocument(name string, _ int) ([]byte, error) {
	return d.held[name], nil
}

func (d *keptDocuments) SaveSignalDocument(name string, document []byte) error {
	if d.fail != nil {
		return d.fail
	}
	d.held[name] = document
	return nil
}

// A removed connection is erased from what was saved, and an erasure that fails at an uninstall says what it is about.
func TestARemovedConnectionAndAnUninstallReachTheSavedRoutes(t *testing.T) {
	const routes = `{"version":1,"bindings":[{"about":{"plugin":"alpha","connection":"a"},"datasource":"","told":{"plugin":"beta","connection":"b"}}],"preferences":null}`
	documents := &keptDocuments{held: map[string][]byte{"routes": []byte(routes)}, fail: nil}
	signals, err := newHostSignals(logging.NewNop(), hubtest.Policy(nil), accesstest.NewWindows(),
		func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		func(context.Context) error { return nil }, func(string, string) {}, func(func(*invocation.Scope)) {}, nil, documents, nil, nil)
	require.NoError(t, err)
	defer func() { signals.close() }()
	resources := &toldConnections{}
	signals.retireOnConnectionChanges(resources, func(string, string) func() { return nil })
	require.NotNil(t, resources.removed, "nothing hears of removals")
	require.NoError(t, resources.removed("beta", "b")())
	assert.NotContains(t, string(documents.held["routes"]), "beta")

	// What neither write could keep is written when the host closes.
	documents.held["routes"], documents.fail = []byte(routes), errors.New("disk")
	closing, err := newHostSignals(logging.NewNop(), hubtest.Policy(nil), accesstest.NewWindows(),
		func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		func(context.Context) error { return nil }, func(string, string) {}, func(func(*invocation.Scope)) {}, nil, documents, nil, nil)
	require.NoError(t, err)
	told := &toldConnections{}
	closing.retireOnConnectionChanges(told, func(string, string) func() { return nil })
	require.Error(t, told.removed("beta", "b")())
	documents.fail = nil
	closing.close()
	assert.NotContains(t, string(documents.held["routes"]), "beta")

	documents.held["routes"], documents.fail = []byte(routes), errors.New("disk")
	signals, err = newHostSignals(logging.NewNop(), hubtest.Policy(nil), accesstest.NewWindows(),
		func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		func(context.Context) error { return nil }, func(string, string) {}, func(func(*invocation.Scope)) {}, nil, documents, nil, nil)
	require.NoError(t, err)
	defer func() { signals.close() }()
	err = signals.uninstalls.OnPluginUninstalled(t.Context(), "beta")
	var about interface{ UninstallSubject() string }
	require.ErrorAs(t, err, &about)
	assert.Equal(t, "the signal connections that were saved about it", about.UninstallSubject())
}

// A connection that a watched list drops is said by its retirement alone, with no change hook around it: what the hub
// kept of it is not served afterwards. A change that the host makes drops it too, and the metric fence still stands. A
// subscriber that fell behind is told that anything may have changed, and then the hub keeps nothing.
// signalDocuments is a settings store that holds nothing.
type signalDocuments struct{}

func (signalDocuments) LoadSignalDocument(string, int) ([]byte, error) { return nil, nil }
func (signalDocuments) SaveSignalDocument(string, []byte) error        { return nil }

func TestEveryConnectionRetirementReachesTheHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := accesstest.NewWindows()
		signals, err := newHostSignals(logging.NewNop(), hubtest.Policy(nil), windows,
			func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
				return ctx, nil
			},
			func(context.Context) error { return nil }, func(string, string) {}, func(func(*invocation.Scope)) {}, nil, signalDocuments{}, nil, nil)
		require.NoError(t, err)
		provider := hubtest.NewFake()
		provider.SetCatalog(sdksignals.Catalog{Descriptors: []sdksignals.Descriptor{{
			ID: "lines", Kind: sdksignals.KindLogs, Source: hubtest.Source(hubtest.Alpha),
			Applies: sdksignals.Applies{Connection: true},
		}}})
		require.NoError(t, signals.controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, signalsBackend{provider: provider}))
		// described reads the catalog of each connection and says how often the provider has described one.
		described := func(connections ...string) int {
			for _, connection := range connections {
				subject := hubtest.Subject(hubtest.Alpha, connection, "box", "one")
				subject.Subject.Reference = nil
				_, catalogErr := signals.hub.Catalog(t.Context(), windows.Principal(), hubsignals.CatalogRequest{Subject: subject, Current: nil, Window: nil, Live: false})
				require.NoError(t, catalogErr)
			}
			return len(provider.Describes())
		}
		var fenced int
		resources := &toldConnections{}
		signals.retireOnConnectionChanges(resources, func(string, string) func() { fenced++; return nil })
		require.Equal(t, 2, described("a", "b"))
		require.Equal(t, 2, described("a", "b"), "the catalogs are kept")

		require.NotNil(t, resources.retired, "nothing hears of retirements")
		resources.retired(hubtest.Alpha, "a")
		require.Equal(t, 3, described("a", "b"), "a retired source")

		resources.retired("", "")
		require.Equal(t, 5, described("a", "b"), "anything may have changed")

		release := resources.begin(hubtest.Alpha, "a")
		require.Equal(t, 6, described("a", "b"), "a change that began")
		release()
		require.Equal(t, 7, described("a", "b"), "a change that was released")
		require.Equal(t, 1, fenced)

		signals.close()
		require.Equal(t, 1, resources.stopped, "the subscription ends with the hub")
	})
}
