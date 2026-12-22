package query

import (
	"context"
	"errors"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	"github.com/omniviewdev/plugin-sdk/pkg/celprofile"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxFiniteRows       = 16384
	maxFiniteOrderTerms = 8
	maxFiniteFields     = 64
	maxProjectedValues  = 4096
)

func unsupported(message string) error { return resourcev2.NewError("UNSUPPORTED", message) }

// FinitePlan is a checked predicate and window plan for one admitted target.
// It contains no source capability and never acquires or admits resource rows.
type FinitePlan struct {
	program    cel.Program
	bindings   map[string]ref.Val
	pageSize   int
	text       finiteText
	projection []finiteProjection
	order      []finiteOrder
}

// CompileFinite compiles a decoded request after target and catalog admission.
// Both languages use one schema-bound native CEL checker and program path.
func CompileFinite(ctx context.Context, spec QuerySpec, snapshotRevision string, entry *resourcecatalog.Entry, schema *resourcecatalog.Schema) (*FinitePlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, contextError(err)
	}
	if len(spec.Targets) != 1 || spec.Delivery.Mode != "once" || spec.Delivery.After != nil ||
		spec.Delivery.AllowPartial != nil && *spec.Delivery.AllowPartial {
		return nil, unsupported("finite queries require one target and exact once delivery without a continuation")
	}
	if schema == nil || schema.Validation != resourcecatalog.ValidationFull || len(schema.Unvalidated) != 0 {
		return nil, unsupported("finite queries require full schema validation")
	}
	parsed, err := Parse(ctx, spec)
	if err != nil {
		return nil, err
	}
	decls, err := celtypes.NewEnvironment(snapshotRevision, entry, schema)
	if err != nil {
		return nil, err
	}
	plan := new(FinitePlan)
	plan.pageSize = int(spec.Delivery.PageSize)
	if fieldsErr := plan.compileFields(spec, schema); fieldsErr != nil {
		return nil, fieldsErr
	}
	if buildErr := plan.compilePredicate(ctx, spec, schema, parsed, decls.Options); buildErr != nil {
		return nil, buildErr
	}
	return plan, nil
}

func (p *FinitePlan) compilePredicate(ctx context.Context, spec QuerySpec, schema *resourcecatalog.Schema, parsed ParsedPredicate, options []cel.EnvOption) error {
	var lowered string
	var literals []finiteLiteral
	if parsed.Builder != nil {
		var lowerErr error
		lowered, literals, lowerErr = lowerFiniteBuilder(parsed.Builder, schema, spec.Declarations)
		if lowerErr != nil {
			return lowerErr
		}
	}
	if len(spec.Declarations)+len(literals) > maxDeclarations {
		return limit("too many declarations after Builder lowering")
	}
	options, err := p.bindingOptions(ctx, options, spec, literals)
	if err != nil {
		return err
	}
	base, err := celprofile.Parser()
	if err != nil {
		return err
	}
	env, err := base.Extend(options...)
	if err != nil {
		return resourcev2.NewError("INTERNAL", "predicate environment initialization failed")
	}
	ast := parsed.CEL
	if ast == nil {
		var issues *cel.Issues
		ast, issues = env.Parse(lowered)
		if issues.Err() != nil {
			return invalid("lowered Builder predicate could not be parsed")
		}
	}
	return p.planProgram(ctx, env, ast)
}

func (p *FinitePlan) bindingOptions(ctx context.Context, options []cel.EnvOption, spec QuerySpec, literals []finiteLiteral) ([]cel.EnvOption, error) {
	if count := len(spec.Bindings) + len(literals); count != 0 {
		p.bindings = make(map[string]ref.Val, count)
	}
	addBinding := func(name string, typ BindingType, value resourcev2.Value) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return contextError(ctxErr)
		}
		native, convertErr := celprofile.ToCEL(value)
		if convertErr != nil {
			return convertErr
		}
		options = append(options, cel.Variable(name, bindingCELType(typ)))
		p.bindings[name] = native
		return nil
	}
	for name, typ := range spec.Declarations {
		if bindErr := addBinding(name, typ, spec.Bindings[name]); bindErr != nil {
			return nil, bindErr
		}
	}
	for _, literal := range literals {
		if bindErr := addBinding(literal.name, literal.typ, literal.value); bindErr != nil {
			return nil, bindErr
		}
	}
	return options, nil
}

