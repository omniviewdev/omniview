package graphtools

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

const (
	// area is the area of every id of the family: omniview/graph.<verb>.v1.
	area = "graph"
	// major is the major of every id of the family.
	major = 1
	// familyName is what a person reads for the family: the host's own name.
	familyName = "Omniview"
)

// The search words that more than one tool declares.
const (
	wordChanges      = "changes"
	wordDependencies = "dependencies"
	wordHistory      = "history"
	wordRelated      = "related"
)

// Reads is what the family reads the graph through, besides the hub: the pool the services of the graph share, and the end of a session.
type Reads interface {
	// Run runs one read of the call that the boundary admitted, in the pool of the graph services: it takes the place of the session and a slot of the pool, and runs under the deadline of a read.
	Run(ctx context.Context, run func(context.Context) error) error
	// Retire lets go of what the hub holds for an owner that ended: the session of an agent is the holder of its watches.
	Retire(owner string)
}

// Config is what the family stands on.
type Config struct {
	// Hub is the one reader of the recorded graph.
	Hub *graphquery.Hub
	// Reads is the pool of the graph services, and the end of a session.
	Reads Reads
	// Boundary is the host's boundary: it admits what a call reads, as it does for every caller.
	Boundary *invocation.Boundary
}

// Family is the host's graph tools. It implements the relay's host family: its tools are static, and it keeps for a session only the names of the watches that the hub holds for it, which are
// the follows of its calls (see [follows]).
type Family struct {
	hub      *graphquery.Hub
	reads    Reads
	boundary *invocation.Boundary
	follows  *follows
	tools    []toolcatalog.HostTool
}

// New returns the family over the hub, the pool and the boundary of the host.
func New(config Config) *Family {
	f := &Family{hub: config.Hub, reads: config.Reads, boundary: config.Boundary, follows: newFollows(), tools: nil}
	for _, s := range specs() {
		f.tools = append(f.tools, f.tool(s))
	}
	return f
}

// ID names the family in the relay's policy: the plugin id that every host id is under.
func (f *Family) ID() string { return ident.HostPlugin }

// Name is what a person reads for the family.
func (f *Family) Name() string { return familyName }

// Tools are the family's tools. They never change.
func (f *Family) Tools() []toolcatalog.HostTool { return slices.Clone(f.tools) }

// Subscribe is called by the relay for a family whose tools change. The tools of this one are fixed, so nothing ever calls changed.
func (f *Family) Subscribe(func()) func() { return func() {} }

// SessionEnded lets go of what the hub holds for a session that ended, and keeps the session from taking more: the holder of the watches of an agent is its session. Every call of the session
// that waits for a change is woken and ends, and the family forgets the names of the watches it took. The hub's registry has the same word through the access policy, and this one cannot be
// outrun by a call still running.
func (f *Family) SessionEnded(session string) {
	f.reads.Retire(session)
	f.follows.end(session)
}

// spec is one tool: what an agent is told of it, and how a call of it is prepared.
type spec struct {
	// verb is the verb of the id: omniview/graph.<verb>.v1.
	verb string
	// label is what a person reads for the tool.
	label string
	// description is what an agent reads for the tool. Its first sentence says what it does, in at most 160 characters.
	description string
	// keywords are the words a search matches besides the label and the description.
	keywords []string
	// operation is the operation of the hub that the tool reads through.
	operation string
	// follows says that a call of the tool may read a watch of the hub besides: the tool is offered the operation of a watch as well as its own.
	follows bool
	// params is the schema of the arguments, closed.
	params sdkaction.Schema
	// prepare decodes the arguments of a call, and refuses ones that no read would accept.
	prepare func(arguments json.RawMessage) (prepared, error)
}

func (s spec) id() string { return ident.HostActionID{Area: area, Verb: s.verb, Major: major}.String() }

// operations are the operations of the hub that a call of the tool may ask the boundary to admit, the one it is recorded under first.
func (s spec) operations() []string {
	if s.follows {
		return []string{s.operation, graphquery.OperationWatch}
	}
	return []string{s.operation}
}

// prepared is a call whose arguments were decoded: what the boundary admits before anything is read, and how the hub is read for it.
type prepared struct {
	// targets are what the boundary admits first, one for each resource or connection the call is about. None is a call that reads every connection its session may.
	targets []invocation.Target
	// following says that the call reads a watch of the hub: it is admitted for the operation of a watch, and it takes the pool for each read it makes and not for the whole of the call, so that
	// the wait for a change holds no place of it.
	following bool
	read      func(r *reading) (result, error)
}

// reading is what the read of one call has: the context that the boundary admitted and the pool bounded, the hub, the principal of the call and the mapper that makes what the hub answers
// safe for an agent. A call that follows is given the pool to take a place of for each of its reads, and the names of the watches that its session holds.
type reading struct {
	ctx       context.Context
	hub       *graphquery.Hub
	principal invocation.Principal
	m         *mapper
	pool      graphquery.ReadPool
	follows   *follows
}

// result is the answer of a tool before it is sized. It is a value that encodes as the JSON an agent reads.
type result interface {
	// cut makes the answer smaller, by whole entries from the end of its lists, until it encodes in at most room bytes or has none left, and says in the answer that it did.
	cut(room int)
}

// specs lists the tools of the family, in the order a person reads them.
func specs() []spec {
	return []spec{
		neighbourhoodSpec(), linkedSpec(), pathSpec(), explainSpec(), diffSpec(), changesSpec(), historySpec(), findSpec(), catalogSpec(), coverageSpec(), statementSpec(), actionRunsSpec(),
	}
}

// tool binds the handler and its one native operation. The relay gates every
// tool behind the graph switch before applying individual tool policy.
func (f *Family) tool(s spec) toolcatalog.HostTool {
	return toolcatalog.HostTool{
		Descriptor: sdkaction.Descriptor{
			ID: s.id(), Label: s.label, Description: s.description, Icon: "", Scope: sdkaction.ScopePlugin, Streaming: false, Effect: sdkaction.EffectRead,
			Keywords: s.keywords, ParamsSchema: s.params.Ptr(), OutputSchema: nil, Hidden: false, Group: "", Order: 0, Confirmation: nil, Availability: nil, Cancellation: "",
			DeadlineSeconds: 0, ProgressSchema: nil, Idempotent: true, OpenWorld: false, Keybinding: "", Presentation: nil, Bulk: false, Preview: "",
			Follows: nil, MinIntervalMs: 0, ConnectionOwner: "",
		},
		Handler:          f.handler(s),
		NativeOperations: s.operations(),
	}
}
