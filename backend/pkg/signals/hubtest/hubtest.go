// Package hubtest is the test double of the signals hub: a scripted provider that the tests of the hub, and of every reader of it, build their cases from, a map of
// providers, a policy over the fake host of [accesstest], and builders of the subjects and the frames that a provider answers with. It is for tests only. It holds no rule of
// the hub: what a caller may read is the policy's, and what a frame must be is the SDK's.
package hubtest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The plugins of the fakes. The host knows no real plugin, so the tests name two that are not.
const (
	// Alpha is the plugin of the first fake provider.
	Alpha = "alpha"
	// Beta is the plugin of the second fake provider.
	Beta = "beta"
)

// Call is one call that a fake provider received.
type Call struct {
	// Describe is the request of a call to Describe, and nil for a call to Query.
	Describe *signals.DescribeRequest
	// Query is the request of a call to Query, and nil for a call to Describe.
	Query *signals.QueryRequest
}

// Fake is a scripted provider. Without a script it describes an empty catalog and answers a query with no frames. Every call is logged, a gate holds calls until it is
// released, and an error may be made to come out of the next calls. It is safe for use by many goroutines.
type Fake struct {
	mu            sync.Mutex
	catalog       signals.Catalog
	describe      func(context.Context, signals.DescribeRequest) (signals.Catalog, error)
	query         func(context.Context, signals.QueryRequest) (signals.QueryResponse, error)
	gate          *gate
	describeError error
	queryError    error
	calls         []Call
}

var _ signals.Provider = (*Fake)(nil)

// NewFake returns a provider with no script.
func NewFake() *Fake {
	return &Fake{
		mu: sync.Mutex{}, catalog: signals.Catalog{Descriptors: nil, Epoch: "", Evaluators: nil, Configure: false}, describe: nil, query: nil, gate: nil,
		describeError: nil, queryError: nil, calls: nil,
	}
}

// SetCatalog sets the catalog that Describe answers, and that the script of Describe is without.
func (f *Fake) SetCatalog(catalog signals.Catalog) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.catalog = catalog
}

// OnDescribe sets the script of Describe, which runs for each call that the gate lets pass. It replaces the catalog.
func (f *Fake) OnDescribe(script func(context.Context, signals.DescribeRequest) (signals.Catalog, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.describe = script
}

// OnQuery sets the script of Query, which runs for each call that the gate lets pass.
func (f *Fake) OnQuery(script func(context.Context, signals.QueryRequest) (signals.QueryResponse, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.query = script
}

// FailDescribe makes Describe answer with err (nil to stop), for the calls that follow.
func (f *Fake) FailDescribe(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.describeError = err
}

// FailQuery makes Query answer with err (nil to stop), for the calls that follow.
func (f *Fake) FailQuery(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queryError = err
}

// Hold closes the gate: a call to Describe or to Query that comes after it waits, in the provider, for the release or for its context. The call is logged when it comes, not
// when it passes. Hold on a gate that is closed already replaces it, and the calls that wait on the old one pass.
func (f *Fake) Hold() func() {
	held := &gate{open: make(chan struct{}), once: sync.Once{}}
	f.mu.Lock()
	if f.gate != nil {
		f.gate.release()
	}
	f.gate = held
	f.mu.Unlock()
	return held.release
}

// gate is a latch that is released once.
type gate struct {
	open chan struct{}
	once sync.Once
}

func (g *gate) release() { g.once.Do(func() { close(g.open) }) }

// Calls returns the calls that the provider received, in the order that they came.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// Queries returns the requests of the calls to Query, in order.
func (f *Fake) Queries() []signals.QueryRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var requests []signals.QueryRequest
	for _, call := range f.calls {
		if call.Query != nil {
			requests = append(requests, *call.Query)
		}
	}
	return requests
}

// Describes returns the requests of the calls to Describe, in order.
func (f *Fake) Describes() []signals.DescribeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var requests []signals.DescribeRequest
	for _, call := range f.calls {
		if call.Describe != nil {
			requests = append(requests, *call.Describe)
		}
	}
	return requests
}

// Describe logs the call, waits for the gate, and answers with the script, the injected error or the catalog.
func (f *Fake) Describe(ctx context.Context, request signals.DescribeRequest) (signals.Catalog, error) {
	f.mu.Lock()
	f.calls = append(f.calls, Call{Describe: &request, Query: nil})
	gate := f.gate
	f.mu.Unlock()
	if err := wait(ctx, gate); err != nil {
		return signals.Catalog{Descriptors: nil, Epoch: "", Evaluators: nil, Configure: false}, err
	}
	f.mu.Lock()
	script, failure, catalog := f.describe, f.describeError, f.catalog
	f.mu.Unlock()
	switch {
	case failure != nil:
		return signals.Catalog{Descriptors: nil, Epoch: "", Evaluators: nil, Configure: false}, failure
	case script != nil:
		return script(ctx, request)
	}
	return catalog, nil
}

