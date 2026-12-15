package resource

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	deletePropagationFact = "delete.propagation"
	deleteFinalizersFact  = "delete.finalizers"
	deleteWarningsFact    = "delete.warnings"
	deleteDependentLink   = "delete.dependent"
	deleteEvidenceItems   = 16
	deleteEvidenceBytes   = 256
	// deleteEvidenceLimited is what the review says when what it lists, or what it could not list, is not the whole of what the provider and the graph hold of the resource.
	deleteEvidenceLimited = "Some provider deletion evidence could not be shown."
)

func deleteRepresentation(descriptor resourcev2.ResourceType) string {
	if descriptor.DefaultRepresentation != "" {
		return descriptor.DefaultRepresentation
	}
	if len(descriptor.Representations) == 1 {
		return descriptor.Representations[0].ID
	}
	return ""
}

// The native record can contradict the selected revision, but never replaces
// it. Delete-only grants still use the provider's exact mutation preconditions.
func (c *controller) observeDeleteRecord(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, mutation resourcev2.MutationRequest) (resourcev2.Record, error) {
	var record resourcev2.Record
	getter, ok := source.provider.(resourcev2.Getter)
	representation := deleteRepresentation(descriptor)
	if !ok || representation == "" {
		return record, nil
	}
	request := resourcev2.GetRequest{Route: mutation.Route, Reference: mutation.Reference, Representation: representation}
	if _, err := resourcev2.AdmitCatalogOperation(catalog, request); err != nil {
		return record, optionalDeleteReadError(err)
	}
	ctx, err := c.admit(ctx, "resource.Get", referenceTarget(source.plugin, request.Route, request.Reference))
	if err != nil {
		return record, optionalDeleteReadError(err)
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return record, err
	}
	ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(source.plugin, target, request.Reference))
	if err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = invocation.Recheck(ctx); err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = source.current(ctx); err != nil {
		return record, err
	}
	observed, err := getter.Get(ctx, request)
	if err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = invocation.Recheck(ctx); err != nil {
		return record, optionalDeleteReadError(err)
	}
	if err = source.current(ctx); err != nil {
		return record, err
	}
	if observed.Reference.Incarnation == nil || *observed.Reference.Incarnation != *mutation.Reference.Incarnation {
		return record, resourcev2.NewError("RESET_REQUIRED", "The selected resource incarnation changed.")
	}
	if err = resourcev2.ValidateOperationResult(request, observed, descriptor); err != nil {
		return record, err
	}
	if observed.SourceRevision != nil && *observed.SourceRevision != *mutation.ExpectedRevision {
		return record, resourcev2.NewError("CONFLICT", "The selected resource revision changed.")
	}
	return observed, nil
}

// errDeleteReadRefused is what an optional read of the review returns when the plugin or the caller's permission refused it. An optional read grants no mutation permission and
// fails nothing, and what it would have shown is missing from the review, which says so: it never reads as a resource with nothing to show.
var errDeleteReadRefused = errors.New("optional deletion read refused")

func optionalDeleteReadError(err error) error {
	switch apperror.ForResource(err, "").Code {
	case scopeCodeUnsupported, forbiddenCode:
		return errDeleteReadRefused
	default:
		return err
	}
}

type deletePreview struct {
	actions.DeleteEvidence
	limited   bool
	cited     map[string]struct{}
	inspected int
}

