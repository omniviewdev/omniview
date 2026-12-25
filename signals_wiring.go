package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/signalsprovider"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	signalsdesktop "github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/builtinplugins/grafana"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// uiReferenceAdmitter admits a resource reference for the window that makes a call, against the catalog of its route.
func uiReferenceAdmitter(resourceController resource.Controller, realm invocation.ContextScope) resource.ReferenceAdmitter {
	return func(ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, ref resourcev2.ResourceReference) (context.Context, error) {
		return resourceController.AdmitReference(realm.Context(ctx), operation, pluginID, route, ref)
	}
}

// hostSignals is the host's one signals hub and what stands around it.
type hostSignals struct {
	hub *hubsignals.Hub
	// controller is what the plugin manager runs for the signals capability: the holder of the providers, which tells
	// the hub of every start, stop and crash. The holder itself is given to the hub and to nothing else.
	controller plugintypes.Controller
	// service is what a window reaches of the hub.
	service *signalsdesktop.Service
	// checks is what the checks read their signals from.
	checks resource.CheckSignals
	log    logging.Logger
	// uninstalls erases what was saved of a plugin that is uninstalled. The plugin manager is told of it.
	uninstalls plugin.UninstallObserver
	// close stops the hub and its diagnostics.
	close func()
}

// connectionChanges is what the resource controller tells of its connections.
type connectionChanges interface {
	SetConnectionChangeHook(begin func(pluginID, connectionID string) func())
	OnConnectionRemoved(callback func(pluginID, connectionID string) func() error)
	OnCatalogRetired(callback func(pluginID, connectionID string)) func()
}