// Query logs the call, waits for the gate, and answers with the script, the injected error or no frames.
func (f *Fake) Query(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, Call{Describe: nil, Query: &request})
	gate := f.gate
	f.mu.Unlock()
	if err := wait(ctx, gate); err != nil {
		return signals.QueryResponse{Frames: nil, NextCursor: ""}, err
	}
	f.mu.Lock()
	script, failure := f.query, f.queryError
	f.mu.Unlock()
	switch {
	case failure != nil:
		return signals.QueryResponse{Frames: nil, NextCursor: ""}, failure
	case script != nil:
		return script(ctx, request)
	}
	return signals.QueryResponse{Frames: nil, NextCursor: ""}, nil
}

// wait blocks until the gate is released or the context ends. A nil gate does not block.
func wait(ctx context.Context, held *gate) error {
	if held == nil {
		return nil
	}
	select {
	case <-held.open:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// Providers is the map of the fake providers by plugin. It implements the hub's port of the same name.
type Providers map[string]signals.Provider

// Provider returns the provider of a plugin.
func (p Providers) Provider(plugin string) (signals.Provider, bool) {
	provider, found := p[plugin]
	return provider, found
}

// Policy returns the policy over a fake host that has the connections open, and lets an agent of any session read the connections named by agentReads. It is the policy of package access,
// whose rules the tests are to hold the hub to, and is built from the fake of [accesstest].
func Policy(open []access.Key, agentReads ...access.Key) *access.Policy {
	connections := make([]accesstest.Connection, len(open))
	for i, key := range open {
		connections[i] = accesstest.Observing(key.Plugin, key.Connection, graphhistory.Environment("env-"+key.Connection))
	}
	return access.New(accesstest.NewSources(connections...), access.WithAgents(everySession(agentReads)))
}

// everySession is the policy of a fake relay that lets every session that has a name read the connections it holds: the tests of the hub call as many sessions as they need, and none of them
// is about which session reads what, which is the access package's to hold.
type everySession []access.Key

func (everySession) SessionCurrent(session string) bool { return session != "" }

// Reads says whether the connection is one the policy holds, for a session that has a name.
func (e everySession) Reads(session, plugin, connection string) bool {
	return session != "" && slices.Contains(e, access.Key{Plugin: plugin, Connection: connection})
}

// Subject returns the subject of a query that is the resource of a plugin, of one type, named by id, reached through a connection.
func Subject(plugin, connection, typ, id string) signals.QuerySubject {
	return signals.QuerySubject{PluginID: plugin, Subject: SubjectOf(plugin, connection, typ, id)}
}

// SubjectOf returns the subject of a resource, as a frame's table holds it.
func SubjectOf(plugin, connection, typ, id string) resourcev2.Subject {
	return resourcev2.Subject{
		Route: resourcev2.AccessRoute{Connection: connection},
		Reference: &resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: plugin, Authority: "authority-of-" + connection, Type: typ, Scope: nil, ID: id},
			Incarnation: nil,
		},
		Part: nil,
	}
}

// NumericFrame returns the numeric frame that a provider of the source answers a current read with: one row for each subject, whose value is the number at the same place, and
// whose observed time is observedAt. It panics for what the builder refuses, which is a mistake of the test.
func NumericFrame(source signals.Source, signal string, subjects []signals.QuerySubject, values []float64, observedAt int64) signals.Frame {
	builder := signals.NewNumeric(signals.NumericSpec{
		Source: source, Stream: nil, Rows: len(subjects), Signal: signal, Display: "", Unit: "", IdentityScope: "",
	})
	for i := range subjects {
		n, err := builder.AddSubject(subjects[i].PluginID, subjects[i].Subject)
		if err != nil {
			panic(err)
		}
		builder.Value(n, values[i], observedAt)
	}
	frame, err := builder.Frame()
	if err != nil {
		panic(err)
	}
	return frame
}

// StreamFake is a [Fake] that serves live sessions too. Without a script it opens every session at once.
type StreamFake struct {
	*Fake
	streamMu sync.Mutex
	open     func(context.Context, *Session) error
	sessions []*Session
}

var _ signals.Streamer = (*StreamFake)(nil)

// NewStreamFake returns a streaming provider with no script.
func NewStreamFake() *StreamFake {
	return &StreamFake{Fake: NewFake(), streamMu: sync.Mutex{}, open: nil, sessions: nil}
}

// OnOpen sets the script of Open, which runs before Open returns. It may send on the session's sink and set the session's scripts. Its error is the error of Open.
func (f *StreamFake) OnOpen(script func(context.Context, *Session) error) {
	f.streamMu.Lock()
	defer f.streamMu.Unlock()
	f.open = script
}

