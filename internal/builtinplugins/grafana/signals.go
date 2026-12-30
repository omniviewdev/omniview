package grafana

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/promql"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/promql/recipe"
)

// Provider evaluates the PromQL recipes of other plugins against the datasources that a person saved. It has no signal
// of its own. It is safe for many goroutines.
type Provider struct {
	openState    func() (*os.Root, error)
	port         plugintypes.CredentialPort
	roundTripper http.RoundTripper

	// mu guards what follows.
	mu          sync.Mutex
	datasources []datasource
	clients     map[string]*generation
	// moving is the datasource whose token is being forgotten, which answers nothing meanwhile.
	moving string
	// epoch counts the changes of the datasources.
	epoch  uint64
	loaded bool
	closed bool

	// changing orders the saves and deletes. It is taken before mu, and held while the host forgets a token.
	changing sync.Mutex
	active   sync.WaitGroup
	lifetime context.Context //nolint:containedctx // The life of the provider, which Close ends.
	cancel   context.CancelFunc
}

var (
	_ signals.Provider   = (*Provider)(nil)
	_ signals.Configurer = (*Provider)(nil)
)

// NewProvider returns a provider over the private state that openState opens, which reads the token of a datasource
// through port at each request.
func NewProvider(openState func() (*os.Root, error), port plugintypes.CredentialPort) *Provider {
	lifetime, cancel := context.WithCancel(context.Background())
	roundTripper := http.DefaultTransport
	if base, ok := roundTripper.(*http.Transport); ok {
		roundTripper = base.Clone()
	}
	return &Provider{
		openState: openState, port: port, roundTripper: roundTripper, mu: sync.Mutex{}, datasources: nil,
		clients: map[string]*generation{}, moving: "", epoch: 0, loaded: false, closed: false, changing: sync.Mutex{}, active: sync.WaitGroup{},
		lifetime: lifetime, cancel: cancel,
	}
}

func (p *Provider) begin() (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, signals.Unavailable(errStopped)
	}
	p.active.Add(1)
	return p.active.Done, nil
}

// Close cancels what is in flight and waits for it.
func (p *Provider) Close() error {
	p.cancel()
	p.mu.Lock()
	p.closed = true
	for id, client := range p.clients {
		client.retire()
		delete(p.clients, id)
	}
	p.mu.Unlock()
	p.active.Wait()
	return nil
}

// call is a request to a saved datasource, over the client of its saved state.
func (p *Provider) call(id string) (call, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return call{}, err
	}
	at := p.indexLocked(id)
	if at < 0 {
		return call{}, signals.NotFound(errUnknown)
	}
	if id == p.moving {
		return call{}, signals.Unavailable(errStopped)
	}
	target := p.datasources[at]
	// What the state file holds is held to the same rules as what is saved.
	if err := target.check(); err != nil {
		return call{}, signals.Invalid(err)
	}
	client := p.clients[id]
	if client == nil {
		client = newGeneration(p.lifetime, p.roundTripper)
		p.clients[id] = client
	}
	out := call{generation: client, target: target, lease: nil, verbatim: false}
	if target.Slot != "" {
		out.lease = p.leaseOf(id, target.Slot)
	}
	return out, nil
}

// leaseOf reads the credential of a datasource's slot for one request.
func (p *Provider) leaseOf(id, slot string) leaser {
	return func(ctx context.Context, to *url.URL) (credential.Lease, func(), error) {
		return p.port.Lease(ctx, id, slot, to)
	}
}

// source is what the evaluator of a datasource says of itself and of its frames.
func source(connection, id string) signals.Source {
	return signals.Source{PluginID: ID, ConnectionID: connection, ProviderID: ID, DatasourceUID: id, DatasourceKind: "prometheus", Native: false}
}

// Describe lists one evaluator for each datasource. It reads no server, so that one that cannot be reached is still
// listed.
func (p *Provider) Describe(_ context.Context, request signals.DescribeRequest) (signals.Catalog, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return signals.Catalog{}, err
	}
	out := signals.Catalog{Descriptors: nil, Epoch: strconv.FormatUint(p.epoch, 10), Evaluators: nil, Configure: true}
	for _, saved := range p.datasources {
		out.Evaluators = append(out.Evaluators, signals.Evaluator{
			// A range on a grid is the same points whenever it is read.
			Name: "promql", Source: source(request.Connection, saved.ID), RangeReuse: true, RangeToCurrent: false,
		})
	}
	return out, nil
}

// Query answers each signal by its recipe, one query for all the subjects.
func (p *Provider) Query(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	var out signals.QueryResponse
	done, err := p.begin()
	if err != nil {
		return out, err
	}
	defer done()
	target, err := p.call(request.Datasource)
	if err != nil {
		return out, err
	}
	read := reading{divisible: len(request.Subjects)*len(request.Signals) > 1, points: 0, size: 0, gaps: nil}
	// silent is the first failure of a server that did not answer, and answered says that another signal was answered.
	var silent error
	answered := false
	for _, signal := range request.Signals {
		at := slices.IndexFunc(request.Recipes, func(r signals.Recipe) bool { return r.ID == signal })
		if at < 0 {
			return signals.QueryResponse{}, signals.Unsupported(errUnknown)
		}
		frames, failure := evaluate(ctx, target, source(request.Connection, target.target.ID), request.Recipes[at], request.Subjects, request.Window)
		if errors.Is(ctx.Err(), context.Canceled) {
			return signals.QueryResponse{}, ctx.Err()
		}
		switch {
		case !unheard(failure):
			answered = true
		case silent == nil:
			silent = failure
		}
		if !read.add(frames) {
			return signals.QueryResponse{}, signals.TooLarge(errSplit)
		}
		out.Frames = append(out.Frames, frames...)
	}
	switch {
	// Nothing was answered: an answer of frames would be kept and shown again, and there is none to keep. What the server
	// may answer later is not held back, and the host is told how the source failed.
	case !answered && silent != nil:
		return signals.QueryResponse{}, silence(ctx, silent)
	case !read.fits(request):
		return signals.QueryResponse{}, signals.TooLarge(errSplit)
	}
	return out, nil
}

