package actions

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Target is the one thing an action is run on: a resource, the type of resources, a
// connection or a plugin. It holds what a graph result, a signals subject or a finding's
// subject holds (the Subject), and adds the plugin that owns it and, for a type action,
// the type. Every caller names its target this way, and Request and Invocation make the
// request that the plugin is sent and the target that the host admits the run for.
type Target struct {
	PluginID string
	// Subject names the route and the resource. A nil Reference makes the target a
	// connection (or, with an empty Route, a plugin). Part narrows what is meant for a
	// caller that draws it: the plugin is not sent it and no run records it, because an
	// ActionRequest has no member for it.
	resourcev2.Subject
	// TypeTarget is set for a type action and never with a Reference.
	TypeTarget *resourcev2.TypeActionTarget
}

// TargetOfRequest returns the target that a request is about. A zero Reference is no
// reference. A request that names both a type and a resource keeps both, so that Validate
// refuses it as the SDK does.
func TargetOfRequest(pluginID string, request resourcev2.ActionRequest) Target {
	target := Target{PluginID: pluginID, Subject: routeSubject(request.Route), TypeTarget: request.TypeTarget}
	if !zeroReference(request.Reference) {
		target.Reference = &request.Reference
	}
	return target
}

// zeroReference reports whether r names no object, as the Reference of an action that is
// not an instance action does.
func zeroReference(r resourcev2.ResourceReference) bool {
	a := r.Address
	return a.Provider == "" && a.Authority == "" && a.Type == "" && a.ID == "" && len(a.Scope) == 0 && r.Incarnation == nil
}

// routeSubject is the subject that names a connection and nothing in it.
func routeSubject(route resourcev2.AccessRoute) resourcev2.Subject {
	return resourcev2.Subject{Route: route, Reference: nil, Part: nil}
}

// pluginTarget is the target of an action of the plugin itself: no route, no resource.
func pluginTarget(pluginID string) Target {
	return Target{PluginID: pluginID, Subject: routeSubject(resourcev2.AccessRoute{Connection: ""}), TypeTarget: nil}
}

// Scope is the scope of the actions that the target takes, as ActionRequest.Scope tells
// it for the request that Request builds.
func (t Target) Scope() sdkaction.Scope {
	return t.bare().Scope()
}

// bare is the request of the target with no action and no input.
func (t Target) bare() resourcev2.ActionRequest {
	var request resourcev2.ActionRequest
	request.Route, request.TypeTarget = t.Route, t.TypeTarget
	if t.Reference != nil {
		request.Reference = *t.Reference
	}
	return request
}

// Request is the request that runs the action on the target. It sets neither the
// expected descriptor nor an operation ID: the host sets them after it resolves the action.
func (t Target) Request(action string, input resourcev2.Value) resourcev2.ActionRequest {
	request := t.bare()
	request.Action, request.Input = action, input
	return request
}

// Invocation is the target that the host admits a run of the action for: the connection,
// the resource or the type that the action is about, and the action's id, in the words
// the policy is written in. A type target wins over a reference, as it does for the request.
func (t Target) Invocation(action string) invocation.Target {
	if typeTarget := t.TypeTarget; typeTarget != nil {
		encoded, _ := json.Marshal(typeTarget.Scope)
		return invocation.Target{
			Provider: t.PluginID, Connection: t.Route.Connection, ResourceType: typeTarget.Type,
			Object: "", Action: action, Scope: map[string]string{
				"query-scope": string(encoded), invocationAuthority: typeTarget.Authority,
			},
		}
	}
	if reference := t.Reference; reference != nil {
		out := invocation.ResourceTarget(t.PluginID, t.Route.Connection, reference.Address)
		out.Action = action
		return out
	}
	return invocation.Target{
		Provider: t.PluginID, Connection: t.Route.Connection, ResourceType: "", Object: "", Action: action, Scope: nil,
	}
}

// Validate refuses a target that no request could name: the subject by the SDK's rules
// (the bound of the part included), a type target beside a reference, and a type target
// the SDK refuses. A plugin target holds no route, no reference and no part. The answer is
// one INVALID_REQUEST error with one sentence, whatever the cause: it repeats nothing of
// the target. No request the SDK accepts is refused.
func (t Target) Validate() error {
	if t.check() != nil {
		return resourcev2.NewError("INVALID_REQUEST", "The action target is not valid.")
	}
	return nil
}

func (t Target) check() error {
	switch t.Scope() {
	case sdkaction.ScopePlugin:
		if t.Reference != nil || t.Part != nil {
			return resourcev2.NewError("INVALID_REQUEST", "A plugin action target holds no reference or part.")
		}
		return nil
	case sdkaction.ScopeType:
		if t.Reference != nil {
			return resourcev2.NewError("INVALID_REQUEST", "An action target is a type or a resource, not both.")
		}
		if err := resourcev2.ValidateSubject(t.Subject); err != nil {
			return err
		}
		for _, text := range []string{t.TypeTarget.Provider, t.TypeTarget.Authority, t.TypeTarget.Type} {
			if text == "" || !utf8.ValidString(text) {
				return resourcev2.NewError("INVALID_REQUEST", "A type action target names a provider, an authority and a type.")
			}
		}
		return resourcev2.ValidateScope(t.TypeTarget.Scope)
	case sdkaction.ScopeInstance, sdkaction.ScopeConnection:
	}
	return resourcev2.ValidateSubject(t.Subject)
}
