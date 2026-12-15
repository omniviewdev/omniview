package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// selfFields is the count of members of self: facts and the body.
const selfFields = 2

const (
	detailSensitive = "the body of this type is sensitive and no check may read it"
	detailNoBody    = "the subject has no body"
	detailBodyRead  = "the body could not be read"
	detailBodyValue = "the body holds a value that CEL cannot read"
)

// binding is what a subject offers to the checks that are evaluated on it. It
// converts each fact and the body to CEL values at most once for all of them, and
// it holds the buffers of an evaluation, so that an evaluation allocates little
// of its own. A binding is for one goroutine, and one subject at a time: reset
// gives it the next subject.
type binding struct {
	redactor Redactor
	subject  Subject
	// facts holds the CEL value of every fact that a check has asked for and the
	// subject has, by name. absent holds the names that it does not have. self is
	// the value of the variable self: facts, and the body once it is read.
	facts  map[string]any
	absent map[string]struct{}
	self   map[string]any
	body   bodyState
	// act is the activation of the evaluation in progress.
	act   activation
	meter meter
	// json and keys are scratch for the evidence and for the keys of an Each list.
	json []byte
	keys map[string]struct{}
	// prefiltered counts the evaluations that an anchor decided, since it was last taken.
	prefiltered uint64
}

// excluded reports whether an anchor of the check is already failed by the subject: the predicate cannot be true, and is false
// for every other fact the subject has. Only a fact that is a text is compared, and an absent fact fails a test of presence
// and nothing else; every other case is left to CEL.
func (b *binding) excluded(anchors []anchor) bool {
	for i := range anchors {
		a := &anchors[i]
		value, present := b.facts[a.fact]
		switch {
		case len(a.values) == 0:
			if !present {
				return true
			}
		case present:
			if text, isText := value.(types.String); isText && !slices.Contains(a.values, string(text)) {
				return true
			}
		}
	}
	return false
}

// takePrefiltered returns the count of the evaluations that an anchor decided, and starts it over.
func (b *binding) takePrefiltered() uint64 {
	n := b.prefiltered
	b.prefiltered = 0
	return n
}

// bodyState is the outcome of reading the body of the subject for the first
// check that needed it.
type bodyState struct {
	done bool
	fail failure
}

func newBinding(redactor Redactor) *binding {
	b := new(binding)
	b.redactor = redactor
	b.facts = make(map[string]any)
	b.absent = make(map[string]struct{})
	b.self = make(map[string]any, selfFields)
	b.keys = make(map[string]struct{})
	b.self[factsField] = b.facts
	return b
}

// reset gives the binding its next subject, and forgets everything it read of
// the last one.
func (b *binding) reset(subject Subject) {
	b.release()
	b.subject = subject
}

// release lets go of the subject, its facts and its body. The engine never keeps
// what the adapter lent it after the call returns, so whoever holds a binding
// releases it when it is done with a subject.
func (b *binding) release() {
	var none Subject
	b.subject = none
	clear(b.facts)
	clear(b.absent)
	clear(b.self)
	b.self[factsField] = b.facts
	b.act.element = nil
	b.body = bodyState{done: false, fail: noFailure()}
}

// fact makes the fact name available to CEL if the subject has it, and reports
// whether it does. The subject is asked once for a name, however many checks read
// it.
func (b *binding) fact(name string) bool {
	if _, ok := b.facts[name]; ok {
		return true
	}
	if _, gone := b.absent[name]; gone {
		return false
	}
	if b.subject.Facts != nil {
		if raw, ok := b.subject.Facts.Lookup(name); ok {
			if value := factValue(raw); value != nil {
				b.facts[name] = value
				return true
			}
		}
	}
	b.absent[name] = struct{}{}
	return false
}

// factValue converts a fact to its CEL value. A value that has no kind is not a
// fact. The value shares the storage of the fact, which the engine only reads.
func factValue(raw resourcev2.FactValue) ref.Val {
	switch raw.Kind() {
	case resourcev2.FactKindString:
		return types.String(*raw.String)
	case resourcev2.FactKindStrings:
		return types.NewStringList(types.DefaultTypeAdapter, raw.Strings)
	case resourcev2.FactKindStringMap:
		return types.NewStringStringMap(types.DefaultTypeAdapter, raw.StringMap)
	case resourcev2.FactKindBool:
		return types.Bool(*raw.Bool)
	case resourcev2.FactKindNumber:
		return types.Double(*raw.Number)
	}
	return nil
}

