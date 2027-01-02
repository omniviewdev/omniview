package desktop

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// admitOperation is the operation that a reference of a signal read is admitted as.
const admitOperation = "signals.Read"

// Windows admits the window that makes a call. [invocation.AuthenticatedWindows] implements it.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
	// CallerCurrent says whether the window of ctx is still the one that principal was admitted as.
	CallerCurrent(ctx context.Context, principal invocation.Principal) bool
}

// Admit admits one resource reference against the catalog of its route, for the window of ctx. It has the shape of the
// resource controller's ReferenceAdmitter.
type Admit func(
	ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
) (context.Context, error)

// Config is what the service stands on. Every member is required.
type Config struct {
	// Hub reads the signals.
	Hub *hub.Hub
	// Windows says which window a call comes from, and refuses a call that none made.
	Windows Windows
	// Admit admits each reference of a call before the hub is asked about it.
	Admit Admit
	// Batch returns the context in which the references of one call are admitted, one after another, so that the
	// catalog of a route is read once for all of them, and what lets go of what it read. An admitted context can be
	// kept for as long as a watch runs, so release is called when the references of the call have been admitted.
	Batch func(context.Context) (batch context.Context, release func())
	// Current says whether what admitted a reference is still there, for a context that Admit returned: the same run
	// of the plugin, with the same source behind the route. The hub asks it before it tells a provider anything.
	Current func(admitted context.Context) error
	// Emit sends one event to every window, on a topic. It does not block.
	Emit func(topic, payload string)
	// Retired registers what runs each time a window is retired, with the scope that the window was admitted as.
	Retired func(func(*invocation.Scope))
	// Names says what a person knows a connection and its plugin by, for the question about a binding, and fails for a connection that there is not. It is optional: a
	// service without it binds nothing.
	Names func(ctx context.Context, pluginID, connectionID string) (plugin, connection string, err error)
	// Providers lists the plugins that serve signals. It is optional: a service without it lists none.
	Providers func() ([]ProviderAnswer, error)
	// Front reports whether a call that says it is the press of a button of the host's own form is taken as the person's yes: the window is the focused one, and the
	// rails of an unasked change hold. It is optional: a service without it takes none, so every such call is asked about as any other.
	Front func(ctx context.Context, caller invocation.Principal) bool
	// Tell tells the window of ctx that a datasource it saved was added, or sends elsewhere now. It is optional.
	Tell func(ctx context.Context, change hub.SourceChange)
}

// changed tells the window of ctx of a datasource that was added or sends elsewhere now.
func (s *Service) changed(ctx context.Context) func(hub.SourceChange) {
	if s.config.Tell == nil {
		return nil
	}
	return func(change hub.SourceChange) { s.config.Tell(ctx, change) }
}

// front reports whether a call that says it is the press of the host's own form is taken as one. A call that does not say so counts nothing.
func (s *Service) front(ctx context.Context, caller invocation.Principal, said bool) bool {
	return said && s.config.Front != nil && s.config.Front(ctx, caller)
}

// Service is the Wails service of signals. Each exported method is bound to the page. The package comment is the
// contract of every call.
type Service struct {
	config Config
	// observe is Config.Hub.Observe, which a test puts a step around.
	observe func(invocation.Principal, hub.ObserveRequest, hub.Sink) (*hub.Interest, error)
	// engine holds the lines of the logs, and behind is [maxBehind]. A test sets both.
	engine *logengine.Engine
	behind uint64

	mu       sync.Mutex
	sessions map[string]*session
	logs     map[logKey]*heldLog
	closed   bool
	// work is what a shutdown waits for: the watches that are being made, the sessions that are being released and the goroutines that wait for interests to end. It is added
	// to under mu, and only while the service is open or for a session that is still there.
	work sync.WaitGroup
}

// New returns the service over the ports of config.
func New(config Config) (*Service, error) {
	if config.Hub == nil || config.Windows == nil || config.Admit == nil || config.Batch == nil || config.Current == nil ||
		config.Emit == nil || config.Retired == nil {
		return nil, errors.New("signals: the window service needs a hub, windows and their retirement, an admission, its batch and its check, and what sends an event")
	}
	service := &Service{
		config: config, observe: config.Hub.Observe, engine: newEngine(logengine.DefaultBudget), behind: maxBehind,
		mu: sync.Mutex{}, sessions: make(map[string]*session), logs: make(map[logKey]*heldLog), closed: false, work: sync.WaitGroup{},
	}
	config.Retired(service.retire)
	config.Hub.OnHealthChanged(func() { config.Emit(healthTopic, "{}") })
	return service, nil
}

func newEngine(budget int64) *logengine.Engine {
	return logengine.New(budget, logengine.Clock{
		Now: time.Now, AfterFunc: func(d time.Duration, f func()) logengine.Timer { return time.AfterFunc(d, f) },
	})
}

