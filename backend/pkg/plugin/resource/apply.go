package resource

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunApply is the native execution lane of the host's apply. It does not route through public Mutate: the hub asks the person with the change list
// and records the run, and this controller reads the stored object and sends the one fenced update or patch.
func (c *controller) RunApply(ctx context.Context, pluginID string, input actions.ApplyRequest) (sdkactivity.Record, error) {
	return c.RunNativeApply(ctx, pluginID, input, func(ctx context.Context, request resourcev2.MutationRequest) (actions.ApplyPlan, error) {
		return c.prepareApply(ctx, pluginID, request)
	})
}

// RunPlanned writes what a plugin planned on a connection it borrows: each object is read and written as the host's own
// apply does, on the owner's plugin, after the person's yes to the host's question.
func (c *controller) RunPlanned(ctx context.Context, consumer string, input resourcev2.ActionRequest) (actions.PlannedOutcome, error) {
	return c.Hub.RunPlanned(ctx, consumer, input, c.prepareApply)
}

// PlannedForm is what stands in the chosen objects, read as RunPlanned reads them, for the form of the action.
func (c *controller) PlannedForm(ctx context.Context, consumer string, input resourcev2.ActionRequest) (resourcev2.Value, error) {
	return c.Hub.PlannedForm(ctx, consumer, input, c.prepareApply)
}

