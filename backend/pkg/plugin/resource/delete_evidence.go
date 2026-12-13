package resource

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	deletePropagationFact = "delete.propagation"
	deleteFinalizersFact  = "delete.finalizers"
	deleteWarningsFact    = "delete.warnings"
	deleteDependentLink   = "delete.dependent"
	deleteEvidenceItems    = 16
	deleteEvidenceBytes    = 256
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
func (c *controller) observeDeleteRecord(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, mutation resourcev2.MutationRequest) (record resourcev2.Record, _ error) {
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

func optionalDeleteReadError(err error) error {
	switch apperror.ForResource(err, "").Code {
	case "UNSUPPORTED", "FORBIDDEN":
		return nil // An optional read grants no mutation permission.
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

func (c *controller) readDeleteEvidence(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest, relationshipObservation *Observation) (*actions.DeleteEvidence, error) {
	record, err := c.observeDeleteRecord(ctx, source, catalog, descriptor, request)
	if err != nil || record.SourceRevision == nil {
		return nil, err
	}
	var preview deletePreview
	if record.Derived != nil && resourcev2.ValidateDerivedFacts(descriptor, *record.Derived) == nil {
		preview.addFacts(record.Derived.Facts)
		for _, link := range record.Derived.Links {
			if link.Relation == deleteDependentLink && !c.addDeleteDependent(ctx, source, catalog, &preview, link.Target, link.UID) {
				break
			}
		}
	}
	// Kubernetes already declares this versioned representation. It supplies
	// finalizers without requiring a new SDK field or copying source bodies.
	if len(preview.Finalizers) == 0 && strings.HasPrefix(record.Representation.ID, "kubernetes.object.v1/") {
		preview.addFinalizers(record.Body.Map["metadata"])
		if record.Body.Map["kind"].String == "Namespace" {
			preview.addFinalizers(record.Body.Map["spec"])
		}
	}
	if relationshipObservation != nil {
		c.readDeleteRelationships(WithObservation(ctx, *relationshipObservation), source, catalog, record, &preview)
	}
	if preview.limited {
		preview.Warnings = append(preview.Warnings, "Some provider deletion evidence could not be shown.")
	}
	if preview.Propagation == "" && len(preview.Finalizers)+len(preview.Dependents)+len(preview.Warnings) == 0 {
		return nil, nil
	}
	return &preview.DeleteEvidence, nil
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
		if value.Kind != "string" {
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
	if text := p.publicText(text); text != "" && !slices.Contains(*values, text) {
		*values = append(*values, text)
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

func (c *controller) readDeleteRelationships(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, record resourcev2.Record, preview *deletePreview) {
	request := resourcev2.GetRequest{Route: source.route, Reference: record.Reference, Representation: record.Representation.ID}
	relationships, err := c.ResolveRelationships(ctx, source.plugin, request)
	if err != nil {
		// Relationship discovery is optional and does not authorize deletion.
		preview.limited = preview.limited || optionalDeleteReadError(err) != nil
		return
	}
	for _, relationship := range relationships {
		if relationship.Descriptor.Type != resourcev2.RelOwns || relationship.Descriptor.Direction != resourcev2.EdgeOutgoing {
			continue
		}
		for _, target := range relationship.Targets {
			if target.Route == source.route && !c.addDeleteDependent(ctx, source, catalog, preview, target.Reference, "") {
				return
			}
		}
	}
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
	key, err := registry.CanonicalAddressKey(reference.Address)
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
