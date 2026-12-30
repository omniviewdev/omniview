package resource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// liveMemberMetadataBytes is what the walk charges for the metadata of a member besides its header: its place in the maps of the walk.
const liveMemberMetadataBytes = 512

// liveEdgeBytes is what the walk charges for an edge it holds besides the text of the resource it points at: the edge itself, and its place in the two lists the graph keeps it in.
const liveEdgeBytes = 256

// liveIndexed says what a member was read as: the header it was listed with, whether its body was read, and the sweeps it was read for. A member that is wanted by a sweep it was not
// read for is read again, so that the selectors it holds go to find the populations they select in.
type liveIndexed struct {
	header *sourceMemberHeader
	body   bool
	// edges says that the edges of the body were read, and not its keys alone.
	edges  bool
	sweeps uint8
}

// liveEnvironment names the one environment of a live walk: a walk reads one connection, so that every resource it names is of the same one, and no history gives it a handle.
const liveEnvironment graphhistory.Environment = "live"

// GraphLive walks the graph of a connection as it is now, for the hub, which asks it for a connection that the history holds nothing of, and for the review of a deletion,
// which asks what a resource owns. It reads the populations that the walk needs from the sources of the connection, a few types at a time and in the scopes the walk reaches,
// and turns what their members declare into edges with the same extractor that the history is recorded with ([graphextract]), so that the two agree on what is linked. Nothing it
// reads outlives the call: the sources it acquires are released, and the edges it found are dropped, when the walk ends or is cancelled.
type GraphLive struct {
	ctrl     *controller
	boundary *invocation.Boundary
	// policy says which kinds the walk stores as a hash and what hashes their values: the policy of the ingest, so that a kind is sensitive for the walk as it is for the ingest, and a key is the same whichever reads it
	// (see [GraphLive.SetKeyPolicy]).
	policy atomic.Pointer[GraphKeyPolicy]
	// clock is the time the walk waits on, so that a test can step it: the wait for the key custody ends by it (see [graphKeyPrepareBound]).
	clock ingestClock
	// leftOut holds the catalogs whose refused declarations were logged: every read of one finds them again.
	leftOut sync.Map
}

// SetKeyPolicy gives the walk the policy that stores the values of keys of sensitive kinds, which the host gives the ingest as well. It is set once, when the host is wired, before a walk: with none, a kind is sensitive
// when the SDK's table says so, and its values are left out.
func (l *GraphLive) SetKeyPolicy(policy *GraphKeyPolicy) { l.policy.Store(policy) }

// keyPolicy returns the policy that stores the values of keys of sensitive kinds, or none.
func (l *GraphLive) keyPolicy() *GraphKeyPolicy { return l.policy.Load() }

var _ graphquery.Live = (*GraphLive)(nil)

// NewGraphLive returns the walk of the live graph over the controller of the host, and gives the controller the means to ask what a resource owns, for the review of a deletion.
func NewGraphLive(ctrl Controller, boundary *invocation.Boundary) *GraphLive {
	implementation, _ := ctrl.(*controller)
	live := &GraphLive{ctrl: implementation, boundary: boundary, policy: atomic.Pointer[GraphKeyPolicy]{}, clock: ingestSystemClock{}}
	if implementation != nil {
		implementation.live.Store(live)
	}
	return live
}

// Neighbourhood walks the graph around one resource as the connection shows it now: the populations the walk reaches are read from the sources of the connection, in at most
// [maxGraphPopulations] of them, within the limits of the live graph, and what a type that the plugin refuses to list would have held is told in the answer and not
// guessed. See [graphquery.Live].
func (l *GraphLive) Neighbourhood(ctx context.Context, request graphquery.LiveRequest) (graphquery.LiveNeighbourhood, error) {
	walk, err := l.newWalk(ctx, request)
	if err != nil {
		return graphquery.LiveNeighbourhood{}, err
	}
	defer walk.close()
	return walk.run(ctx)
}

// liveNode is a resource of a walk, by the name the extractor gives it and by the address the host gives it.
type liveNode struct {
	ref     graphhistory.Ref
	address resourcev2.ResourceAddress
	key     string
}

// liveScope is a population of candidates that a member selects from, found when its body was read.
type liveScope struct {
	typ   string
	scope []resourcev2.ScopeEntry
}

// Which sweeps of a walk a member is read for: the ones that cross what it holds.
const (
	liveDown uint8 = 1 << iota
	liveUp
)

// liveWalk is one walk of a live graph: the declarations of the connection, the populations it has acquired, and what has been read from them so far. It is the demand of a
// call and nothing more: the populations are the ones the frontier of the walk needs, each type in the scope it needs, and no other.
type liveWalk struct {
	// doc is shared by the edge, key and candidate reads of each member.
	doc       graphextract.Doc
	live      *GraphLive
	request   graphquery.LiveRequest
	pluginID  string
	route     resourcev2.AccessRoute
	root      resourcev2.ResourceReference
	operation string
	// review reads one-off ownership snapshots, not a neighbourhood of the recorded graph.
	review bool

	admission   catalogAdmission
	observation Observation
	catalog     resourcev2.Catalog
	// declarations are the declarations of each type of the catalog as the plugin gave them, and revision the catalog's revision they were read for.
	declarations map[string][]resourcev2.RelationshipDescriptor
	revision     string
	authorities  map[string]string
	// readers read the edges of the members of each type, and candidates holds the types that selectors select the members of.
	readers    map[string]graphextract.Reader
	candidates map[string]bool
	// keyKinds are what the types of the catalog declare of keys, as data (a walk is carried on over a catalog of another revision only when they are the same), and keyReaders read them: the
	// reader that the ingest reads the members of a type with. keys are the keys of the members the walk read for their edges, and keyBytes what each member's are charged to the walk. The walk
	// holds them for the join of what it found with what the history holds; it reads no member for its keys alone.
	keyKinds   map[string]ingestKeys
	keyReaders map[string]*graphextract.KeyReader
	keys       map[graphhistory.Ref][]graphhistory.Key
	keyBytes   map[graphhistory.Ref]int

	// targets are the populations the walk reads, by the key of their source; interests hold them open; holders are the ones read as every member of
	// a type, which a plugin may refuse.
	targets   map[string]resourcev2.ReadTarget
	interests map[string]*sourceInterest
	holders   map[string]bool
	order     []string
	// whole are the types read as every member of them, and own the members read for the edges they hold, with the sweeps they are read for.
	whole map[string]bool
	own   map[string]uint8
	// keyed holds the roots of a linked read whose bodies are read for their keys, whatever their edges are asked for.
	keyed map[string]bool
	// moved says that a listing of an earlier round of a walk that accepts it (see [liveWalk.held]) had changed when a later one was read.
	moved bool
	// keyless holds the roots whose documents are not complete, and so say no key: whether a key links them is not known.
	keyless map[graphhistory.Ref]bool
	// expanded holds the roots of a linked read that were there when it began, which are the ones that it answers.
	expanded map[string]bool
	// The answer reports gaps by type. Acquisition and re-admission remember the particular
	// scopes that could not be listed; the other scopes of the same type remain readable.
	unread     map[string]graphquery.UnreadReason
	unreadKeys map[string]resourcev2.ReadTarget
	// linkedTypes restricts demand for a one-hop linked list to the requested far types.
	linkedTypes []string
	// A dependency walk follows different declarations in each direction.
	dependUp, dependDown []string
	// pending are the populations of candidates found, which the next round reads.
	pending []liveScope

	populations          []graphPopulation
	retained             sourceMemberLedger
	metadataUsed         int
	memberMetadataCharge int
	// Only identities that affected a result, including counts and cuts, need
	// re-admission. Never retain all the field values a selector considered.
	contributors    map[graphhistory.Ref]bool
	contributionErr error
	resultHeld      bool

	// index answers selectors; graph holds the edges read, and edgeBytes what each member's are charged to the walk; observed are the members that were listed; indexed says what each
	// was read as.
	index     *graphextract.Index
	graph     liveGraph
	edgeBytes map[graphhistory.Ref]int
	observed  map[graphhistory.Ref]*sourceMemberHeader
	facts     map[graphhistory.Ref]*derived.FactSet
	tracked   map[string][]ingestFact
	indexed   map[string]liveIndexed
	cut       bool
	// followed holds what reads the members of a type for the relationships the walk was asked for;
	// noted says which sweeps examined the declarations, and providerOnly and computed what they found.
	followed     map[string]graphextract.Reader
	noted        map[string]uint8
	providerOnly bool
	computed     bool
}

