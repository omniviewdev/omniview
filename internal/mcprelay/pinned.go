package mcprelay

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// observeTarget reads the object that a write names, as the host and for no agent, before a person is asked about it. The write is then for
// that object alone: it carries its incarnation, and the question says which one it is. A write that names another one, or none that is
// there, is refused. Where the plugin gives no identity the question says so, whatever the agent named.
func (r *Relay) observeTarget(ctx context.Context, tool ToolInfo, exact *resourceInvocation) error {
	binding := tool.Resource
	writes := binding.Operation == opResourceMutate && binding.Verb != string(resourcev2.OperationCreate) || binding.Operation == opResourceAction
	if tool.ReadOnly || !writes || exact.args.Reference == nil {
		return nil
	}
	now, err := r.readTarget(ctx, tool, exact)
	switch code := resourcev2.ErrorCode(err); {
	case code == codeNotFound:
		return errConsentNotThere
	case code == codeForbidden || code == codeUnsupported:
		return r.authority.pin(ctx, "", nil) // A credential may delete what it may not read.
	case err != nil:
		return actions.MCPPreflightError(err)
	}
	incarnation, revision := now.Reference.Incarnation, exact.args.ExpectedRevision
	if incarnation == nil || *incarnation == "" {
		return r.authority.pin(ctx, "", nil)
	}
	if named := exact.args.incarnation(); named != "" && named != *incarnation ||
		revision != nil && now.SourceRevision != nil && *revision != *now.SourceRevision {
		return errConsentNotThere
	}
	exact.observed = now
	exact.args.Reference = &resourcev2.ResourceReference{Address: exact.args.Reference.Address, Incarnation: incarnation}
	return r.authority.pin(ctx, *incarnation, createdAt(now.Body))
}

// checkTarget says, after the yes, that the object is still the one that the person was asked about, and that an update undoes nothing that
// was written meanwhile. The update is then held to the revision that was looked at here, so that nothing comes between.
func (r *Relay) checkTarget(ctx context.Context, tool ToolInfo, exact *resourceInvocation) error {
	if exact == nil || exact.observed == nil {
		return nil
	}
	now, err := r.readTarget(ctx, tool, exact)
	if resourcev2.ErrorCode(err) == codeNotFound {
		return errConsentReplaced
	}
	if err != nil {
		return actions.MCPPreflightError(err)
	}
	if now.Reference.Incarnation == nil || *now.Reference.Incarnation != exact.args.incarnation() {
		return errConsentReplaced
	}
	if tool.Resource.Operation == opResourceMutate && tool.Resource.Verb == verbUpdate {
		if exact.held && now.SourceRevision == nil {
			return errConsentReplaced // Nothing would hold the next try.
		}
		if input := exact.args.Input; undoes(input, withoutKept(exact.observed.Body, input), withoutKept(now.Body, input)) {
			return errConsentReplaced
		}
		if exact.args.ExpectedRevision == nil || exact.held {
			exact.args.ExpectedRevision, exact.held = now.SourceRevision, now.SourceRevision != nil
		}
	}
	return nil
}

// How often an update is tried again of an object that is written to between the look and the write, and how long all of that may take.
const (
	busyTries = 10
	busyFor   = 5 * time.Second
	busyPause = 20 * time.Millisecond
)

// dispatchHeld sends the write. One that the host held to a revision, and that came too late for it, is tried again after another look, as
// long as that finds nothing that the write would undo. A conflict says that nothing was written.
func (r *Relay) dispatchHeld(ctx context.Context, tool ToolInfo, exact *resourceInvocation) (any, error) {
	since := time.Now()
	for try := 1; ; try++ {
		value, err := dispatchBoundResource(ctx, r.connections, tool, exact)
		switch {
		case exact.observed != nil && tool.Resource.Operation == opResourceMutate && resourcev2.ErrorCode(err) == codeNotFound && !unknownEnd(err):
			return nil, errConsentReplaced // It went between the look and the write.
		case !exact.held || resourcev2.ErrorCode(err) != codeConflict || unknownEnd(err):
			return value, err
		case try == busyTries || time.Since(since) > busyFor:
			return nil, errConsentRestless
		}
		select {
		case <-ctx.Done():
			return nil, actions.MCPPreflightError(context.Cause(ctx))
		case <-time.After(busyPause):
		}
		if err = r.checkTarget(ctx, tool, exact); err != nil {
			return nil, err
		}
	}
}

// settleTries is how often a yes is held to a catalog that changes under the look.
const settleTries = 5

