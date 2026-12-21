package resource

import (
	"context"
	"errors"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunApply is the native execution lane of the host's apply. It does not route through public Mutate: the hub asks the person with the change list
// and records the run, and this controller reads the stored object and sends the one fenced update.
func (c *controller) RunApply(ctx context.Context, pluginID string, input actions.ApplyRequest) (sdkactivity.Record, error) {
	return c.RunNativeApply(ctx, pluginID, input, func(ctx context.Context, request resourcev2.MutationRequest) (actions.ApplyPlan, error) {
		return c.prepareApply(ctx, pluginID, request)
	})
}

// Preview routes the host's apply to its own preview, which reads the stored object and diffs it. Every other action is the hub's preview.
func (c *controller) Preview(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (sdkaction.Preview, actions.ActionObservation, error) {
	if request.Action != actions.ApplyActionID {
		return c.Hub.Preview(ctx, pluginID, request)
	}
	preview, err := c.PreviewNativeApply(ctx, pluginID, request, func(ctx context.Context, request resourcev2.MutationRequest) (actions.ApplyPlan, error) {
		return c.prepareApply(ctx, pluginID, request)
	})
	var none actions.ActionObservation
	return preview, none, err
}

// prepareApply admits the update capability of the catalog and reads the whole stored object at the expected revision. It refuses, before anyone is
// asked: a type that cannot be read and updated, a projection of the object, an object with no revision to fence the write, and a stale revision.
func (c *controller) prepareApply(ctx context.Context, pluginID string, request resourcev2.MutationRequest) (_ actions.ApplyPlan, retErr error) {
	provider, generation, ctx, release, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	defer func() {
		if retErr != nil {
			release()
		}
	}()
	mutator, writes := provider.(resourcev2.Mutator)
	getter, reads := provider.(resourcev2.Getter)
	if !writes || !reads {
		return actions.ApplyPlan{}, resourcev2.NewError("UNSUPPORTED", "Apply is not supported for this resource.")
	}
	source := actionCatalogSource{ctrl: c, plugin: pluginID, route: request.Route, provider: provider, admission: captureCatalogAdmission(ctx, generation)}
	var stamp actions.Stamp
	ctx, descriptor, err := c.admitMutation(ctx, source, request, &stamp)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	stored, err := c.readApplyBase(ctx, source, getter, descriptor, request)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	schema, withheld := c.applySchema(ctx, pluginID, provider, generation, request, stored.Representation)
	if err = source.checkStamp(ctx, stamp); err != nil {
		return actions.ApplyPlan{}, err
	}
	verified := descriptor
	return actions.ApplyPlan{
		Context: ctx, Lifetime: generation.ctx, Generation: generation.generationID, Digest: digest, DisplayName: descriptor.DisplayName,
		Revision: stamp.Changes, Stored: stored.Body, Sensitive: withheld || (descriptor.History != nil && descriptor.History.Sensitive),
		Private: func(path []string) bool { return applyPathPrivate(schema, path) },
		Recheck: func(ctx context.Context) error {
			current, recheckErr := recheckDelete(ctx, source, stamp, digest, request)
			if recheckErr != nil {
				return recheckErr
			}
			verified = current
			// The catalog read above can outlive the connection: the stamp is checked again after it, as delete's final fence does.
			return c.finalMutationFence(ctx, source, stamp)
		},
		Dispatch: func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
			record, dispatchErr := c.dispatchMutation(ctx, source, mutator, request, verified)
			return record, applyProviderError(dispatchErr)
		},
		Release: release,
	}, nil
}

// applySchema reads the declared schema of the applied type, for the privacy marks of its fields. A type that declares no schema has none, and only the
// host's name rule applies. A schema that could not be read for any other reason withholds every value (withheld is true): the host does not show a value
// it could not check.
func (c *controller) applySchema(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, request resourcev2.MutationRequest, representation resourcev2.Representation) (*resourcecatalog.Schema, bool) {
	schemaRequest := resourcev2.SchemaRequest{Route: request.Route, Type: request.Reference.Address.Type, Target: resourcev2.SchemaTarget{Representation: &representation, Auxiliary: nil}}
	_, admitted, err := c.admitSchemaTarget(ctx, pluginID, provider, generation, schemaRequest)
	if err != nil {
		return nil, true
	}
	resolution, err := admitted.entry.Resolve(ctx, schemaBindingSource(provider), schemaDocumentSource(provider, request.Route))
	switch {
	case err == nil && resolution.Schema != nil:
		return resolution.Schema, false
	case resolution.Binding.State == editorStatusAbsent:
		return nil, false
	default:
		return nil, true
	}
}

// applyPathPrivate says that the value at path is never shown: a member on the way to it has a name of a secret or is a first-level data payload (the
// rule the host's public projections follow), or the schema marks a node on the way sensitive (write-only, x-sensitive, a password or byte format).
func applyPathPrivate(schema *resourcecatalog.Schema, path []string) bool {
	for depth, segment := range path {
		if privateMember(segment, depth) {
			return true
		}
	}
	return schema != nil && schemaMarksPrivate(schema, path)
}

// schemaMarksPrivate walks the schema along path, through references, combinators, named and additional properties and list items, and reports a
// sensitive node on the way. A walk past the host's navigation bound is taken as private.
func schemaMarksPrivate(schema *resourcecatalog.Schema, path []string) bool {
	walk := schemaPrivacyWalk{schema: schema, visits: 0, limit: resourcecatalog.DefaultPolicy().MaxNavigationVisits, seen: nil, next: nil, part: "", descend: false}
	positions := []resourcecatalog.NodeID{schema.Root}
	for depth := 0; ; depth++ {
		walk.seen, walk.next = map[resourcecatalog.NodeID]bool{}, nil
		walk.descend = depth < len(path)
		if walk.descend {
			walk.part = path[depth]
		}
		for _, position := range positions {
			if walk.inspect(position) {
				return true
			}
		}
		if !walk.descend || len(walk.next) == 0 {
			return false
		}
		positions = walk.next
	}
}

// schemaPrivacyWalk is one tier of schemaMarksPrivate: the nodes a position stands for, and the nodes its next segment reaches.
type schemaPrivacyWalk struct {
	schema        *resourcecatalog.Schema
	visits, limit int
	seen          map[resourcecatalog.NodeID]bool
	next          []resourcecatalog.NodeID
	part          string
	descend       bool
}

func (w *schemaPrivacyWalk) inspect(id resourcecatalog.NodeID) bool {
	if id == 0 || w.seen[id] {
		return false
	}
	w.seen[id] = true
	if w.visits++; w.visits > w.limit {
		return true
	}
	node := &w.schema.Document.Nodes[id]
	if schemaNodeSensitive(node) {
		return true
	}
	if w.descend {
		w.children(node)
	}
	if w.inspect(node.Ref) {
		return true
	}
	for _, branches := range [][]resourcecatalog.NodeID{node.AllOf, node.AnyOf, node.OneOf} {
		for _, branch := range branches {
			if w.inspect(branch) {
				return true
			}
		}
	}
	return false
}

func (w *schemaPrivacyWalk) children(node *resourcecatalog.Node) {
	named := false
	for _, property := range node.Properties {
		if property.Name == w.part {
			w.next, named = append(w.next, property.Node), true
		}
	}
	if !named && node.Additional == resourcecatalog.AdditionalSchema {
		w.next = append(w.next, node.AdditionalOf)
	}
	if node.Items != 0 && isListIndex(w.part) {
		w.next = append(w.next, node.Items)
	}
}

func isListIndex(segment string) bool {
	_, err := strconv.ParseUint(segment, 10, 32)
	return err == nil
}

const applyConflictCode = "CONFLICT"

// applyProviderError replaces a plugin's refusal of an apply's read or write with the host's own sentence for its class. The plugin's sentence can
// echo what it was sent, which may hold a secret: it is neither shown nor logged. A cancellation stays what it is.
func applyProviderError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	code := resourcev2.ErrorCode(err)
	switch code {
	case applyConflictCode:
		return resourcev2.NewError(code, "The resource changed since it was read.")
	case errorCodeNotFound:
		return resourcev2.NewError(code, "The resource no longer exists.")
	case scopeCodeResetRequired:
		return resourcev2.NewError(code, "The resource was replaced since it was read.")
	case scopeCodeInvalidRequest:
		return resourcev2.NewError(code, "The plugin refused the edited object.")
	case forbiddenCode, unauthorizedCode:
		return resourcev2.NewError(code, "The plugin did not allow this change.")
	case "":
		return resourcev2.NewError("PROVIDER_ERROR", "The plugin could not apply the change.")
	default:
		return resourcev2.NewError(code, "The plugin could not apply the change.")
	}
}