func (l *GraphLive) newWalk(ctx context.Context, request graphquery.LiveRequest) (*liveWalk, error) {
	walk, err := l.prepareWalk(ctx, request, false)
	if err != nil {
		return nil, err
	}
	if err = walk.compile(ctx); err != nil {
		walk.close()
		return nil, err
	}
	return walk, nil
}

// prepareWalk binds the walk to the caller and the connection before either the graph or a deletion review chooses what it must list.
func (l *GraphLive) prepareWalk(ctx context.Context, request graphquery.LiveRequest, review bool) (*liveWalk, error) {
	ctrl := l.ctrl
	finding := request.Operation == graphquery.OperationFind
	if ctrl == nil || request.Target.Reference == nil && !finding {
		return nil, resourcev2.NewError("UNAVAILABLE", "Graph source coordinator is unavailable.")
	}
	pluginID, route := request.Target.PluginID, request.Target.Route
	const acquisitionScratch = 8 << 20
	if !ctrl.graphScratch.reserveLimit(acquisitionScratch, maxGraphAggregateScratchBytes) {
		return nil, apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Graph metadata acquisition scratch is saturated."))
	}
	defer ctrl.graphScratch.release(acquisitionScratch)
	admission, catalog, err := ctrl.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return nil, graphquery.ReadCatalog.Wrap(err)
	}
	if catalog.Coverage.Kind != readCoverageComplete {
		return nil, graphquery.ReadCatalog.Wrap(resourcev2.NewError("UNAVAILABLE", "Graph declarations require complete discovered support."))
	}
	ctx = context.WithValue(ctx, sourceEpochKey{}, admission.epoch)
	provider, generation, ctx, cleanup, err := ctrl.operationGenerationExpected(ctx, pluginID, route, &admission.catalogAdmission)
	if err != nil {
		return nil, err
	}
	// Metadata acquisition has the lifetime of the call. Population interests keep the principal of the call separately; they never keep this canceled I/O context.
	defer cleanup()
	walk := &liveWalk{ //nolint:exhaustruct // the walk is made in two steps: what it reads and retains is set as it goes
		live: l, request: request, pluginID: pluginID, route: route, operation: request.Operation, admission: admission.catalogAdmission, catalog: catalog, review: review,
		declarations: make(map[string][]resourcev2.RelationshipDescriptor), revision: catalog.Revision, authorities: make(map[string]string),
		targets: make(map[string]resourcev2.ReadTarget), interests: make(map[string]*sourceInterest),
		holders: make(map[string]bool), whole: make(map[string]bool), own: make(map[string]uint8), keyed: make(map[string]bool), keyless: make(map[graphhistory.Ref]bool), expanded: make(map[string]bool), unread: make(map[string]graphquery.UnreadReason),
		index: graphextract.NewIndex(), graph: newLiveGraph(), edgeBytes: make(map[graphhistory.Ref]int), observed: make(map[graphhistory.Ref]*sourceMemberHeader),
		indexed: make(map[string]liveIndexed), keys: make(map[graphhistory.Ref][]graphhistory.Key), keyBytes: make(map[graphhistory.Ref]int),
	}
	if request.Target.Reference != nil {
		walk.root = *request.Target.Reference
	}
	accepted := false
	defer func() {
		if !accepted {
			walk.close()
		}
	}()
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return nil, err
	}
	if len(encoded) > acquisitionScratch {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", graphCatalogTooLarge)
	}
	if err = walk.reserveMetadata(8*len(encoded)+1024*len(catalog.Types), graphCatalogTooLarge); err != nil {
		return nil, err
	}
	walk.observation = Observation{admission: admission.catalogAdmission, plugin: pluginID, route: route, digest: sha256.Sum256(encoded), discovery: nil}
	if !finding {
		features, featureErr := ctrl.providerFeatures(ctx, pluginID, provider)
		if featureErr != nil {
			return nil, graphquery.ReadDeclarations.Wrap(featureErr)
		}
		relations, ok := provider.(resourcev2.RelationshipProvider)
		if !features.Has(resourcev2.FeatureRelationships) || !ok {
			return nil, graphquery.ReadOutsideGraph.Wrap(resourcev2.NewError("UNSUPPORTED", "Relationships are not supported."))
		}
		if err = walk.declare(ctx, relations, acquisitionScratch); err != nil {
			return nil, graphquery.ReadDeclarations.Wrap(err)
		}
	}
	if len(request.Attributes) > 0 || request.CountBy != "" {
		walk.facts = make(map[graphhistory.Ref]*derived.FactSet)
		walk.tracked = make(map[string][]ingestFact)
		for _, descriptor := range catalog.Types {
			if len(descriptor.Facts) > 0 {
				walk.tracked[descriptor.Type] = ingestFactsOf(descriptor)
			}
		}
	}
	resolved, err := ctrl.resolveCatalogAuthorities(ctx, pluginID, route, catalog, admission)
	if err != nil {
		return nil, err
	}
	for typ, authority := range resolved {
		walk.authorities[typ] = authority.Authority
	}
	if err = ctrl.currentGeneration(ctx, pluginID, generation); err != nil {
		return nil, err
	}
	accepted = true
	return walk, nil
}

// declare asks the plugin for the declarations of every type of the catalog and keeps them, within the metadata the walk may hold. Reverse declarations can come from any discovered
// type, so every type is asked; asking does not acquire a population.
func (w *liveWalk) declare(ctx context.Context, relations resourcev2.RelationshipProvider, acquisitionScratch int) error {
	for _, descriptor := range w.catalog.Types {
		if w.review && !ownershipPopulation(descriptor, w.root.Address.Scope) {
			continue
		}
		admitted, err := w.live.boundary.Admit(ctx, w.operation, invocation.Target{
			Provider: w.pluginID, Connection: w.route.Connection, ResourceType: descriptor.Type, Object: "", Action: "", Scope: nil,
		})
		if err != nil {
			if w.review && ctx.Err() == nil {
				w.cutAt(descriptor.Type, "declaration admission", err)
				continue
			}
			return err
		}
		// Another walk of the same call may have been told: the type is admitted for this one as for that.
		key := w.catalog.Revision + "\x00" + descriptor.Type
		declarations, told := w.request.Declarations[key]
		if !told {
			declarations, err = relations.GetRelationships(resourcev2.WithCatalogRevision(admitted, w.catalog.Revision), w.route, descriptor.Type)
		}
		if stopped := ctx.Err(); stopped != nil {
			return stopped
		}
		if err != nil {
			if w.review {
				// The listing can still supply derived ownership links even if the declarations are unavailable.
				w.cutAt(descriptor.Type, "relationship declarations", err)
				w.declarations[descriptor.Type] = nil
				continue
			}
			return err
		}
		if len(declarations) > resourcev2.MaxRelationshipTargets {
			return resourcev2.NewError("RESOURCE_LIMIT", "Too many graph declarations.")
		}
		declared, err := json.Marshal(declarations)
		if err != nil {
			return err
		}
		if len(declared) > acquisitionScratch {
			return resourcev2.NewError("RESOURCE_LIMIT", graphDeclarationsTooLarge)
		}
		if err = w.reserveMetadata(8*len(declared)+512*len(declarations), graphDeclarationsTooLarge); err != nil {
			return err
		}
		w.declarations[descriptor.Type] = declarations
		if w.request.Declarations != nil {
			w.request.Declarations[key] = declarations
		}
	}
	return nil
}

// compile makes what reads the edges of each type of the catalog, from the declarations the host takes of the plugin and the relations its types declare for their links, by
// the rules the history is recorded with: a declaration is read by the end that holds it, to a type of the catalog in the same environment.
func (w *liveWalk) compile(ctx context.Context) error {
	readers, candidates, refused := w.compileReaders(w.catalog.Types)
	w.readers, w.candidates = readers, candidates
	w.sayLeftOut(ctx, refused)
	if _, reads := w.readers[w.root.Address.Type]; !reads && slices.ContainsFunc(w.catalog.Types, func(t resourcev2.ResourceType) bool {
		return t.Type == w.root.Address.Type && len(t.Links) > 0
	}) {
		return graphquery.ReadOutsideGraph.Wrap(resourcev2.NewError("UNSUPPORTED", "This type declares links but is not part of the graph."))
	}
	// Only the neighbourhood, and a linked read that follows links, contribute keys to a join. A read of declared relationships
	// needs neither key readers nor access to the key used for sensitive kinds.
	switch w.operation {
	case graphquery.OperationPath, graphquery.OperationExplain, graphquery.OperationDependents:
		return nil
	case graphquery.OperationLinked:
		if !w.request.Keys {
			return nil
		}
	}
	policy := w.live.keyPolicy()
	kinds, _, err := ingestKeysOf(w.pluginID, w.catalog, policy)
	if err != nil {
		return err
	}
	w.keyKinds = kinds
	if len(kinds) == 0 {
		return nil
	}
	// The custody is asked for its key only when a type of the catalog declares a key of a sensitive kind: a walk that holds none never touches it.
	var hasher graphextract.KeyHasher
	if holdsSensitive(kinds) {
		hasher = policy.prepared(ctx, w.live.clock)
	}
	w.keyReaders = make(map[string]*graphextract.KeyReader, len(kinds))
	for typ, declared := range kinds {
		reader, readerErr := declared.reader(hasher)
		if readerErr != nil {
			return readerErr
		}
		w.keyReaders[typ] = reader
	}
	return nil
}

