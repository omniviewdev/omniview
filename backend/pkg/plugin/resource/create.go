package resource

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/systemdigest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	createNeedsNewer = "This needs a newer Omniview."
	createTellsOnce  = "This create shows a value once. This version of Omniview cannot show it safely."
	// existsWithin bounds the look for an object of the same name, which is a help and no guard.
	existsWithin = 5 * time.Second
)

// runWriter is a plugin that begins a write that can be looked at again.
type runWriter interface {
	Write(ctx context.Context, request resourcev2.WriteRequest) (resourcev2.RunAnswer, error)
}

// createHost is what a create and its run ask of the host's controller, and nothing else of it.
type createHost interface {
	// The catalog of the plugin.
	beginCatalogRead() func()
	askCatalog(ctx context.Context, provider ResourceProvider, request resourcev2.CatalogRequest) (resourcev2.Catalog, uint64, error)
	resolveCatalogAuthorities(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAcquisition) (map[string]AuthorityResolution, error)
	applySchema(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, request resourcev2.MutationRequest, representation resourcev2.Representation, seen *[]schemaSeen) (*resourcecatalog.Schema, bool, error)
	// CheckConnection starts no connection.
	CheckConnection(ctx context.Context, pluginID, connectionID string) (types.ConnectionStatus, error)
}

// createPath is the path of every write on one route of a plugin (actionCatalogSource).
type createPath interface {
	admitWrite(ctx context.Context, request any, stamp *actions.Stamp) (context.Context, resourcev2.ResourceType, error)
	writeOfferedAgain(ctx context.Context, asked actions.Stamp, digest string, request any) (offered, error)
	writeFence(ctx context.Context, stamp actions.Stamp) error
	mutate(ctx context.Context, pass writegate.Pass, mutator resourcev2.Mutator, request resourcev2.MutationRequest, descriptor resourcev2.ResourceType) (resourcev2.Record, error)
	writeModes(ctx context.Context, stamp actions.Stamp, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest) (applyWriteModes, error)
}

// createSource is the plugin and the route of one create.
type createSource struct {
	path     createPath
	plugin   string
	route    resourcev2.AccessRoute
	provider ResourceProvider
}

// createRuns prepares the creates of pages, and is the plugins as the hub follows the runs that came of them ([actions.RunSource]). It has its own state and lock.
type createRuns struct {
	generations *generations
	book        *connectionBook
	targets     *connectionTargets
	host        createHost
	path        func(pluginID string, route resourcev2.AccessRoute, provider ResourceProvider, admission catalogAdmission) createPath
	// pluginName is what a person calls a plugin, and wrote has lists read again.
	pluginName func(pluginID string) string
	wrote      func(pluginID, connectionID string, target resourcev2.TypeActionTarget, scope []resourcev2.ScopeEntry)

	mu sync.Mutex
	// heard is what connections said a moment ago of the account that they reach.
	heard map[heardPlace]*heardNow
}

// listersOf are the plugins that list a connection of this ID.
func listersOf(book *connectionBook, connectionID string) []string {
	book.connsMu.RLock()
	defer book.connsMu.RUnlock()
	var plugins []string
	for pluginID, connections := range book.connections {
		if slices.ContainsFunc(connections, func(one types.Connection) bool { return one.ID == connectionID }) {
			plugins = append(plugins, pluginID)
		}
	}
	return plugins
}

// RunCreate is the native execution lane of the host's create: the hub asks, saves and follows, and createRuns checks and sends.
func (c *controller) RunCreate(ctx context.Context, pluginID string, in actions.CreateRequest) (actions.CreateAnswer, error) {
	return c.RunNativeCreate(ctx, pluginID, in, func(ctx context.Context, in actions.CreateRequest) (actions.CreatePlan, error) {
		return c.creates.prepare(ctx, pluginID, in)
	})
}

// refuseBorrowed refuses a create on a connection of another plugin.
func (r *createRuns) refuseBorrowed(pluginID, connectionID string) error {
	listers := listersOf(r.book, connectionID)
	if len(listers) == 0 || slices.Contains(listers, pluginID) {
		return nil
	}
	return resourcev2.NewError("UNSUPPORTED", "Open "+r.pluginName(slices.Min(listers))+" to create this.")
}

