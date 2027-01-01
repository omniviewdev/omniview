package resource

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// This file is the one rule of what the host's pages may show unasked: a value that may be secret is covered until the
// person asks for it. A page asks ConcealedValues and keeps no rule of its own. A value may be secret when
//   - the type's schema marks its place: writeOnly, x-sensitive, or a password, binary or byte format;
//   - the name of a member on the way to it is one of a secret, by the rule of the host's other projections, but for
//     the name of a secret where a reference holds it (namesSecret). Where a name is the only reason, a text that is one
//     of the closed list its own place has in the type's schema (resourcecatalog.ClosedPlaces) is shown all the same:
//     such a text is a setting, as required or optional (see cover); and so are the names that an object holds which the
//     schema declares to be a selector of a secret (namesInSelector), and a declared secretName (namesBySecretName);
//   - it is the value of an entry whose name or key is a secret's, or the argument after a flag that is one;
//   - it is text that holds a serialized object, whose members no rule of names or places has read; or
//   - it is text with the shape of a credential.
// It is a rule of names, marks and shapes, and not a guarantee: a secret in a plain sentence under a plain name is
// not found.

// Concealed is what a page is told of one record: the values it covers, and the names that are the type's own. Each is
// the steps to it from the root of the body: a member name for each object on the way, and an index for each list.
type Concealed struct {
	Covered [][]string `json:"covered"`
	// Declared are the members whose name the schema declares. Any other name is a key of a value, which a page draws as
	// it is written.
	Declared [][]string `json:"declared"`
}

// ConcealedValues answers for a type whose schema the host has read, as the write-only values of the catalog do, and for
// a plugin that resolves no schema, which marks nothing: of its values the names and shapes alone say what may be
// secret. It answers for no other: what the host has not judged is not shown.
func (c *controller) ConcealedValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, body resourcev2.Value) (Concealed, error) {
	var none Concealed
	if err := resourcev2.ValidateValue(body); err != nil {
		return none, err
	}
	places, schema, known := c.sensitivePlaces(pluginID, route.Connection, typ)
	if !known && c.resolvesSchemas(ctx, pluginID) {
		return none, errUnreadSchema()
	}
	covered, err := coveredOf(body, places)
	if err != nil {
		return none, err
	}
	declared := [][]string{}
	if schema != nil {
		// One budget is spent on all the names of a record, so it is wider than that of one pointer.
		policy := resourcecatalog.DefaultPolicy()
		policy.MaxNavigationVisits = maxNameVisits
		privacy := resourcecatalog.NewDeclaredNames(ctx, schema, policy)
		declared = declaredNames(privacy, privacy.Root(), body, nil, declared)
	}
	return Concealed{Covered: covered, Declared: declared}, ctx.Err()
}

func errUnreadSchema() error {
	return resourcev2.NewError("UNAVAILABLE", "The host has not read the schema of this type.")
}

func coveredOf(body resourcev2.Value, places resourcecatalog.WriteOnly) ([][]string, error) {
	found := concealer{found: [][]string{}, path: nil}
	at, secret := rootOf(places)
	found.walk(body, at, 0, secret, false)
	if len(found.found) > maxCovered {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "This record has more values to cover than the host lists.")
	}
	return found.found, nil
}

// declaredNames adds to found the members beneath value whose name the schema declares, up to the bound of an answer.
func declaredNames(privacy *resourcecatalog.PointerPrivacy, at resourcecatalog.PrivacyScope, value resourcev2.Value, path []string, found [][]string) [][]string {
	for i := range value.List {
		if len(found) >= maxCovered {
			return found
		}
		step := strconv.Itoa(i)
		found = declaredNames(privacy, privacy.Child(at, step), value.List[i], append(path, step), found)
	}
	for name, member := range value.Map {
		if len(found) >= maxCovered {
			return found
		}
		if privacy.Declares(at, name) {
			found = append(found, append(slices.Clone(path), name))
		}
		if len(member.Map) > 0 || len(member.List) > 0 {
			found = declaredNames(privacy, privacy.Child(at, name), member, append(path, name), found)
		}
	}
	return found
}

// The members that name what an entry or a reference holds, and the kind of yes and no.
const (
	memberName       = "name"
	memberKey        = "key"
	memberSecretName = "secretName"
	valueKindBool    = "bool"
)

// maxCovered bounds the answer: past it a page draws nothing of the body.
const maxCovered = 5000

// maxNameVisits bounds the reading of a schema for the names of one record.
const maxNameVisits = 1 << 17