// sayLeftOut logs, once for a catalog, the relations whose declarations the host does not take: their links are missing, and only the plugin's author can say why. It names the
// relations and nothing of the resources.
func (w *liveWalk) sayLeftOut(ctx context.Context, relations []resourcev2.RelationshipType) {
	if len(relations) == 0 || w.live.ctrl.logger == nil {
		return
	}
	if _, told := w.live.leftOut.LoadOrStore(w.pluginID+"\x00"+w.catalog.Revision, true); told {
		return
	}
	w.live.ctrl.logger.Warnw(ctx, "the graph leaves out relationship declarations the host does not take", "pluginID", w.pluginID, "relations", relations)
}

// compileLiveReaders makes what reads the edges of each type of a catalog from the declarations of its types, and says which types selectors select the members of: what a walk
// reads its members for is a function of the two, so that a walk is carried on over a catalog of another revision only when they make the same. It also says the relations whose
// declarations it does not take.
func compileLiveReaders(pluginID string, declarations map[string][]resourcev2.RelationshipDescriptor, catalogTypes []resourcev2.ResourceType) (map[string]graphextract.Reader, map[string]bool, []resourcev2.RelationshipType) {
	declared, refused := graphextract.Admit(pluginID, declarations)
	types, refusedLinks := graphextract.AdmitLinks(pluginID, catalogTypes)
	refused = slices.Compact(slices.Sorted(slices.Values(slices.Concat(refused, refusedLinks))))
	byType := make(map[string]resourcev2.ResourceType, len(types))
	for _, descriptor := range types {
		byType[descriptor.Type] = descriptor
	}
	// As in planIngest, links supplement the endpoints of declarations and types that opt in to recording their listings. A relation alone says nothing about
	// the types it can point at. Treating it as a declaration would list the whole catalog for a plugin that gives every type an owner link.
	kept := make(map[string]bool)
	for _, descriptor := range types {
		for _, declaration := range declared[descriptor.Type] {
			if ingestRecordable(descriptor, declaration, byType) {
				kept[descriptor.Type], kept[declaration.TargetType] = true, true
			}
		}
		if descriptor.History != nil && descriptor.History.RecordListings {
			if _, updates := ingestCapabilityOf(descriptor, resourcev2.OperationSourceUpdates); updates == 0 {
				kept[descriptor.Type] = true
			}
		}
	}
	readers, candidates := readersOf(kept, byType, declared)
	return readers, candidates, refused
}

// compileReaders is [compileLiveReaders] of the walk's declarations. A walk that is asked for the edges that name their other end reads no selector, and so lists nothing for one.
func (w *liveWalk) compileReaders(catalogTypes []resourcev2.ResourceType) (map[string]graphextract.Reader, map[string]bool, []resourcev2.RelationshipType) {
	readers, candidates, refused := compileLiveReaders(w.pluginID, w.declarations, catalogTypes)
	if w.request.Exact {
		for typ, reader := range readers {
			reader.Rules = slices.DeleteFunc(reader.Rules, func(rule graphextract.Rule) bool { return rule.Selecting() })
			readers[typ] = reader
		}
		clear(candidates)
	}
	return readers, candidates, refused
}

// readersOf compiles only edges between the types the read includes.
func readersOf(kept map[string]bool, byType map[string]resourcev2.ResourceType, declared map[string][]resourcev2.RelationshipDescriptor) (map[string]graphextract.Reader, map[string]bool) {
	readers, candidates := make(map[string]graphextract.Reader), make(map[string]bool)
	for typ := range kept {
		descriptor := byType[typ]
		reader := graphextract.Reader{Rules: ingestRulesOf(typ, declared, byType, kept), Links: liveLinksOf(descriptor, kept, byType)}
		if len(reader.Rules) == 0 && len(reader.Links.Relations) == 0 {
			continue
		}
		reader.Compile(descriptor.Keys)
		readers[descriptor.Type] = reader
		for i := range reader.Rules {
			if reader.Rules[i].Selecting() {
				candidates[reader.Rules[i].Target] = true
			}
		}
	}
	return readers, candidates
}

// liveLinksOf says which derived links the members of a type are read for: the relations the type declares for its links, and the types they may point at, which are the
// types of the graph in the environment of the type.
func liveLinksOf(descriptor resourcev2.ResourceType, kept map[string]bool, byType map[string]resourcev2.ResourceType) graphextract.Links {
	none := graphextract.Links{Relations: nil, Targets: nil, Facts: nil}
	if len(descriptor.Links) == 0 {
		return none
	}
	relations := slices.Clone(descriptor.Links)
	slices.Sort(relations)
	targets := make(map[string]graphextract.LinkTarget, len(kept))
	for typ := range kept {
		target := byType[typ]
		if ingestSameEnvironment(descriptor, target) {
			targets[typ] = graphextract.LinkTarget{Identity: ingestDimensionNames(target.IdentityDimensions), Sensitive: ingestDetailsOf(target) == GraphHistoryDetailsSensitive}
		}
	}
	return graphextract.Links{Relations: slices.Compact(relations), Targets: targets, Facts: ingestEdgeFactsOf(ingestFactsOf(descriptor))}
}

func (w *liveWalk) close() {
	for i := range w.populations {
		w.populations[i].release()
	}
	w.populations = nil
	interests := make([]*sourceInterest, 0, len(w.interests))
	for key, interest := range w.interests {
		interests = append(interests, interest)
		delete(w.interests, key)
	}
	w.live.ctrl.sources.releaseInterests(interests)
	w.index, w.observed, w.indexed, w.edgeBytes, w.keys, w.keyBytes = nil, nil, nil, nil, nil, nil
	w.facts, w.tracked = nil, nil
	w.graph = newLiveGraph()
	w.releaseMetadata(w.metadataUsed)
	w.releaseResult()
}

const (
	graphCatalogTooLarge      = "Graph catalog metadata is saturated."
	graphDeclarationsTooLarge = "Graph declaration metadata is saturated."
)

// reserveMetadata charges the walk for what it holds beside the rows. It fails with the sentence when the walk itself is too large, and as a host that is busy when it is the walks together that are.
func (w *liveWalk) reserveMetadata(size int, tooLarge string) error {
	if size < 0 || size > maxGraphMetadataBytes-w.metadataUsed {
		return resourcev2.NewError("RESOURCE_LIMIT", tooLarge)
	}
	if !w.live.ctrl.graphMetadata.reserveLimit(size, maxGraphAggregateMetadataBytes) {
		return apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", tooLarge))
	}
	w.metadataUsed += size
	return nil
}

func (w *liveWalk) releaseMetadata(size int) {
	w.metadataUsed -= size
	w.live.ctrl.graphMetadata.release(size)
}

func (w *liveWalk) releaseResult() {
	if w.resultHeld {
		w.live.ctrl.graphResults.release(maxGraphResultBytes)
		w.resultHeld = false
	}
}

// Reservation limits concurrent deliveries. Also enforce the limit on the actual encoded
// result: the length of a token in memory is not a bound on its escaped size on the wire.
// Linked charges one root at a time instead of encoding the entire batch at once.
func liveDelivery[T any](answer T, err error) (T, error) {
	var none T
	if err != nil {
		return none, err
	}
	n, err := sourceJSONSize(&answer)
	if err != nil {
		return none, err
	}
	if n > maxGraphResultBytes {
		return none, resourcev2.NewError("RESOURCE_LIMIT", "Graph result delivery limit reached.")
	}
	return answer, nil
}

func (w *liveWalk) farType(typ string) bool {
	return len(w.linkedTypes) == 0 || slices.Contains(w.linkedTypes, typ)
}

func (w *liveWalk) wants(relationship resourcev2.RelationshipType) bool {
	return len(w.request.Relationships) == 0 || slices.Contains(w.request.Relationships, string(relationship))
}

