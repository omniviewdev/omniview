package graphquery

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Reader is the part of the history that the hub reads through: the seam's reads, and none of its writes or its maintenance. The hub is the only reader of the
// seam, so that what a caller may read is decided in one place and every answer is held to it.
type Reader interface {
	Info(ctx context.Context) (graphhistory.Info, error)
	History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error)
	ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error)
	PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error)
	PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error)
	Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error)
	Path(ctx context.Context, query graphhistory.PathQuery) (graphhistory.PathResult, error)
	Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error)
	Count(ctx context.Context, query graphhistory.CountQuery) (graphhistory.CountResult, error)
	Tally(ctx context.Context, query graphhistory.TallyQuery) (graphhistory.TallyResult, error)
	Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error)
	Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error)
	Diff(ctx context.Context, query graphhistory.DiffQuery) (graphhistory.DiffResult, error)
	Coverage(ctx context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error)
	Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error)
	Catalog(ctx context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error)
}

// AdmitFunc admits one resource of an answer again, for an operation, before the answer shows it: the history was asked for what the caller may read and is not
// trusted to have kept to it.
type AdmitFunc func(ctx context.Context, operation string, location access.Location) error

// PopulationAdmission certifies that Admit permits every member of the location's type and scope, including every
// scope when none is named. The location has no object ID. A successful admission of one object is not such a proof.
type PopulationAdmission func(ctx context.Context, operation string, location access.Location) bool

// Option changes what a read reaches.
type Option func(*options)

type options struct {
	targets []invocation.Target
	size    bool
	person  bool
	stubs   bool
	// recorded says that the read answers from the history alone: a connection that records nothing is not read live (see [WithRecordedOnly]).
	recorded bool
	detail   Detail
	// anchor is the target a read names as the root of what it reads, when the read takes an anchor (see [anchoredAt]).
	anchor *Target
	// contributor is the UI of the plugin that a window reads for (see [WithContribution]).
	contributor invocation.Principal
}

// anchoredAt says that a read names its target as an anchor: the resource of another plugin that the UI of a plugin reads as the root of what it reads of its own plugin's connections (see
// [access.Anchors]). It is the hub's own: only the reads that take an anchor (see [takesAnchor]) set it, so that no caller can ask for one that a read does not take. It takes effect for the kinds of caller
// that may name an anchor and for a target of another plugin than the caller's own, and for no other.
func anchoredAt(target *Target) Option {
	return func(o *options) { o.anchor = target }
}

// takesAnchor says whether a read takes an anchor as its root. Every other read refuses a target in a connection of another plugin as it refuses every connection that the rules of its caller do not
// read, so that what a plugin's UI reads of another plugin's connection is one resource, as the root of a neighbourhood, of a linked read or of an explanation, and nothing else. A read that is added to
// this list must drop what its answer says of the rest of the population of the anchor before it names anything.
func takesAnchor(operation string) bool {
	switch operation {
	case OperationNeighbourhood, OperationExplain, OperationLinked:
		return true
	case OperationInfo, OperationHistory, OperationActionRuns, OperationFind, OperationPath, OperationDiff, OperationChanges, OperationCoverage, OperationStatement, OperationCatalog, OperationWatch, OperationDependents:
		return false
	}
	return false
}

// WithStubs says that the host asks for the links to what lies outside the reach of the call to be told as stubs (see [Stub]): the plugin and the type of the far end, and nothing else. Only the
// host sets it, for the person's own window, which is the one view that draws them; it takes effect for a window of the host and for the host itself and for no other kind of caller, so that
// a plugin, an agent and an automation are never told that something they may not read is there, whatever asks. Without it a read says nothing of what lies outside its reach.
func WithStubs() Option {
	return func(o *options) { o.stubs = true }
}

// WithPerson says that a person reads: the window of the host that a person is at asked for the call. A read that follows links tells the host so, which lists again, once, the
// polled types of the connections the person reads that the live key index holds older than its bound (see [LinkSource.Indexing]). Nothing else about the answer depends on it, and
// the host never sets it for a caller that is not a person's own window: nothing lists a connection on a timer, and nothing lists one for a plugin, an agent or an automation.
func WithPerson() Option {
	return func(o *options) { o.person = true }
}

// WithContribution says that a person's window reads for the UI of a plugin that contributes to a page.
func WithContribution(contributor invocation.Principal) Option {
	return func(o *options) { o.contributor = contributor }
}

// WithRecordedOnly says that a read answers from what the history recorded and from nothing else: where the history holds nothing of the connection, is off, is absent or may not be read, the
// call is answered as it is for a connection with no history, and the live graph is never asked. A confirmation takes it, so that a count that it shows is a count of the record, and a
// connection that records nothing can never read as one that has nothing to count.
func WithRecordedOnly() Option {
	return func(o *options) { o.recorded = true }
}

// WithSize asks [Hub.Info] to tell the size of what the history holds of the environments the connection reads. That size is the history's measure of the whole
// environment: it includes what is recorded there of populations that the caller's reach leaves out, so that the answer would depend on what the caller may not
// read. The host asks for it only for the person's own window, which is shown its own disk and no more than the whole history's usage; every other call is answered a zero size.
func WithSize() Option {
	return func(o *options) { o.size = true }
}

