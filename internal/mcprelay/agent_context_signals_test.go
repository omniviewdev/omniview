package mcprelay

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/contextsource"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The signals of a page over the real reader and hub, with the relay's own gate: what an agent reads is kept for a while,
// so that one that polls does not ask the sources again, and never outlives a permission.

// boundPlugin and boundConnection are of a second source that serves the fixture's resources too.
const (
	boundPlugin     = "bound"
	boundConnection = "c2"
)

// answered has a fake source answer the value of every signal that it is asked, and one warning for its events.
func answered(plugin, text string) func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
	return func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		var response signals.QueryResponse
		if request.Window.Rows != nil {
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(plugin)})
			n, err := builder.AddSubject(request.Subjects[0].PluginID, request.Subjects[0].Subject)
			if err != nil {
				return response, err
			}
			builder.Event(signals.Event{
				Time: time.Date(2026, 3, 1, 9, 59, 0, 0, time.UTC).UnixMicro(), Severity: severity.Warning, Reason: "Reason",
				Message: text + "-event", Subject: n, ID: "event-1", Count: 1,
			})
			frame, err := builder.Frame()
			response.Frames = []signals.Frame{frame}
			return response, err
		}
		for _, id := range request.Signals {
			builder := signals.NewNumeric(signals.NumericSpec{Source: hubtest.Source(plugin), Signal: id, Unit: unit.None})
			n, err := builder.AddSubject(request.Subjects[0].PluginID, request.Subjects[0].Subject)
			if err != nil {
				return response, err
			}
			builder.Value(n, 1, time.Date(2026, 3, 1, 9, 59, 0, 0, time.UTC).UnixMicro())
			frame, err := builder.Frame()
			if err != nil {
				return response, err
			}
			response.Frames = append(response.Frames, frame)
		}
		return response, nil
	}
}

// signalRig is a page rig whose signals are read from two fake sources through the real hub. Its clock of the steps does
// not move, so that every read of a test is of one step.
func signalRig(t *testing.T) (*pageRig, *hubtest.Fake, *hubtest.Fake) {
	t.Helper()
	own, other := hubtest.NewFake(), hubtest.NewFake()
	describe := func(plugin, id string, kind signals.Kind) signals.Descriptor {
		out := signals.Descriptor{
			ID: id, Kind: kind, Display: id, Source: hubtest.Source(plugin),
			Applies: signals.Applies{Connection: true, Targets: []signals.Target{{Provider: "fixture-native", Type: "*"}}},
		}
		if kind == signals.KindNumeric {
			out.Unit = unit.None
		}
		return out
	}
	own.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{
		describe(contextPlugin, "canary.own", signals.KindNumeric), describe(contextPlugin, "canary.events", signals.KindEvents),
	}})
	other.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{describe(boundPlugin, "canary.bound", signals.KindNumeric)}})
	signalHub, err := hub.New(hub.Config{
		Providers: hubtest.Providers{contextPlugin: own, boundPlugin: other}, Policy: hubtest.Policy(nil),
		Sources: func(key access.Key) []access.Key {
			if key == (access.Key{Plugin: contextPlugin, Connection: contextConnection}) {
				return []access.Key{{Plugin: boundPlugin, Connection: boundConnection}}
			}
			return nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(signalHub.Close)
	source := contextsource.New(contextsource.Config{
		Hub: signalHub, Serves: func(string) bool { return true },
		Now:       func() time.Time { return time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC) },
		AfterFunc: func(time.Duration, func()) {},
	})
	port := pagePort(t, "Lab", "Fixture plugin")
	r := newPageRigOf(t, pagePorts{port: port, types: port, health: heldHost{}, signals: source, windows: mainWindow{}})
	r.publish(t, detail("alpha"))
	return r, own, other
}

// askedOf counts what the sources were asked: each list, and each signal of each query.
func askedOf(fakes ...*hubtest.Fake) map[string]int {
	asked := map[string]int{}
	for _, fake := range fakes {
		for _, request := range fake.Describes() {
			asked["list of "+request.Connection]++
		}
		for _, query := range fake.Queries() {
			for _, id := range query.Signals {
				asked[id]++
			}
		}
	}
	return asked
}

func TestSourcesThatRefuseAreAskedOnceHoweverOftenAnAgentReads(t *testing.T) {
	r, own, other := signalRig(t)
	for _, fake := range []*hubtest.Fake{own, other} {
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{}, status.Error(codes.PermissionDenied, "canary-words")
		})
	}
	session := r.connect(t, nil)

	first := body(t, readContext(t, session, contextCurrent))
	require.Contains(t, first, `"why":"denied"`)
	require.Contains(t, first, `"eventsState":"not read: denied"`)
	require.NotContains(t, first, "canary-words")
	for range 2 {
		require.Equal(t, first, body(t, readContext(t, session, contextCurrent)))
	}
	require.JSONEq(t, first, structuredJSON(t, callContext(t, session, map[string]any{})), "the tool reads what the resource does")

	require.Equal(t, map[string]int{
		"list of " + contextConnection: 1, "list of " + boundConnection: 1, "canary.own": 1, "canary.bound": 1, "canary.events": 1,
	}, askedOf(own, other))
}

// A permission that is taken away between two reads of one step holds at the second: nothing that was kept under it is
// shown, and nothing is read of what may not be.
func TestWhatWasKeptIsNotShownOnceAPermissionIsTakenAway(t *testing.T) {
	r, own, other := signalRig(t)
	own.OnQuery(answered(contextPlugin, "canary-own"))
	other.OnQuery(answered(boundPlugin, "canary-bound"))
	session := r.connect(t, nil)
	read := func() string { return body(t, readContext(t, session, contextCurrent)) }

	whole := read()
	require.Contains(t, whole, `"signal":"canary.own"`)
	require.Contains(t, whole, `"signal":"canary.bound"`)
	require.Contains(t, whole, "canary-own-event")
	require.Equal(t, whole, read())

	require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, boundPlugin, "", boundConnection, actions.AccessBlocked))
	before := askedOf(other)
	less := read()
	require.Contains(t, less, `"signal":"canary.own"`)
	for _, trace := range []string{"canary.bound", boundConnection, boundPlugin} {
		require.NotContains(t, less, trace)
	}
	require.Equal(t, before, askedOf(other), "nothing is read of the blocked source")

	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{PluginID: contextPlugin, ConnectionID: contextConnection},
		ident.MCPName(contextPlugin, "resource_"+resourceTelemetryGroup), ToolOverride{Enabled: new(false)}))
	before = askedOf(own, other)
	none := read()
	for _, trace := range []string{`"signals"`, "canary.own", "canary-own-event", "canary.bound"} {
		require.NotContains(t, none, trace)
	}
	require.Equal(t, before, askedOf(own, other))
}