// readApplyBase reads the object an apply replaces, as the caller, in the type's whole representation. The answer must be the whole object at the
// expected revision: the host never diffs or fences against a projection, and never lets a write over a newer object through.
func (c *controller) readApplyBase(ctx context.Context, source actionCatalogSource, getter resourcev2.Getter, descriptor resourcev2.ResourceType, mutation resourcev2.MutationRequest) (resourcev2.Record, error) {
	var none resourcev2.Record
	representation := deleteRepresentation(descriptor)
	if representation == "" {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs a resource type with one whole representation.")
	}
	request := resourcev2.GetRequest{Route: mutation.Route, Reference: mutation.Reference, Representation: representation}
	ctx, err := c.admit(ctx, "resource.Get", referenceTarget(source.plugin, request.Route, request.Reference))
	if err != nil {
		return none, err
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return none, err
	}
	if ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(source.plugin, target, request.Reference)); err != nil {
		return none, err
	}
	if err = source.current(ctx); err != nil {
		return none, err
	}
	stored, err := getter.Get(ctx, request)
	if err != nil {
		return none, applyProviderError(err)
	}
	if err = invocation.Recheck(ctx); err != nil {
		return none, err
	}
	if err = source.current(ctx); err != nil {
		return none, err
	}
	// The reference carries the incarnation the person read: an object re-created under the same name is refused here.
	if err = resourcev2.ValidateOperationResult(request, stored, descriptor); err != nil {
		return none, err
	}
	if stored.Coverage.Kind != readCoverageComplete {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs the whole stored object, and the plugin returned part of it.")
	}
	if stored.SourceRevision == nil {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs a resource that reports its revision.")
	}
	if *stored.SourceRevision != *mutation.ExpectedRevision {
		return none, resourcev2.NewError("CONFLICT", "The resource changed since it was read.")
	}
	return stored, nil
}
