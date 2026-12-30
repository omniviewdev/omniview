package viewdata

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"slices"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/problems/query"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The caps of a binding. A value over one is refused with the field named.
const (
	// MaxBindingBytes is the most bytes a binding holds, not counting its params.
	MaxBindingBytes = 16 << 10
	// MaxParamsBytes is the most bytes the params of a read binding hold, as the JSON of the tagged value.
	MaxParamsBytes = 64 << 10
	// MaxScopeEntries is the most entries of a scope: the constraints of a query scope, and the identity dimensions of an address.
	MaxScopeEntries = 64
	// MaxCountTypes is the most types that a counts binding names.
	MaxCountTypes = 256
	// DefaultProblemRows is how many rows a problems binding that names no limit asks for, and MaxProblemRows the most it may ask for.
	DefaultProblemRows = 50
	MaxProblemRows     = 500

	// MaxOrganizationPage is the last page that an organization binding may ask for.
	MaxOrganizationPage = 127

	maxTokenBytes     = 256
	maxVerbBytes      = 32
	maxFieldNameBytes = 64
	maxPointerBytes   = 512
	maxPointerTokens  = 32
	maxFactNameBytes  = resourcev2.MaxFactNameBytes
)

const (
	codeInvalid     = "INVALID_REQUEST"
	codeUnsupported = "UNSUPPORTED"
	codeForbidden   = "FORBIDDEN"

	reasonRequired = "is required"
	reasonNull     = "must not be null"
	reasonInvalid  = "is not valid"
	reasonString   = "must be a string"

	memberBinding = "binding"
	memberSource  = "source"
	memberParams  = "params"
	memberScope   = "scope"
)

// refuse is the refusal of one field of a binding. It names the field and says what is wrong with it, and it never holds a value of the binding: a field a caller
// invented is named only when its name is short and plain.
func refuse(field, reason string) error { return refuseIn("Binding", field, reason) }

// refuseIn is refuse for the value that what names: a binding, or a projection.
func refuseIn(what, field, reason string) error {
	return resourcev2.NewError(codeInvalid, what+" field "+fieldLabel(field)+" "+reason+".")
}

// fieldLabel quotes the name of a field, or says that the field has no name that is safe to repeat.
func fieldLabel(name string) string {
	if len(name) > maxFieldNameBytes || name == "" {
		return "(unnamed)"
	}
	for i := range len(name) {
		c := name[i]
		plain := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
		if !plain {
			return "(unnamed)"
		}
	}
	return strconv.Quote(name)
}

func overCap(field string, limit int, unit string) error {
	return refuse(field, "is over its cap of "+strconv.Itoa(limit)+" "+unit)
}