// WithTargets names connections that a read reaches besides the one its request names, which is read first: the call reads the union of what the caller may read
// of them, in the order they are named, and says in its coverage which of them it did not read and why. A target may narrow its connection to one resource type. The
// Wails services of the host name none: a window asks about one connection at a time.
func WithTargets(targets ...invocation.Target) Option {
	return func(o *options) {
		// Options name connections and types only. Never forward an object as an anchor.
		for _, target := range targets {
			o.targets = append(o.targets, invocation.Target{
				Provider: target.Provider, Connection: target.Connection, ResourceType: target.ResourceType, Object: "", Action: "", Scope: nil,
			})
		}
	}
}

// Gate says whether the history is open to a call, and what a person chose to clear.
type Gate interface {
	// Active says whether the history is on as a whole: the person's first switch.
	Active() bool
	// Enabled says whether recording is on for a connection of a plugin.
	Enabled(pluginID, connection string) bool
	// ClearedIn is the instant a person last chose to clear one of the environments, empty when none was chosen.
	ClearedIn(environments []graphhistory.Environment) graphhistory.Instant
	// ClearingIn says whether a clearing of the environment is waiting or being done.
	ClearingIn(environment graphhistory.Environment) bool
}

// Reporter is told what a window is not: that a read failed for a reason of the history, or that the history answered a statement with something that breaks the
// rules of the seam. The host logs the class of the error and never its text, which may name a path.
type Reporter interface {
	// Failed says that the history failed an operation.
	Failed(ctx context.Context, operation string, err error)
	// Broke says that the history answered an operation with what the seam does not allow, and which rule.
	Broke(ctx context.Context, operation string, err error)
}

// Config is what the hub stands on. The host builds it from the history, its ingest and its settings.
type Config struct {
	Reader Reader
	// Policy says what a caller may read of which connections, and how to name what the history returns in the caller's terms. The hub reads nothing that the reach
	// of a call does not hold.
	Policy *access.Policy
	Admit  AdmitFunc
	// WholePopulation is independent of the resources present. Without it neither aggregates nor statements are safe.
	WholePopulation PopulationAdmission
	Gate            Gate
	// Depth is how many steps around a resource a graph view shows to begin with: the person's setting.
	Depth  func() int
	Report Reporter
	// Clock is the time the registry of watches reads and waits on, and the system's when it is left out.
	Clock Clock
	// Nudge tells the window of an owner (the principal's [invocation.Principal.Holder], which is its [invocation.Principal.Owner] for a window) that a watch of its has something to read (see [Nudge]). It is called by a goroutine that the
	// hub starts for each owner that has nudges to tell, one call at a time for an owner and in order, and ends when the owner has none: calls for different owners run at the same
	// time, so it must be safe for concurrent use. The host tells the nudge to the window of the owner and to no other. A call that waits holds up the nudges of its owner and nothing
	// else, and the hub does not wait for it when it is closed. A hub with none tells nobody: its watches are read with Next.
	Nudge func(owner string, nudge Nudge)
	// State reads the host's in-memory state. It is called during admission and by the host's state feed, never under the registry lock.
	State StateReader
	// Live answers current reads of a connection the history holds nothing of (see [Live]).
	Live Live
	// Holders says which types of a connection can hold the relationships into a type (see [Holders]). A hub with none says nothing of the types that a neighbourhood lacks.
	Holders Holders
	// Links is what the hub joins the live ends of keys through (see [LinkSource]). A hub with none follows no link: a request that asks for links is answered as one that asks for none.
	Links LinkSource
	// Keys supplies the kinds declared by plugins and the host's policy for storing values. Without it only the SDK's core kinds are known and no sensitive value can be hashed.
	Keys KeyPolicy
	// Ticks follows the sources of the populations that the history does not record, so that the watches that name them are told when they change (see [Ticks]). A hub with none follows
	// only what the history records, and a follow of a type that it does not record is refused as one that is not covered.
	Ticks Ticks
}

// Hub is the one reader of the recorded graph. A call names the principal it is made for, which must be the caller that admitted the call, and the hub computes what
// that principal may read before it asks the history anything, holds every answer to it, names every resource of an answer in the caller's terms, and never shows an
// environment handle: the cursors it gives are its own, sealed for the caller and the request they continue. It imports no window and no plugin, so a headless caller
// can use it as the host's windows do. Every read of it names a principal, and none reads the history without one ([Presence] is the host's own question).
//
// A plugin and the UI of a plugin are told a handle for every resource of an answer, which [Hub.OpenHandle] opens for the caller it was sealed for, and the references of the resources of their own plugin
// only (see [Handle]). The UI of a plugin reads one resource of another plugin besides: the anchor of a neighbourhood or of an explanation, which its page is about (see [access.Anchors]).
type Hub struct {
	reader  Reader
	policy  *access.Policy
	admit   AdmitFunc
	gate    Gate
	depth   func() int
	report  Reporter
	cursors cursors
	rows    rowKeys
	// watches is the registry of the watches that the hub's callers hold.
	watches *registry
	live    Live
	holders Holders
	links   LinkSource
	keys    KeyPolicy
	ticks   Ticks
	// handles seals the handles that the plugins and the UIs of plugins are told, and opens the ones they give back.
	handles *handles
	// wholePopulation is the host's proof that no object-level rule narrows a population.
	wholePopulation PopulationAdmission
}

