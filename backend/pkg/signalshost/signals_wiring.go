package signalshost

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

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
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// UIReferenceAdmitter admits a resource reference for the window that makes a call, against the catalog of its route.
func UIReferenceAdmitter(resourceController resource.Controller, realm invocation.ContextScope) resource.ReferenceAdmitter {
	return func(ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, ref resourcev2.ResourceReference) (context.Context, error) {
		return resourceController.AdmitReference(realm.Context(ctx), operation, pluginID, route, ref)
	}
}

// hostSignals is the host's one signals hub and what stands around it.
type hostSignals struct {
	Hub *hubsignals.Hub
	// Controller is what the plugin manager runs for the signals capability: the holder of the providers, which tells
	// the hub of every start, stop and crash. The holder itself is given to the hub and to nothing else.
	Controller plugintypes.Controller
	// Service is what a window reaches of the hub.
	Service *signalsdesktop.Service
	// Checks is what the checks read their signals from.
	Checks resource.CheckSignals
	log    logging.Logger
	// Uninstalls erases what was saved of a plugin that is uninstalled. The plugin manager is told of it.
	Uninstalls plugin.UninstallObserver
	// Close stops the hub and its diagnostics.
	Close func()
}

// connectionChanges is what the resource controller tells of its connections.
type connectionChanges interface {
	SetConnectionChangeHook(begin func(pluginID, connectionID string) func())
	OnConnectionRemoved(callback func(pluginID, connectionID string) func() error)
	OnCatalogRetired(callback func(pluginID, connectionID string)) func()
}

