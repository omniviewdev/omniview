package mcprelay

import (
	"context"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// observeTarget reads the object that a write names, as the host and for no agent, before a person is asked about it. The write is then for
// that object alone: it carries its incarnation, and the question says which one it is. A write that names another one, or none that is
// there, is refused. Where the plugin gives no identity, exact stays as it was.
func (r *Relay) observeTarget(ctx context.Context, tool ToolInfo, exact *resourceInvocation) error {
	binding := tool.Resource
	writes := binding.Operation == opResourceMutate && binding.Verb != string(resourcev2.OperationCreate) || binding.Operation == opResourceAction
	if tool.ReadOnly || !writes || exact.args.Reference == nil {
		return nil
	}
	now, err := r.readTarget(ctx, tool, exact)
	switch code := resourcev2.ErrorCode(err); {
	case code == "NOT_FOUND":
		return errConsentNotThere
	case code == codeForbidden || code == codeUnsupported:
		return nil // A credential may delete what it may not read.
	case err != nil:
		return actions.MCPPreflightError(err)
	}
	incarnation, revision := now.Reference.Incarnation, exact.args.ExpectedRevision
	if incarnation == nil || *incarnation == "" {
		return nil
	}
	if named := exact.args.incarnation(); named != "" && named != *incarnation ||
		revision != nil && now.SourceRevision != nil && *revision != *now.SourceRevision {
		return errConsentNotThere
	}
	exact.observed = now
	exact.args.Reference = &resourcev2.ResourceReference{Address: exact.args.Reference.Address, Incarnation: incarnation}
	return r.authority.pin(ctx, *incarnation)
}

// checkTarget says, after the yes, that the object is still the one that the person was asked about, and that an update undoes nothing that
// was written meanwhile. The update is then held to the revision that was looked at here, so that nothing comes between.
func (r *Relay) checkTarget(ctx context.Context, tool ToolInfo, exact *resourceInvocation) error {
	if exact == nil || exact.observed == nil {
		return nil
	}
	now, err := r.readTarget(ctx, tool, exact)
	if resourcev2.ErrorCode(err) == "NOT_FOUND" {
		return errConsentReplaced
	}
	if err != nil {
		return actions.MCPPreflightError(err)
	}
	if now.Reference.Incarnation == nil || *now.Reference.Incarnation != exact.args.incarnation() {
		return errConsentReplaced
	}
	if tool.Resource.Operation == opResourceMutate && tool.Resource.Verb == verbUpdate {
		if undoes(exact.args.Input, exact.observed.Body, now.Body) {
			return errConsentReplaced
		}
		if exact.args.ExpectedRevision == nil {
			exact.args.ExpectedRevision = now.SourceRevision
		}
	}
	return nil
}

// readTarget reads the object by its address, whichever one has that now.
func (r *Relay) readTarget(ctx context.Context, tool ToolInfo, exact *resourceInvocation) (*resourcev2.Record, error) {
	declared := tool.Resource.declared(exact.args)
	representation := declared.DefaultRepresentation
	if representation == "" && len(declared.Representations) == 1 {
		representation = declared.Representations[0].ID
	}
	if representation == "" || !slices.ContainsFunc(declared.Capabilities, func(c resourcev2.Capability) bool { return c.Operation == resourcev2.OperationGet }) {
		return nil, resourcev2.NewError(codeUnsupported, "The object cannot be read.")
	}
	read, err := r.connections.Get(invocation.HostContext(ctx), tool.PluginID, resource.HostGetRequest{TargetID: tool.MCPName, Request: resourcev2.GetRequest{
		Route: tool.Resource.Route, Reference: resourcev2.ResourceReference{Address: exact.args.Reference.Address, Incarnation: nil}, Representation: representation,
	}})
	return &read.Record, err
}

// undoes says that writing input over an object takes back what became of it between two reads. What input leaves out and the object had,
// such as the status that a controller goes on to write, is not looked at: the write is as it was when the person was asked.
func undoes(input, asked, now resourcev2.Value) bool {
	switch {
	case reflect.DeepEqual(asked, now) || reflect.DeepEqual(input, now):
		return false
	case input.Map != nil && asked.Map != nil && now.Map != nil:
		return undoesMember(input.Map, asked.Map, now.Map)
	case len(input.List) > 0 && len(input.List) == len(asked.List) && len(asked.List) == len(now.List):
		for i := range now.List {
			if undoes(input.List[i], asked.List[i], now.List[i]) {
				return true
			}
		}
		return false
	}
	return true
}

func undoesMember(input, asked, now map[string]resourcev2.Value) bool {
	for name, held := range now {
		given, writes := input[name]
		before, had := asked[name]
		if writes && undoes(given, before, held) || !writes && !had {
			return true
		}
	}
	for name := range asked {
		_, writes := input[name]
		if _, still := now[name]; writes && !still {
			return true
		}
	}
	return false
}