// readBody reads the body of the subject, once, for the checks that need it. A
// failure says why it cannot be read: the type is sensitive (forbidden), the
// subject has no body (missing), the port that gives it failed (unavailable) or
// it holds a value that CEL cannot read (invalid).
func (b *binding) readBody(ctx context.Context) failure {
	if b.body.done {
		return b.body.fail
	}
	b.body.done = true
	switch {
	case b.subject.Sensitive:
		b.body.fail = failure{reason: check.ReasonForbidden, detail: detailSensitive}
	case b.subject.Body == nil:
		b.body.fail = failure{reason: check.ReasonMissing, detail: detailNoBody}
	default:
		value, err := b.subject.Body(ctx)
		if err != nil {
			b.body.fail = failure{reason: check.ReasonUnavailable, detail: detailBodyRead}
			return b.body.fail
		}
		converted, err := celtypes.ToCEL(value)
		if err != nil {
			b.body.fail = failure{reason: check.ReasonInvalid, detail: detailBodyValue}
			return b.body.fail
		}
		b.self[bodyField] = converted
	}
	return b.body.fail
}

// prepare makes what a check reads available to CEL, and says why it cannot run
// when something it needs is not there: the body first, then the facts that it
// reads without testing for presence, in name order.
func (b *binding) prepare(ctx context.Context, p *program) failure {
	if p.needsBody {
		if fail := b.readBody(ctx); fail.failed() {
			return fail
		}
	}
	for _, read := range p.reads {
		if !b.fact(read.name) && read.required {
			return unknownBecause(check.ReasonMissing, "the fact "+read.name+" is absent")
		}
	}
	return noFailure()
}

// activation resolves the variables of one CEL run. It is a value that a binding
// reuses, so that a run allocates no activation of its own.
type activation struct {
	self    any
	params  any
	now     any
	element any
	as      string
}

// ResolveName implements cel.Activation.
func (a *activation) ResolveName(name string) (any, bool) {
	switch name {
	case selfVar:
		return a.self, true
	case paramsVar:
		return a.params, true
	case nowVar:
		return a.now, a.now != nil
	}
	if a.as != "" && name == a.as {
		return a.element, true
	}
	return nil, false
}

// Parent implements cel.Activation.
func (*activation) Parent() cel.Activation { return nil }

// run evaluates one program with the activation as it stands, and charges its
// cost to the evaluation. The failure says why the result is unknown when the
// program fails, or when the cost of the evaluation as a whole has passed the
// limit.
func (b *binding) run(prog cel.Program) (ref.Val, failure) {
	value, details, err := prog.Eval(&b.act)
	over := b.meter.charge(details, err)
	switch {
	case over:
		return nil, failure{reason: check.ReasonOverBudget, detail: detailCost}
	case err != nil:
		return nil, classify(err)
	}
	return value, noFailure()
}

// paramSet is the typed parameters of a check: their names, their types for the
// checker and what it takes to bind a value to each.
type paramSet struct {
	// decls holds the parameters ordered by name.
	decls []paramDecl
	// fields is the type of each parameter for the checker, by name.
	fields map[string]*types.Type
	// defaults are the values of the parameters that have a default, bound once.
	defaults map[string]any
}

type paramDecl struct {
	name      string
	property  action.SchemaProperty
	validator *action.Validator
	fallback  json.RawMessage
}

// newParamSet admits the parameters of a check: every name is a plain name, every
// schema compiles, and every default satisfies its schema. It returns a problem
// for each parameter that fails.
func newParamSet(id string, params map[string]check.Param) (*paramSet, []LoadError) {
	set := &paramSet{
		decls:    make([]paramDecl, 0, len(params)),
		fields:   make(map[string]*types.Type, len(params)),
		defaults: nil,
	}
	var errs []LoadError
	for _, name := range slices.Sorted(mapKeys(params)) {
		param := params[name]
		field := "params." + name
		if !identifier(name) {
			errs = append(errs, LoadError{Check: id, Field: field, Message: "a parameter is read as params.name, so its name is a plain name"})
			continue
		}
		closed := false
		validator, err := action.CompileSchema(action.Schema{
			Properties:           map[string]action.SchemaProperty{name: param.Schema},
			Required:             nil,
			Description:          "",
			AdditionalProperties: &closed,
		})
		if err != nil {
			errs = append(errs, LoadError{Check: id, Field: field + ".schema", Message: err.Error()})
			continue
		}
		set.decls = append(set.decls, paramDecl{name: name, property: param.Schema, validator: validator, fallback: slices.Clone(param.Default)})
		set.fields[name] = paramType(param.Schema)
	}
	if len(errs) > 0 {
		return set, errs
	}
	defaults, err := set.bind(nil)
	if err != nil {
		var invalid paramError
		if errors.As(err, &invalid) {
			errs = append(errs, LoadError{Check: id, Field: "params." + invalid.name + ".default", Message: invalid.Error()})
		}
		return set, errs
	}
	set.defaults = defaults
	return set, nil
}

func mapKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for key := range m {
			if !yield(key) {
				return
			}
		}
	}
}

// paramError says which parameter a value was refused for, and why.
type paramError struct {
	name string
	err  error
}

func (e paramError) Error() string { return fmt.Sprintf("the value of %s: %v", e.name, e.err) }
func (e paramError) Unwrap() error { return e.err }