// A dependency follows a relationship only in the direction the hub selected for it.
func (w *liveWalk) follows(sign int, relation resourcev2.RelationshipType) bool {
	if w.operation != graphquery.OperationDependents {
		return w.wants(relation)
	}
	if sign < 0 {
		return slices.Contains(w.dependUp, string(relation))
	}
	return slices.Contains(w.dependDown, string(relation))
}

func (w *liveWalk) wantsLink(reader graphextract.Reader, sign int) bool {
	return slices.ContainsFunc(reader.Links.Relations, func(relation string) bool { return w.follows(sign, resourcev2.RelationshipType(relation)) })
}

// crossesFromHolder says whether a sweep crosses an edge of the sense from the member that holds it: down when the edge reads from its holder, up when it reads to it, and
// both when it reads both ways.
func crossesFromHolder(sense graphhistory.Sense, sign int) bool {
	return sense == graphhistory.SenseSymmetric || (sense == graphhistory.SenseForward) == (sign > 0)
}

// crossesFromTarget says whether a sweep crosses an edge of the sense from the resource it points at.
func crossesFromTarget(sense graphhistory.Sense, sign int) bool {
	return sense == graphhistory.SenseSymmetric || (sense == graphhistory.SenseForward) == (sign < 0)
}

// sweepBit is the bit of a sweep in what a member is read for.
func sweepBit(sign int) uint8 {
	if sign > 0 {
		return liveDown
	}
	return liveUp
}

// refOf names a resource for the extractor.
func refOf(address resourcev2.ResourceAddress) graphhistory.Ref {
	return graphhistory.Ref{Environment: liveEnvironment, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}
}

// nodeAt names the resource of an address.
func nodeAt(address resourcev2.ResourceAddress) (liveNode, error) {
	key, err := resourcev2.AddressKey(address)
	if err != nil {
		var none liveNode
		return none, err
	}
	return liveNode{ref: refOf(address), address: address, key: key}, nil
}

// nodeOf names a resource the extractor named, by the address the host gives its type on this connection. It reports false for a resource of a type the connection has no
// authority for, which nothing can name.
func (w *liveWalk) nodeOf(ref graphhistory.Ref) (liveNode, bool) {
	authority, bound := w.authorities[ref.Type]
	entries, err := graphhistory.ParseScopeKey(ref.Scope)
	if !bound || err != nil {
		var none liveNode
		return none, false
	}
	scope := make([]resourcev2.ScopeEntry, len(entries))
	for i, entry := range entries {
		scope[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	node, err := nodeAt(resourcev2.ResourceAddress{Provider: w.catalog.Provider, Authority: authority, Type: ref.Type, Scope: scope, ID: ref.Name})
	return node, err == nil
}

func (w *liveWalk) typeTarget(typ string, scope []resourcev2.ScopeEntry) (resourcev2.ReadTarget, error) {
	descriptor := w.descriptor(typ)
	if descriptor == nil || descriptor.DefaultRepresentation == "" && w.operation != graphquery.OperationFind {
		return resourcev2.ReadTarget{}, resourcev2.NewError("UNSUPPORTED", "Graph population requires an explicit representation.")
	}
	return w.descriptorTarget(descriptor, scope)
}

func (w *liveWalk) descriptorTarget(descriptor *resourcev2.ResourceType, scope []resourcev2.ScopeEntry) (resourcev2.ReadTarget, error) {
	typ := descriptor.Type
	authority, bound := w.authorities[typ]
	if !bound {
		return resourcev2.ReadTarget{}, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
	}
	target := resourcev2.ReadTarget{
		Route: w.route, Provider: w.catalog.Provider, Authority: authority, Type: typ, Representation: descriptor.DefaultRepresentation,
		Scope: make(resourcev2.QueryScope, 0, len(descriptor.QueryDimensions)),
	}
	for _, dimension := range descriptor.QueryDimensions {
		constraint := resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny, Values: nil}
		for _, entry := range scope {
			if entry.Dimension == dimension.Name {
				values := []string{entry.Value}
				constraint.Match, constraint.Values = resourcev2.ScopeOneOf, &values
			}
		}
		target.Scope = append(target.Scope, constraint)
	}
	return target, nil
}

// addTarget has the walk read a type, in a scope or in every scope, as the holders of edges (every member of it) or as what is selected. A type whose listing the plugin refused
// is not asked again.
func (w *liveWalk) addTarget(ctx context.Context, typ string, scope []resourcev2.ScopeEntry, holder bool) error {
	target, err := w.typeTarget(typ, scope)
	if err != nil {
		return err
	}
	admitted, err := w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, target))
	if err != nil {
		return err
	}
	// The populations belong to the audience of the caller the walk runs for, as the sessions the coordinator opens for them do: the person's windows share them, and a caller
	// that has no audience (an automation) is refused here as it is there.
	request, _ := invocation.FromContext(admitted)
	audience, err := sessionAudience(request.Principal())
	if err != nil {
		return err
	}
	key := sourceKey(w.pluginID, audience, target, "ifSupported")
	// A type with no default or listing operation is a coverage gap, not a population.
	// Admit it like every other named gap, but do not let it displace a usable listing.
	if w.operation == graphquery.OperationFind && !w.listable(target) {
		w.notRead(key, target, graphquery.UnreadPending)
		if len(w.unread) > graphquery.MaxUnobserved {
			return resourcev2.NewError("RESOURCE_LIMIT", "Graph coverage limit reached.")
		}
		return nil
	}
	if _, exists := w.targets[key]; !exists && len(w.targets) >= maxGraphPopulations {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph population limit reached.")
	}
	w.targets[key] = target
	if holder {
		w.holders[key] = true
	}
	return nil
}