// New returns the hub over what the host gives it, and the host's inputs of its registry of watches (see [Upkeep]), which only the caller that builds the hub holds. The keys of its
// cursors and of the names it gives to action runs are made here, random for the hub: a cursor or a name of one hub is nothing to another.
func New(config Config) (*Hub, *Upkeep) {
	h := &Hub{
		reader: config.Reader, policy: config.Policy, admit: config.Admit, wholePopulation: config.WholePopulation, gate: config.Gate, depth: config.Depth, report: config.Report,
		cursors: newCursors(), rows: newRowKeys(), watches: nil, live: config.Live, holders: config.Holders, links: config.Links, keys: config.Keys, ticks: config.Ticks, handles: newHandles(),
	}
	h.watches = newRegistry(h, config.Clock, config.Nudge, config.State)
	upkeep := &Upkeep{registry: h.watches}
	if h.policy != nil {
		h.watches.stopAgents = h.policy.ObserveAgents(upkeep)
	}
	return h, upkeep
}

// call is the state of one read.
type call struct {
	hub       *Hub
	operation string
	principal invocation.Principal
	// contributor is the UI of the plugin that a window reads for (see [WithContribution]), and the zero principal for every other call. What a call reads is its [call.reader]'s.
	contributor invocation.Principal
	target      Target
	// extra are the connections the read names besides the one of its request.
	extra []invocation.Target
	// person says that a person's own window asked for the call (see [WithPerson]).
	person bool
	// stubs says that the host asked for the links beyond the reach to be told (see [WithStubs]).
	stubs bool
	// recorded says that the call is answered from the history alone (see [WithRecordedOnly]).
	recorded bool
	// link is what a read that follows links keeps for the call, and is nil for every other read.
	link  *linkCall
	reach access.Reach
	// anchor is the target the read names as the root of what it reads, when the read takes one and its caller may name one (see [anchoredAt]); and anchored is the anchor that the reach admitted, set
	// when it is one. seam is the list of populations that the history is asked about when the call is anchored: the populations the caller reads, and the one that holds the anchor.
	anchor   *Target
	anchored *access.Anchor
	seam     []graphhistory.Population
	// handleKey is acquired only if the answer needs a handle.
	handleKey *handleKey
	// root is the resource a call about one is about, in the history's terms, named through the connection of its request.
	root    graphhistory.Ref
	located map[graphhistory.Ref]Resource
	// bound is what the cursors of the read are bound to, set by a read that pages when it opens the cursor it was sent.
	bound binding
	// grants is the relay's generation at the start of an agent read. A concurrent grant change must not refresh the cursors it returns.
	grants uint64
	// horizons are what the history told of its environments when the call began (see [graphhistory.Info]).
	horizons []graphhistory.Horizon
	// edgeAttributes is true only when the provider says it records edge facts.
	edgeAttributes bool
	// maxRows is the requested bound (zero asks for the default), then the admitted plan's bound for a run (zero allows no rows).
	maxRows int
	running bool
	// Two connections observing the same type and environment may cover disjoint scopes.
	connections map[graphhistory.Population]string
	// laid is the allow list of the reach laid out to be asked about every resource of an answer, made when the first is asked.
	laid graphhistory.AllowSet
	// isLaid says that laid was made.
	isLaid bool
}

// owned refuses a read that names a principal other than the caller that admitted the call. What the host decides of what a caller may read, it decides from the
// call, and an answer, a cursor and the name of a run are made for the principal the read names: a read must not be made for one caller with the call of another.
func owned(ctx context.Context, principal invocation.Principal, operation string) error {
	admitted, _ := invocation.FromContext(ctx)
	if admitted.Principal() != principal {
		return resourcev2.NewError("FORBIDDEN", "The graph is read for the caller that made the call, and for no other.")
	}
	if principal.Kind() == invocation.KindAgent && admitted.Operation() != operation {
		return historyForbidden()
	}
	return nil
}

// admits refuses a read that is not the caller's, and a read of a kind of caller that reads no graph, before the history is asked anything and before the host is. What a
// caller may read of the connections is the reach's to say; whether its kind reads at all costs the host nothing and tells the caller nothing.
func (h *Hub) admits(ctx context.Context, principal invocation.Principal, operation string) error {
	if err := owned(ctx, principal, operation); err != nil {
		return err
	}
	if err := h.policy.Admits(principal); err != nil {
		return kindForbidden()
	}
	return nil
}

func kindForbidden() error {
	return resourcev2.NewError("FORBIDDEN", "Graph history is not read by this kind of caller.")
}