// createdScope is where an object of the target is: each dimension that tells two objects apart needs exactly one value.
func createdScope(target resourcev2.TypeActionTarget, dimensions []resourcev2.Dimension) ([]resourcev2.ScopeEntry, error) {
	scope := make([]resourcev2.ScopeEntry, 0, len(dimensions))
	for _, dimension := range dimensions {
		at := slices.IndexFunc(target.Scope, func(one resourcev2.ScopeConstraint) bool { return one.Dimension == dimension.Name })
		if at < 0 || target.Scope[at].Values == nil || len(*target.Scope[at].Values) != 1 {
			return nil, resourcev2.NewError(scopeCodeInvalidRequest, "Choose one "+dimension.Name+".")
		}
		scope = append(scope, resourcev2.ScopeEntry{Dimension: dimension.Name, Value: (*target.Scope[at].Values)[0]})
	}
	return scope, nil
}

// createOffer is what the catalog says of a create. A type that says nothing of it is sent by mutate, and the question says that nothing was told.
type createOffer struct {
	typ    resourcev2.ResourceType
	facts  resourcev2.CreateFacts
	writes bool
}

func (r *createRuns) offered(ctx context.Context, source createSource, in actions.CreateRequest) (createOffer, error) {
	var none createOffer
	defer r.host.beginCatalogRead()()
	catalog, _, err := r.host.askCatalog(ctx, source.provider, resourcev2.CatalogRequest{Route: in.Route, Refresh: false})
	if err != nil {
		return none, err
	}
	at := slices.IndexFunc(catalog.Types, func(t resourcev2.ResourceType) bool { return t.Type == in.Target.Type })
	if at < 0 {
		return none, resourcev2.NewError("NOT_FOUND", "The plugin does not offer this type.")
	}
	return offerOf(catalog.Types[at], in)
}

// offerOf is the create that a type offers for what a page asks.
func offerOf(typ resourcev2.ResourceType, in actions.CreateRequest) (createOffer, error) {
	var none createOffer
	var err error
	offer := createOffer{typ: typ, facts: none.facts, writes: false}
	if offer.facts, offer.writes, err = resourcev2.DeclaredCreate(offer.typ); err != nil {
		// Something that a person must know is said in words that this host does not have.
		return none, resourcev2.NewError("UNSUPPORTED", createNeedsNewer)
	}
	switch {
	case offer.writes && offer.facts.AnswersOnce == resourcev2.Yes:
		return none, resourcev2.NewError("UNSUPPORTED", createTellsOnce)
	case in.Name == "" && (!offer.writes || offer.facts.Naming == resourcev2.NamedByPerson):
		return none, resourcev2.NewError(scopeCodeInvalidRequest, "Give it a name.")
	case in.Name != "" && offer.writes && offer.facts.Naming == resourcev2.NamedByBackend:
		return none, resourcev2.NewError(scopeCodeInvalidRequest, "This object cannot be given a name.")
	}
	return offer, nil
}