// expand has the walk read what the nodes of a sweep need: the member of each, for the edges it holds, and every member of the types that hold an edge that points at it,
// for the edges others hold of it. A selector needs the labels of what it selects, so a resource that a selector may select has its own scope of its type read for them.
func (w *liveWalk) expand(ctx context.Context, nodes []liveNode, sign int) error { //nolint:gocognit // each node asks what it holds, what points at it and what selects it, which is one question of the demand
	for _, node := range nodes {
		typ := node.address.Type
		w.noteDeclared(typ, sign)
		reader := w.readers[typ]
		holds := slices.ContainsFunc(reader.Rules, func(rule graphextract.Rule) bool {
			return w.farType(rule.Target) && w.follows(sign, rule.Descriptor.Type) && crossesFromHolder(rule.Sense, sign)
		})
		if holds || w.wantsLink(reader, sign) {
			if err := w.addTarget(ctx, typ, node.address.Scope, false); err != nil {
				return err
			}
			w.own[node.key] |= sweepBit(sign)
		}
		for held, other := range w.readers {
			if !w.farType(held) {
				continue
			}
			// A member may carry a link to the resource, whatever else its type declares: the types that declare the relation for their links are read whole.
			if _, linkable := other.Links.Targets[typ]; linkable && w.wantsLink(other, sign) {
				if err := w.addHolders(ctx, held); err != nil {
					return err
				}
			}
			for i := range other.Rules {
				rule := &other.Rules[i]
				if rule.Target != typ || !w.follows(sign, rule.Descriptor.Type) || !crossesFromTarget(rule.Sense, sign) {
					continue
				}
				if err := w.addHolders(ctx, held); err != nil {
					return err
				}
				if rule.Selecting() {
					if err := w.addTarget(ctx, typ, node.address.Scope, false); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// addHolders lists the whole holder type to find incoming edges. addTarget
// admits that population under the operation that opened the walk.
func (w *liveWalk) addHolders(ctx context.Context, typ string) error {
	if err := w.addTarget(ctx, typ, nil, true); err != nil {
		return err
	}
	w.whole[typ] = true
	return nil
}

func (w *liveWalk) acquire(ctx context.Context) error {
	ctx = WithObservation(ctx, w.observation)
	keys := make([]string, 0, len(w.targets))
	for key := range w.targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	w.order = keys
	for _, key := range keys {
		if _, unread := w.unreadKeys[key]; w.interests[key] != nil || unread {
			continue
		}
		target := w.targets[key]
		interest, err := w.openPopulation(ctx, target, "ifSupported")
		if err != nil {
			if interest == nil {
				return err
			}
			refused := w.refusing(ctx, key, interest, err)
			w.live.ctrl.sources.releaseInterest(interest)
			if refused {
				w.notRead(key, w.targets[key], graphquery.UnreadRefused)
				continue
			}
			return err
		}
		w.interests[key] = interest
	}
	return nil
}

// openPopulation admits the population for this caller and opens its source. The caller releases any interest returned, even when attaching the read failed.
func (w *liveWalk) openPopulation(ctx context.Context, target resourcev2.ReadTarget, updates string) (*sourceInterest, error) {
	admitted, err := w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, target))
	if err != nil {
		return nil, err
	}
	interest, err := w.live.ctrl.sources.acquire(admitted, w.pluginID, target, updates)
	if err != nil {
		return nil, graphquery.ReadPopulationIncomplete.Wrap(err)
	}
	return interest, graphquery.ReadPopulationIncomplete.Wrap(w.live.ctrl.sources.attachReadInterest(interest))
}

// needsBody says whether the body of a member is read: its type holds an edge that the walk follows from it, and the member is one the walk reads as a holder, or as a root for its keys.
func (w *liveWalk) needsBody(header *sourceMemberHeader) bool {
	if header == nil {
		return false
	}
	typ := header.reference.Address.Type
	if reader, _ := w.following(typ); len(reader.Rules) == 0 && w.keyReaders[typ] == nil {
		return false
	}
	return w.whole[typ] || w.own[header.key] != 0 || w.keyed[header.key]
}

// following is what reads the edges of the members of a type for this walk: the rules and the relations of links of its reader that say a relationship the walk follows. The edges of one
// it does not follow are not read, so that they are not counted toward the limit of a member.
func (w *liveWalk) following(typ string) (graphextract.Reader, bool) {
	reader, reads := w.readers[typ]
	// A counted walk charges every admitted directed interval of a demanded member,
	// including relationships rejected by the result filter. Expansion still asks
	// only for the populations that can supply a requested relationship.
	if !reads || len(w.request.Relationships) == 0 || w.request.Counts || w.operation == graphquery.OperationLinked || w.operation == graphquery.OperationDependents {
		return reader, reads
	}
	if followed, made := w.followed[typ]; made {
		return followed, true
	}
	reader.Rules = slices.DeleteFunc(slices.Clone(reader.Rules), func(rule graphextract.Rule) bool { return !w.wants(rule.Descriptor.Type) })
	reader.Links.Relations = slices.DeleteFunc(slices.Clone(reader.Links.Relations), func(relation string) bool { return !w.wants(resourcev2.RelationshipType(relation)) })
	if w.followed == nil {
		w.followed = make(map[string]graphextract.Reader)
	}
	w.followed[typ] = reader
	return reader, true
}

// noteDeclared records what the declarations that a sweep from a type meets are read by: one that says a relationship the walk follows is read by
// the host when it has an extractor, and by the plugin alone when it has none and the type it points to does not say the same relationship back with one.
func (w *liveWalk) noteDeclared(typ string, sign int) {
	if w.noted[typ]&sweepBit(sign) != 0 {
		return
	}
	if w.noted == nil {
		w.noted = make(map[string]uint8)
	}
	w.noted[typ] |= sweepBit(sign)
	for sourceType, declarations := range w.declarations {
		for i := range declarations {
			declaration := &declarations[i]
			if !declaredAt(sourceType, declaration, typ, sign) || !w.follows(sign, declaration.Type) {
				continue
			}
			switch {
			case declaration.Extractor != nil:
				w.computed = true
			case !w.extractedInverse(sourceType, *declaration):
				w.providerOnly = true
			}
		}
	}
}

// declaredAt says whether a declaration of a type is one that a sweep from another type meets: an outgoing sweep meets the declarations that read from the type, an incoming one those that read to
// it, and a declaration that reads both ways is met by either.
func declaredAt(sourceType string, declaration *resourcev2.RelationshipDescriptor, typ string, sign int) bool {
	from, to := sourceType, declaration.TargetType
	if declaration.Direction == resourcev2.EdgeIncoming {
		from, to = to, from
	}
	if declaration.Direction == resourcev2.EdgeSymmetric {
		return from == typ || to == typ
	}
	return (sign > 0 && from == typ) || (sign < 0 && to == typ)
}

// extractedInverse reports whether a declaration on the type that a declaration points to points back at its own type with the same relationship and an extractor: the same relationship
// from the other end, whose edges the host computes whenever a walk reaches either end.
func (w *liveWalk) extractedInverse(sourceType string, declaration resourcev2.RelationshipDescriptor) bool {
	return slices.ContainsFunc(w.declarations[declaration.TargetType], func(inverse resourcev2.RelationshipDescriptor) bool {
		return inverse.Extractor != nil && inverse.TargetType == sourceType && inverse.Type == declaration.Type
	})
}

func (w *liveWalk) notRead(key string, target resourcev2.ReadTarget, reason graphquery.UnreadReason) {
	typ := target.Type
	if w.unread[typ] != graphquery.UnreadRefused {
		w.unread[typ] = reason
	}
	if w.unreadKeys == nil {
		w.unreadKeys = make(map[string]resourcev2.ReadTarget)
	}
	w.unreadKeys[key] = target
	if interest := w.interests[key]; interest != nil {
		w.live.ctrl.sources.releaseInterest(interest)
		delete(w.interests, key)
	}
}

// refusing says whether a population failed because the plugin refused to list its type, and it was read to find what holds an edge that points at a resource: the walk
// goes on without it. The end of the call, and any other failure, are the walk's.
func (w *liveWalk) refusing(ctx context.Context, key string, interest *sourceInterest, err error) bool {
	return w.holders[key] && ctx.Err() == nil && (refusedByPlugin(err) || sessionRefused(interest))
}

// sessionRefused says whether the session an interest reads ended because the plugin refused to let the host read the type: a session that ends closes its interests, and the
// reason it ended is what the session recorded.
func sessionRefused(interest *sourceInterest) bool {
	if interest == nil {
		return false
	}
	session := interest.session
	session.mu.Lock()
	defer session.mu.Unlock()
	return errors.Is(sourceReadFailure(session.readFailureCode), errSourceReadDenied) || sourceStatusDenied(&session.status)
}

// refusedByPlugin says whether a plugin refused to do what it was asked: it answered that the caller may not.
func refusedByPlugin(err error) bool {
	switch resourcev2.ErrorCode(err) {
	case forbiddenCode, unauthorizedCode, "PERMISSION_DENIED":
		return true
	}
	var host *apperror.AppError
	return errors.As(err, &host) && (host.Status == 401 || host.Status == 403)
}

// project reads the populations the walk has acquired and turns what their members declare into edges. The labels of the members that selectors select go to the index of
// selectors, and a type is covered when every population of it that the walk reads was listed, so that a selector is answered only by a scope that was listed whole. Members
// that were read before and did not change are not read again.
func (w *liveWalk) project(ctx context.Context) error {
	// A previous round can already have selected a frontier, path or result. Keep its
	// watermarks until this round's listings have been acquired, even after releasing bodies.
	prior := w.populations
	for i := range prior {
		prior[i].release()
	}
	w.populations = nil
	defer func() {
		for i := range w.populations {
			w.populations[i].release()
		}
	}()
	if len(prior) == 0 && len(w.interests) > 1 {
		if err := w.awaitListings(ctx); err != nil {
			return err
		}
	}
	seen := make(map[string]sourceMember)
	metadataBytes := 0
	// The journal borrows just the keys of new members. A failed population
	// may overlap another one, so deleting by type or scope is not sufficient.
	var added []string
	for _, key := range w.order {
		interest := w.interests[key]
		if interest == nil {
			continue
		}
		retained, before := 0, metadataBytes
		added = added[:0]
		partial := w.holders[key]
		population, err := w.live.ctrl.sources.graphPopulation(ctx, interest, func(member sourceMember) error {
			if member.header != nil && !w.admitHeader(ctx, member.header) {
				return ctx.Err()
			}
			n := len(seen)
			takeErr := w.take(seen, member, &retained, &metadataBytes)
			if partial && len(seen) != n {
				added = append(added, member.header.key)
			}
			return takeErr
		})
		population.retained, population.ledger, population.aggregate = retained, &w.retained, &w.live.ctrl.graphRetained
		if err != nil && w.refusing(ctx, key, interest, err) {
			for _, address := range added {
				delete(seen, address)
			}
			clear(added)
			metadataBytes = before
			population.release()
			w.notRead(key, w.targets[key], graphquery.UnreadRefused)
			continue
		}
		w.populations = append(w.populations, population)
		if err != nil {
			return err
		}
	}
	for i := range prior {
		moved, err := w.held(prior[i])
		if err != nil {
			return err
		}
		w.moved = w.moved || moved
	}
	return w.projectMembers(ctx, seen, metadataBytes)
}

// A denied holder contributes no edges, and a denied selector candidate must never occupy a
// selection slot. Check the actual incarnation before retaining either, not just the address
// a field might have named in an earlier round.
func (w *liveWalk) admitHeader(ctx context.Context, header *sourceMemberHeader) bool {
	if w.request.Admit == nil {
		return true
	}
	ref := refOf(header.reference.Address)
	if w.observed[ref] == header || w.operation != graphquery.OperationLinked && ref == refOf(w.root.Address) {
		return true
	}
	if w.request.Admit(ctx, header.reference) == nil {
		return true
	}
	if w.contributors[ref] {
		// The member might have been known by name only on the preceding round.
		// It must not silently become an unresolved but still counted reference.
		w.contributionErr = liveGrantChanged()
	}
	return false
}

// projectMembers reads the members of complete populations, whether held open for a walk or listed once for a deletion review.
func (w *liveWalk) projectMembers(ctx context.Context, seen map[string]sourceMember, metadataBytes int) error {
	if metadataBytes > w.memberMetadataCharge {
		if err := w.reserveMetadata(metadataBytes-w.memberMetadataCharge, "Graph member metadata is saturated."); err != nil {
			return err
		}
		w.memberMetadataCharge = metadataBytes
	}
	w.retire(seen)
	for _, member := range seen {
		if err := w.list(member); err != nil {
			return err
		}
	}
	w.cover()
	dirty := make(map[graphextract.Holder]struct{})
	for _, holder := range w.index.Drain() {
		dirty[holder] = struct{}{}
	}
	for address, member := range seen {
		if err := w.read(ctx, address, member, dirty); err != nil {
			return err
		}
	}
	if err := w.current(ctx); err != nil {
		return err
	}
	if metadataBytes < w.memberMetadataCharge {
		w.releaseMetadata(w.memberMetadataCharge - metadataBytes)
		w.memberMetadataCharge = metadataBytes
	}
	return nil
}

// take keeps a member of a population that was listed, within the limits of what a walk retains. A member that two populations list is one, and two that disagree about it
// fail the walk.
func (w *liveWalk) take(seen map[string]sourceMember, member sourceMember, retained, metadataBytes *int) error {
	if member.header == nil {
		return resourcev2.NewError("UNAVAILABLE", "Graph member admission is unavailable.")
	}
	if !w.needsBody(member.header) {
		member.body = nil
		member.size = member.retainedHeaderBytes()
		member.transient = member.headerTransient
	}
	address := member.header.key
	if old, exists := seen[address]; exists {
		if !sameIncarnation(old.header.reference.Incarnation, member.header.reference.Incarnation) || !sameIncarnation(old.header.sourceRevision, member.header.sourceRevision) ||
			!bytes.Equal(old.body, member.body) || !reflect.DeepEqual(old.metadata, member.metadata) {
			if w.lenient() {
				return nil // The two sessions list one member at two moments: the first that was read stands.
			}
			return graphquery.ReadPopulationChanged.Wrap(resourcev2.NewError("UNAVAILABLE", "Overlapping graph populations contain conflicting observations."))
		}
		return nil
	}
	if len(seen) >= maxSourceSessionMembers {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph member limit reached.")
	}
	cost := member.retainedHeaderBytes() + liveMemberMetadataBytes
	if cost < 0 || cost > maxGraphMetadataBytes-*metadataBytes {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph metadata limit reached.")
	}
	if !w.retained.reserveLimit(member.size, maxGraphProjectionRetainedBytes) {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph extraction retention is saturated.")
	}
	if !w.live.ctrl.graphRetained.reserveLimit(member.size, maxGraphAggregateRetainedBytes) {
		w.retained.release(member.size)
		return apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Aggregate graph extraction retention is saturated."))
	}
	// Graph retention pays separately; it does not pin source rows.
	member.ref = nil
	*retained += member.size
	*metadataBytes += cost
	seen[address] = member
	return nil
}

// retire forgets the members that an earlier round listed and this one does not.
func (w *liveWalk) retire(seen map[string]sourceMember) {
	for ref, header := range w.observed {
		if _, listed := seen[header.key]; listed {
			continue
		}
		address := header.reference.Address
		delete(w.observed, ref)
		delete(w.facts, ref)
		delete(w.indexed, header.key)
		w.dropEdges(ref)
		w.dropKeys(ref)
		w.index.Release(graphextract.Holder{Type: address.Type, Key: header.key})
		if w.candidates[address.Type] {
			w.index.Remove(address.Type, ref.Scope, ref.Name)
		}
	}
}

// holdEdges keeps the edges a member holds in place of the ones it held, and charges them to the metadata the walk may hold: a broad selector makes an edge for each member it
// selects, so what they cost is bound before anything is cut for the answer.
func (w *liveWalk) holdEdges(ref graphhistory.Ref, edges []graphhistory.Edge) error {
	cost := 0
	for i := range edges {
		edge := &edges[i]
		cost += liveEdgeBytes + len(edge.Target.Type) + len(edge.Target.Scope) + len(edge.Target.Name) + len(edge.Relationship) + len(edge.Label) + len(edge.Attributes)
	}
	switch charged := w.edgeBytes[ref]; {
	case cost > charged:
		if err := w.reserveMetadata(cost-charged, "Graph edge limit reached."); err != nil {
			return err
		}
	case cost < charged:
		w.releaseMetadata(charged - cost)
	}
	if cost == 0 {
		delete(w.edgeBytes, ref)
	} else {
		w.edgeBytes[ref] = cost
	}
	w.graph.replace(ref, edges)
	return nil
}

// liveKeyBytes is what the walk charges for a key it holds besides its text: the key itself and its place in the lists of the walk.
const liveKeyBytes = 96

// holdKeys keeps the keys a member holds in place of the ones it held, and charges them to the metadata the walk may hold, as the edges are: what a walk holds is bound before anything is cut for the
// answer.
func (w *liveWalk) holdKeys(ref graphhistory.Ref, keys []graphhistory.Key) error {
	cost := 0
	for i := range keys {
		cost += liveKeyBytes + len(keys[i].Kind) + len(keys[i].Value) + len(keys[i].Relationship)
	}
	switch charged := w.keyBytes[ref]; {
	case cost > charged:
		if err := w.reserveMetadata(cost-charged, "Graph key limit reached."); err != nil {
			return err
		}
	case cost < charged:
		w.releaseMetadata(charged - cost)
	}
	if cost == 0 {
		delete(w.keyBytes, ref)
		delete(w.keys, ref)
		return nil
	}
	w.keyBytes[ref] = cost
	w.keys[ref] = keys
	return nil
}

// dropKeys forgets the keys a member holds, and gives back what they were charged.
func (w *liveWalk) dropKeys(ref graphhistory.Ref) {
	if charged, held := w.keyBytes[ref]; held {
		w.releaseMetadata(charged)
		delete(w.keyBytes, ref)
	}
	delete(w.keys, ref)
}

// dropEdges forgets the edges a member holds, and gives back what they were charged.
func (w *liveWalk) dropEdges(ref graphhistory.Ref) {
	if charged, held := w.edgeBytes[ref]; held {
		w.releaseMetadata(charged)
		delete(w.edgeBytes, ref)
	}
	w.graph.drop(ref)
}

// list names a member that was listed, and gives the index of selectors its labels when a selector may select it.
func (w *liveWalk) list(member sourceMember) error {
	address := member.header.reference.Address
	ref := refOf(address)
	if ref.Validate() != nil {
		return nil //nolint:nilerr // a member the history cannot name is left out, as the ingest leaves it out
	}
	w.observed[ref] = member.header
	if len(w.tracked[address.Type]) > 0 {
		w.facts[ref] = member.facts
	}
	if w.candidates[address.Type] {
		w.index.Put(graphextract.Candidate{Type: address.Type, Scope: ref.Scope, Name: ref.Name, Labels: member.labels()})
	}
	return nil
}

// cover says to the index of selectors which scopes of each type the populations of the walk list whole.
func (w *liveWalk) cover() {
	covered := make(map[string]*graphextract.Coverage)
	// Several selector scopes can name the same underlying source. Use the listing's
	// constraints, not the last selector that asked for it. A partially queryable
	// identity can still span several complete candidate scopes in one listing.
	for key := range w.interests {
		target := w.targets[key]
		if !w.candidates[target.Type] {
			continue
		}
		held := covered[target.Type]
		if held == nil {
			held = &graphextract.Coverage{All: false, Scopes: nil}
			covered[target.Type] = held
		}
		if !slices.ContainsFunc(target.Scope, func(c resourcev2.ScopeConstraint) bool { return c.Match != resourcev2.ScopeAny }) {
			held.All = true
		}
	}
	if len(covered) == 0 {
		return
	}
	for ref := range w.observed {
		if held := covered[ref.Type]; held != nil && !held.All {
			held.Scopes = append(held.Scopes, ref.Scope)
		}
	}
	for typ, held := range covered {
		slices.Sort(held.Scopes)
		held.Scopes = slices.Compact(held.Scopes)
		w.index.Cover(typ, *held)
	}
}

// read reads the edges a member holds, when the walk reads its type for them and the member is one that it reads, and keeps them. A member that was read before as it is now
// is read again only when what its selectors select has changed.
func (w *liveWalk) read(ctx context.Context, address string, member sourceMember, dirty map[graphextract.Holder]struct{}) error {
	header := member.header
	typ := header.reference.Address.Type
	reader, reads := w.following(typ)
	keyReader := w.keyReaders[typ]
	if !reads && keyReader == nil {
		return nil
	}
	bodied := w.needsBody(header)
	linked := member.facts != nil && len(reader.Links.Relations) > 0
	if !bodied && !linked {
		if before, was := w.indexed[address]; was && before.header != header {
			// This version of the member says no link, and the one that did is gone.
			w.dropEdges(refOf(header.reference.Address))
			delete(w.indexed, address)
		}
		return nil
	}
	holder := graphextract.Holder{Type: typ, Key: header.key}
	// The body of a root that is read for its keys alone says nothing of its edges, which nobody asked for.
	edged := bodied && (w.whole[typ] || w.own[header.key] != 0)
	witness := liveIndexed{header: header, body: bodied, edges: edged, sweeps: w.own[header.key]}
	if _, changed := dirty[holder]; !changed && w.indexed[address] == witness {
		return nil
	}
	ref := refOf(header.reference.Address)
	if ref.Validate() != nil {
		return nil //nolint:nilerr // a member the history cannot name is left out, as the ingest leaves it out
	}
	read := graphextract.Member{Holder: holder, Provider: header.reference.Address.Provider, Body: nil, Links: nil, Keep: nil, Admit: nil}
	if w.request.Admit != nil {
		read.Admit = func(target graphhistory.Ref) bool { return w.admittedName(ctx, target) }
	}
	if linked {
		read.Links = member.facts.Links()
	}
	delete(w.keyless, ref)
	if bodied && !edged && header.coverage.Kind != readCoverageComplete {
		// The other roots of the read have their answer.
		w.keyless[ref] = true
		w.dropKeys(ref)
		bodied = false
	}
	if bodied {
		if header.coverage.Kind != readCoverageComplete {
			return resourcev2.NewError("UNAVAILABLE", "Graph declaring document is not complete.")
		}
		body, err := w.live.ctrl.ingestBody(member)
		if errors.Is(err, errSourceReadLimit) {
			return apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Graph extraction scratch is saturated."))
		}
		if err != nil {
			return err
		}
		read.Body = body
	}
	body := read.Body
	if !edged {
		read.Body = nil
	}
	defer w.doc.Clear()
	if reads && (edged || linked) {
		if err := w.readEdges(ref, reader, read); err != nil {
			return err
		}
	}
	if keyReader != nil && bodied {
		// The keys are read from the body that the edges were read from, through the same lookups, as the ingest reads them.
		if !edged || !reads {
			reader.ScanValid(&w.doc, body)
		}
		if err := w.holdKeys(ref, keyReader.ReadDoc(&w.doc, nil, nil)); err != nil {
			return err
		}
	}
	w.indexed[address] = witness
	if bodied && w.own[header.key] != 0 {
		w.wantCandidates(reader, w.own[header.key])
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// readEdges reads the edges a member holds, from its body when it has one here and from the links that came with it, and leaves its document scanned.
func (w *liveWalk) readEdges(ref graphhistory.Ref, reader graphextract.Reader, read graphextract.Member) error {
	// The body is what the host encoded itself from the checked value of the member ([controller.ingestBody]), or none: never the bytes of a plugin, so the scan does not validate it again.
	reader.ScanValid(&w.doc, read.Body)
	limit := maxGraphIngestEdges
	if w.request.Counts || w.operation == graphquery.OperationLinked || w.operation == graphquery.OperationDependents {
		// The ingest caps the edges one member writes. That cap is not a count of its neighbours.
		limit = maxGraphResultItems
	}
	result := reader.ReadDoc(liveEnvironment, read, &w.doc, w.index, limit)
	if result.Cut > 0 && !w.cut {
		w.contributes(ref)
		w.cutAt(read.Holder.Type, "edge limit", nil)
	}
	// An edge to a type that the connection has no authority for names a resource that nothing can name.
	edges := slices.DeleteFunc(result.Edges, func(edge graphhistory.Edge) bool { _, bound := w.authorities[edge.Target.Type]; return !bound })
	return w.holdEdges(ref, edges)
}

func (w *liveWalk) candidateRule(sweeps uint8, rule *graphextract.Rule) bool {
	return sweeps&liveDown != 0 && crossesFromHolder(rule.Sense, 1) && w.follows(1, rule.Descriptor.Type) ||
		sweeps&liveUp != 0 && crossesFromHolder(rule.Sense, -1) && w.follows(-1, rule.Descriptor.Type)
}

// A selector needs the labels of candidates only for a sweep that follows that rule.
func (w *liveWalk) wantCandidates(reader graphextract.Reader, sweeps uint8) {
	for i := range reader.Rules {
		rule := &reader.Rules[i]
		if !rule.Selecting() || !w.farType(rule.Target) || !w.candidateRule(sweeps, rule) {
			continue
		}
		if reading := graphextract.ReadDoc(rule.Descriptor, &w.doc); !reading.Selecting {
			continue
		}
		scope, named := graphextract.TargetScopeDoc(rule.Descriptor, &w.doc)
		if !named || len(scope) != len(rule.Identity) {
			continue
		}
		entries := make([]resourcev2.ScopeEntry, len(scope))
		for j, entry := range scope {
			entries[j] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: strings.Clone(entry.Value)}
		}
		if !slices.ContainsFunc(w.pending, func(held liveScope) bool { return held.typ == rule.Target && slices.Equal(held.scope, entries) }) {
			w.pending = append(w.pending, liveScope{typ: rule.Target, scope: entries})
		}
	}
}

// lenient says whether the walk answers though a member of a list changes while it reads: a linked read and a neighbourhood do. A walk that finds a path or counts dependents, and one that reviews a
// deletion, answers for one moment.
func (w *liveWalk) lenient() bool {
	return w.operation == graphquery.OperationLinked || w.operation == graphquery.OperationNeighbourhood
}

// held refuses a population that changed since the walk read it. A lenient walk accepts one whose members changed: in a busy connection something always does, and a list column or the card of a
// resource with many neighbours would never have its answer. Its links are all of what the last round read (see [liveWalk.linkedAnswer] and [liveWalk.answer]), whose lists are read one after the other,
// and nothing is written from them.
func (w *liveWalk) held(population graphPopulation) (bool, error) {
	if !w.lenient() {
		return false, w.live.ctrl.sources.graphPopulationCurrent(population)
	}
	return w.live.ctrl.sources.graphPopulationMoved(population)
}

// current refuses a walk whose catalog, authorities, populations or declarations changed while it read: what it found was found for a catalog that is not the plugin's now.
func (w *liveWalk) current(ctx context.Context) error {
	if w.contributionErr != nil {
		return w.contributionErr
	}
	ctrl := w.live.ctrl
	ctx = context.WithValue(ctx, sourceEpochKey{}, w.admission.epoch)
	admission, catalog, err := ctrl.routeCatalog(ctx, w.pluginID, w.route)
	if err != nil {
		return graphquery.ReadCatalog.Wrap(err)
	}
	if admission.catalogAdmission != w.admission {
		return resourcev2.NewError("RESET_REQUIRED", "Graph support observation retired.")
	}
	if catalog.Coverage.Kind != readCoverageComplete {
		return graphquery.ReadCatalog.Wrap(resourcev2.NewError("UNAVAILABLE", "Graph support coverage is not complete."))
	}
	authorities, err := ctrl.resolveCatalogAuthorities(ctx, w.pluginID, w.route, catalog, admission)
	if err != nil {
		return err
	}
	root := w.root.Address
	rootAuthority, exists := authorities[root.Type]
	if w.operation == graphquery.OperationFind || w.operation == graphquery.OperationLinked {
		// A listing has no root. A batch can start with a stale root, which keeps an empty
		// slot rather than deciding the authority of all the other roots.
		for typ, prior := range w.authorities {
			if now, ok := authorities[typ]; !ok || prior != now.Authority {
				return resourcev2.NewError(scopeCodeResetRequired, "Graph listing authority retired.")
			}
		}
	} else if !exists || catalog.Provider != root.Provider || rootAuthority.Authority != root.Authority {
		return resourcev2.NewError(scopeCodeResetRequired, "Graph root authority retired.")
	}
	for _, population := range w.populations {
		// A one-off deletion snapshot is checked at its final boundary, before its batch releases it. Its binding and admission are checked again below.
		if !w.review {
			if _, err = w.held(population); err != nil {
				return err
			}
		}
		if _, err = w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, population.target)); err != nil {
			return err
		}
		request := resourcev2.SourceOpenRequest{ //nolint:exhaustruct // the check reads the target, the mode, the acquisition and the binding of the population, as the old demand's did
			Target: population.target, Mode: population.mode, Acquisition: resourcev2.SourceAcquisition{Kind: resourcev2.SourceAcquisitionEnumerate}, //nolint:exhaustruct // an enumeration names no language and no query
			Binding: resourcev2.RepresentationBinding{Representation: population.binding.Representation},
		}
		if err = resourcev2.CheckSourceCatalog(resourcev2.WithCatalogRevision(ctx, population.binding.CatalogRevision), catalog, request, population.binding.Descriptor); err != nil {
			return err
		}
	}
	if err = w.admitUnread(ctx); err != nil {
		return err
	}
	if catalog.Revision != w.revision {
		if w.operation == graphquery.OperationFind || w.tracked != nil {
			return resourcev2.NewError("RESET_REQUIRED", "Graph projection declarations changed.")
		}
		if w.review {
			return resourcev2.NewError("RESET_REQUIRED", "The catalog changed during deletion review.")
		}
		if err = w.sameDeclarations(ctx, catalog); err != nil {
			return graphquery.ReadDeclarations.Wrap(err)
		}
	}
	return ctrl.currentGeneration(ctx, w.pluginID, w.admission.generation)
}

// admitUnread asks again for the types the plugin refused to list. They are named in the answer, so the caller must still be allowed to read them when the answer is made, and they are
// not among the populations that are checked as the walk reads.
func (w *liveWalk) admitUnread(ctx context.Context) error {
	for _, target := range w.unreadKeys {
		if _, err := w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, target)); err != nil {
			return err
		}
	}
	return nil
}