// reading counts what the frames of a response hold. A response that cannot hold every pair whole, or cannot say which
// signal a gap is of, is asked for in parts, where it is of more than one pair.
type reading struct {
	divisible    bool
	points, size int
	gaps         []signals.Status
}

// add counts the frames of one signal, and says false for those that were cut and can be asked for in parts.
func (r *reading) add(frames []signals.Frame) bool {
	for i := range frames {
		frame := &frames[i]
		// What did not fit a response is left out by the decoder, and reads as missing.
		if r.divisible && (slices.Contains(frame.Meta.Truncated.Causes, signals.CauseRows) ||
			slices.Contains(frame.Meta.Truncated.Causes, signals.CauseBytes)) {
			return false
		}
		switch {
		case frame.Meta.Status != signals.StatusOK:
			r.gaps = append(r.gaps, frame.Meta.Status)
		case frame.Meta.Kind == signals.KindSeries:
			r.points += frame.Rows
		}
		r.size += frame.Size()
	}
	return true
}

// fits says whether the response holds what was counted and says each gap of its signal. A frame of no data names no
// signal: the host gives the first one's status to every pair that has no answer.
func (r *reading) fits(request signals.QueryRequest) bool {
	if r.points > signals.MaxPoints || r.size > signals.MaxResponseBytes {
		return false
	}
	slices.Sort(r.gaps)
	return request.Window.Range == nil || len(request.Signals) == 1 || len(slices.Compact(r.gaps)) <= 1
}

// evaluate reads one recipe for the subjects. A failure is a status of the frames that answer, never a value; what
// failed of the request is returned too.
func evaluate(
	ctx context.Context, target call, from signals.Source, wanted signals.Recipe, subjects []signals.QuerySubject, window signals.ReadWindow,
) ([]signals.Frame, error) {
	switch {
	case window.Rows != nil:
		return []signals.Frame{signals.NoData(signals.KindLogs, signals.StatusUnsupported, "")}, nil
	case window.Range != nil && window.Range.Step <= 0:
		return []signals.Frame{signals.NoData(signals.KindSeries, signals.StatusUnsupported, "")}, nil
	}
	compiled, err := recipe.Compile(wanted, subjects)
	if err != nil {
		why := signals.StatusFailed
		if refused := (*recipe.Error)(nil); errors.As(err, &refused) {
			why = refused.Status
		}
		return unanswered(from, wanted, subjects, window, why), err
	}
	var body []byte
	if compiled.Query != "" {
		path, form := "/api/v1/query", url.Values{"query": {compiled.Query}}
		if window.Current != nil {
			form.Set("time", seconds(window.Current.At))
		} else {
			path = "/api/v1/query_range"
			form.Set("start", seconds(window.Range.From))
			form.Set("end", seconds(window.Range.To))
			form.Set("step", strconv.FormatFloat((time.Duration(window.Range.Step)*time.Microsecond).Seconds(), 'f', 3, 64))
		}
		u, apiErr := target.api(path)
		if apiErr != nil {
			return unanswered(from, wanted, subjects, window, signals.StatusFailed), apiErr
		}
		if body, err = target.send(ctx, u, form); err != nil {
			return unanswered(from, wanted, subjects, window, status(err)), err
		}
	}
	frames, err := compiled.Decode(body, from, window)
	if err != nil {
		var refused *promql.Error
		if errors.As(err, &refused) {
			switch refused.Kind {
			// The server says that the query is wrong.
			case promql.InvalidQuery:
				err = errRefused
			// It answered the query with what no signal can be read from, which the frames say as a failure.
			case promql.InvalidResult:
			case promql.Unavailable, promql.InvalidRequest:
				err = errFailed
			}
		}
		return unanswered(from, wanted, subjects, window, status(err)), err
	}
	return frames, nil
}

// unanswered are the frames of a read that gave nothing: a row of the status for each subject of a current read, and one
// frame of no data for a range.
func unanswered(
	from signals.Source, wanted signals.Recipe, subjects []signals.QuerySubject, window signals.ReadWindow, why signals.Status,
) []signals.Frame {
	if window.Current != nil {
		rows := signals.NewNumeric(signals.NumericSpec{
			Source: from, Rows: len(subjects), Signal: wanted.ID, Unit: wanted.Unit, IdentityScope: signals.ScopeName, Stream: nil, Display: "",
		})
		ok := true
		for _, subject := range subjects {
			n, err := rows.AddSubject(subject.PluginID, subject.Subject)
			if ok = err == nil; !ok {
				break
			}
			rows.NoValue(n, why, 0)
		}
		if frame, err := rows.Frame(); ok && err == nil {
			return []signals.Frame{frame}
		}
		return []signals.Frame{signals.NoData(signals.KindNumeric, why, "")}
	}
	return []signals.Frame{signals.NoData(signals.KindSeries, why, "")}
}

// preview reads a recipe for one subject, as a query does.
func (p *Provider) preview(ctx context.Context, connection string, request signals.PreviewRequest) (*signals.QueryResponse, error) {
	target, err := p.call(request.Datasource)
	if err != nil {
		return nil, err
	}
	// A preview shows what became of the request in its frames.
	frames, _ := evaluate(ctx, target, source(connection, request.Datasource), request.Recipe, []signals.QuerySubject{request.Subject}, request.Window)
	return &signals.QueryResponse{Frames: frames, NextCursor: ""}, nil
}