type concealer struct {
	found [][]string
	path  []string
}

// place is what a type's schema says of where a walk of a record stands.
type place struct {
	marked [][]resourcecatalog.WriteOnlyStep // the marked places that lead on from here
	closed *resourcecatalog.ClosedPlaces     // the closed lists and objects here and beneath
	// selected says that the text here is a name that a selector of a secret holds.
	selected bool
}

// cover is why a value is covered, which says what may still show a text of it.
type cover uint8

const (
	uncovered cover = iota
	// coveredByName is covered for the name of a member alone, its own or of one above it: a text of the closed list of
	// its own place is shown.
	coveredByName
	// coveredByMore is covered for more than a name, or for less than all is known: nothing of the schema shows it. A
	// mark, the value of a pair, the argument after a flag, a payload and what a reference holds beside its names are so.
	coveredByMore
)

// rootOf is the place of a whole record, and why all of it is covered where the schema marks the record itself.
func rootOf(places resourcecatalog.WriteOnly) (place, cover) {
	at := place{marked: places.Paths, closed: places.Closed, selected: false}
	if places.Everything {
		return at, coveredByMore
	}
	return at, uncovered
}

// walk reads the members and the items of a value that lies depth steps from the root, at a place. With
// secret, everything it holds may be. With reference, the value refers to a secret: it names one, and holds none in the
// members that do the naming.
func (c *concealer) walk(value resourcev2.Value, at place, depth int, secret cover, reference bool) {
	// The list and the members are both read whatever the kind says, so that no value goes past unread.
	c.items(value.List, at, depth, secret, reference)
	c.members(value.Map, at, depth, secret, reference)
}

func (c *concealer) items(list []resourcev2.Value, at place, depth int, secret cover, reference bool) {
	for i := range list {
		beneath, covered := judgeItem(list, i, at, depth, secret, reference)
		c.value(list[i], strconv.Itoa(i), beneath, depth+1, covered, reference)
	}
}

// judgeItem says whether the item at i of a list may be secret, and what the schema says of its place.
func judgeItem(list []resourcev2.Value, i int, at place, depth int, secret cover, reference bool) (place, cover) {
	beneath, marked := resourcecatalog.Under(at.marked, depth, "", true)
	flagged := i > 0 && agentout.FlagNamesNext(list[i-1].String)
	// The items of a list of references are references, and a text that a reference lists is none of its names.
	if marked || flagged || reference && len(list[i].Map) == 0 {
		secret = coveredByMore
	}
	return place{marked: beneath, closed: at.closed.Item(), selected: false}, secret
}

func (c *concealer) members(members map[string]resourcev2.Value, at place, depth int, secret cover, reference bool) {
	for name, member := range members {
		beneath, covered, refers := judgeMember(members, name, member, at, depth, secret, reference)
		c.value(member, name, beneath, depth+1, covered, refers)
	}
}

// judgeMember says whether a member may be secret, by its name, its place and what stands beside it, what the schema
// says of its place, and whether it refers to a secret.
func judgeMember(
	members map[string]resourcev2.Value, name string, member resourcev2.Value, at place, depth int, secret cover, reference bool,
) (place, cover, bool) {
	under, marked := resourcecatalog.Under(at.marked, depth, name, false)
	beneath := place{
		marked: under, closed: at.closed.Member(name),
		selected: member.Kind == valueKindString &&
			(namesInSelector(at.closed.DeclaredOnly(), name, member.String) || namesBySecretName(at.closed.DeclaredOnly(), name, member.String)),
	}
	if marked {
		secret = coveredByMore
	}
	// What a reference holds is judged member by member.
	refers := !reference && refersToSecret(name) && len(member.Map) > 0
	if refers || !reference && namesSecrets(name, member) {
		return beneath, secret, true
	}
	switch {
	case holdsPairSecret(name, members),
		namedPayload(name, member), payloadMemberName(normalizedMemberName(name), depth),
		reference && !namesInReference(name, member.String):
		secret = coveredByMore
	case !reference && secretMemberName(name, depth) && !namesSecret(name, member):
		secret = max(secret, coveredByName)
	}
	return beneath, secret, refers
}

// holdsPairSecret says that name is the value of a pair among members whose label names a secret (see [agentout.PairLabel]).
func holdsPairSecret(name string, members map[string]resourcev2.Value) bool {
	if !agentout.PairValue(name) {
		return false
	}
	for beside, member := range members {
		if agentout.PairLabel(beside) && agentout.NamesPairValue(member.String) {
			return true
		}
	}
	return false
}