// sameDeclarations asks the plugin for the declarations of a catalog of another revision, and refuses the walk when they are not the ones it read.
func (w *liveWalk) sameDeclarations(ctx context.Context, catalog resourcev2.Catalog) error {
	ctrl := w.live.ctrl
	if len(catalog.Types) != len(w.declarations) {
		return resourcev2.NewError("RESET_REQUIRED", "Graph declaration membership changed.")
	}
	const scratch = 8 << 20
	if !ctrl.graphScratch.reserveLimit(scratch, maxGraphAggregateScratchBytes) {
		return apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Graph declaration admission scratch is saturated."))
	}
	defer ctrl.graphScratch.release(scratch)
	provider, _, work, cleanup, err := ctrl.operationGenerationExpected(ctx, w.pluginID, w.route, &w.admission)
	if err != nil {
		return err
	}
	defer cleanup()
	relations, ok := provider.(resourcev2.RelationshipProvider)
	if !ok {
		return resourcev2.NewError("UNSUPPORTED", "Graph declaration provider is unavailable.")
	}
	for _, descriptor := range catalog.Types {
		previous, exists := w.declarations[descriptor.Type]
		if !exists {
			return resourcev2.NewError("RESET_REQUIRED", "Graph declaration membership changed.")
		}
		admitted, admitErr := w.live.boundary.Admit(work, w.operation, invocation.Target{
			Provider: w.pluginID, Connection: w.route.Connection, ResourceType: descriptor.Type, Object: "", Action: "", Scope: nil,
		})
		if admitErr != nil {
			return admitErr
		}
		declarations, getErr := relations.GetRelationships(resourcev2.WithCatalogRevision(admitted, catalog.Revision), w.route, descriptor.Type)
		if stopped := work.Err(); stopped != nil {
			return stopped
		}
		if getErr != nil {
			return getErr
		}
		if !reflect.DeepEqual(previous, declarations) {
			return resourcev2.NewError("RESET_REQUIRED", "Graph declarations changed.")
		}
	}
	if err = ctrl.currentGeneration(work, w.pluginID, w.admission.generation); err != nil {
		return err
	}
	// The declarations are as they were, but what the members of a type are read for comes from the catalog too: the relations a type declares for its links, the types they may
	// point at and the environments those are in.
	readers, candidates, _ := w.compileReaders(catalog.Types)
	if !reflect.DeepEqual(readers, w.readers) || !maps.Equal(candidates, w.candidates) {
		return resourcev2.NewError("RESET_REQUIRED", "Graph link declarations changed.")
	}
	if kinds, _, keysErr := ingestKeysOf(w.pluginID, catalog, w.live.keyPolicy()); keysErr != nil || !reflect.DeepEqual(kinds, w.keyKinds) {
		return resourcev2.NewError("RESET_REQUIRED", "Graph key declarations changed.")
	}
	w.revision = catalog.Revision
	return nil
}

