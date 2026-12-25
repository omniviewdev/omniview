package resource

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
)

// This file is the one rule of what the host's pages may show unasked: a value that may be secret is covered until the
// person asks for it. A page asks ConcealedValues and keeps no rule of its own. A value may be secret when
//   - the type's schema marks its place: writeOnly, x-sensitive, or a password, binary or byte format;
//   - the name of a member on the way to it is one of a secret, by the rule of the host's other projections;
//   - it is text that holds a serialized object, whose members no rule of names or places has read; or
//   - it is text with the shape of a credential.
// It is a rule of names, marks and shapes, and not a guarantee: a secret in a plain sentence under a plain name is
// not found.

// ConcealedValues lists the values of a record of the type that a page covers, each as the steps to it from the root of
// the body: a member name for each object on the way, and an index for each list. It answers for a type whose schema
// the host has read, as the write-only values of the catalog do, and for no other: what the host has not judged is not
// shown.
func (c *controller) ConcealedValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, body resourcev2.Value) ([][]string, error) {
	if err := resourcev2.ValidateValue(body); err != nil {
		return nil, err
	}
	places, known := c.sensitivePlaces(pluginID, route.Connection, typ)
	if !known {
		return nil, resourcev2.NewError("FAILED_PRECONDITION", "The host has not read the schema of this type.")
	}
	found := concealer{found: [][]string{}, path: nil}
	found.walk(body, places.Paths, 0, places.Everything)
	return found.found, ctx.Err()
}

type concealer struct {
	found [][]string
	path  []string
}

// walk reads the members and the items of a value that lies depth steps from the root, where places lead on from. With
// secret, everything it holds may be.
func (c *concealer) walk(value resourcev2.Value, places [][]resourcecatalog.WriteOnlyStep, depth int, secret bool) {
	// The list and the members are both read whatever the kind says, so that no value goes past unread.
	for i := range value.List {
		beneath, marked := resourcecatalog.Under(places, depth, "", true)
		c.value(value.List[i], strconv.Itoa(i), beneath, depth+1, secret || marked)
	}
	for name, member := range value.Map {
		beneath, marked := resourcecatalog.Under(places, depth, name, false)
		c.value(member, name, beneath, depth+1, secret || marked || secretMemberName(name, depth) || namedPayload(name, member))
	}
}

func (c *concealer) value(value resourcev2.Value, step string, places [][]resourcecatalog.WriteOnlyStep, depth int, secret bool) {
	c.path = append(c.path, step)
	defer func() { c.path = c.path[:len(c.path)-1] }()
	switch {
	case len(value.List) > 0 || len(value.Map) > 0:
		c.walk(value, places, depth, secret)
	// Nothing, or yes and no, is no secret; an empty text and an empty group hold nothing to cover.
	case value.Kind == "null" || value.Kind == "bool" || value.Kind == "list" || value.Kind == "map":
	case value.Kind == "string":
		if value.String != "" && (secret || readsAsSecret(value.String)) {
			c.found = append(c.found, slices.Clone(c.path))
		}
	case secret:
		c.found = append(c.found, slices.Clone(c.path))
	}
}

// namedPayload says that a member deeper than the root is a payload as the root's is: it has the name of one, and holds
// text by name. A record that another record embeds has its payload there.
func namedPayload(name string, member resourcev2.Value) bool {
	if !payloadMemberName(normalizedMemberName(name), 0) || len(member.Map) == 0 {
		return false
	}
	for _, item := range member.Map {
		if item.Kind != "string" {
			return false
		}
	}
	return true
}

// readsAsSecret says that a text may be secret whatever its name.
func readsAsSecret(text string) bool {
	return serializedObject(text) || strings.Contains(text, "PRIVATE KEY-----") || agentout.Redact(text) != text
}

// serializedObject says that the text is JSON that holds an object with a member: a copy of a record, or a part of one,
// that was written into one value.
func serializedObject(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || text[0] != '{' && text[0] != '[' {
		return false
	}
	var decoded any
	if json.Unmarshal([]byte(text), &decoded) != nil {
		return false
	}
	return holdsMember(decoded)
}

func holdsMember(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		return len(v) > 0
	case []any:
		return slices.ContainsFunc(v, holdsMember)
	}
	return false
}