// Sessions returns the sessions that Open was called for, in order, whatever Open answered.
func (f *StreamFake) Sessions() []*Session {
	f.streamMu.Lock()
	defer f.streamMu.Unlock()
	return slices.Clone(f.sessions)
}

// Open logs the session and runs the script.
func (f *StreamFake) Open(ctx context.Context, request signals.OpenRequest, sink signals.Sink) (signals.Session, error) {
	session := new(Session)
	session.Request, session.Sink, session.Context = request, sink, ctx
	f.streamMu.Lock()
	f.sessions = append(f.sessions, session)
	script := f.open
	f.streamMu.Unlock()
	if script != nil {
		if err := script(ctx, session); err != nil {
			return nil, err
		}
	}
	return session, nil
}

// Session is one session of a [StreamFake]. Its scripts are set by the script of Open, or by the test after Open has returned and before the calls that use them.
type Session struct {
	// Request and Sink are what Open was given, and Context the context that it was given.
	Request signals.OpenRequest
	Sink    signals.Sink
	Context context.Context //nolint:containedctx // The test reads whether the hub ended it.

	// The scripts. A nil one answers with nothing.
	OnUpdate          func(context.Context, signals.Selection) (signals.SelectionResult, error)
	OnListSources     func(context.Context, signals.SourcesRequest) (signals.SourcePage, error)
	OnListFacetValues func(context.Context, signals.FacetValuesRequest) (signals.FacetValuePage, error)
	OnClose           func(context.Context) error

	mu     sync.Mutex
	closes int
}

var _ signals.Session = (*Session)(nil)

// Closes is how many times Close was called.
func (s *Session) Closes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closes
}

// Update answers with its script, or with the first revision and the default limit.
func (s *Session) Update(ctx context.Context, selection signals.Selection) (signals.SelectionResult, error) {
	if s.OnUpdate != nil {
		return s.OnUpdate(ctx, selection)
	}
	return signals.SelectionResult{Revision: 1, Limit: signals.DefaultSourceLimit}, nil
}

// ListSources answers with its script, or with an empty page.
func (s *Session) ListSources(ctx context.Context, request signals.SourcesRequest) (signals.SourcePage, error) {
	if s.OnListSources != nil {
		return s.OnListSources(ctx, request)
	}
	return signals.SourcePage{Sources: nil, Next: "", Revision: 0, Total: nil, Matching: nil, Facets: nil}, nil
}

// ListFacetValues answers with its script, or with an empty page.
func (s *Session) ListFacetValues(ctx context.Context, request signals.FacetValuesRequest) (signals.FacetValuePage, error) {
	if s.OnListFacetValues != nil {
		return s.OnListFacetValues(ctx, request)
	}
	return signals.FacetValuePage{Values: nil, Next: ""}, nil
}

// Close counts the call and runs its script.
func (s *Session) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closes++
	s.mu.Unlock()
	if s.OnClose != nil {
		return s.OnClose(ctx)
	}
	return nil
}

// LogsFrame returns the stream frame at the numbers that brings one new subject and one new log source of the id, with a line for each body.
func LogsFrame(source signals.Source, at signals.Stream, subject signals.QuerySubject, id string, bodies ...string) signals.Frame {
	builder := signals.NewLogs(signals.LogsSpec{Source: source, Stream: &at, Rows: len(bodies), Bytes: 0})
	n, err := builder.AddSubject(subject.PluginID, subject.Subject)
	if err != nil {
		panic(err)
	}
	from, err := builder.AddSource(id, n, true)
	if err != nil {
		panic(err)
	}
	for _, body := range bodies {
		builder.Line(signals.Line{Source: from, Time: 0, Body: []byte(body), Severity: "", Origin: "", Replay: false})
	}
	return built(builder.Frame())
}

// EventsFrame returns the stream frame at the numbers that brings one new subject, with an event at each time, in microseconds.
func EventsFrame(source signals.Source, at signals.Stream, subject signals.QuerySubject, times ...int64) signals.Frame {
	builder := signals.NewEvents(signals.EventsSpec{Source: source, Stream: &at, Rows: len(times)})
	n, err := builder.AddSubject(subject.PluginID, subject.Subject)
	if err != nil {
		panic(err)
	}
	for i, at64 := range times {
		builder.Event(signals.Event{
			Time: at64, Last: 0, Severity: "warning", Reason: "Restarted", Message: "", Subject: n, Count: 0,
			ID: fmt.Sprintf("event-%d-%d", at.Seq, i), Origin: "",
		})
	}
	return built(builder.Frame())
}

func built(frame signals.Frame, err error) signals.Frame {
	if err != nil {
		panic(err)
	}
	return frame
}

// Source returns a native source of a plugin: the one a fake provider's descriptors and frames say.
func Source(plugin string) signals.Source {
	return signals.Source{PluginID: plugin, ConnectionID: "", ProviderID: plugin, DatasourceUID: "", DatasourceKind: "", Native: true}
}