// coverFields takes out of body every value that may be secret at or beneath the fields, each the steps to one from the
// root, with `*` for each item of a list, and answers their RFC 6901 pointers. It judges them by the whole body, and
// reads nothing of it beside the way to each field and what the field holds.
func coverFields(body *resourcev2.Value, fields [][]string, places resourcecatalog.WriteOnly) []string {
	// Every field is judged before any is emptied: what one value is depends on what stands beside it.
	// The path is one for all the fields: nothing is made for a value that holds nothing to cover, which most of a list's are.
	found := concealer{found: nil, path: make([]string, 0, maxFieldSteps)}
	at, secret := rootOf(places)
	for _, steps := range fields {
		found.field(*body, steps, at, secret, false)
	}
	var covered []string
	for _, path := range found.found {
		setNull(body, path)
		covered = append(covered, coveredPointer(path))
	}
	return covered
}

// coveredPointer is the RFC 6901 pointer of the steps to a covered value.
func coveredPointer(steps []string) string {
	var pointer strings.Builder
	for _, step := range steps {
		pointer.WriteByte('/')
		pointer.WriteString(strings.ReplaceAll(strings.ReplaceAll(step, "~", "~0"), "/", "~1"))
	}
	return pointer.String()
}

// maxFieldSteps is as deep as the field of a list commonly lies. A deeper one makes the path grow.
const maxFieldSteps = 8

// field finds the values to cover at or beneath the steps from value, which lies as deep as the path is long.
func (c *concealer) field(value resourcev2.Value, steps []string, at place, secret cover, reference bool) {
	step, depth := steps[0], len(c.path)
	if member, ok := value.Map[step]; ok {
		beneath, covered, refers := judgeMember(value.Map, step, member, at, depth, secret, reference)
		c.stepInto(member, step, steps[1:], beneath, covered, refers)
		return
	}
	first, end := 0, len(value.List)
	if step != anyElement {
		i, err := strconv.Atoi(step)
		if err != nil || i < 0 || i >= end {
			return
		}
		first, end = i, i+1
	}
	for i := first; i < end; i++ {
		beneath, covered := judgeItem(value.List, i, at, depth, secret, reference)
		c.stepInto(value.List[i], strconv.Itoa(i), steps[1:], beneath, covered, reference)
	}
}

func (c *concealer) stepInto(value resourcev2.Value, step string, rest []string, at place, secret cover, reference bool) {
	if len(rest) == 0 {
		c.value(value, step, at, len(c.path)+1, secret, reference)
		return
	}
	c.path = append(c.path, step)
	c.field(value, rest, at, secret, reference)
	c.path = c.path[:len(c.path)-1]
}

// setNull replaces the value at path of a tree that its caller owns by nothing.
func setNull(value *resourcev2.Value, path []string) {
	if len(path) == 0 {
		var nothing resourcev2.Value
		nothing.Kind = packedSourceNullKind
		*value = nothing
		return
	}
	if member, ok := value.Map[path[0]]; ok {
		setNull(&member, path[1:])
		value.Map[path[0]] = member
		return
	}
	if i, err := strconv.Atoi(path[0]); err == nil && i >= 0 && i < len(value.List) {
		setNull(&value.List[i], path[1:])
	}
}

func (c *concealer) value(value resourcev2.Value, step string, at place, depth int, secret cover, reference bool) {
	c.path = append(c.path, step)
	defer func() { c.path = c.path[:len(c.path)-1] }()
	switch {
	case len(value.List) > 0 || len(value.Map) > 0:
		c.walk(value, at, depth, secret, reference)
	// Nothing, or yes and no, is no secret; an empty text and an empty group hold nothing to cover.
	case value.Kind == packedSourceNullKind || value.Kind == valueKindBool || value.Kind == packedSourceListKind || value.Kind == packedSourceMapKind:
	case value.Kind == valueKindString:
		listed := secret == coveredByName && (at.selected || at.closed.Lists(value.String))
		if value.String != "" && (secret != uncovered && !listed || readsAsSecret(value.String)) {
			c.found = append(c.found, slices.Clone(c.path))
		}
	case secret != uncovered:
		c.found = append(c.found, slices.Clone(c.path))
	}
}