func (p *FinitePlan) planProgram(ctx context.Context, env *cel.Env, ast *cel.Ast) error {
	if err := celprofile.Admit(ast, p.shadows); err != nil {
		return err
	}
	checked, issues := env.Check(ast)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return contextError(ctxErr)
	}
	if issues.Err() != nil {
		return invalid("predicate does not type-check against the admitted schema and declarations")
	}
	if checked.OutputType() != cel.BoolType && checked.OutputType() != cel.DynType {
		return invalid("predicate must have a Boolean result")
	}
	if err := celprofile.AdmitRegex(checked); err != nil {
		return err
	}
	options, err := celprofile.ProgramOptions()
	if err != nil {
		return err
	}
	program, programErr := env.Program(checked, options...)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return contextError(ctxErr)
	}
	if programErr != nil {
		return invalid("predicate program rejected")
	}
	p.program = program
	return nil
}

// bindingCELType consumes already admitted host declarations. Nullable values
// stay dynamically checked without weakening typed value admission.
func bindingCELType(t BindingType) *cel.Type {
	switch t.Kind {
	case kindBool:
		return cel.BoolType
	case kindString:
		return cel.StringType
	case kindInt64:
		return cel.IntType
	case kindUint64:
		return cel.UintType
	case kindDouble:
		return cel.DoubleType
	case kindTimestamp:
		return cel.TimestampType
	case kindList:
		return cel.ListType(bindingCELType(*t.Element))
	case kindMap:
		return cel.MapType(cel.StringType, bindingCELType(*t.Value))
	default: // nullable
		return cel.DynType
	}
}

// shadows says which names a CEL macro element variable may not take: a name
// CEL or the query language reserves, and every bound parameter.
func (p *FinitePlan) shadows(name string) bool {
	_, bound := p.bindings[name]
	return bound || reservedName(name)
}

type finiteActivation struct {
	bindings map[string]ref.Val
	body     resourcev2.Value
	resource ref.Val
	err      error
}

func (a *finiteActivation) ResolveName(name string) (any, bool) {
	if name != resourceRoot {
		v, present := a.bindings[name]
		return v, present
	}
	if a.resource == nil && a.err == nil {
		a.resource, a.err = celprofile.ToCEL(a.body)
	}
	return a.resource, a.err == nil
}

func (*finiteActivation) Parent() cel.Activation { return nil }

func (w *FiniteWindow) match(ctx context.Context, body resourcev2.Value) (bool, error) {
	if !w.plan.text.matches(body) {
		return false, nil
	}
	inputs := finiteActivation{bindings: w.plan.bindings, body: body, resource: nil, err: nil}
	value, details, err := w.plan.program.ContextEval(ctx, &inputs)
	if errCtx := ctx.Err(); errCtx != nil {
		return false, contextError(errCtx)
	}
	var stopped interpreter.EvalCancelledError
	if errors.As(err, &stopped) && (stopped.Cause == interpreter.CostLimitExceeded || stopped.Cause == interpreter.MemoryLimitExceeded) {
		return false, limit("native CEL evaluation exceeds work limit")
	}
	if cost := details.ActualCost(); cost != nil {
		if *cost > celprofile.MaxCost-w.cost {
			return false, limit("finite query exceeds cumulative CEL cost limit")
		}
		w.cost += *cost
	}
	if inputs.err != nil {
		return false, inputs.err
	}
	if err != nil {
		return false, invalid("native CEL predicate evaluation failed")
	}
	switch value {
	case types.True:
		return true, nil
	case types.False:
		return false, nil
	default:
		return false, invalid("predicate result is not Boolean")
	}
}
