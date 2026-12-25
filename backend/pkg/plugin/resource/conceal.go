package resource

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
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
//   - the name of a member on the way to it is one of a secret, by the rule of the host's other projections, but for
//     the name of a secret where a reference holds it (namesSecret);
//   - it is the value of an entry whose name or key is a secret's, or the argument after a flag that is one;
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
	found.walk(body, places.Paths, 0, places.Everything, false)
	if len(found.found) > maxCovered {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "This record has more values to cover than the host lists.")
	}
	return found.found, ctx.Err()
}

// maxCovered bounds the answer: past it a page draws nothing of the body.
const maxCovered = 5000

type concealer struct {
	found [][]string
	path  []string
}

// walk reads the members and the items of a value that lies depth steps from the root, where places lead on from. With
// secret, everything it holds may be. With reference, the value refers to a secret: it names one, and holds none in the
// members that do the naming.
func (c *concealer) walk(value resourcev2.Value, places [][]resourcecatalog.WriteOnlyStep, depth int, secret, reference bool) {
	// The list and the members are both read whatever the kind says, so that no value goes past unread.
	flagged := false
	for i := range value.List {
		beneath, marked := resourcecatalog.Under(places, depth, "", true)
		// The items of a list of references are references, and a text that a reference lists is none of its names.
		c.value(value.List[i], strconv.Itoa(i), beneath, depth+1, secret || marked || flagged || reference && len(value.List[i].Map) == 0, reference)
		text := value.List[i].String
		flagged = strings.HasPrefix(text, "-") && !strings.Contains(text, "=") && agentout.NamesPairValue(strings.TrimLeft(text, "-"))
	}
	paired := agentout.NamesPairValue(value.Map["name"].String) || agentout.NamesPairValue(value.Map["key"].String)
	for name, member := range value.Map {
		beneath, marked := resourcecatalog.Under(places, depth, name, false)
		covered := secret || marked || paired && name == "value" || namedPayload(name, member)
		if reference {
			covered = covered || !namesInReference(name, member.String)
		} else {
			covered = covered || secretMemberName(name, depth) && !namesSecret(name, member)
		}
		// What a reference holds is judged member by member.
		refers := !reference && refersToSecret(name) && len(member.Map) > 0
		if refers || !reference && namesSecrets(name, member) {
			covered = secret || marked
			refers = true
		}
		c.value(member, name, beneath, depth+1, covered, refers)
	}
}

func (c *concealer) value(value resourcev2.Value, step string, places [][]resourcecatalog.WriteOnlyStep, depth int, secret, reference bool) {
	c.path = append(c.path, step)
	defer func() { c.path = c.path[:len(c.path)-1] }()
	switch {
	case len(value.List) > 0 || len(value.Map) > 0:
		c.walk(value, places, depth, secret, reference)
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

var (
	dnsName   = regexp.MustCompile(`^[a-z0-9]([-.a-z0-9]{0,251}[a-z0-9])?$`)
	entryName = regexp.MustCompile(`^[-._a-zA-Z0-9]{1,253}$`)
)

// refersToSecret says that a member holds a reference to a secret, by its name.
func refersToSecret(name string) bool {
	normalized := normalizedMemberName(name)
	return strings.HasSuffix(normalized, "secretref") || strings.HasSuffix(normalized, "secretkeyref")
}

// namesInReference says that a member of such a reference holds the name of the secret, of its namespace or of one of
// its entries, and not a value of it.
func namesInReference(name, text string) bool {
	switch name {
	case "name", "namespace":
		return dnsName.MatchString(text)
	case "key":
		return entryName.MatchString(text)
	}
	return false
}

// namesSecrets says that a member is a list of references that each hold a name and nothing else, under the name of
// secrets: a list of the secrets an object uses.
func namesSecrets(name string, member resourcev2.Value) bool {
	if !strings.HasSuffix(normalizedMemberName(name), "secrets") || len(member.List) == 0 {
		return false
	}
	for _, item := range member.List {
		if len(item.Map) != 1 || !dnsName.MatchString(item.Map["name"].String) {
			return false
		}
	}
	return true
}

// namesSecret says that a member holds the name of a secret, as a secretName does.
func namesSecret(name string, member resourcev2.Value) bool {
	return strings.HasSuffix(normalizedMemberName(name), "secretname") && dnsName.MatchString(member.String)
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
	// A link's query is covered for a credential in it, not for being one: the rest of the link is judged without it.
	if address, err := url.Parse(text); err == nil && address.Host != "" && address.RawQuery != "" {
		if address.User != nil || carriesSecretQuery(address.Query()) {
			return true
		}
		address.RawQuery = ""
		text = address.String()
	}
	return serializedObject(text) || strings.Contains(text, "PRIVATE KEY-----") || addressWithPassword.MatchString(text) || agentout.Redact(text) != text
}

// carriesSecretQuery says that a query of a link holds a credential, by the name of a key or the shape of a value.
func carriesSecretQuery(query url.Values) bool {
	for key, values := range query {
		lower := strings.ToLower(key)
		if agentout.NamesPairValue(key) || lower == "key" || lower == "auth" || lower == "sig" || strings.Contains(lower, "signature") {
			return true
		}
		if slices.ContainsFunc(values, func(value string) bool { return agentout.Redact(value) != value }) {
			return true
		}
	}
	return false
}

// addressWithPassword is the address of a database as some drivers write it: user:password@tcp(host)/database.
var addressWithPassword = regexp.MustCompile(`[^\s:/@]+:[^\s@]+@(tcp|udp|unix)\(`)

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