// settle holds a yes to what it was given for. The change is looked up anew, since a question may stand for long and the catalog of a living
// connection changes with every type that somebody adds: the same definition goes on, by the catalog and the plugin as they are now, and
// another one runs nothing. Then the object is looked at. What moves in between is looked at again.
func (r *Relay) settle(ctx context.Context, exact *resourceInvocation) (context.Context, error) {
	for try := 1; ; try++ {
		now, err := exact.again()
		if err != nil {
			return ctx, err
		}
		if !sameChange(exact.tool, now) {
			return ctx, errConsentChanged
		}
		if authority := now.Resource.Target.Authority; authority != exact.target.Authority {
			// The host takes no connection of a plugin that was started anew for the one before. The object says that it is: its incarnation is
			// looked at below, and without one nothing does.
			if exact.observed == nil {
				return ctx, errConsentChanged
			}
			reference := *exact.args.Reference
			reference.Address.Authority, exact.target.Authority = authority, authority
			exact.args.Reference = &reference
		}
		exact.tool = now
		ctx = resource.WithObservation(ctx, now.Resource.Observation)
		err = r.checkTarget(ctx, now, exact)
		if err == nil {
			return ctx, r.authority.adopt(ctx, now, now.Resource.invocationTarget(exact.args, exact.target))
		}
		if agentReplyCode(err) != codeResetRequired || try == settleTries {
			return ctx, err
		}
	}
}

// connectionReach is the host's own view of what a connection reaches (resource.Controller).
type connectionReach interface {
	ConnectionReach(pluginID, connectionID string) (system, login, noun string)
}

type reach struct{ system, login string }

func (r *Relay) reaches(pluginID, connectionID string) reach {
	host, ok := r.connections.(connectionReach)
	if !ok {
		return reach{system: "", login: ""}
	}
	system, login, _ := host.ConnectionReach(pluginID, connectionID)
	return reach{system: system, login: login}
}

// reachedNoun is the host's word for what a connection reaches.
func (r *Relay) reachedNoun(pluginID, connectionID string) string {
	if host, ok := r.connections.(connectionReach); ok {
		_, _, noun := host.ConnectionReach(pluginID, connectionID)
		return noun
	}
	return "cluster"
}

// offeredAgain finds the change that a person was asked about in the catalog of its connection as it is now. The host looks, for no agent.
// called is the tool of the agent's call, which its access is of.
func (r *Relay) offeredAgain(ctx context.Context, called, asked ToolInfo, route ResourceRoute, selection resourceActionSelection, reached reach) (ToolInfo, error) {
	host := invocation.HostContext(ctx)
	if _, lifetime := asked.Resource.Observation.Generation(); retiredLifetime(lifetime) {
		// A plugin that was started anew has none of its connections. This one ran when the person was asked, and a Disconnect since would
		// have ended the question.
		_, err := r.startFor(host, route.PluginID, route.Route.Connection, called) // A yes to the action is no press on Connect.
		switch {
		case resourcev2.ErrorCode(err) == codeConflict: // The host starts no connection that moved.
			return ToolInfo{}, movedQuestionError{why: "", reaches: r.reachedNoun(route.PluginID, route.Route.Connection)}
		case err != nil && resourcev2.ErrorCode(err) != codeUnsupported:
			return ToolInfo{}, errConsentUnread
		}
	}
	catalog, err := buildResourceCatalog(host, r.connections, []ResourceRoute{route},
		ResourceReaders{Logs: r.logs, LogsV2: r.logsV2, Metrics: r.metrics, Facts: r.facts}, selection)
	if err != nil {
		return ToolInfo{}, errConsentUnread
	}
	switch now := r.reaches(route.PluginID, route.Route.Connection); {
	case reached.system != "" && now.system != "" && now.system != reached.system:
		return ToolInfo{}, movedQuestionError{why: "", reaches: r.reachedNoun(route.PluginID, route.Route.Connection)}
	case reached.login != "" && now.login != "" && now.login != reached.login:
		return ToolInfo{}, errConsentChanged
	}
	finalizeCatalog(catalog)
	for _, tool := range catalog {
		was, is := asked.Resource, tool.Resource
		if is != nil && is.Type == was.Type && is.Operation == was.Operation && is.Verb == was.Verb && is.Action == was.Action {
			return tool, nil
		}
	}
	return ToolInfo{}, errConsentChanged // It is offered no more.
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

const metadataMember = "metadata"

// createdAt is when an object was made, where its body says that in the place of a Kubernetes object, else nil.
func createdAt(body resourcev2.Value) *time.Time {
	said := body.Map[metadataMember].Map["creationTimestamp"]
	at, err := time.Parse(time.RFC3339, cmp.Or(said.Timestamp, said.String))
	if err != nil {
		return nil
	}
	return &at
}

// withoutKept is the body of an object without what its server goes on to write by itself, where input leaves that out.
func withoutKept(body, input resourcev2.Value) resourcev2.Value {
	less := func(value, input resourcev2.Value, names ...string) resourcev2.Value {
		value.Map = maps.Clone(value.Map)
		for _, name := range names {
			if _, writes := input.Map[name]; !writes {
				delete(value.Map, name)
			}
		}
		return value
	}
	body = less(body, input, "status")
	if held, ok := body.Map[metadataMember]; ok {
		body.Map[metadataMember] = less(held, input.Map[metadataMember], "managedFields", "resourceVersion", "generation")
	}
	return body
}

// undoes says that writing input over an object takes back or takes away what somebody wrote to it between two reads.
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
		if writes && undoes(given, before, held) || !writes && (!had || !reflect.DeepEqual(before, held)) {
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