// prepare is the steps of a create before the question that read the plugin: the catalog, the address and the look for an object of the name.
//
//nolint:gocognit // The plan is made in one place.
func (r *createRuns) prepare(ctx context.Context, pluginID string, in actions.CreateRequest) (_ actions.CreatePlan, retErr error) {
	var none actions.CreatePlan
	if err := r.refuseBorrowed(pluginID, in.Route.Connection); err != nil {
		return none, err
	}
	if _, waits := r.targets.move(pluginID, in.Route.Connection); waits {
		return none, systemWords{r.book}.moved(pluginID, in.Route.Connection)
	}
	provider, generation, ctx, release, err := r.generations.operationGeneration(ctx, pluginID, in.Route)
	if err != nil {
		return none, err
	}
	defer func() {
		if retErr != nil {
			release()
		}
	}()
	source := createSource{path: r.path(pluginID, in.Route, provider, captureCatalogAdmission(ctx, generation)), plugin: pluginID, route: in.Route, provider: provider}
	offer, err := r.offered(ctx, source, in)
	if err != nil {
		return none, err
	}
	if _, err = createdScope(in.Target, offer.typ.IdentityDimensions); err != nil {
		return none, err
	}
	var mutation resourcev2.MutationRequest
	mutation.Route, mutation.Operation, mutation.Input = in.Route, resourcev2.VerbCreate, in.Object
	mutation.Reference.Address = resourcev2.ResourceAddress{Provider: in.Target.Provider, Authority: in.Target.Authority, Type: in.Target.Type, ID: in.Name, Scope: nil}
	var write resourcev2.WriteRequest
	write.Route, write.Verb, write.Target, write.Name, write.Input = in.Route, resourcev2.VerbCreate, in.Target, in.Name, in.Object
	// A create can have no name, so it is admitted by its type and its scope.
	var stamp actions.Stamp
	unread := ctx
	ctx, descriptor, err := source.path.admitWrite(ctx, write, &stamp)
	if err != nil {
		return none, err
	}
	// The catalog can have changed since the first look, which is for the words of a refusal. What the person is asked and what is sent are of the type that
	// was admitted, and the yes is held to it.
	if offer, err = offerOf(descriptor, in); err != nil {
		return none, err
	}
	if mutation.Reference.Address.Scope, err = createdScope(in.Target, descriptor.IdentityDimensions); err != nil {
		return none, err
	}
	if in.Name != "" {
		if err = resourcev2.ValidateMutationRequest(mutation); err != nil {
			return none, err
		}
	}
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return none, err
	}
	representation := createRepresentation(descriptor)
	schema, withheld, _ := r.host.applySchema(ctx, pluginID, provider, generation, mutation, representation, nil)
	plan := actions.CreatePlan{
		Context: unread, Lifetime: generation.ctx, Generation: generation.generationID, Digest: digest, DisplayName: descriptor.DisplayName,
		Revision: stamp.Changes, IDDimension: actions.IDDimension(&descriptor), Exists: false, Privacy: newApplyScope(ctx, schema), Covered: coveredPlaces(ctx, schema),
		Sensitive: withheld || descriptor.History != nil && descriptor.History.Sensitive,
		Writes:    offer.writes, Facts: offer.facts,
		Place: func(ctx context.Context) (actions.CreatePlace, error) {
			return r.place(ctx, source, in.Target.Type)
		},
		DryRun: nil,
		Recheck: func(ctx context.Context) error {
			now, recheckErr := source.path.writeOfferedAgain(ctx, stamp, digest, write)
			if recheckErr != nil {
				return recheckErr
			}
			stamp, descriptor = now.stamp, now.descriptor
			return source.path.writeFence(ctx, stamp)
		},
		Dispatch: func(ctx context.Context, pass writegate.Pass, head resourcev2.WriteHead) (resourcev2.RunAnswer, error) {
			ctx = resourcev2.WithCatalogRevision(ctx, stamp.Revision)
			if offer.writes {
				write.WriteHead = head
				return sendWrite(ctx, pass, source, write)
			}
			return r.sendMutation(ctx, pass, source, mutation, descriptor)
		},
		Release: release,
	}
	if in.Name == "" {
		return plan, nil
	}
	plan.Exists = r.exists(ctx, source, mutation.Reference, representation.ID)
	modes, err := source.path.writeModes(ctx, stamp, descriptor, mutation)
	if err != nil {
		return none, err
	}
	if modes.previews {
		plan.DryRun = func(ctx context.Context) (resourcev2.Record, error) {
			return r.preview(resourcev2.WithCatalogRevision(ctx, stamp.Revision), source, stamp, modes.previewer, mutation, descriptor, representation)
		}
	}
	return plan, nil
}

// createRepresentation is the form that the object of a create is in, by whose schema its secrets are found.
func createRepresentation(descriptor resourcev2.ResourceType) resourcev2.Representation {
	for _, representation := range descriptor.Representations {
		if representation.ID == descriptor.DefaultRepresentation {
			return representation
		}
	}
	if len(descriptor.Representations) == 1 {
		return descriptor.Representations[0]
	}
	return resourcev2.Representation{ID: "", Revision: ""}
}

// exists says that an object of the name is there. Every answer but the object itself says nothing.
func (r *createRuns) exists(ctx context.Context, source createSource, reference resourcev2.ResourceReference, representation string) bool {
	getter, reads := source.provider.(resourcev2.Getter)
	if !reads || representation == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, existsWithin)
	defer cancel()
	ctx, err := r.generations.admit(ctx, "resource.Get", referenceTarget(source.plugin, source.route, reference))
	if err != nil {
		return false
	}
	_, err = getter.Get(ctx, resourcev2.GetRequest{Route: source.route, Reference: reference, Representation: representation})
	return err == nil
}