// A plugin UI can read only its host-approved foreign page anchor, never a list or its own target.
// Browser and remote windows retain the window rules of the access policy.
// An agent reads the resources that its roots are linked to through the tool of the relay that declares the operation, and counts no dependents: the hub holds the call to that operation at its
// door ([owned]), so no other tool can ask it, and the reach of the session is the one every other read of an agent has. The same holds for a statement: an agent runs one through the tool that declares
// the operation, under the guest budget, and a plugin, the UI of a plugin and an automation run none.
func (c *call) admitsOperation() bool {
	if c.operation != OperationLinked && c.operation != OperationDependents && c.operation != OperationStatement {
		return true
	}
	switch c.principal.Kind() {
	case invocation.KindHost, invocation.KindWindow:
		return true
	case invocation.KindPluginUI:
		return c.operation == OperationLinked && c.anchor != nil && c.target.Reference != nil && c.hub.approved(c.principal, &c.target)
	case invocation.KindAgent:
		return c.operation == OperationLinked || c.operation == OperationStatement
	case invocation.KindPlugin, invocation.KindAutomation:
		return false
	}
	return false
}

// ownWindow requires both the host realm's marker and the transport stamp for this very call.
// A browser page can be authenticated, and a native window can call without a stamp.
func (h *Hub) ownWindow(ctx context.Context, principal invocation.Principal) bool {
	if principal.Kind() != invocation.KindWindow || !h.policy.Permits(principal, access.HostKey()) {
		return false
	}
	window, authenticated := h.policy.AuthenticatedWindow(ctx)
	return authenticated && window == principal
}

// connectionChanged is the answer to a page that continues in a connection, or an environment, that the reach of the call no longer holds.
func connectionChanged() error {
	return resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
}

func optionsOf(opts []Option) options {
	var chosen options
	for _, option := range opts {
		option(&chosen)
	}
	return chosen
}

func (h *Hub) begin(operation string, principal invocation.Principal, target Target, chosen options) *call {
	// A grant or agent policy can authorize the original read, never a cross-connection key join.
	if !windowOrHost(principal.Kind()) {
		chosen.person, chosen.stubs = false, false
	}
	var grants uint64
	if principal.Kind() == invocation.KindAgent {
		grants = h.watches.grantGen.Load()
	}
	var anchor *Target
	if chosen.anchor != nil && takesAnchor(operation) && access.Anchors(principal.Kind()) && h.approved(principal, chosen.anchor) {
		anchor = chosen.anchor
	}
	// A contribution's read narrows what a window reads to what the contributor's UI reads, and the host's option is what names the subject of its page as the root.
	var contributor invocation.Principal
	if operation == OperationLinked && principal.Kind() == invocation.KindWindow && chosen.contributor.Kind() == invocation.KindPluginUI && chosen.contributor.Plugin() != "" {
		contributor = chosen.contributor
		if target.Reference != nil && target.PluginID != contributor.Plugin() {
			anchor = &target
		}
	}
	return &call{
		hub: h, operation: operation, principal: principal, contributor: contributor, target: target, extra: chosen.targets, person: chosen.person, stubs: chosen.stubs, recorded: chosen.recorded, link: nil, reach: access.Reach{}, anchor: anchor, anchored: nil, seam: nil,
		handleKey: nil, located: nil, bound: binding{}, grants: grants,
		root:     graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""},
		horizons: nil, edgeAttributes: false, maxRows: 0, running: false, connections: nil, laid: graphhistory.AllowSet{}, isLaid: false,
	}
}

// words turns what the history or the reach returned into the host's words.
func (c *call) words(ctx context.Context, err error) error { return c.hub.Words(ctx, c.operation, err) }

// Words turns what the history or the reach computation returned into the host's words. Only the error classes of the seam are told apart, and none of the
// text of an error reaches a window: a file error names a path, and an error that wraps the end of the call may name one too, so that the end of the call is
// answered with the bare error of the context.
func (h *Hub) Words(ctx context.Context, operation string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
		return ReadHistoryUnavailable.Wrap(resourcev2.NewError("UNAVAILABLE", "Graph history is not available."))
	case errors.Is(err, graphhistory.ErrInvalid):
		return resourcev2.NewError("INVALID_REQUEST", "The graph history request is not valid.")
	case errors.Is(err, graphhistory.ErrNotFound):
		return notFound()
	case errors.Is(err, graphhistory.ErrLimit):
		return resourcev2.NewError("RESOURCE_LIMIT", "The graph history request is over a limit.")
	}
	h.report.Failed(ctx, operation, err)
	return resourcev2.NewError("INTERNAL", "Graph history could not complete the request.")
}

// available says whether the history can serve the connection of a call: the history must be on, it must be open, and recording must be on for a connection the
// call names. Info says the same, so a window that asked first is never refused. A history that is off is not asked anything, so that its files are left alone. It returns what the
// history said of itself.
func (h *Hub) available(ctx context.Context, target Target) (graphhistory.Info, error) {
	if !h.gate.Active() {
		return graphhistory.Info{}, graphhistory.Unavailable(graphhistory.ReasonOff)
	}
	info, err := h.reader.Info(ctx)
	if err != nil {
		return graphhistory.Info{}, err
	}
	if !info.Available {
		return graphhistory.Info{}, graphhistory.Unavailable(info.Reason)
	}
	if target.Route.Connection != "" && !h.gate.Enabled(target.PluginID, target.Route.Connection) {
		return graphhistory.Info{}, graphhistory.Unavailable(graphhistory.ReasonOff)
	}
	return info, nil
}