// run walks the graph around the root: a level at a time, each direction apart, it reads what the nodes of the level need and follows the edges it found to the nodes of the
// next, and when the walk is as deep as it was asked it answers with the nodes and edges the sweeps reached.
func (w *liveWalk) run(ctx context.Context) (graphquery.LiveNeighbourhood, error) {
	root, err := nodeAt(w.root.Address)
	if err != nil {
		return graphquery.LiveNeighbourhood{}, err
	}
	up, down := w.request.Up, w.request.Down
	if w.request.Counts {
		up, down = max(1, up), max(1, down)
	}
	if w.request.Counts || len(w.request.Attributes) > 0 {
		if err = w.addTarget(ctx, root.ref.Type, root.address.Scope, false); err != nil {
			return graphquery.LiveNeighbourhood{}, err
		}
		if err = w.load(ctx); err != nil {
			return graphquery.LiveNeighbourhood{}, err
		}
		if w.observed[root.ref] == nil {
			return graphquery.LiveNeighbourhood{}, liveNotFound()
		}
		if !w.present(w.root) {
			return graphquery.LiveNeighbourhood{}, resourcev2.NewError("RESET_REQUIRED", "Graph root incarnation retired.")
		}
	}
	// A list that changed between two rounds can have brought a resource that no level went on from: the levels are walked again, over what the last round read, for as long as that asks for another list.
	for {
		before := len(w.targets)
		w.moved = false
		if err = w.levels(ctx, root, up, down); err != nil {
			return graphquery.LiveNeighbourhood{}, err
		}
		if !w.moved || before == len(w.targets) {
			return w.answer(ctx, root)
		}
	}
}