// preview asks the plugin what the create would store. Its refusal goes to the person as it is, with its fields: they gave the input.
func (r *createRuns) preview(
	ctx context.Context, source createSource, stamp actions.Stamp, previewer resourcev2.DryRunMutator, request resourcev2.MutationRequest,
	descriptor resourcev2.ResourceType, representation resourcev2.Representation,
) (resourcev2.Record, error) {
	var none resourcev2.Record
	if err := source.path.writeFence(ctx, stamp); err != nil {
		return none, err
	}
	request.DryRun = true
	record, err := previewer.MutateDryRun(ctx, request)
	if err != nil {
		return none, err
	}
	if err = resourcev2.ValidateOperationResult(request, record, descriptor); err != nil {
		return none, err
	}
	if record.Representation != representation {
		// The rules of what is secret are those of the other form.
		return none, resourcev2.NewError("UNSUPPORTED", "The plugin's dry run answered another form of this object, so it cannot be shown.")
	}
	return record, nil
}

// place is which account a connection reaches right now. An error says that it cannot be told.
func (r *createRuns) place(ctx context.Context, source createSource, typ string) (actions.CreatePlace, error) {
	var place actions.CreatePlace
	connection := source.route.Connection
	// What proves the account is read last, since it can change while the other one waits: that is the place, or the hint in the catalog where the plugin names no
	// place.
	hint := func() error {
		catalog, _, err := r.host.askCatalog(ctx, source.provider, resourcev2.CatalogRequest{Route: source.route, Refresh: false})
		if err == nil {
			said := systemOf(catalog, typ)
			place.Hint = hintDigest(&said)
		}
		return err
	}
	if err := hint(); err != nil {
		return place, err
	}
	status, err := r.host.CheckConnection(ctx, source.plugin, connection)
	if err != nil {
		return place, err
	}
	if status.Status != types.ConnectionStatusConnected {
		return place, resourcev2.NewError("CONNECTION_NOT_STARTED", "The connection is not connected.")
	}
	place.State, place.Place = status.PlaceState, status.Place
	// This is newer than what the lines of the connection's runs were drawn from.
	r.mu.Lock()
	delete(r.heard, heardPlace{source.plugin, source.route})
	r.mu.Unlock()
	if place.State != types.PlaceReached {
		if err = hint(); err != nil {
			return place, err
		}
	}
	place.System, _, _ = r.targets.ConnectionReach(source.plugin, connection)
	place.Moved = r.targets.lastMove(source.plugin, connection)
	if _, waits := r.targets.move(source.plugin, connection); waits {
		return place, systemWords{r.book}.moved(source.plugin, connection)
	}
	return place, nil
}

// hintDigest is the system that a plugin says is behind a type, as a digest, and empty where it says none.
func hintDigest(hint *resourcev2.NativeAuthorityHint) string {
	if hint == nil || hint.ID == "" {
		return ""
	}
	return systemdigest.Of(hint.Scheme + "\x00" + hint.ID).Hex()
}

// sendMutation makes the one call of a create of a type that declares none.
func (r *createRuns) sendMutation(ctx context.Context, pass writegate.Pass, source createSource, request resourcev2.MutationRequest, descriptor resourcev2.ResourceType) (resourcev2.RunAnswer, error) {
	var answer resourcev2.RunAnswer
	mutator, ok := source.provider.(resourcev2.Mutator)
	if !ok {
		return answer, resourcev2.WriteRefused(resourcev2.NewError("UNSUPPORTED", "Creation is not supported."))
	}
	record, err := source.path.mutate(ctx, pass, mutator, request, descriptor)
	if err != nil {
		return answer, err
	}
	answer.Report = new(resourcev2.Stored(record))
	return answer, nil
}

// sendWrite makes the one call that begins a declared write.
func sendWrite(ctx context.Context, pass writegate.Pass, source createSource, request resourcev2.WriteRequest) (resourcev2.RunAnswer, error) {
	if err := pass.Take(source.plugin, request.Route.Connection); err != nil {
		return resourcev2.RunAnswer{}, resourcev2.WriteRefused(err)
	}
	writer, ok := source.provider.(runWriter)
	if !ok {
		return resourcev2.RunAnswer{}, resourcev2.WriteRefused(resourcev2.NewError("UNSUPPORTED", "Creation is not supported."))
	}
	return writer.Write(ctx, request)
}
