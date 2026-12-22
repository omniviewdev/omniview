package resource

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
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
		Privacy: newApplyScope(ctx, schema),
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

// applyScope is what an apply may show at one pointer of the object. A member is hidden, with all beneath it, when its name names a secret by either
// of the host's rules (its public projections' and its logs'), or when the catalog's scope of the pointer is sensitive. The scope is the catalog's one
// privacy rule: a document it does not model, and a walk past its budget, which all the pointers of one apply share, hide every value.
type applyScope struct {
	privacy *resourcecatalog.PointerPrivacy // nil: the type declares no schema
	at      resourcecatalog.PrivacyScope
	depth   int
	named   bool
}

func newApplyScope(ctx context.Context, schema *resourcecatalog.Schema) applyScope {
	scope := applyScope{privacy: nil, at: resourcecatalog.PrivacyScope{}, depth: 0, named: false}
	if schema != nil {
		scope.privacy = resourcecatalog.NewPointerPrivacy(ctx, schema, resourcecatalog.DefaultPolicy())
		scope.at = scope.privacy.Root()
	}
	return scope
}

func (s applyScope) Member(token string) actions.ApplyScope {
	child := applyScope{privacy: s.privacy, at: s.at, depth: s.depth + 1, named: s.named || privateMember(token, s.depth) || agentout.SecretKey(token)}
	if s.privacy != nil && !child.named {
		child.at = s.privacy.Child(s.at, token)
	}
	return child
}

func (s applyScope) Hidden() bool {
	return s.named || (s.privacy != nil && s.at.Sensitive())
}

const applyConflictCode = "CONFLICT"

// applyProviderError replaces a plugin's refusal of an apply's read or write with the host's own sentence for its class. The plugin's sentence can
// echo what it was sent, which may hold a secret: it is neither shown nor logged. Its field map is dropped with it: the apply
// answers with the host's sentence only. A cancellation stays what it is.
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