func (c *controller) readDeleteEvidence(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest, relationshipObservation Observation) (actions.DeleteEvidence, error) {
	var preview deletePreview
	derived, graph := deleteDependentsRule(source, descriptor)
	record, err := c.observeDeleteRecord(ctx, source, catalog, descriptor, request)
	switch {
	case errors.Is(err, errDeleteReadRefused):
		// What the read would have shown is missing, whatever the type names as dependents.
		preview.limited = true
	case err != nil:
		return preview.DeleteEvidence, err
	case record.SourceRevision == nil:
		// There is no record to review the resource by: the plugin gives none for the type, or the one it gives is bound to no revision, so that it cannot be taken for the resource that
		// was selected. What a type that names dependents would have shown through it is missing.
		preview.limited = derived || graph
	default:
		c.addDerivedDeleteEvidence(ctx, source, catalog, descriptor, record.Derived, &preview)
		preview.addRepresentationFinalizers(record)
		if graph {
			if err = c.readDeleteRelationships(ctx, source, catalog, descriptor, request, relationshipObservation, record, &preview); err != nil {
				return preview.DeleteEvidence, err
			}
		}
	}
	if preview.limited {
		preview.Warnings = append(preview.Warnings, deleteEvidenceLimited)
	}
	return preview.DeleteEvidence, nil
}

// deleteDependentsRule says how the review of a type learns what a deletion takes with the resource. The plugin may name the dependents with its record, which it does for a type that
// declares the link for it, and the host lists them from its graph for a type of a plugin that offers relationships and declares no such link. A type that has neither has no rule
// that names dependents: nothing is missing from its review when there are none to show. It answers whether the plugin names them with its record, and whether the graph lists them.
func deleteDependentsRule(source actionCatalogSource, descriptor resourcev2.ResourceType) (bool, bool) {
	_, relationships := source.provider.(resourcev2.RelationshipProvider)
	derived := slices.Contains(descriptor.Links, deleteDependentLink)
	return derived, relationships && !derived
}

// addDerivedDeleteEvidence adds what the plugin gave with its record: its facts, and the dependents it names. The evidence is the plugin's to give for the types that declare it, and
// one fact or link that the type does not declare makes all of it invalid: none of it is shown, and the review says that it is missing.
func (c *controller) addDerivedDeleteEvidence(
	ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, derived *resourcev2.DerivedFacts, preview *deletePreview,
) {
	if derived == nil {
		return
	}
	if resourcev2.ValidateDerivedFacts(descriptor, *derived) != nil {
		preview.limited = true
		return
	}
	preview.addFacts(derived.Facts)
	for _, link := range derived.Links {
		if link.Relation == deleteDependentLink && !c.addDeleteDependent(ctx, source, catalog, preview, link.Target, link.UID) {
			return
		}
	}
}

// addRepresentationFinalizers adds the finalizers that the representation of a record names. Kubernetes already declares its versioned representation, which supplies finalizers
// without requiring a new SDK field or copying source bodies.
func (p *deletePreview) addRepresentationFinalizers(record resourcev2.Record) {
	if len(p.Finalizers) != 0 || !strings.HasPrefix(record.Representation.ID, "kubernetes.object.v1/") {
		return
	}
	p.addFinalizers(record.Body.Map["metadata"])
	if record.Body.Map["kind"].String == "Namespace" {
		p.addFinalizers(record.Body.Map["spec"])
	}
}

func (p *deletePreview) addFacts(facts map[string]resourcev2.FactValue) {
	if propagation := facts[deletePropagationFact].String; propagation != nil {
		p.Propagation = p.publicText(*propagation)
	}
	for _, text := range facts[deleteFinalizersFact].Strings {
		p.appendText(&p.Finalizers, text)
	}
	for _, text := range facts[deleteWarningsFact].Strings {
		p.appendText(&p.Warnings, text)
	}
}

func (p *deletePreview) addFinalizers(object resourcev2.Value) {
	for i, value := range object.Map["finalizers"].List {
		if i >= deleteEvidenceItems || len(p.Finalizers) >= deleteEvidenceItems {
			p.limited = true
			return
		}
		if value.Kind != relatedFieldString {
			p.limited = true
			continue
		}
		p.appendText(&p.Finalizers, value.String)
	}
}

func (p *deletePreview) appendText(values *[]string, text string) {
	if len(*values) >= deleteEvidenceItems {
		p.limited = true
		return
	}
	if public := p.publicText(text); public != "" && !slices.Contains(*values, public) {
		*values = append(*values, public)
	}
}

