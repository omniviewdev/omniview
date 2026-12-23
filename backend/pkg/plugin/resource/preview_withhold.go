package resource

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PreviewWithholds says which values of a dry run are never told (see [actions.Host]): one under a member that names a
// secret, one at, beneath or above a place that the type's schema marks sensitive, and one that may be a secret by the
// rules of the params of a fix.
func (h actionHost) PreviewWithholds(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (func(path, value string) bool, error) {
	places, err := h.ctrl.previewPlaces(ctx, pluginID, request, descriptor)
	if err != nil {
		return nil, err
	}
	return withholdsValue(places), nil
}

// previewPlaces is the sensitive places of the type that is previewed, in any of its representations. Where a schema of
// it cannot be read now, every value may be at one. The schema is read as the host: the marks are metadata of the type.
func (c *controller) previewPlaces(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (resourcecatalog.WriteOnly, error) {
	var places resourcecatalog.WriteOnly
	typ := request.Reference.Address.Type
	if request.TypeTarget != nil {
		typ = request.TypeTarget.Type
	}
	if typ == "" || len(descriptor.Representations) == 0 || !c.resolvesSchemas(ctx, pluginID) {
		return places, nil
	}
	provider, generation, _, cleanup, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return places, err
	}
	defer cleanup()
	var named resourcev2.MutationRequest
	named.Route, named.Reference = request.Route, request.Reference
	named.Reference.Address.Type = typ
	for _, representation := range descriptor.Representations {
		schema, withheld, _ := c.applySchema(invocation.HostContext(ctx), pluginID, provider, generation, named, representation, nil)
		switch {
		case schema != nil:
			marked := schema.Sensitive(ctx)
			places.Everything = places.Everything || marked.Everything
			places.Paths = append(places.Paths, marked.Paths...)
		case withheld:
			places.Everything = true
		}
	}
	return places, ctx.Err()
}

// withholdsValue is the rule over the places: path is the JSON Pointer of the value in the object, and value its JSON
// text.
func withholdsValue(places resourcecatalog.WriteOnly) func(path, value string) bool {
	return func(path, value string) bool {
		if value == "" {
			return false
		}
		if places.Everything || pointsAtASecret(places, path) {
			return true
		}
		decoded, read := readDocument(value)
		walk := readWalk{looked: 0, read: 0, own: ""}
		return !read || walk.secretWhole(decoded, 0)
	}
}

// pointsAtASecret says the pointer goes through a member that names a secret, or leads at, beneath or above a place
// that is marked.
func pointsAtASecret(places resourcecatalog.WriteOnly, path string) bool {
	live := []resourcecatalog.WriteOnlyPlace{places.Root()}
	if path != "" {
		for segment := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
			name := strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
			if agentout.CredentialKey(name) {
				return true
			}
			var next []resourcecatalog.WriteOnlyPlace
			for _, place := range live {
				// A segment of digits may be an item of a list or a member of a map.
				candidates := []resourcecatalog.WriteOnlyPlace{place.Member(name, false)}
				if name == "-" || strings.Trim(name, "0123456789") == "" {
					candidates = append(candidates, place.Member(name, true))
				}
				for _, member := range candidates {
					if member.Marked() {
						return true
					}
					if member.Within() {
						next = append(next, member)
					}
				}
			}
			live = next
		}
	}
	return slices.ContainsFunc(live, resourcecatalog.WriteOnlyPlace.Within)
}