// open starts a read that reaches the history and pages through nothing: the call must be the caller's, the history must be able to serve the connection, and the reach of
// the call is computed and checked before the history is asked anything.
func (h *Hub) open(ctx context.Context, operation string, principal invocation.Principal, target Target, opts []Option) (*call, error) {
	c, err := h.openFor(ctx, operation, principal, target, opts)
	var none noRecordError
	if errors.As(err, &none) {
		return nil, none.words
	}
	return c, err
}

// openFor is open for a read that can be answered another way when the history holds nothing of its connection: it returns the call with the error that says so (see
// [noRecordError]), and no call with any other.
func (h *Hub) openFor(ctx context.Context, operation string, principal invocation.Principal, target Target, opts []Option) (*call, error) {
	if err := h.admits(ctx, principal, operation); err != nil {
		return nil, err
	}
	c := h.begin(operation, principal, target, optionsOf(opts))
	if !c.admitsOperation() {
		return nil, kindForbidden()
	}
	if err := c.reachable(ctx); err != nil {
		var none noRecordError
		if errors.As(err, &none) {
			return c, err
		}
		return nil, err
	}
	return c, nil
}

// openPage is open for a read that pages. The cursor a window sends is opened first, right after the call is known to be the caller's and before the history is asked or
// the reach is computed for anything: the cursor is bound to the caller, the operation and the request, none of which needs the reach, so that a cursor that was forged, or
// that another caller, another read or another request was given, costs no read of the seam, not even its Info, and no computation of the host. It returns the call and the
// cursor of the seam to continue from, empty for a first page. bind adds the fields of the request that the cursors of the read are bound to.
func (h *Hub) openPage(
	ctx context.Context, operation string, principal invocation.Principal, target Target, sealed string, bind func(*fields) *fields, opts []Option,
) (*call, string, error) {
	c, _, cursor, err := h.openPageAt(ctx, operation, principal, target, sealed, bind, opts, false)
	return c, cursor, err
}

// openPageAt is openPage for a read that may go on in another environment than the one it began in, as a find of a type that several environments hold does: the cursor it
// is sent may name the environment it continues in, by a tag that only this hub can make, and the tag is returned with the cursor of the seam. A read that does not span
// environments refuses a cursor that names one.
func (h *Hub) openPageAt(
	ctx context.Context, operation string, principal invocation.Principal, target Target, sealed string, bind func(*fields) *fields, opts []Option, spans bool,
) (*call, string, string, error) {
	if err := h.admits(ctx, principal, operation); err != nil {
		return nil, "", "", err
	}
	c := h.begin(operation, principal, target, optionsOf(opts))
	tag, cursor, err := c.continuesAt(sealed, bind, spans)
	if err != nil {
		return nil, "", "", err
	}
	if err = c.reachable(ctx); err != nil {
		var none noRecordError
		if errors.As(err, &none) {
			if operation == OperationFind {
				return c, tag, cursor, err
			}
			return nil, "", "", none.words
		}
		return nil, "", "", err
	}
	return c, tag, cursor, nil
}

// resolve computes what the caller may read of the connections of the call, and says why a call that reads nothing does not, which is [access.Reads] when it does: the reach,
// the resource of the history that a call about a resource names, and the reason. A call about a resource is about one the caller may read: a resource of a type or a scope
// that the connection of the request does not observe is answered as one that was never recorded, so that what the history says of the neighbours or the versions of a
// resource it was not allowed to read is never passed on.
func (c *call) resolve(ctx context.Context) (access.Reach, graphhistory.Ref, access.Reason, error) {
	root, why := graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, access.Reads
	if c.anchor != nil && invocation.Recheck(ctx) != nil {
		return access.Reach{}, root, why, notFound()
	}
	reach, err := c.readsOf(ctx)
	if err != nil {
		return reach, root, why, err
	}
	if c.anchor != nil {
		root, why, err = c.resolveRef(reach, c.anchor)
	} else if c.target.Reference != nil {
		root, why, err = c.resolveRef(reach, &c.target)
	} else if len(reach.Allow()) == 0 {
		why = firstReason(reach, c.target.Route.Connection != "" || len(c.extra) != 0)
	}
	return reach, root, why, err
}

// An unlisted binding must not resolve a stale handle or an agent's reference to a new namesake.
func (c *call) resolveRef(reach access.Reach, target *Target) (graphhistory.Ref, access.Reason, error) {
	ref, why := reach.Ref(target.PluginID, target.Route, *target.Reference)
	if why == access.Unlisted && (handlesFor(c.reader().Kind()) || c.reader().Kind() == invocation.KindAgent) {
		return ref, why, notFound()
	}
	return ref, why, nil
}

