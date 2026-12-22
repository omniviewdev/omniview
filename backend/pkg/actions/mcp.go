package actions

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// MCPConnectionID is the public argument for the advertised connection.
const MCPConnectionID = "connection_id"

const mcpInputArgument = "input"

// MCPResourceActionEligible restricts the grouped action tool to resource scopes.
func MCPResourceActionEligible(d *sdkaction.Descriptor) bool {
	return toolcatalog.Eligible(d) && (d.Scope == sdkaction.ScopeInstance || d.Scope == sdkaction.ScopeType)
}

// MCPConnectionActionEligible reports whether a connection or plugin action is offered to a finite MCP caller. Its plugin
// must have opted in: Presentation.Agent is a pointer to true. Nil is not enough for these two scopes, as it is for a
// resource action: such actions were written for a window, and an agent must not get one because a field was absent. A
// stream and an open-ui action are never offered. Like toolcatalog.Eligible it authorizes nothing.
func MCPConnectionActionEligible(d *sdkaction.Descriptor) bool {
	return toolcatalog.Eligible(d) && (d.Scope == sdkaction.ScopeConnection || d.Scope == sdkaction.ScopePlugin) &&
		d.Effect != sdkaction.EffectOpenUI && d.Presentation != nil && d.Presentation.Agent != nil && *d.Presentation.Agent
}

func mcpResourceActionRequiresIncarnation(d *sdkaction.Descriptor) bool {
	return d.Scope == sdkaction.ScopeInstance && (d.Effect == sdkaction.EffectWrite || d.Effect == sdkaction.EffectDestructive)
}

// ValidateMCPResourceActionIncarnation checks the identity required to bind an
// admitted instance change to its observed resource in History. The native
// provider must still fence the write against that exact incarnation.
func ValidateMCPResourceActionIncarnation(d *sdkaction.Descriptor, incarnation *string) error {
	if mcpResourceActionRequiresIncarnation(d) &&
		(incarnation == nil || *incarnation == "" || !graphhistory.ValidText(*incarnation)) {
		return resourcev2.NewError("INVALID_REQUEST", "Use the nonempty incarnation from the observed resource reference.")
	}
	return nil
}