func (p *deletePreview) publicText(text string) string {
	if len(text) <= deleteEvidenceBytes {
		if clean, ok := apperror.PublicText(text, deleteEvidenceBytes); ok && clean == text {
			return text
		}
	}
	p.limited = true
	return ""
}

// readDeleteRelationships lists what the host's own graph says the resource owns, which a deletion of it takes with it: the members whose owner references name it, read
// from the connection as it is now. The plugin is not asked: what it resolves is its own word, and the host can say what it reads. A graph that cannot vouch for the list
// (the plugin refused to list a type that holds such references, or a bound cut the read) says so with the mark of a list that could not be shown, never with a short list.
func (c *controller) readDeleteRelationships(
	ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest, observation Observation,
	record resourcev2.Record, preview *deletePreview,
) error {
	live := c.live.Load()
	if live == nil || observation.admission.generation == nil {
		// The graph cannot be asked, for want of the walk or of the observation of the catalog that the review is of: what it would have listed is missing.
		preview.limited = true
		return nil
	}
	ctx = WithObservation(ctx, observation)
	owned, complete, err := live.Owned(ctx, source.plugin, source.route, record.Reference, deleteEvidenceItems)
	if err != nil {
		// Relationship discovery is optional and does not authorize deletion, and whatever stopped it, the review does not read as if the resource owned nothing.
		preview.limited = true
		return nil //nolint:nilerr // the failure of an optional read is said in the mark of the review and fails nothing
	}
	// The members are listed by the name of the resource. They are its members only if the resource that was selected stood while they were listed: one that was replaced has the
	// members of its replacement listed under its name. It is read again, and a resource that is not the one selected fails the review, as it does when the first read finds it so.
	again, err := c.observeDeleteRecord(ctx, source, catalog, descriptor, request)
	if errors.Is(err, errDeleteReadRefused) || (err == nil && again.SourceRevision == nil) {
		preview.limited = true
		return nil
	}
	if err != nil {
		return err
	}
	for _, reference := range owned {
		if !c.addDeleteDependent(ctx, source, catalog, preview, reference, "") {
			return nil
		}
	}
	preview.limited = preview.limited || !complete
	return nil
}

func (c *controller) addDeleteDependent(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, preview *deletePreview, reference resourcev2.ResourceReference, uid string) bool {
	if preview.inspected >= deleteEvidenceItems {
		preview.limited = true
		return false
	}
	preview.inspected++
	if reference.Incarnation == nil && uid != "" {
		reference.Incarnation = new(uid)
	}
	key, err := resourcev2.AddressKey(reference.Address)
	if err != nil || reference.Incarnation == nil {
		preview.limited = true
		return true
	}
	if _, seen := preview.cited[key]; seen {
		return true
	}
	if !c.admitDeleteDependent(ctx, source, catalog, reference) {
		preview.limited = true
		return true
	}
	if preview.cited == nil {
		preview.cited = make(map[string]struct{})
	}
	preview.cited[key] = struct{}{}
	preview.Dependents = append(preview.Dependents, reference)
	return true
}

func (c *controller) admitDeleteDependent(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, reference resourcev2.ResourceReference) bool {
	c.pluginsMu.RLock()
	current := c.referenceCurrentLocked(source.plugin, source.route, reference)
	c.pluginsMu.RUnlock()
	if !current {
		return false
	}
	var representation string
	for _, candidate := range catalog.Types {
		if candidate.Type == reference.Address.Type {
			representation = deleteRepresentation(candidate)
			break
		}
	}
	request := resourcev2.GetRequest{Route: source.route, Reference: reference, Representation: representation}
	descriptor, err := resourcev2.AdmitCatalogOperation(catalog, request)
	if err != nil {
		return false
	}
	ctx, err = c.admit(ctx, "resource.Get", referenceTarget(source.plugin, request.Route, request.Reference))
	if err != nil {
		return false
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return false
	}
	ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(source.plugin, target, reference))
	return err == nil && invocation.Recheck(ctx) == nil
}