// bind returns the values of the parameters for a connection: the defaults, and
// then the overrides, each checked against the schema of its parameter. A
// parameter without a default and without an override has no value, and reading
// it makes an evaluation unknown. The map is the caller's to share between
// evaluations, and no evaluation changes it.
func (s *paramSet) bind(overrides map[string]json.RawMessage) (map[string]any, error) {
	for _, name := range slices.Sorted(mapKeys(overrides)) {
		if !slices.ContainsFunc(s.decls, func(d paramDecl) bool { return d.name == name }) {
			return nil, paramError{name: name, err: errors.New("the check has no such parameter")}
		}
	}
	if len(overrides) == 0 && s.defaults != nil {
		return s.defaults, nil
	}
	values := make(map[string]any, len(s.decls))
	for i := range s.decls {
		decl := &s.decls[i]
		raw, overridden := overrides[decl.name]
		if !overridden {
			raw = decl.fallback
			if len(raw) == 0 {
				continue
			}
		}
		value, err := decl.value(raw)
		if err != nil {
			return nil, paramError{name: decl.name, err: err}
		}
		values[decl.name] = value
	}
	return values, nil
}

// value checks one JSON value against the schema of the parameter, and converts
// it to the CEL value of its type.
func (d *paramDecl) value(raw json.RawMessage) (any, error) {
	wrapped := make([]byte, 0, len(raw)+len(d.name)+6) //nolint:mnd // the braces, the quotes and the colon around the value
	wrapped = append(wrapped, `{"`...)
	wrapped = append(wrapped, d.name...)
	wrapped = append(wrapped, `":`...)
	wrapped = append(wrapped, raw...)
	wrapped = append(wrapped, '}')
	if err := d.validator.ValidateJSON(wrapped); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	return nativeValue(d.property, decoded)
}

// paramType is the type of a parameter for the checker.
func paramType(property action.SchemaProperty) *types.Type {
	switch property.Type {
	case action.SchemaString:
		return types.StringType
	case action.SchemaInteger:
		return types.IntType
	case action.SchemaNumber:
		return types.DoubleType
	case action.SchemaBoolean:
		return types.BoolType
	case action.SchemaArray:
		if property.Items != nil {
			return types.NewListType(paramType(*property.Items))
		}
		return types.NewListType(types.DynType)
	case action.SchemaObject:
		return types.NewMapType(types.StringType, types.DynType)
	}
	return types.DynType
}

var errParamType = errors.New("the value does not have the type of its schema")

// nativeValue converts a decoded JSON value, whose numbers are json.Number, to the
// Go value that CEL reads as the type of its schema: int64 for an integer,
// float64 for a number, and lists and maps of the same.
func nativeValue(property action.SchemaProperty, decoded any) (any, error) {
	switch property.Type {
	case action.SchemaString:
		if text, ok := decoded.(string); ok {
			return text, nil
		}
	case action.SchemaBoolean:
		if flag, ok := decoded.(bool); ok {
			return flag, nil
		}
	case action.SchemaInteger:
		if number, ok := decoded.(json.Number); ok {
			return integerValue(number)
		}
	case action.SchemaNumber:
		if number, ok := decoded.(json.Number); ok {
			return numberValue(number)
		}
	case action.SchemaArray:
		if list, ok := decoded.([]any); ok {
			return nativeList(property.Items, list)
		}
	case action.SchemaObject:
		if object, ok := decoded.(map[string]any); ok {
			return nativeObject(property.Properties, object)
		}
	}
	return nil, errParamType
}

func nativeList(items *action.SchemaProperty, list []any) (any, error) {
	out := make([]any, len(list))
	for i, element := range list {
		var err error
		if items != nil {
			out[i], err = nativeValue(*items, element)
		} else {
			out[i], err = dynamicValue(element)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func nativeObject(properties map[string]action.SchemaProperty, object map[string]any) (any, error) {
	out := make(map[string]any, len(object))
	for name, member := range object {
		var err error
		if declared, ok := properties[name]; ok {
			out[name], err = nativeValue(declared, member)
		} else {
			out[name], err = dynamicValue(member)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// dynamicValue converts a decoded JSON value that no schema types: an integral
// number that fits is an int64, any other number a float64.
func dynamicValue(decoded any) (any, error) {
	switch v := decoded.(type) {
	case json.Number:
		if i, err := integerValue(v); err == nil {
			return i, nil
		}
		return numberValue(v)
	case []any:
		return nativeList(nil, v)
	case map[string]any:
		return nativeObject(nil, v)
	default:
		return v, nil
	}
}

func integerValue(number json.Number) (int64, error) {
	if i, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
		return i, nil
	}
	f, err := strconv.ParseFloat(number.String(), 64)
	// 2^63 is the first float64 that an int64 cannot hold.
	if err != nil || f != math.Trunc(f) || f < float64(math.MinInt64) || f >= -float64(math.MinInt64) {
		return 0, errParamType
	}
	return int64(f), nil
}

func numberValue(number json.Number) (float64, error) {
	f, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, errParamType
	}
	return f, nil
}