// reachable says what the caller may read of the connections of the call and that the history can serve them, and keeps both in the call, with the environments the history
// told of. What the caller may not read is refused first, before the history is asked anything, so that a caller that is refused is told nothing of the state of the history;
// then the history must be on and open; then a call that reads nothing is answered from why, and never reaches the history with an empty list.
func (c *call) reachable(ctx context.Context) error {
	why, err := c.admitReach(ctx)
	if err != nil {
		return err
	}
	return c.serveReach(ctx, why)
}

// admitReach asks no history, so an agent can be refused before even trying its cursor.
func (c *call) admitReach(ctx context.Context) (access.Reason, error) {
	reach, root, why, err := c.resolve(ctx)
	if err != nil {
		return why, err
	}
	if c.principal.Kind() == invocation.KindAgent && c.operation == OperationChanges && len(reach.Allow()) == 0 {
		return why, historyForbidden()
	}
	if why == access.NotPermitted || why == access.NotConnected {
		return why, c.refusal(ctx, why)
	}
	if c.primaryNotPermitted(reach) {
		return why, c.refusal(ctx, access.NotPermitted)
	}
	// A live fallback needs the same admitted base as a recorded read when it widens for links.
	c.useReach(reach)
	c.root = root
	return why, nil
}

func (c *call) serveReach(ctx context.Context, why access.Reason) error {
	reach := c.reach
	// A statement can project a member into a scalar without returning its reference. The provider
	// filters only by population, so require the entire grant before checking history availability.
	if c.operation == OperationStatement && why == access.Reads && !c.wholeReach(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Statements require permission to read every resource in the requested populations.")
	}
	info, err := c.hub.available(ctx, c.target)
	if err != nil {
		if c.recordsNothing(err) {
			// The history holds nothing of the connection, which is no reason to name a resource of a scope the connection did not list, or to read more than a call may.
			if why == access.Unlisted || why == access.Capped {
				return c.refusal(ctx, why)
			}
			if c.stalled(reach) {
				return c.refusal(ctx, access.NotObserved)
			}
			return c.noRecording()
		}
		return c.words(ctx, err)
	}
	if c.principal.Kind() == invocation.KindPlugin && (why == access.NeverRecorded || why == access.NotObserved && !c.stalled(reach)) {
		return c.noRecording()
	}
	// A batch has a slot for each unknown root. It does not issue a scan when none is readable.
	if c.operation == OperationLinked && c.target.Reference == nil && (why == access.Capped || why == access.NeverRecorded && c.hub.live == nil) {
		return nil
	}
	if why != access.Reads {
		if c.holdsNothing(reach) {
			return c.noRecording()
		}
		return c.refusal(ctx, why)
	}
	if err = graphhistory.ValidateAllow(c.allow()); err != nil {
		return c.words(ctx, err)
	}
	c.horizons, c.edgeAttributes = info.Horizons, info.EdgeAttributes
	return nil
}

// Only a host, window or agent may turn missing history into live demand. A plugin
// must not make the host open sources (including its own) by asking for a read.
func (c *call) noRecording() error {
	if c.principal.Kind() == invocation.KindPlugin && c.target.Route.Connection == "" && len(c.extra) == 1 {
		return NotRecorded(c.extra[0].Connection)
	}
	if c.contributes() && c.anchor != nil {
		// The links of a subject that no history holds are made from the keys that the index holds of it.
		return noRecordError{words: NotRecorded(c.target.Route.Connection)}
	}
	if c.anchor != nil || c.target.Route.Connection == "" {
		return ReadNotRecorded.Wrap(resourcev2.NewError("UNAVAILABLE", "No history is recorded for this request."))
	}
	err := NotRecorded(c.target.Route.Connection)
	if windowOrHost(c.principal.Kind()) || c.principal.Kind() == invocation.KindAgent {
		return noRecordError{words: err}
	}
	return err
}

// useReach keeps the reach of the call. A call that has an anchor is asked of the history with the populations that its caller reads and the one that holds the anchor, besides: the reach lists the second
// apart, and the first is the only one that the caller reads.
func (c *call) useReach(reach access.Reach) {
	c.reach, c.isLaid, c.anchored, c.seam = reach, false, nil, nil
	if c.anchor == nil {
		return
	}
	anchor, anchored := reach.Anchor()
	if !anchored || anchor.Key.Plugin != c.anchor.PluginID || anchor.Key.Connection != c.anchor.Route.Connection {
		return
	}
	if ref, why := reach.Ref(c.anchor.PluginID, c.anchor.Route, *c.anchor.Reference); why != access.Reads || ref != anchor.Root {
		return
	}
	c.anchored = &anchor
	own := reach.Allow()
	c.seam = make([]graphhistory.Population, len(own), len(own)+len(anchor.Populations))
	copy(c.seam, own)
	for _, population := range anchor.Populations {
		if !slices.Contains(own, population) {
			c.seam = append(c.seam, population)
		}
	}
}

// allow is the populations the history is asked about for the call: what the caller reads and, for a call that has an anchor, the population that holds it. A read that follows the anchor asks the history
// with it, and drops everything of it but the root from what it answers.
func (c *call) allow() []graphhistory.Population {
	if c.anchored != nil {
		return c.seam
	}
	return c.reach.Allow()
}