// levels reads what each level of the walk needs, from the root outwards.
func (w *liveWalk) levels(ctx context.Context, root liveNode, up, down int) error { //nolint:gocognit // the levels of the walk and the rounds that read what each needs
	fronts := [...]struct {
		sign  int
		depth int
		front []liveNode
		seen  map[graphhistory.Ref]bool
	}{
		{sign: 1, depth: down, front: []liveNode{root}, seen: map[graphhistory.Ref]bool{root.ref: true}},
		{sign: -1, depth: up, front: []liveNode{root}, seen: map[graphhistory.Ref]bool{root.ref: true}},
	}
	for depth := range max(1, up, down) {
		for i := range fronts {
			if depth < fronts[i].depth {
				if err := w.expand(ctx, fronts[i].front, fronts[i].sign); err != nil {
					return err
				}
			}
		}
		if err := w.load(ctx); err != nil {
			return err
		}
		for i := range fronts {
			var next []liveNode
			if depth+1 < fronts[i].depth {
				var err error
				if next, err = w.follow(ctx, fronts[i].front, fronts[i].sign, fronts[i].seen); err != nil {
					return err
				}
			}
			fronts[i].front = next
		}
		if len(fronts[0].front) == 0 && len(fronts[1].front) == 0 {
			break
		}
	}
	return nil
}

// Load holders first, then each scope their selectors need. All rounds belong to one demand.
func (w *liveWalk) load(ctx context.Context) error {
	for {
		if err := w.acquire(ctx); err != nil {
			return err
		}
		if err := w.project(ctx); err != nil {
			return err
		}
		before := len(w.targets)
		pending := w.pending
		w.pending = nil
		for _, scope := range pending {
			if err := w.addTarget(ctx, scope.typ, scope.scope, false); err != nil {
				return err
			}
		}
		if before == len(w.targets) {
			return nil
		}
	}
}