// Decode reads one binding from its JSON text. It is strict: it refuses text that is not one JSON object, a member twice, a member the arm does not define (a member
// that another arm defines is one of them), a value of the wrong kind and a value over a cap. Every refusal is an INVALID_REQUEST that names the field and never
// repeats a value of the binding, except that a source that the format reserves is refused as UNSUPPORTED.
func Decode(data []byte) (Binding, error) {
	if err := checkBudget(data); err != nil {
		return nil, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil || members == nil {
		return nil, refuse("binding", "is not a JSON object")
	}
	r := &reader{what: "Binding", members: members, err: nil}
	var version string
	readText(r, memberBinding, &version)
	if r.err == nil && version != BindingVersion {
		return nil, refuse(memberBinding, "must be "+strconv.Quote(BindingVersion))
	}
	var source Source
	readText(r, memberSource, &source)
	switch {
	case r.err != nil:
		return nil, r.err
	case source == "":
		return nil, refuse(memberSource, reasonRequired)
	}
	return r.arm(source)
}

// checkBudget bounds the input before the strict validator builds its duplicate-name sets or the reader copies members.
func checkBudget(data []byte) error {
	if len(data) > MaxBindingBytes+MaxParamsBytes {
		return overCap(memberBinding, MaxBindingBytes+MaxParamsBytes, "bytes")
	}
	if len(data) > MaxBindingBytes {
		size := paramsSize(data)
		if size > MaxParamsBytes {
			return overCap(memberParams, MaxParamsBytes, "bytes")
		}
		if len(data)-size > MaxBindingBytes {
			return overCap(memberBinding, MaxBindingBytes, "bytes")
		}
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return refuse(memberBinding, "is not one JSON value")
	}
	return nil
}

// paramsSize measures just the top-level params value, not its name or surrounding whitespace. A bytes.Buffer lets the decoder read spans in place.
// Duplicate detection belongs to ValidateJSON after this pass; even a repeated params can exempt at most one span.
func paramsSize(data []byte) int {
	d := jsontext.NewDecoder(bytes.NewBuffer(data), jsontext.AllowDuplicateNames(true))
	if first, err := d.ReadToken(); err != nil || first.Kind() != jsontext.KindBeginObject {
		return 0
	}
	for d.PeekKind() == jsontext.KindString {
		name, err := d.ReadToken()
		if err != nil || d.InputOffset() > MaxBindingBytes {
			return 0
		}
		params := name.String() == memberParams
		value, err := d.ReadValue()
		if err != nil {
			return 0
		}
		if params {
			return len(value)
		}
	}
	return 0
}

// reader takes the members of a binding, or of a projection, one by one. Its first failure sticks, and what it reads after one is nothing.
type reader struct {
	// what names the value that is read, in the words of a refusal.
	what    string
	members map[string]json.RawMessage
	err     error
}

func (r *reader) refuse(field, reason string) error { return refuseIn(r.what, field, reason) }

// arm reads the members that the source defines, and refuses every member left over.
func (r *reader) arm(source Source) (Binding, error) {
	var b Binding
	switch source {
	case SourceResources:
		b = r.resources()
	case SourceObject:
		b = r.object()
	case SourceGraph:
		b = r.graph()
	case SourceRead:
		b = r.read()
	case SourceSchema:
		b = r.schema()
	case SourceCounts:
		b = r.counts()
	case SourceProblems:
		b = r.problems()
	case SourceOrganization:
		b = r.organization()
	case SourceUnion:
		b = r.union()
	case SourceTelemetry:
		return nil, resourcev2.NewError(codeUnsupported, "Binding field "+strconv.Quote(memberSource)+" names a source that this version reserves and does not read.")
	default:
		return nil, refuse(memberSource, "is not a source that this version defines")
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(r.members) > 0 {
		names := make([]string, 0, len(r.members))
		for name := range r.members {
			names = append(names, name)
		}
		return nil, refuse(slices.Min(names), "is not defined for source "+strconv.Quote(string(source)))
	}
	checked, _, err := b.checked()
	return checked, err
}

// take removes a member from the ones that are left, and returns its text.
func (r *reader) take(name string) (json.RawMessage, bool) {
	raw, ok := r.members[name]
	if ok {
		delete(r.members, name)
	}
	return raw, ok && r.err == nil
}

func (r *reader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// readText reads a member that is a string. A member that the value does not have is left alone.
func readText[T ~string](r *reader, name string, out *T) {
	raw, ok := r.take(name)
	if !ok {
		return
	}
	if len(raw) == 0 || raw[0] != '"' {
		r.fail(r.refuse(name, reasonString))
		return
	}
	if err := json.Unmarshal(raw, out); err != nil {
		r.fail(r.refuse(name, reasonInvalid))
	}
}

// value reads a member into out, which is a type with a strict decoding of its own, or a struct that holds such types. A member that is null is refused.
func (r *reader) value(name string, out any) {
	raw, ok := r.take(name)
	if !ok {
		return
	}
	if string(raw) == "null" {
		r.fail(r.refuse(name, reasonNull))
		return
	}
	if containsNull(raw, false) || jsonv2.Unmarshal(raw, out, jsonv2.RejectUnknownMembers(true)) != nil {
		r.fail(r.refuse(name, reasonInvalid))
	}
}

// A null would otherwise silently zero a scalar or clear an optional pointer. Only the inside of a statement's opaque params object admits JSON null.
func containsNull(raw []byte, statement bool) bool {
	if !bytes.Contains(raw, []byte("null")) {
		return false
	}
	d := jsontext.NewDecoder(bytes.NewBuffer(raw), jsontext.AllowDuplicateNames(true))
	for d.PeekKind() != jsontext.KindInvalid {
		token, err := d.ReadToken()
		if err != nil {
			return true
		}
		if token.Kind() == jsontext.KindNull && (!statement || d.StackDepth() == 1 || !jsontext.Pointer("/params").Contains(d.StackPointer())) {
			return true
		}
	}
	return false
}

func (r *reader) resources() Binding {
	var b ResourcesBinding
	b.Updates = UpdatesIfSupported
	readText(r, "plugin", &b.Plugin)
	readText(r, "connection", &b.Connection)
	readText(r, "type", &b.Type)
	r.value(memberScope, &b.Scope)
	readText(r, "representation", &b.Representation)
	readText(r, "updates", &b.Updates)
	if len(b.Scope) == 0 {
		b.Scope = nil
	}
	return b
}

func (r *reader) object() Binding {
	var b ObjectBinding
	readText(r, "plugin", &b.Plugin)
	r.value("subject", &b.Subject)
	readText(r, "representation", &b.Representation)
	// A member that is written asks for something: empty, it is refused, so that only its omission reads with no requirement.
	_, written := r.members["require"]
	readText(r, "require", &b.Require)
	if written && b.Require == "" {
		r.fail(r.refuse("require", requireReason))
	}
	return b
}

func (r *reader) graph() Binding {
	var b GraphBinding
	readText(r, "plugin", &b.Plugin)
	readText(r, "read", &b.Read)
	b.Request, _ = r.take("request")
	return b
}

func (r *reader) read() Binding {
	var b ReadBinding
	b.Params = nullValue()
	readText(r, "plugin", &b.Plugin)
	readText(r, "action", &b.Action)
	r.value("target", &b.Target)
	r.value(memberParams, &b.Params)
	return b
}

func (r *reader) schema() Binding {
	var b SchemaBinding
	readText(r, "plugin", &b.Plugin)
	readText(r, "connection", &b.Connection)
	readText(r, "type", &b.Type)
	readText(r, "path", &b.Path)
	return b
}

func (r *reader) counts() Binding {
	var b CountsBinding
	readText(r, "plugin", &b.Plugin)
	readText(r, "connection", &b.Connection)
	r.value("types", &b.Types)
	r.value(memberScope, &b.Scope)
	return b
}

// The value rules of the arms. Both [Decode] and a value built in Go meet them, so that a binding that exists is one that [Decode] would read.

func (b ResourcesBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkText("connection", b.Connection, true); err != nil {
		return err
	}
	if err := checkText("type", b.Type, true); err != nil {
		return err
	}
	if err := checkScope(memberScope, b.Scope); err != nil {
		return err
	}
	if err := checkText("representation", b.Representation, false); err != nil {
		return err
	}
	switch b.Updates {
	case UpdatesIfSupported, UpdatesNone:
	default:
		return refuse("updates", "must be one of "+string(UpdatesIfSupported)+", "+string(UpdatesNone))
	}
	return nil
}

// requireReason is why a requirement that is not one the host knows is refused.
const requireReason = `must be "` + string(RequirePointNotSensitive) + `"`

func (b ObjectBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkSubject("subject", b.Subject); err != nil {
		return err
	}
	if err := checkText("representation", b.Representation, false); err != nil {
		return err
	}
	if b.Require != "" && b.Require != RequirePointNotSensitive {
		return refuse("require", requireReason)
	}
	return nil
}

func (r *reader) problems() Binding {
	var b ProblemsBinding
	readText(r, "plugin", &b.Plugin)
	readText(r, "filter", &b.Filter)
	if _, named := r.members["limit"]; named {
		r.value("limit", &b.Limit)
		// Zero stands for the default in a value made in Go; written, it asks for no row.
		if r.err == nil && b.Limit == 0 {
			r.fail(refuse("limit", reasonInvalid))
		}
	}
	return b
}

func (b ProblemsBinding) validate() error {
	if err := checkText("plugin", b.Plugin, false); err != nil {
		return err
	}
	if b.Limit < 0 {
		return refuse("limit", reasonInvalid)
	}
	if b.Limit > MaxProblemRows {
		return overCap("limit", MaxProblemRows, "rows")
	}
	// The words of a search are read as the Problems tool reads them. What the search says of a bad one names a key of the host's and no value.
	if _, err := query.Parse(b.Filter, time.Time{}, time.UTC); err != nil {
		return refuse("filter", reasonInvalid)
	}
	return nil
}

func (r *reader) organization() Binding {
	var b OrganizationBinding
	readText(r, "read", &b.Read)
	readText(r, "plugin", &b.Plugin)
	readText(r, "connection", &b.Connection)
	readText(r, "folder", &b.Folder)
	if _, named := r.members["page"]; named {
		r.value("page", &b.Page)
	}
	return b
}

func (b OrganizationBinding) validate() error {
	if b.Folder != "" && b.Read != ReadFolder {
		return refuse("folder", reasonInvalid)
	}
	if b.Page != 0 && b.Read != ReadHome {
		return refuse("page", reasonInvalid)
	}
	switch b.Read {
	case ReadHome, ReadFolder:
		if b.Plugin != "" {
			return refuse("plugin", reasonInvalid)
		}
		if b.Connection != "" {
			return refuse("connection", reasonInvalid)
		}
		if b.Read == ReadFolder {
			return checkText("folder", b.Folder, true)
		}
	case ReadCard:
		if err := checkText("plugin", b.Plugin, true); err != nil {
			return err
		}
		if err := checkText("connection", b.Connection, true); err != nil {
			return err
		}
	default:
		return refuse("read", `must be "`+ReadHome+`", "`+ReadCard+`" or "`+ReadFolder+`"`)
	}
	if b.Page < 0 {
		return refuse("page", reasonInvalid)
	}
	if b.Page > MaxOrganizationPage {
		return overCap("page", MaxOrganizationPage, "pages")
	}
	return nil
}

func (b GraphBinding) validate() error {
	// The version, source and verb are ASCII tokens that need no escaping. Count the raw request before compaction, as Decode does.
	const envelope = len(`{"binding":"` + BindingVersion + `","source":"` + string(SourceGraph) + `","read":"","request":}`)
	if err := checkVerb("read", b.Read); err != nil {
		return err
	}
	if err := checkText("plugin", b.Plugin, false); err != nil {
		return err
	}
	// The plugin member is charged only when it is written, so a binding without one keeps the whole allowance it always had.
	marked := 0
	if b.Plugin != "" {
		marked = len(b.Plugin) + len(`"plugin":"",`)
	}
	switch {
	case len(b.Request) == 0:
		return refuse("request", reasonRequired)
	case len(b.Request) > MaxBindingBytes-envelope-len(b.Read)-marked:
		return overCap(memberBinding, MaxBindingBytes, "bytes")
	case b.Request.Kind() != jsontext.KindBeginObject || resourcev2.ValidateJSON(b.Request) != nil:
		return refuse("request", "must be an object")
	}
	return nil
}

func (b ReadBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkText("action", b.Action, true); err != nil {
		return err
	}
	if err := checkTarget("target", b.Target); err != nil {
		return err
	}
	if resourcev2.ValidateValue(b.paramsOrNull()) != nil {
		return refuse(memberParams, reasonInvalid)
	}
	return nil
}

func (b SchemaBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkText("connection", b.Connection, true); err != nil {
		return err
	}
	if err := checkText("type", b.Type, true); err != nil {
		return err
	}
	if b.Path != "" && !validPointer(b.Path) {
		return refuse("path", "must be an RFC 6901 pointer of at most "+strconv.Itoa(maxPointerBytes)+" bytes and "+strconv.Itoa(maxPointerTokens)+" steps")
	}
	return nil
}

func (b CountsBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkText("connection", b.Connection, true); err != nil {
		return err
	}
	switch {
	case len(b.Types) == 0:
		return refuse("types", reasonRequired)
	case len(b.Types) > MaxCountTypes:
		return overCap("types", MaxCountTypes, "entries")
	}
	for _, typ := range b.Types {
		if err := checkText("types", typ, true); err != nil {
			return err
		}
	}
	return checkScope(memberScope, b.Scope)
}

// checkText holds a token of a binding: valid UTF-8 with no control character, at most maxTokenBytes long, and not empty when the field is required.
func checkText(field, value string, required bool) error {
	switch {
	case value == "":
		if required {
			return refuse(field, reasonRequired)
		}
		return nil
	case len(value) > maxTokenBytes:
		return overCap(field, maxTokenBytes, "bytes")
	case !utf8.ValidString(value) || hasControl(value):
		return refuse(field, reasonInvalid)
	}
	return nil
}

func hasControl(s string) bool {
	for _, c := range s {
		if unicode.IsControl(c) {
			return true
		}
	}
	return false
}

// checkVerb holds the hub verb of a graph binding to a lower camel case word.
func checkVerb(field, verb string) error {
	if verb == "" {
		return refuse(field, reasonRequired)
	}
	if len(verb) > maxVerbBytes {
		return overCap(field, maxVerbBytes, "bytes")
	}
	for i := range len(verb) {
		c := verb[i]
		lower := c >= 'a' && c <= 'z'
		inner := c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !lower && (i == 0 || !inner) {
			return refuse(field, "must be a lower camel case word")
		}
	}
	return nil
}

func checkScope(field string, scope resourcev2.QueryScope) error {
	if len(scope) > MaxScopeEntries {
		return overCap(field, MaxScopeEntries, "entries")
	}
	if resourcev2.ValidateScope(scope) != nil {
		return refuse(field, reasonInvalid)
	}
	return nil
}

func checkSubject(field string, subject resourcev2.Subject) error {
	if subject.Reference == nil {
		return refuse(field, "must name a resource")
	}
	if len(subject.Reference.Address.Scope) > MaxScopeEntries {
		return overCap(field, MaxScopeEntries, "entries")
	}
	if resourcev2.ValidateSubject(subject) != nil {
		return refuse(field, reasonInvalid)
	}
	return nil
}

// checkTarget holds an action target to the members of its scope, and each to the rules that a request of the SDK holds it to.
func checkTarget(field string, target ActionTarget) error {
	if target.Reference != nil && target.TypeTarget != nil {
		return refuse(field, "must name a resource or a type, not both")
	}
	scope := target.Scope()
	if scope != sdkaction.ScopePlugin && target.Route.Connection == "" {
		return refuse(field, "needs a route")
	}
	if target.Reference != nil {
		return checkSubject(field, resourcev2.Subject{Route: target.Route, Reference: target.Reference, Part: nil})
	}
	if !utf8.ValidString(target.Route.Connection) {
		return refuse(field, reasonInvalid)
	}
	if t := target.TypeTarget; t != nil {
		for _, text := range [...]string{t.Provider, t.Authority, t.Type} {
			if text == "" || !utf8.ValidString(text) {
				return refuse(field, reasonInvalid)
			}
		}
		return checkScope(field, t.Scope)
	}
	return nil
}

// validPointer says whether p is an RFC 6901 JSON pointer within the bounds of a path of a binding, or of a projection: it starts with a slash, escapes a tilde as
// ~0 and a slash as ~1, and holds no control character.
func validPointer(p string) bool {
	if p == "" || p[0] != '/' || len(p) > maxPointerBytes || !utf8.ValidString(p) {
		return false
	}
	steps := 0
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '/':
			steps++
		case c == '~':
			if i+1 >= len(p) || p[i+1] != '0' && p[i+1] != '1' {
				return false
			}
			i++
		case c < ' ' || c == 0x7f:
			return false
		}
	}
	return steps <= maxPointerTokens
}