var (
	dnsName   = regexp.MustCompile(`^[a-z0-9]([-.a-z0-9]{0,251}[a-z0-9])?$`)
	entryName = regexp.MustCompile(`^[-._a-zA-Z0-9]{1,253}$`)
	kindName  = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,62}$`)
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
	case memberName, "namespace":
		return dnsName.MatchString(text)
	case memberKey:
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
		if len(item.Map) != 1 || !dnsName.MatchString(item.Map[memberName].String) {
			return false
		}
	}
	return true
}

// secretTextName says that a name alone covers a text under it, which a closed list may free.
func secretTextName(name string) bool {
	return sensitiveMemberName(normalizedMemberName(name)) || agentout.SecretKey(name)
}

// namesSecret says that a member holds the name of a secret, as a secretName or a credentialName does.
func namesSecret(name string, member resourcev2.Value) bool {
	normalized := normalizedMemberName(name)
	return (strings.HasSuffix(normalized, "secretname") || strings.HasSuffix(normalized, "credentialname")) && dnsName.MatchString(member.String)
}

// namesInSelector says that the member name of an object holds a name by which the object selects a secret: the
// secret's, its namespace's or its kind's, and its entry's only where the object is declared as the selector of an entry
// is, with "optional": a name and a key alone may be an account and its key. declared are the members that the schema
// declares of the object, which can have no others.
func namesInSelector(declared []string, name, text string) bool {
	if !slices.Contains(declared, name) || !slices.Contains(declared, memberName) {
		return false
	}
	for _, member := range declared {
		switch member {
		case memberName, "namespace", "kind", memberKey, "optional":
		default:
			return false
		}
	}
	switch name {
	case memberName, "namespace":
		return dnsName.MatchString(text)
	case "kind":
		return kindName.MatchString(text)
	case memberKey:
		return slices.Contains(declared, "optional") && entryName.MatchString(text)
	}
	return false
}

// namesBySecretName says that the member name of an object holds the name of a secret that its secretName declares, or
// the entry of it: the key, where the object declares nothing but what says where that entry is. declared are as for
// namesInSelector; "optional" need not be among them, since a secretName already says that the key is a secret's entry.
func namesBySecretName(declared []string, name, text string) bool {
	if !slices.Contains(declared, name) || !slices.Contains(declared, memberSecretName) {
		return false
	}
	switch name {
	case memberSecretName:
		return dnsName.MatchString(text)
	case memberKey:
		return entryName.MatchString(text) && !slices.ContainsFunc(declared, func(member string) bool {
			return member != memberSecretName && member != memberKey && member != "namespace" && member != "optional"
		})
	}
	return false
}

// namedPayload says that a member deeper than the root is a payload as the root's is: it has the name of one, and holds
// text by name. A record that another record embeds has its payload there.
func namedPayload(name string, member resourcev2.Value) bool {
	if !payloadMemberName(normalizedMemberName(name), 0) || len(member.Map) == 0 {
		return false
	}
	for _, item := range member.Map {
		if item.Kind != valueKindString {
			return false
		}
	}
	return true
}

// readsAsSecret says that a text may be secret whatever its name.
func readsAsSecret(text string) bool {
	// A link's query is covered for a credential in it, not for being one: the rest of the link is judged without it.
	if address, err := url.Parse(text); err == nil && address.Host != "" && address.RawQuery != "" {
		// A pair that cannot be read is not known to hold no credential.
		query, broken := url.ParseQuery(address.RawQuery)
		if broken != nil || address.User != nil || carriesSecretQuery(query) {
			return true
		}
		address.RawQuery = ""
		text = address.String()
	}
	return hasSecretShape(text)
}

// hasSecretShape says that a text, as it is, may be secret.
func hasSecretShape(text string) bool {
	return serializedObject(text) || strings.Contains(text, "PRIVATE KEY-----") || agentout.Redact(text) != text
}

// carriesSecretQuery says that a query of a link holds a credential, by the name of a key or the shape of a value.
func carriesSecretQuery(query url.Values) bool {
	for key, values := range query {
		lower := strings.ToLower(key)
		if agentout.NamesPairValue(key) || lower == "key" || lower == "auth" || lower == "sig" || strings.Contains(lower, "signature") {
			return true
		}
		// The values as they read once decoded.
		if slices.ContainsFunc(values, hasSecretShape) {
			return true
		}
	}
	return false
}

// serializedObject says that the text is JSON that holds an object with a member: a copy of a record, or a part of one,
// that was written into one value.
func serializedObject(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || text[0] != '{' && text[0] != '[' {
		return false
	}
	if !json.Valid([]byte(text)) {
		return false
	}
	// A number is kept as it is written: one too large for a float64 does not make the text any less a document.
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var decoded any
	if decoder.Decode(&decoded) != nil {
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