// retireOnConnectionChanges has the hub drop what it kept of a connection, on both of the ways the resource controller
// says that one changes: around a change it makes (begin's own hook, the metric fence, stays), and at each retirement for
// cause, which is all it says of a connection that a watched list changed or dropped. A retirement that names no plugin
// says that anything may have changed, and the hub retires everything. The subscription ends at close.
func (s *hostSignals) retireOnConnectionChanges(resources connectionChanges, begin func(pluginID, connectionID string) func()) {
	resources.SetConnectionChangeHook(signalsprovider.RetiringConnection(begin, s.hub.RetireOffLock))
	stop := resources.OnCatalogRetired(s.hub.Retire)
	// A connection that is made again under a removed one's id is told to nobody that was allowed to hear of the removed one: what is shared of it ends in memory before
	// the id can be used again, and is written afterwards.
	resources.OnConnectionRemoved(func(pluginID, connectionID string) func() error {
		persist := s.hub.ForgetConnection(pluginID, connectionID)
		return func() error {
			err := persist()
			if err != nil {
				s.log.Errorw(context.Background(), "the saved signal connections of a removed connection were not erased from the store",
					"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			}
			return err
		}
	})
	closeHub := s.close
	s.close = func() {
		stop()
		closeHub()
	}
}

// scopeRetirements tells what was registered with it of the scope of each window that the realm retires.
func scopeRetirements(realm *invocation.WindowRealm) func(func(*invocation.Scope)) {
	return func(told func(*invocation.Scope)) {
		realm.OnScopeRetire(func(_ invocation.WindowIdentity, scope *invocation.Scope) { told(scope) })
	}
}

// payloads is the host's assets with the route of the payloads that signal sessions hold for their windows in front of them.
func (s *hostSignals) payloads(next http.Handler) http.Handler {
	return signalsdesktop.PayloadMiddleware(s.service)(next)
}

// savedUninstalls is the hub as the plugin manager tells it of uninstalls.
type savedUninstalls struct{ hub *hubsignals.Hub }

func (s savedUninstalls) OnPluginUninstalled(_ context.Context, pluginID string) error {
	if err := s.hub.EraseSaved(pluginID); err != nil {
		return savedEraseError{err}
	}
	return nil
}

// savedEraseError is an erasure of saved signal connections that failed, which an uninstall names as what it is (plugin.UninstallObserver).
type savedEraseError struct{ error }

func (savedEraseError) UninstallSubject() string {
	return "the signal connections that were saved about it"
}

func (e savedEraseError) Unwrap() error { return e.error }

// connectionNames says what a person knows a connection and its plugin by, as the window that asks is told them. A connection that is not listed has no name, and a
// binding to it is refused.
func connectionNames(
	resources resource.Controller, realm invocation.ContextScope, pluginName func(id string) (string, error),
) func(context.Context, string, string) (string, string, error) {
	return func(ctx context.Context, pluginID, connectionID string) (string, string, error) {
		if fixed, ok := fixedConnections()[pluginID]; ok && fixed.ID == connectionID {
			name, err := pluginName(pluginID)
			if err != nil {
				return "", "", fmt.Errorf("read the plugin: %w", err)
			}
			return name, fixed.Name, nil
		}
		connection, err := resources.GetConnection(realm.Context(ctx), pluginID, connectionID)
		if err != nil {
			return "", "", fmt.Errorf("read the connection: %w", err)
		}
		name, err := pluginName(pluginID)
		if err != nil {
			return "", "", fmt.Errorf("read the plugin: %w", err)
		}
		return name, connection.Name, nil
	}
}

// fixedConnections are the connections that the host fixes for its built-ins, which have no resource connections.
func fixedConnections() map[string]signalsdesktop.FixedConnection {
	return map[string]signalsdesktop.FixedConnection{grafana.ID: {ID: grafana.ConnectionID, Name: grafana.Name}}
}

// builtInRefuses is what a built-in refuses of its own datasources before the host asks a person about them.
func builtInRefuses(plugin string, source signals.Datasource) *signals.TestResult {
	if plugin != grafana.ID {
		return nil
	}
	return grafana.Refuses(source)
}

// signalProviders lists the plugins that serve signals, by the names that the plugin manager knows them by.
func signalProviders(list func() ([]string, error), pluginName func(id string) (string, error)) func() ([]signalsdesktop.ProviderAnswer, error) {
	return func() ([]signalsdesktop.ProviderAnswer, error) {
		ids, err := list()
		if err != nil {
			return nil, err
		}
		out := make([]signalsdesktop.ProviderAnswer, 0, len(ids))
		for _, id := range ids {
			name, nameErr := pluginName(id)
			if nameErr != nil {
				// One that is being removed is not listed.
				continue
			}
			answer := signalsdesktop.ProviderAnswer{PluginID: id, Name: name, Connections: []signalsdesktop.FixedConnection{}}
			if fixed, ok := fixedConnections()[id]; ok {
				answer.Connections = append(answer.Connections, fixed)
			}
			out = append(out, answer)
		}
		return out, nil
	}
}

// newHostSignals builds the hub over the signals providers of the running plugins, read under the host's one policy.
func newHostSignals(
	log logging.Logger, policy hubsignals.Policy, connected func(access.Key) bool, windows signalsdesktop.Windows, admit resource.ReferenceAdmitter,
	current func(admitted context.Context) error, emit func(topic, payload string), retired func(func(*invocation.Scope)),
	approver hubsignals.ConfigApprover, documents signalsdesktop.Documents, names func(context.Context, string, string) (string, string, error),
	pluginName func(id string) (string, error),
) (hostSignals, error) {
	providers := signalsprovider.NewController(log)
	saved, err := hubsignals.NewSaved(signalsdesktop.SavedStore(documents))
	if err != nil {
		// What cannot be read binds nothing and is left as it is.
		log.Errorw(context.Background(), "the saved signal connections could not be read", "errorClass", telemetryutil.ErrorClass(err))
	}
	connected = hostConnected(providers.HasPlugin, connected)
	hub, err := hubsignals.New(hubsignals.Config{
		Providers: providers, Policy: hostReadsOpen(policy, connected), Sources: nil, Preferences: nil, Approver: approver, Saved: saved, Refuses: builtInRefuses,
	})
	if err != nil {
		return hostSignals{}, fmt.Errorf("build the signals hub: %w", err)
	}
	service, err := signalsdesktop.New(signalsdesktop.Config{
		Hub: hub, Windows: windows, Admit: signalsdesktop.Admit(admit), Batch: resource.WithReleasableAdmissionBatch, Current: current,
		Emit: emit, Retired: retired, Names: names, Providers: signalProviders(providers.ListPlugins, pluginName),
	})
	if err != nil {
		return hostSignals{}, fmt.Errorf("build the signals service: %w", err)
	}
	unregister := telemetry.RegisterPipelineState(func() telemetry.PipelineState {
		sample := hub.Diagnostics()
		return telemetry.PipelineState{
			Queued: int64(sample.QueuedJobs), Inflight: int64(sample.RunningJobs),
			CacheEntries: int64(sample.CacheEntries), CacheBytes: int64(sample.CacheBytes),
			Observations: int64(sample.Pollers),
			// The hub counts no catalog reads apart from its jobs and keeps no snapshot.
			CatalogInflight: 0, CatalogWaiters: 0, SnapshotBytes: 0,
		}
	})
	return hostSignals{
		hub:        hub,
		log:        log,
		controller: signalsprovider.Retiring(providers, hub.Retire),
		service:    service,
		checks: resource.CheckSignals{
			Hub: hub, Saved: saved, Serves: providers.HasPlugin, Connected: connected, OnRetired: hub.OnRetired,
		},
		uninstalls: savedUninstalls{hub},
		close: func() {
			unregister()
			if flushErr := hub.FlushSaved(); flushErr != nil {
				log.Errorw(context.Background(), "the saved signal connections could not be written at close", "errorClass", telemetryutil.ErrorClass(flushErr))
			}
			hub.Close()
		},
	}, nil
}

// hostConnected is the one rule of which connections the host may read: one that a person connected, and the one that
// the host fixes for a built-in plugin while it serves signals, which there is nothing to connect.
func hostConnected(serves func(pluginID string) bool, connected func(access.Key) bool) func(access.Key) bool {
	return func(key access.Key) bool {
		if fixed, ok := fixedConnections()[key.Plugin]; ok && fixed.ID == key.Connection {
			return serves(key.Plugin)
		}
		return connected(key)
	}
}

// hostReadsOpen keeps the host's own reads to the connections that are connected: a person connects one, and no check
// does. It says nothing of what a window or an agent may read.
func hostReadsOpen(policy hubsignals.Policy, connected func(access.Key) bool) hubsignals.Policy {
	return connectedForHost{policy: policy, connected: connected}
}

type connectedForHost struct {
	policy    hubsignals.Policy
	connected func(access.Key) bool
}

// Permits implements signals.Policy.
func (p connectedForHost) Permits(caller invocation.Principal, key access.Key) bool {
	return p.policy.Permits(caller, key) && (caller.Kind() != invocation.KindHost || p.connected(key))
}

// grantAbout fills what the host knows of where a credential would be used: what a person calls the connection, and of a built-in's data source its name and
// where it sends. What cannot be read is left empty, and the question says so.
func grantAbout(
	names func(context.Context, string, string) (string, string, error), datasources *signalsdesktop.Service,
) func(context.Context, *plugin.GrantRequest) {
	return func(ctx context.Context, request *plugin.GrantRequest) {
		if request.ConnectionID == "" {
			return
		}
		if !request.Datasources {
			if _, name, err := names(ctx, request.Plugin, request.ConnectionID); err == nil {
				request.ConnectionName = name
			}
			return
		}
		fixed, ok := fixedConnections()[request.Plugin]
		if !ok {
			return
		}
		ask, err := json.Marshal(map[string]string{"pluginId": request.Plugin, "connection": fixed.ID})
		if err != nil {
			return
		}
		form, err := datasources.Settings(ctx, string(ask))
		if err != nil {
			return
		}
		list, err := datasources.ListDatasources(ctx, string(ask))
		if err != nil {
			return
		}
		at := slices.IndexFunc(list.Datasources, func(d signalsdesktop.Datasource) bool { return d.ID == request.ConnectionID })
		if at < 0 {
			return
		}
		request.ConnectionName, request.SendsTo = list.Datasources[at].Name, originsOf(form.Fields, list.Datasources[at].Settings)
	}
}

// originsOf is where the values of the form's addresses send, by their origins.
func originsOf(fields []signalsdesktop.SettingField, values []signalsdesktop.Setting) []string {
	var origins []string
	for _, value := range values {
		if !slices.ContainsFunc(fields, func(f signalsdesktop.SettingField) bool {
			return f.Name == value.Name && f.Type == string(signals.SettingURL)
		}) {
			continue
		}
		if address, err := url.Parse(value.Value); err == nil && address.Host != "" {
			origins = append(origins, address.Scheme+"://"+address.Host)
		}
	}
	return origins
}