// contributes says whether a window reads for a contributor (see [WithContribution]).
func (c *call) contributes() bool { return c.contributor.Plugin() != "" }

// reader is whose reach and handles a call has: the contributor's that a window reads for, and otherwise the caller's own.
func (c *call) reader() invocation.Principal {
	if c.contributes() {
		return c.contributor
	}
	return c.principal
}

// readsOf computes the reach of a call. A targetless statement, like a window's targetless catalog or changes read,
// repeats the invocation boundary's check for each connection before the host observes it or counts it towards a cap.
func (c *call) readsOf(ctx context.Context) (access.Reach, error) {
	targets := c.targets()
	var reach access.Reach
	var err error
	windowUnion := c.principal.Kind() == invocation.KindWindow && (c.operation == OperationCatalog || c.operation == OperationChanges)
	switch {
	case c.contributes() && c.anchor != nil:
		// A contribution reads its own connections only as the links from the subject reach them, as a window reads the connections its links reach.
		reach, err = c.hub.policy.AnchorReach(ctx, c.contributor, targets[0])
	case c.operation == OperationChanges && c.principal.Kind() == invocation.KindAgent && len(targets) > 0:
		request, _ := invocation.FromContext(ctx)
		reach, err = c.hub.boundedReach(ctx, c.principal, targets, &request)
	case len(targets) == 0 && c.operation == OperationStatement && c.link != nil:
		request, _ := invocation.FromContext(ctx)
		reach, err = c.hub.policy.ExpandedWhere(ctx, &request, c.wholeReader(ctx))
	case len(targets) == 0 && (c.operation == OperationStatement || windowUnion):
		request, _ := invocation.FromContext(ctx)
		reach, err = c.hub.policy.ExpandedWatch(ctx, &request)
	default:
		reach, err = c.hub.policy.Reach(ctx, c.reader(), targets)
	}
	if err != nil {
		return reach, c.words(ctx, err)
	}
	return reach, nil
}

// targets lists the connections a call reads: the one its request names, then the ones its options name. None at all is every connection the caller may read.
func (c *call) targets() []invocation.Target {
	named := make([]invocation.Target, 0, 1+len(c.extra))
	if connection := c.target.Route.Connection; connection != "" {
		if c.anchor != nil {
			named = append(named, access.AnchorTarget(c.anchor.PluginID, c.anchor.Route.Connection, c.anchor.Reference.Address))
		} else {
			named = append(named, invocation.Target{Provider: c.target.PluginID, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil})
		}
	}
	return append(named, c.extra...)
}

// firstReason is why the first connection of a reach that reads nothing does not read, in the order the call named them. A call that reached no connection at all reads
// from none: it is answered as the call of a connection that is not connected, which is what it names none of.
func firstReason(reach access.Reach, named bool) access.Reason {
	for _, connection := range reach.Connections() {
		if connection.Reason != access.Reads && (named || connection.Reason != access.NotPermitted) {
			return connection.Reason
		}
	}
	return access.NotConnected
}

func historyForbidden() error {
	return resourcev2.NewError("FORBIDDEN", "The caller may not read the history of this connection.")
}

// refusal says in the host's words why a resource or a connection is not read: a connection the host does not have open, a kind it does not read just now, which a page may
// ask again, something that was never recorded, a connection the caller may not read, a call that reaches more than one read covers, and a resource of a scope the
// connection did not list.
func (c *call) refusal(ctx context.Context, why access.Reason) error {
	switch why {
	case access.NotConnected:
		// A connection that an agent names, as the target of the call or in the list of one that reads several, is one that it may not read or one the host does not have: the same words.
		if c.principal.Kind() == invocation.KindAgent && (c.target.Route.Connection != "" || len(c.extra) != 0) {
			return historyForbidden()
		}
		return ReadNotConnected.Wrap(resourcev2.NewError("UNAVAILABLE", "The connection is not connected."))
	case access.NotObserved:
		reason := ReadNotObserved
		if c.stalled(c.reach) {
			reason = ReadObservationTimeout
		}
		return reason.Wrap(resourcev2.NewError("UNAVAILABLE", "The history of this kind is not being read just now."))
	case access.NeverRecorded:
		return resourcev2.NewError("NOT_FOUND", "No history is recorded for this connection.")
	case access.NotPermitted:
		return historyForbidden()
	case access.Capped:
		return resourcev2.NewError("RESOURCE_LIMIT", "The caller can reach more populations than one read covers.")
	case access.Unlisted, access.Reads:
	}
	return c.words(ctx, graphhistory.ErrNotFound)
}

// within reports whether the caller may read a resource of an answer. An answer names a great many, in any order, and the list may hold a thousand populations: the list is laid
// out once for the call, so that each resource is one lookup and not a search of the list.
func (c *call) within(ref graphhistory.Ref) bool {
	if c.anchored != nil && ref == c.anchored.Root {
		return true
	}
	if !c.isLaid {
		c.laid, c.isLaid = graphhistory.NewAllowSet(c.reach.Allow()), true
	}
	return c.laid.Covers(ref)
}