// MCPHints describe an exact action to the model, not a policy classification.
type MCPHints struct {
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

// MCPHintsForDescriptor derives presentation hints from one descriptor.
func MCPHintsForDescriptor(d *sdkaction.Descriptor) MCPHints {
	return MCPHints{
		ReadOnly: d.Effect == sdkaction.EffectRead, Destructive: d.Effect == sdkaction.EffectDestructive,
		Idempotent: d.Idempotent, OpenWorld: d.OpenWorld,
	}
}

// MCPResourceAction is the projection of one admitted descriptor within the
// grouped resource catalog. Descriptor is the owned dispatch pin, not MCP input.
type MCPResourceAction struct {
	MCPHints
	Title       string
	Description string
	InputSchema map[string]any
	Descriptor  *sdkaction.Descriptor
}

// ProjectMCPResourceAction describes one admitted resource action for a route.
func ProjectMCPResourceAction(d *sdkaction.Descriptor, typ *resourcev2.ResourceType, target *resourcev2.ReadTarget) (MCPResourceAction, bool) {
	if !MCPResourceActionEligible(d) {
		var absent MCPResourceAction
		return absent, false
	}
	retained := d.Clone()
	label := agentout.Inline(retained.Label, agentout.LabelBytes)
	separator := ": "
	if label == "" {
		// An id that cleaning would change is not said in a title: the catalog entry's action member holds it exactly.
		label, separator = "action_"+retained.ID, " "
		if agentout.Inline(label, agentout.LabelBytes) != label {
			label = "action"
		}
	}
	hints := MCPHintsForDescriptor(&retained)
	// The provider's words, then how to write `input`. The id, the type and the
	// destructive mark are members of the catalog entry, not text. The host's
	// sentence is added after the cleaning and on a line of its own, so that no
	// words of a provider change it, whatever redacts the reply.
	description := "Values use canonical tagged resource Value encoding."
	if text := agentout.Description(retained.Description); text != "" {
		description = text + "\n" + description
	}
	return MCPResourceAction{
		MCPHints: hints, Title: agentout.Inline(typ.DisplayName, agentout.LabelBytes) + separator + label, Description: description,
		InputSchema: mcpResourceActionSchema(&retained, typ, target), Descriptor: &retained,
	}, true
}

func mcpResourceActionSchema(d *sdkaction.Descriptor, typ *resourcev2.ResourceType, target *resourcev2.ReadTarget) map[string]any {
	properties := map[string]any{
		MCPConnectionID:  mcpStringEnum([1]string{target.Route.Connection}),
		mcpInputArgument: MCPTaggedSchema(d.ParamsSchema),
	}
	var required []string
	if d.Scope == sdkaction.ScopeType {
		properties["scope"] = MCPResourceScopeSchema(typ.QueryDimensions)
		required = []string{MCPConnectionID, mcpInputArgument}
	} else {
		properties["reference"] = mcpResourceReferenceSchema(target, typ.IdentityDimensions, mcpResourceActionRequiresIncarnation(d))
		required = []string{MCPConnectionID, "reference", mcpInputArgument}
	}
	return mcpClosedObjectMap(properties, required)
}

type mcpActionDispatcher interface {
	Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
}

// MCPPreflightError attests a host validation refusal before native invocation.
func MCPPreflightError(err error) *apperror.AppError {
	problem := apperror.ForResource(err, "")
	problem.NotDispatched = true
	return problem
}

// DispatchMCPConnectionAction sends an exact, host-observed unary connection or plugin action through the native pipeline,
// for an agent's call. An action that borrows a connection runs on the route of the borrowed connection: the mark that says
// so is set here from the pinned descriptor, and the hub refuses a call whose resolved descriptor says otherwise, so the
// request cannot choose. The token is not made here: the hub mints it after the question for this call, and the plugin's
// handler never sees it.
func DispatchMCPConnectionAction(ctx context.Context, dispatcher mcpActionDispatcher, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	descriptor := request.ExpectedDescriptor
	if !MCPConnectionActionEligible(descriptor) {
		err := resourcev2.NewError("UNSUPPORTED", "Action is not available to agents.")
		return resourcev2.Value{}, MCPPreflightError(err)
	}
	request.ExpectedDescriptor = nil
	if err := resourcev2.ValidateActionDescriptorRequest(request, *descriptor, false); err != nil {
		return resourcev2.Value{}, MCPPreflightError(err)
	}
	request.ExpectedDescriptor = descriptor
	if borrows(descriptor) {
		ctx = WithBorrowedRoute(ctx)
	}
	return dispatcher.Action(ctx, pluginID, request)
}

// DispatchMCPResourceAction sends an exact, host-observed unary action through
// the native pipeline. The caller must retain its authorization and observation
// context; the pipeline rechecks both before reaching a provider.
func DispatchMCPResourceAction(ctx context.Context, dispatcher mcpActionDispatcher, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	descriptor := request.ExpectedDescriptor
	if !MCPResourceActionEligible(descriptor) {
		err := resourcev2.NewError("UNSUPPORTED", "Action is not available to agents.")
		return resourcev2.Value{}, MCPPreflightError(err)
	}
	if err := ValidateMCPResourceActionIncarnation(descriptor, request.Reference.Incarnation); err != nil {
		return resourcev2.Value{}, MCPPreflightError(err)
	}
	// Validate against the retained declaration, not against a second copy of
	// itself. The native pipeline still receives and checks the exact pin.
	request.ExpectedDescriptor = nil
	if err := resourcev2.ValidateActionDescriptorRequest(request, *descriptor, false); err != nil {
		return resourcev2.Value{}, MCPPreflightError(err)
	}
	request.ExpectedDescriptor = descriptor
	return dispatcher.Action(ctx, pluginID, request)
}