// ConnectionCatalog answers, for each signal of a connection, the sources that claim it on any of its subjects, for a person to choose among.
func (s *Service) ConnectionCatalog(ctx context.Context, request string) (*CatalogAnswer, error) {
	var in connectionRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	catalog, err := s.config.Hub.ConnectionCatalog(ctx, caller, in.key(), nil, func() error {
		if !s.config.Windows.CallerCurrent(ctx, caller) {
			return classError(hub.ClassUnavailable)
		}
		return nil
	})
	if err != nil {
		return nil, appError(err)
	}
	return catalogAnswer(catalog), nil
}

// Catalog answers what can be read for one subject.
func (s *Service) Catalog(ctx context.Context, request string) (*CatalogAnswer, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return nil, err
	}
	var in catalogRequest
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	subjects, current, err := s.admit(ctx, []subjectRequest{in.Subject})
	if err != nil {
		return nil, err
	}
	catalog, err := s.config.Hub.Catalog(ctx, caller, hub.CatalogRequest{Subject: subjects[0], Current: current, Window: nil, Live: false})
	if err != nil {
		return nil, appError(err)
	}
	return catalogAnswer(catalog), nil
}

// Query reads current values, a range, or a first page of rows.
func (s *Service) Query(ctx context.Context, request string) (*QueryAnswer, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return nil, err
	}
	var in queryRequest
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	subjects, current, err := s.admit(ctx, in.Subjects)
	if err != nil {
		return nil, err
	}
	query, err := in.Window.query(subjects, in.Signals)
	if err != nil {
		return nil, err
	}
	query.Current = current
	answer, err := s.config.Hub.Query(ctx, caller, query)
	if err != nil {
		return nil, appError(err)
	}
	out, err := queryAnswer(answer)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Read reads as a caller with no screen reads: with a row limit, a cursor and summaries.
func (s *Service) Read(ctx context.Context, request string) (*ReadAnswer, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return nil, err
	}
	var in readRequest
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	subjects, current, err := s.admit(ctx, in.Subjects)
	if err != nil {
		return nil, err
	}
	query, err := in.Window.query(subjects, in.Signals)
	if err != nil {
		return nil, err
	}
	query.Current = current
	answer, err := s.config.Hub.Read(ctx, caller, hub.ReadRequest{
		QueryRequest: query, MaxBytes: 0, MaxRows: in.MaxRows, Cursor: in.Cursor, Mode: in.Mode,
	})
	if err != nil {
		return nil, appError(err)
	}
	return readAnswer(answer)
}

// window returns the principal of the window that calls, which the hub asks the access rules about before and after it
// reads. Every method asks it first: nothing of a request is decoded for a caller that is no window.
func (s *Service) window(ctx context.Context) (invocation.Principal, error) {
	scope, err := s.scope(ctx)
	if err != nil {
		var none invocation.Principal
		return none, err
	}
	return scope.Principal(), nil
}

// scope is the scope of the window that calls, which is what its sessions belong to.
func (s *Service) scope(ctx context.Context) (*invocation.Scope, error) {
	_, scope, err := s.config.Windows.AdmitCaller(ctx)
	if err != nil {
		return nil, windowError(err)
	}
	return scope, nil
}

// admit admits every subject that has a reference against the catalog of its route, and returns the subjects it admitted
// with the check of their admissions, which is nil when none had a reference. One refusal refuses the call.
func (s *Service) admit(ctx context.Context, requested []subjectRequest) ([]signals.QuerySubject, func() error, error) {
	// Every subject is checked before the first is admitted: an admission calls a plugin.
	for i := range requested {
		if err := requested[i].valid(); err != nil {
			return nil, nil, err
		}
	}
	batch, release := s.config.Batch(ctx)
	defer release()
	subjects := make([]signals.QuerySubject, len(requested))
	var admissions []context.Context
	for i := range requested {
		subject := requested[i].query()
		if reference := subject.Subject.Reference; reference != nil {
			admitted, err := s.config.Admit(batch, admitOperation, subject.PluginID, subject.Subject.Route, *reference)
			if err != nil {
				return nil, nil, admissionError(err)
			}
			// The check is of the run of the plugin that admitted the reference, which a watch asks long after this call has ended.
			admissions = append(admissions, context.WithoutCancel(admitted))
		}
		subjects[i] = subject
	}
	if admissions == nil {
		return subjects, nil, nil
	}
	// A plugin that started again, or a source that was retired, between the first admission and the read is caught
	// here: the check of every reference, not of the last alone.
	current := func() error {
		for _, admitted := range admissions {
			if err := s.config.Current(admitted); err != nil {
				return err
			}
		}
		return nil
	}
	return subjects, current, nil
}
