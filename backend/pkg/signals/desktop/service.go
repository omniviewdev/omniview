package desktop

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// admitOperation is the operation that a reference of a signal read is admitted as.
const admitOperation = "signals.Read"

// Windows admits the window that makes a call. [invocation.AuthenticatedWindows] implements it.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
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
	// catalog of a route is read once for all of them.
	Batch func(context.Context) context.Context
}

// Service is the Wails service of signals. Each exported method is bound to the page. The package comment is the
// contract of every call.
type Service struct {
	config Config
}

// New returns the service over the ports of config.
func New(config Config) (*Service, error) {
	if config.Hub == nil || config.Windows == nil || config.Admit == nil || config.Batch == nil {
		return nil, errors.New("signals: the window service needs a hub, windows, an admission and its batch")
	}
	return &Service{config: config}, nil
}

// Catalog answers what can be read for one subject.
func (s *Service) Catalog(ctx context.Context, request string) (*CatalogAnswer, error) {
	var in catalogRequest
	if err := decode(request, &in); err != nil {
		return nil, err
	}
	caller, subjects, err := s.admit(ctx, []subjectRequest{in.Subject})
	if err != nil {
		return nil, err
	}
	catalog, err := s.config.Hub.Catalog(ctx, caller, hub.CatalogRequest{Subject: subjects[0]})
	if err != nil {
		return nil, appError(err)
	}
	return catalogAnswer(catalog), nil
}

// Query reads current values, a range, or a first page of rows.
func (s *Service) Query(ctx context.Context, request string) (*QueryAnswer, error) {
	var in queryRequest
	if err := decode(request, &in); err != nil {
		return nil, err
	}
	caller, subjects, err := s.admit(ctx, in.Subjects)
	if err != nil {
		return nil, err
	}
	query, err := in.Window.query(subjects, in.Signals)
	if err != nil {
		return nil, err
	}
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
	var in readRequest
	if err := decode(request, &in); err != nil {
		return nil, err
	}
	caller, subjects, err := s.admit(ctx, in.Subjects)
	if err != nil {
		return nil, err
	}
	query, err := in.Window.query(subjects, in.Signals)
	if err != nil {
		return nil, err
	}
	answer, err := s.config.Hub.Read(ctx, caller, hub.ReadRequest{
		QueryRequest: query, MaxBytes: 0, MaxRows: in.MaxRows, Cursor: in.Cursor, Mode: in.Mode,
	})
	if err != nil {
		return nil, appError(err)
	}
	return readAnswer(answer)
}

// admit returns the principal of the window that calls and the subjects of the call, after every subject that has a
// reference has been admitted against the catalog of its route. One refusal refuses the call. The subjects it returns
// are the ones it admitted.
func (s *Service) admit(ctx context.Context, requested []subjectRequest) (invocation.Principal, []signals.QuerySubject, error) {
	var caller invocation.Principal
	_, scope, err := s.config.Windows.AdmitCaller(ctx)
	if err != nil {
		return caller, nil, windowError(err)
	}
	// The hub asks what this principal may read, before and after it reads.
	caller = scope.Principal()
	// Every subject is checked before the first is admitted: an admission calls a plugin.
	for i := range requested {
		if err = requested[i].valid(); err != nil {
			return caller, nil, err
		}
	}
	batch := s.config.Batch(ctx)
	subjects := make([]signals.QuerySubject, len(requested))
	for i := range requested {
		subject := requested[i].query()
		if reference := subject.Subject.Reference; reference != nil {
			if _, err = s.config.Admit(batch, admitOperation, subject.PluginID, subject.Subject.Route, *reference); err != nil {
				return caller, nil, admissionError(err)
			}
		}
		subjects[i] = subject
	}
	return caller, subjects, nil
}