// PreviewApply is the host's own preview of its apply: it reads the stored object and answers what the write would change.
func (c *controller) PreviewApply(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (actions.ApplyPreview, error) {
	return c.PreviewNativeApply(ctx, pluginID, request, func(ctx context.Context, request resourcev2.MutationRequest) (actions.ApplyPlan, error) {
		return c.prepareApply(ctx, pluginID, request)
	})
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
	unread := ctx
	ctx, descriptor, err := c.admitMutation(ctx, source, request, &stamp)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	// An apply reads the object at whatever revision it is by now: the hub puts the edit onto it.
	anyRevision := request
	anyRevision.ExpectedRevision = nil
	stored, err := c.readApplyBase(ctx, source, getter, descriptor, anyRevision)
	if err != nil {
		return actions.ApplyPlan{}, actions.ApplyUnread(err)
	}
	schema, withheld, cause := c.applySchema(ctx, pluginID, provider, generation, request, stored.Representation, nil)
	if err = source.checkStamp(ctx, stamp); err != nil {
		return actions.ApplyPlan{}, err
	}
	modes, err := c.applyModesOf(ctx, source, stamp, descriptor, request)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	var readOnly []resourcev2.FieldPath
	if descriptor.Presentation != nil {
		readOnly = descriptor.Presentation.ReadOnlyPaths
	}
	verified := descriptor
	privacy := newApplyScope(ctx, schema)
	writeOnly, err := c.writeOnlyOf(ctx, pluginID, request, stored.Representation, schema, withheld, cause)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	plan := actions.ApplyPlan{
		Context: unread, Lifetime: generation.ctx, Generation: generation.generationID, Digest: digest, DisplayName: descriptor.DisplayName,
		Revision: stamp.Changes, Stored: stored.Body, StoredRevision: *stored.SourceRevision, Representation: stored.Representation, Sensitive: withheld || (descriptor.History != nil && descriptor.History.Sensitive),
		Privacy: privacy, Covered: coveredPlaces(ctx, schema), Unmarked: schema == nil && resolvesNoSchema(ctx, &c.generations, generation, provider), ReadOnly: readOnly, WriteOnly: writeOnly,
		Patches: modes.patches, Previews: modes.previews, PreviewsPatches: modes.previewsPatches, DryRun: nil,
		Reread: func(ctx context.Context) (resourcev2.Record, error) {
			now, readErr := c.offeredAgain(ctx, source, stamp, digest, request)
			if readErr != nil {
				return resourcev2.Record{}, readErr
			}
			stamp = now.stamp
			record, readErr := c.readApplyBase(resourcev2.WithCatalogRevision(ctx, stamp.Revision), source, getter, descriptor, anyRevision)
			if readErr == nil {
				// What the plugin's refusal of the write is read against.
				stored = record
			}
			return record, readErr
		},
		Recheck: func(ctx context.Context, sent resourcev2.MutationRequest) error {
			now, recheckErr := c.offeredAgain(ctx, source, stamp, digest, sent)
			if recheckErr != nil {
				return recheckErr
			}
			stamp, verified = now.stamp, now.descriptor
			ctx = resourcev2.WithCatalogRevision(ctx, stamp.Revision)
			// The person may have answered long after the schema was read: a newer one may mark more.
			var seen []schemaSeen
			again, lost, why := c.applySchema(ctx, pluginID, provider, generation, request, stored.Representation, &seen)
			marks, marksErr := c.writeOnlyOf(ctx, pluginID, request, stored.Representation, again, lost, why)
			if marksErr != nil {
				return marksErr
			}
			if !reflect.DeepEqual(marks, writeOnly) {
				return errSchemaMoved
			}
			// The catalog read above can outlive the connection: the stamp is checked again after it, as delete's final fence does.
			if fenceErr := c.finalMutationFence(ctx, source, stamp); fenceErr != nil {
				return fenceErr
			}
			// Last: a newer schema can be published while the caller is rechecked.
			return c.checkSchemasSeen(ctx, pluginID, generation, request.Route, seen)
		},
		Dispatch: func(ctx context.Context, pass writegate.Pass, sent resourcev2.MutationRequest) (resourcev2.Record, error) {
			writer := mutator
			if sent.Patch != nil {
				writer = patchWriter{patcher: modes.patcher}
			}
			record, dispatchErr := c.dispatchMutation(resourcev2.WithCatalogRevision(ctx, stamp.Revision), pass, source, writer, sent, verified)
			// The write was sent: what does not say how it ended is not told with the sentence of a class alone, which would say that it was refused.
			written := applyWritten{sent: sent, stored: stored.Body, privacy: privacy}
			switch {
			case dispatchErr == nil || !actions.WriteUnsettled(dispatchErr):
			case actions.PluginAnswered(dispatchErr):
				// Why it failed is still said, beside that nobody knows.
				return record, actions.MayBeMade(applyProviderError(dispatchErr, written))
			default:
				dispatchErr = actions.MarkOutcomeUnknown(dispatchErr)
			}
			return record, applyProviderError(dispatchErr, written)
		},
		Release: release,
	}
	if modes.previews || modes.previewsPatches {
		plan.DryRun = func(ctx context.Context, sent resourcev2.MutationRequest) (resourcev2.Record, error) {
			record, dryErr := c.dryRunMutation(resourcev2.WithCatalogRevision(ctx, stamp.Revision), source, stamp, modes.previewer, applyWritten{sent: sent, stored: stored.Body, privacy: privacy}, descriptor)
			// The privacy rules are the read representation's: an answer of another cannot be read by them, so none of it is. Its revision is not compared:
			// it is of the record the write would store, and the expected revision sent with the dry run holds the concurrency.
			if dryErr == nil && record.Representation != stored.Representation {
				return resourcev2.Record{}, resourcev2.NewError("UNSUPPORTED", "The plugin's dry run answered another form of this object, so it cannot be shown.")
			}
			return record, dryErr
		}
	}
	return plan, nil
}

// writeOnlyOf is where a write of the object may touch a write-only value, as the schema that was read says (see
// [controller.applySchema]). A schema that cannot be read now takes back nothing of what an earlier reading of it marked.
// With no such reading of the type as it is now, what a write may touch cannot be said, and the write is refused; cause
// is why it could not be read, and a retry is asked for only where one may help.
func (c *controller) writeOnlyOf(ctx context.Context, pluginID string, request resourcev2.MutationRequest, representation resourcev2.Representation, schema *resourcecatalog.Schema, withheld bool, cause error) (resourcecatalog.WriteOnly, error) {
	var none resourcecatalog.WriteOnly
	if err := ctx.Err(); err != nil {
		return none, err
	}
	switch {
	case schema != nil:
		return schema.WriteOnly(ctx), nil
	case withheld:
		writeOnly, known := c.lastWriteOnly(pluginID, request.Route.Connection, request.Reference.Address.Type, representation)
		if !known {
			switch resourcev2.ErrorCode(cause) {
			case "", sourceReadUnavailableCode, sourceTimeoutCode, scopeCodeResetRequired:
				return none, resourcev2.NewError("UNAVAILABLE", "The schema could not be read, so this write cannot be checked. Try again.")
			}
			return none, resourcev2.NewError("UNSUPPORTED", "The schema of this type cannot be read, so this write cannot be checked.")
		}
		return writeOnly, nil
	}
	return none, nil
}

// applyWriteModes is how a plugin takes one update beyond a whole-object write.
type applyWriteModes struct {
	previewer                          resourcev2.DryRunMutator
	patcher                            resourcev2.PatchMutator
	previews, patches, previewsPatches bool
}

// applyModesOf reads the modes of an apply. Each needs all three: the plugin's handler, the trait the plugin states, and a capability that declares it
// for this object. A plugin whose type declares neither flag is asked nothing more than before.
func (c *controller) applyModesOf(ctx context.Context, source actionCatalogSource, stamp actions.Stamp, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest) (applyWriteModes, error) {
	var none applyWriteModes
	if !slices.ContainsFunc(descriptor.Capabilities, func(capability resourcev2.Capability) bool { return capability.DryRun || capability.Patch }) {
		return none, nil
	}
	features, err := c.providerFeatures(ctx, source.plugin, source.provider)
	if err != nil {
		return none, err
	}
	modes := none
	previewer, previews := source.provider.(resourcev2.DryRunMutator)
	patcher, patches := source.provider.(resourcev2.PatchMutator)
	previews = previews && features.Has(resourcev2.FeatureMutationDryRun)
	patches = patches && features.Has(resourcev2.FeatureMutationPatch)
	if !previews && !patches {
		return none, nil
	}
	catalog, err := currentDeleteCatalog(ctx, source, stamp)
	if err != nil {
		return none, err
	}
	declared := func(dryRun, patch bool) bool {
		probe := request
		probe.DryRun = dryRun
		if patch {
			// Admission reads only that there is a patch: the probe names no real field and is never sent.
			var none resourcev2.Value
			probe.Input = none
			probe.Patch = []resourcev2.FieldChange{{Path: resourcev2.FieldPath{"probe"}, Value: nil, Remove: true, Expected: nil, ExpectAbsent: false}}
		}
		_, admitErr := resourcev2.AdmitCatalogOperation(catalog, probe)
		return admitErr == nil
	}
	modes.previewer, modes.patcher = previewer, patcher
	modes.previews = previews && declared(true, false)
	modes.patches = patches && declared(false, true)
	modes.previewsPatches = previews && modes.patches && declared(true, true)
	return modes, nil
}

// patchWriter sends a patch where a write is dispatched: it reaches the plugin's MutatePatch and never its Mutate.
type patchWriter struct{ patcher resourcev2.PatchMutator }

func (w patchWriter) Mutate(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	return w.patcher.MutatePatch(ctx, request)
}

// dryRunMutation asks the plugin what a write would store, under the fences of the write itself. It is no write: nothing is observed, counted or recorded.
func (c *controller) dryRunMutation(ctx context.Context, source actionCatalogSource, stamp actions.Stamp, previewer resourcev2.DryRunMutator, written applyWritten, descriptor resourcev2.ResourceType) (resourcev2.Record, error) {
	var none resourcev2.Record
	if err := c.finalMutationFence(ctx, source, stamp); err != nil {
		return none, err
	}
	record, err := previewer.MutateDryRun(ctx, written.sent)
	if err != nil {
		return none, applyProviderError(err, written)
	}
	if err = resourcev2.ValidateOperationResult(written.sent, record, descriptor); err != nil {
		var unwritten applyWritten
		return none, applyProviderError(err, unwritten)
	}
	if record.Coverage.Kind != readCoverageComplete {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs the whole object, and the plugin's dry run returned part of it.")
	}
	return record, c.finalMutationFence(ctx, source, stamp)
}

// applySchema reads the declared schema of the applied type, for the privacy marks of its fields. A type that declares no schema has none, and only the
// host's rule of names and shapes applies (conceal.go), and so it is for a plugin that states that it resolves no schema: it marks nothing. A schema that
// could not be read for any other reason withholds every value (withheld is true): the host does not show a value it could not check, and err is why. An
// absent schema is trusted only from an answer that passed validation.
func (c *controller) applySchema(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, request resourcev2.MutationRequest, representation resourcev2.Representation, seen *[]schemaSeen) (*resourcecatalog.Schema, bool, error) {
	schemaRequest := resourcev2.SchemaRequest{Route: request.Route, Type: request.Reference.Address.Type, Target: resourcev2.SchemaTarget{Representation: &representation, Auxiliary: nil}}
	// A plugin that resolves no schema is asked all the same, so that marks which it does answer hold.
	unread := func(cause error) (*resourcecatalog.Schema, bool, error) {
		if resolvesNoSchema(ctx, &c.generations, generation, provider) {
			return nil, false, nil
		}
		return nil, true, cause
	}
	_, admitted, err := c.admitSchemaTarget(ctx, pluginID, provider, generation, schemaRequest)
	if err != nil {
		return unread(err)
	}
	resolution, err := admitted.entry.Resolve(ctx, schemaBindingSource(provider), schemaDocumentSource(provider, request.Route))
	if seen != nil && resolution.Observation != "" {
		*seen = append(*seen, schemaSeen{admitted: admitted, observation: resolution.Observation})
	}
	switch {
	case err == nil && resolution.Schema != nil:
		return resolution.Schema, false, nil
	case err == nil && resolution.Binding.State == editorStatusAbsent:
		return nil, false, nil
	default:
		return unread(err)
	}
}

// resolvesNoSchema says that one start of a plugin states that it resolves no schema: the start that was asked, whichever runs by now. It is false where the
// host cannot say.
func resolvesNoSchema(ctx context.Context, generations *generations, generation *pluginState, provider ResourceProvider) bool {
	generations.pluginsMu.RLock()
	features, ready := generation.features, generation.featuresReady
	generations.pluginsMu.RUnlock()
	if !ready {
		var err error
		if features, err = resourcev2.DetectFeatures(ctx, provider); err != nil {
			return false
		}
	}
	return !features.Has(resourcev2.FeatureSchemaResolver)
}

// coveredPlaces asks the host's one rule of what may be secret (see conceal.go) of an object of the applied type.
func coveredPlaces(ctx context.Context, schema *resourcecatalog.Schema) func(resourcev2.Value) ([][]string, error) {
	var places resourcecatalog.WriteOnly
	if schema != nil {
		places = schema.Sensitive(ctx)
		places.Closed = schema.ClosedPlaces(ctx, secretTextName)
	}
	return func(body resourcev2.Value) ([][]string, error) { return coveredOf(body, places) }
}

// applyScope is what the schema keeps from an apply at one pointer of the object: the catalog's scope of the pointer is sensitive. What a member's name or
// a value's shape keeps from it is the host's one rule of what may be secret (see [coveredPlaces]), which covers values and no path. The scope is the
// catalog's one privacy rule: a document it does not model, and a walk past its budget, which all the pointers of one apply share, hide every value.
type applyScope struct {
	privacy *resourcecatalog.PointerPrivacy // nil: the type declares no schema
	at      resourcecatalog.PrivacyScope
	depth   int
	secret  bool // a member on the way here has a secret's name, which hides no value: it keeps the keys beneath it from being named
}

func newApplyScope(ctx context.Context, schema *resourcecatalog.Schema) applyScope {
	scope := applyScope{privacy: nil, at: resourcecatalog.PrivacyScope{}, depth: 0, secret: false}
	if schema != nil {
		scope.privacy = resourcecatalog.NewPointerPrivacy(ctx, schema, resourcecatalog.DefaultPolicy())
		scope.at = scope.privacy.Root()
	}
	return scope
}

func (s applyScope) Member(token string) actions.ApplyScope {
	s.secret = s.secret || secretMemberName(token, s.depth)
	s.depth++
	if s.privacy != nil {
		s.at = s.privacy.Child(s.at, token)
	}
	return s
}

func (s applyScope) Secret() bool { return s.secret }

func (s applyScope) Hidden() bool {
	return s.privacy != nil && s.at.Sensitive()
}

func (s applyScope) Declares(name string) bool {
	return s.privacy != nil && s.privacy.Declares(s.at, name)
}

const applyConflictCode = "CONFLICT"

// applyWritten is a write a plugin was asked for, with what the host read and may show. It is zero where a refusal is of no write.
type applyWritten struct {
	sent    resourcev2.MutationRequest
	stored  resourcev2.Value
	privacy actions.ApplyScope
}

// applyProviderError replaces a plugin's refusal of an apply's read, dry run or write with the host's own sentence for its class. The plugin's sentence
// can echo what it was sent, which may hold a secret: it is neither shown nor logged. Its field map is dropped with it: the apply answers with the
// host's sentence only, and that sentence, for a conflict of a patch or a write refused as not valid, names fields of the host's own edit, by the
// host's own paths. A cancellation stays what it is.
func applyProviderError(err error, written applyWritten) error {
	said := applyProviderSentence(err, written)
	// The words change and the proof that nothing was written stays.
	if resourcev2.IsWriteRefused(err) {
		return resourcev2.WriteRefused(said)
	}
	return said
}

// applyProviderSentence is [applyProviderError] without the proof.
func applyProviderSentence(err error, written applyWritten) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	// Where the plugin says that the outcome is not known, its class says nothing: not that another wrote first, nor that the write was refused.
	if actions.OutcomeUnknown(err) {
		return actions.MarkOutcomeUnknown(resourcev2.NewError("PROVIDER_ERROR", "The plugin did not say whether the change was made."))
	}
	var reply *resourcev2.ResourceOperationError
	var fields map[string]string
	if errors.As(err, &reply) && reply != nil {
		fields = reply.Fields
	}
	code := resourcev2.ErrorCode(err)
	switch code {
	case applyConflictCode:
		return resourcev2.NewError(code, actions.ApplyConflictSentence(written.sent.Patch, fields, written.privacy))
	case scopeCodeInvalidRequest, "INVALID_INPUT":
		return resourcev2.NewError(code, actions.ApplyRefusalSentence(written.stored, written.sent, fields, written.privacy))
	case "":
		return resourcev2.NewError("PROVIDER_ERROR", "The plugin could not apply the change.")
	default:
		return resourcev2.NewError(code, apperror.WriteSentence("update", code))
	}
}

// readApplyBase reads the object a write replaces, as the caller, in the type's whole representation. The answer must be the whole object, at the expected
// revision where the request names one: the host never diffs or fences against a projection.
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
		var unwritten applyWritten
		return none, applyProviderError(err, unwritten)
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
	if mutation.ExpectedRevision != nil && *stored.SourceRevision != *mutation.ExpectedRevision {
		return none, resourcev2.NewError("CONFLICT", "The resource changed since it was read.")
	}
	return stored, nil
}
