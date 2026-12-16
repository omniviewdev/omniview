package viewdata

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"unicode"
	"unicode/utf8"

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
	if len(data) > MaxBindingBytes+MaxParamsBytes {
		return nil, overCap("binding", MaxBindingBytes+MaxParamsBytes, "bytes")
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return nil, refuse("binding", "is not one JSON value")
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil || members == nil {
		return nil, refuse("binding", "is not a JSON object")
	}
	if len(data)-len(members[memberParams]) > MaxBindingBytes {
		return nil, overCap("binding", MaxBindingBytes, "bytes")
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
	case SourceProblems, SourceTelemetry:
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
	if err := b.validate(); err != nil {
		return nil, err
	}
	return b, nil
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
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		r.fail(r.refuse(name, reasonInvalid))
	}
}

func (r *reader) resources() Binding {
	var b ResourcesBinding
	b.Updates, b.First = UpdatesIfSupported, FirstNone
	readText(r, "plugin", &b.Plugin)
	readText(r, "connection", &b.Connection)
	readText(r, "type", &b.Type)
	r.value(memberScope, &b.Scope)
	readText(r, "representation", &b.Representation)
	readText(r, "updates", &b.Updates)
	readText(r, "first", &b.First)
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
	return b
}

func (r *reader) graph() Binding {
	var b GraphBinding
	readText(r, "read", &b.Read)
	raw, ok := r.take("request")
	if !ok {
		return b
	}
	if len(raw) == 0 || raw[0] != '{' {
		r.fail(r.refuse("request", "must be an object"))
		return b
	}
	canonical, err := canonicalJSON(raw)
	if err != nil {
		r.fail(r.refuse("request", reasonInvalid))
		return b
	}
	b.Request = canonical
	return b
}

func (r *reader) read() Binding {
	var b ReadBinding
	b.Params = nullValue()
	readText(r, "plugin", &b.Plugin)
	readText(r, "action", &b.Action)
	r.value("target", &b.Target)
	if raw, ok := r.members[memberParams]; ok && len(raw) > MaxParamsBytes {
		r.fail(r.refuse(memberParams, "is over its cap of "+strconv.Itoa(MaxParamsBytes)+" bytes"))
	}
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
	switch b.First {
	case FirstNone, FirstPage:
	default:
		return refuse("first", "must be one of "+string(FirstNone)+", "+string(FirstPage))
	}
	return nil
}

func (b ObjectBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkSubject("subject", b.Subject); err != nil {
		return err
	}
	return checkText("representation", b.Representation, false)
}

func (b GraphBinding) validate() error {
	if err := checkVerb("read", b.Read); err != nil {
		return err
	}
	switch {
	case len(b.Request) == 0:
		return refuse("request", reasonRequired)
	case len(b.Request) > MaxBindingBytes:
		return overCap("request", MaxBindingBytes, "bytes")
	case b.Request[0] != '{' || !json.Valid(b.Request):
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
	switch scope {
	case sdkaction.ScopePlugin, sdkaction.ScopeConnection:
		return nil
	case sdkaction.ScopeInstance:
		if len(target.Reference.Address.Scope) > MaxScopeEntries {
			return overCap(field, MaxScopeEntries, "entries")
		}
		if resourcev2.ValidateAddress(target.Reference.Address) != nil || target.Reference.Incarnation != nil && *target.Reference.Incarnation == "" {
			return refuse(field, reasonInvalid)
		}
	case sdkaction.ScopeType:
		t := target.TypeTarget
		if t.Provider == "" || t.Authority == "" || t.Type == "" || !utf8.ValidString(t.Provider+t.Authority+t.Type) {
			return refuse(field, reasonInvalid)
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