// locate names a recorded resource or population in the caller's terms. What cannot be named for the caller fails the whole call: it is never shown.
func (c *call) locate(ref graphhistory.Ref) (access.Location, error) {
	if location, found := c.reach.Locate(ref); found {
		return location, nil
	}
	var none resourcev2.ResourceReference
	return access.Location{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: none}, connectionChanged()
}

// resourceOf names a resource the history returned in the caller's terms, and admits it again, once for a call. The history was asked for what the caller may
// read, and it is not trusted to have kept to it: a resource that cannot be named for the caller, or that the host refuses, fails the whole call and is never
// shown. The incarnation is the one the history recorded of the resource in the answer, empty when it holds none. A read whose answer may name a resource more than once keeps
// what it named for the rest of the call, and admits the resource once; every other read names each resource from the one place it stands in the answer, and keeps nothing.
func (c *call) resourceOf(ctx context.Context, ref graphhistory.Ref, incarnation string) (Resource, error) {
	named, err := c.namedOf(ctx, ref, incarnation)
	if err != nil {
		return Resource{}, err
	}
	return c.shown(named)
}

// namedOf is the resource of an answer as the host names it, with the reference that the caller that may read it is told: [call.shown] says what the caller is told of it.
func (c *call) namedOf(ctx context.Context, ref graphhistory.Ref, incarnation string) (Resource, error) {
	known, ok := c.located[ref]
	if !ok {
		var err error
		if known, err = c.nameOf(ctx, ref); err != nil {
			return Resource{}, err
		}
	}
	if incarnation != "" {
		// The reference is shared with the resource kept in located: an answer gets its own.
		reference := *known.Reference
		reference.Incarnation = &incarnation
		known.Reference = &reference
	}
	return known, nil
}

// namesTwice says whether the answer of the read may name a resource more than once: the changes of a window and the differences between two instants name it for each change and each
// edge that reaches it, and so does the delta of a watch, and the lists of the roots of a linked read name a resource that several of the roots link to for each. The nodes of a neighbourhood
// or of a path and the matches of a find are each a resource once.
func (c *call) namesTwice() bool {
	return c.operation == OperationChanges || c.operation == OperationDiff || c.operation == OperationWatch || c.operation == OperationLinked
}

// nameOf names a resource the history returned, and admits it.
func (c *call) nameOf(ctx context.Context, ref graphhistory.Ref) (Resource, error) {
	if !c.within(ref) {
		return Resource{}, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
	}
	location, err := c.locate(ref)
	if err != nil {
		return Resource{}, err
	}
	if err = c.admitAt(ctx, ref, location); err != nil {
		return Resource{}, err
	}
	return c.admittedResource(ref, location, c.namesTwice())
}

// admitAt checks a resource whose population and location are in this reach.
func (c *call) admitAt(ctx context.Context, ref graphhistory.Ref, location access.Location) error {
	err := c.hub.admit(ctx, c.operation, location)
	if err != nil && c.anchored != nil && ref == c.anchored.Root {
		return notFound()
	}
	return err
}

// admittedResource caches only the admitted address for this call's principal. Early admission
// and projection share it within a read, never across reads, holders or caller kinds.
// Each row supplies its own incarnation and gets its own handle in resourceOf.
func (c *call) admittedResource(ref graphhistory.Ref, location access.Location, keep bool) (Resource, error) {
	resource, err := namedResource(location)
	if err != nil || !keep {
		return resource, err
	}
	if c.located == nil {
		c.located = make(map[graphhistory.Ref]Resource)
	}
	c.located[ref] = resource
	return resource, nil
}

func namedResource(location access.Location) (Resource, error) {
	reference := location.Reference
	return resourceAt(location.PluginID, location.Route, &reference)
}

// A statement writes each resource immediately and can borrow the reference.
// Reads returning the resource itself keep a copy through namedResource.
func resourceAt(plugin string, route resourcev2.AccessRoute, reference *resourcev2.ResourceReference) (Resource, error) {
	key, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		return Resource{}, err
	}
	return Resource{PluginID: plugin, Subject: resourcev2.Subject{Route: route, Reference: reference, Part: nil}, AddressKey: key, Handle: ""}, nil
}

// connectionOf names the connection that observes this exact population, once per call.
func (c *call) connectionOf(pop graphhistory.Population) (string, error) {
	if connection, ok := c.connections[pop]; ok {
		return connection, nil
	}
	location, err := c.locate(graphhistory.Ref{Environment: pop.Environment, Type: pop.Type, Scope: pop.Scope, Name: ""})
	if err != nil {
		return "", err
	}
	if c.connections == nil {
		c.connections = make(map[graphhistory.Population]string)
	}
	c.connections[pop] = location.Route.Connection
	return location.Route.Connection, nil
}

// settledOf is the instant a history says its answer is complete up to, when it is one: an instant that is not in the form of an instant is the history's fault
// and is no instant, so a window claims nothing of how complete the answer is.
func settledOf(settled graphhistory.Instant) Instant {
	if _, err := settled.Micros(); err != nil {
		return ""
	}
	return Instant(settled)
}