// RetireOnConnectionChanges has the hub drop what it kept of a connection, on both of the ways the resource controller
// says that one changes: around a change it makes (begin's own hook, the metric fence, stays), and at each retirement for
// cause, which is all it says of a connection that a watched list changed or dropped. A retirement that names no plugin
// says that anything may have changed, and the hub retires everything. The subscription ends at close.
func (s *hostSignals) RetireOnConnectionChanges(resources connectionChanges, begin func(pluginID, connectionID string) func()) {
	resources.SetConnectionChangeHook(signalsprovider.RetiringConnection(begin, s.Hub.RetireOffLock))
	stop := resources.OnCatalogRetired(s.Hub.Retire)
	// A connection that is made again under a removed one's id is told to nobody that was allowed to hear of the removed one: what is shared of it ends in memory before
	// the id can be used again, and is written afterwards.
	resources.OnConnectionRemoved(func(pluginID, connectionID string) func() error {
		persist := s.Hub.ForgetConnection(pluginID, connectionID)
		return func() error {
			err := persist()
			if err != nil {
				s.log.Errorw(context.Background(), "the saved signal connections of a removed connection were not erased from the store",
					"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			}
			return err
		}
	})
	closeHub := s.Close
	s.Close = func() {
		stop()
		closeHub()
	}
}

// ScopeRetirements tells what was registered with it of the scope of each window that the realm retires.
func ScopeRetirements(realm *invocation.WindowRealm) func(func(*invocation.Scope)) {
	return func(told func(*invocation.Scope)) {
		realm.OnScopeRetire(func(_ invocation.WindowIdentity, scope *invocation.Scope) { told(scope) })
	}
}

// Payloads is the host's assets with the route of the payloads that signal sessions hold for their windows in front of them.
func (s *hostSignals) Payloads(next http.Handler) http.Handler {
	return signalsdesktop.PayloadMiddleware(s.Service)(next)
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

// ConnectionNames says what a person knows a connection and its plugin by, as the window that asks is told them. A connection that is not listed has no name, and a
// binding to it is refused.
func ConnectionNames(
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

// SignalLending is who is lent what for the recipes of one plugin over another's connection: the one policy says whether,
// and the plugin manager which plugins borrow.
type SignalLending struct {
	*access.Policy
	BorrowersOf func(owner string) []string
}

func (l SignalLending) Borrowers(owner string) []string { return l.BorrowersOf(owner) }

// NewHostSignals builds the hub over the signals providers of the running plugins, read under the host's one policy.
// sourceChangedTopic is the event that tells a window that a data source it saved was added or sends elsewhere now.
const sourceChangedTopic = "signals/changed"

// tellWindow tells the window that saved a data source, and no other, what changed of where data goes.
func tellWindow(ctx context.Context, change hubsignals.SourceChange) {
	if window, ok := ctx.Value(application.WindowKey).(application.Window); ok {
		window.DispatchWailsEvent(&application.CustomEvent{Name: sourceChangedTopic, Data: change, Sender: ""})
	}
}

// WindowFocused says that the window a call came from is the one the person is at. A remote window is none.
func WindowFocused(ctx context.Context) bool {
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	return ok && window.IsFocused()
}

// FormPress says whether a call that a window sends as the press of a form of the host's own may be taken as the person's yes: the window that calls is the focused one,
// and the rails of an unasked change hold. A window that is not looked at, a remote one among them, is asked as any caller is.
func FormPress(stands func(invocation.Principal) bool) func(context.Context, invocation.Principal) bool {
	return func(ctx context.Context, caller invocation.Principal) bool {
		return WindowFocused(ctx) && stands(caller)
	}
}

func NewHostSignals(
	log logging.Logger, policy hubsignals.Policy, lending hubsignals.Lending, connected func(access.Key) bool, windows signalsdesktop.Windows, admit resource.ReferenceAdmitter,
	current func(admitted context.Context) error, emit func(topic, payload string), retired func(func(*invocation.Scope)),
	approver hubsignals.ConfigApprover, documents signalsdesktop.Documents, names func(context.Context, string, string) (string, string, error),
	pluginName func(id string) (string, error), front func(context.Context, invocation.Principal) bool,
) (hostSignals, error) {
	providers := signalsprovider.NewController(log)
	saved, err := hubsignals.NewSaved(signalsdesktop.SavedStore(documents))
	if err != nil {
		// What cannot be read binds nothing and is left as it is.
		log.Errorw(context.Background(), "the saved signal connections could not be read", "errorClass", telemetryutil.ErrorClass(err))
	}
	connected = hostConnected(providers.HasPlugin, connected)
	hub, err := hubsignals.New(hubsignals.Config{
		Providers: providers, Policy: hostReadsOpen(policy, connected), Sources: nil, Lending: lending, Preferences: nil, Approver: approver, Saved: saved, Refuses: builtInRefuses,
	})
	if err != nil {
		return hostSignals{}, fmt.Errorf("build the signals hub: %w", err)
	}
	service, err := signalsdesktop.New(signalsdesktop.Config{
		Front: front, Tell: tellWindow, Hub: hub, Windows: windows, Admit: signalsdesktop.Admit(admit), Batch: resource.WithReleasableAdmissionBatch, Current: current,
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
		Hub:        hub,
		log:        log,
		Controller: signalsprovider.Retiring(providers, hub.Retire),
		Service:    service,
		Checks: resource.CheckSignals{
			Hub: hub, Saved: saved, Serves: providers.HasPlugin, Connected: connected, OnRetired: hub.OnRetired,
		},
		Uninstalls: savedUninstalls{hub},
		Close: func() {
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

// datasourceReads is how the host reads a built-in's data sources.
type datasourceReads interface {
	Settings(ctx context.Context, request string) (*signalsdesktop.SettingsAnswer, error)
	ListDatasources(ctx context.Context, request string) (*signalsdesktop.DatasourceListAnswer, error)
}

const (
	// grantReads is how often a read of a data source for a grant's question is tried, and grantReadPause how long between: the connection runs one call at a time.
	grantReads     = 5
	grantReadPause = 100 * time.Millisecond
)

// GrantAbout fills what the host knows of where a credential would be used: what a person calls the connection, and of a built-in's data source its name, where it
// sends and which other settings may name an address. It fails where that cannot be told, so that nobody is asked to allow what is not known.
func GrantAbout(
	names func(context.Context, string, string) (string, string, error), datasources datasourceReads,
) func(context.Context, *plugin.GrantRequest) error {
	return func(ctx context.Context, request *plugin.GrantRequest) error {
		if request.ConnectionID == "" {
			return nil
		}
		if !request.Datasources {
			_, name, err := names(ctx, request.Plugin, request.ConnectionID)
			if err != nil {
				return plugin.ErrCredentialGrantTargetUnread
			}
			request.ConnectionName = name
			return nil
		}
		fields, list, err := readDatasources(ctx, datasources, request.Plugin)
		for tried := 1; err != nil && tried < grantReads; tried++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(grantReadPause):
			}
			fields, list, err = readDatasources(ctx, datasources, request.Plugin)
		}
		if err != nil {
			return plugin.ErrCredentialGrantTargetUnread
		}
		at := slices.IndexFunc(list, func(d signalsdesktop.Datasource) bool { return d.ID == request.ConnectionID })
		if at < 0 {
			return plugin.ErrCredentialGrantTargetUnknown
		}
		request.ConnectionName = list[at].Name
		if err = grantDestinations(request, fields, list[at].Settings); err != nil {
			return err
		}
		request.Covered = namedAlready(fields, list, request)
		return nil
	}
}

// readDatasources is the built-in's data sources, and the form that says what their settings are.
func readDatasources(
	ctx context.Context, datasources datasourceReads, pluginID string,
) ([]signalsdesktop.SettingField, []signalsdesktop.Datasource, error) {
	fixed, ok := fixedConnections()[pluginID]
	if !ok {
		return nil, nil, plugin.ErrCredentialGrantTargetUnread
	}
	ask, err := json.Marshal(map[string]string{"pluginId": pluginID, "connection": fixed.ID})
	if err != nil {
		return nil, nil, err
	}
	form, err := datasources.Settings(ctx, string(ask))
	if err != nil {
		return nil, nil, err
	}
	list, err := datasources.ListDatasources(ctx, string(ask))
	if err != nil {
		return nil, nil, err
	}
	return form.Fields, list.Datasources, nil
}

// namedAlready says whether the source of the request sends only where the data sources that have the credential already do: a yes, or the question of a change of
// one of them, named each of those addresses. A source with no address was never named by one.
func namedAlready(fields []signalsdesktop.SettingField, list []signalsdesktop.Datasource, request *plugin.GrantRequest) bool {
	var named plugin.GrantRequest
	for _, source := range list {
		// One whose address cannot be written adds nothing that was named.
		if slices.Contains(request.Bound, source.ID) {
			_ = grantDestinations(&named, fields, source.Settings)
		}
	}
	return len(request.SendsTo) != 0 && !slices.ContainsFunc(request.SendsTo, func(origin string) bool { return !slices.Contains(named.SendsTo, origin) }) &&
		!slices.ContainsFunc(request.MayName, func(setting access.FactValue) bool { return !slices.Contains(named.MayName, setting) }) &&
		!slices.ContainsFunc(request.Other, func(setting access.FactValue) bool { return !slices.Contains(named.Other, setting) })
}

// grantDestinations says where the settings send, by their origins as the host writes them (credential.Origin), and names the others that may name an address. An
// address of the form that has no origin to write is not known.
func grantDestinations(request *plugin.GrantRequest, fields []signalsdesktop.SettingField, settings []signalsdesktop.Setting) error {
	for _, setting := range settings {
		var kind signals.SettingType
		name := setting.Name
		if at := slices.IndexFunc(fields, func(f signalsdesktop.SettingField) bool { return f.Name == setting.Name }); at >= 0 {
			kind, name = signals.SettingType(fields[at].Type), cmp.Or(fields[at].Display, name)
		}
		origin, ok := originOfSetting(setting.Value)
		switch {
		case ok:
			if !slices.Contains(request.SendsTo, origin) {
				request.SendsTo = append(request.SendsTo, origin)
			}
		case kind == signals.SettingURL && setting.Value != "":
			return plugin.ErrCredentialGrantTargetUnread
		case mayNameAnAddress(kind, setting.Value):
			request.MayName = append(request.MayName, access.FactValue{Text: setting.Value, Was: "", Note: name, Help: "", Warn: "", Address: false})
		case setting.Value != "":
			request.Other = append(request.Other, access.FactValue{Text: saidValue(kind, setting.Value), Was: "", Note: name, Help: "", Warn: "", Address: false})
		}
	}
	return nil
}

// originOfSetting is the origin of a setting's value that is a URL.
func originOfSetting(value string) (string, bool) {
	address, err := url.Parse(value)
	if err != nil || address.Scheme == "" || address.Host == "" {
		return "", false
	}
	claim, err := credential.Origin(address.Scheme + "://" + address.Host)
	return claim.Value, err == nil
}

// boundRecordsReader is what BoundCredential reads of the credential service.
type boundRecordsReader interface {
	ListCredentialBindings(ctx context.Context, pluginID, connectionID string) ([]plugin.CredentialBindingView, error)
	ListCredentials(ctx context.Context) ([]plugin.CredentialInfo, error)
}

// BoundCredential is what the question's slot holds: nothing, a credential by the name that a person gave it with its type and when it was saved, or an error where
// the host cannot say. An installed plugin's slot is bound to its connection; a built-in that the host lends each data source's sign-in to (lends) has it bound to
// the data source.
func BoundCredential(service boundRecordsReader, lends func(pluginID string) bool) func(context.Context, *hubsignals.ConfigQuestion) (*boundSignIn, error) {
	return func(ctx context.Context, q *hubsignals.ConfigQuestion) (*boundSignIn, error) {
		nothing := &boundSignIn{Name: "", Type: "", Created: time.Time{}, Unread: false, OfConnection: false}
		holder, ofConnection := q.Connection, !lends(q.Plugin)
		if !ofConnection {
			// A data source that is not saved yet has none of its own.
			if holder = q.DatasourceID; holder == "" {
				return nothing, nil
			}
		}
		bindings, err := service.ListCredentialBindings(ctx, q.Plugin, holder)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(bindings, func(b plugin.CredentialBindingView) bool { return b.Damaged }) {
			return nil, errBoundUnknown
		}
		slot := slices.IndexFunc(bindings, func(b plugin.CredentialBindingView) bool { return b.Slot == q.CredentialSlot })
		if slot < 0 {
			return nothing, nil
		}
		credentials, err := service.ListCredentials(ctx)
		if err != nil {
			return nil, err
		}
		at := slices.IndexFunc(credentials, func(c plugin.CredentialInfo) bool { return c.ID == bindings[slot].Credential })
		if at < 0 || credentials[at].Label == "" {
			return nil, errBoundUnknown
		}
		return &boundSignIn{Name: credentials[at].Label, Type: credentials[at].Type, Created: credentials[at].Created, Unread: false, OfConnection: ofConnection}, nil
	}
}
