package celprofile

import (
	"regexp/syntax"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/overloads"
	"cel.dev/cel-go/common/types"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func unsupported(message string) error { return resourcev2.NewError("UNSUPPORTED", message) }
func invalid(message string) error     { return resourcev2.NewError("INVALID_REQUEST", message) }
func limit(message string) error       { return resourcev2.NewError("RESOURCE_LIMIT", message) }

// Admit applies the profile's gate to a parsed predicate, before it is type
// checked. It bounds the depth and the node count of the AST after macro
// expansion (MaxDepth, MaxNodes), and it enforces the shadowing rule: a CEL macro
// (exists, all, filter, map) names an element variable, and shadows says which
// names that variable may not take, because the predicate's environment declares
// them or CEL reserves them. The errors carry the codes RESOURCE_LIMIT and
// INVALID_REQUEST.
func Admit(ast *cel.Ast, shadows func(name string) bool) error {
	if celast.ExceedsDepth(ast.NativeRep(), MaxDepth) {
		return limit("predicate AST exceeds depth limit")
	}
	gate := predicateGate{shadows: shadows, nodes: 0, shadowed: false}
	celast.PreOrderVisit(ast.NativeRep().Expr(), &gate)
	if gate.nodes > MaxNodes {
		return limit("predicate AST exceeds node limit")
	}
	if gate.shadowed {
		return invalid("CEL macro element shadows a reserved name or binding")
	}
	return nil
}

type predicateGate struct {
	shadows  func(name string) bool
	nodes    int
	shadowed bool
}

func (g *predicateGate) VisitExpr(expr celast.Expr) {
	g.nodes++
	if expr.Kind() == celast.ComprehensionKind {
		g.shadowed = g.shadowed || g.shadows(expr.AsComprehension().IterVar())
	}
}

func (g *predicateGate) VisitEntryExpr(celast.EntryExpr) { g.nodes++ }

// AdmitRegex applies the profile's regex gate to a type-checked predicate: every
// call of matches in the standard environment needs a literal pattern, and the
// planning work of the patterns is bounded (MaxRegexPatternBytes,
// MaxRegexPatternWork, MaxRegexWork). The regex planner expands repetitions
// before CEL's evaluation budgets apply, so the bound has to come first. The
// errors carry the codes UNSUPPORTED, INVALID_REQUEST and RESOURCE_LIMIT.
func AdmitRegex(ast *cel.Ast) error {
	remaining := MaxRegexWork
	var admissionErr error
	celast.PreOrderVisit(ast.NativeRep().Expr(), celast.NewExprVisitor(func(expr celast.Expr) {
		if admissionErr != nil || expr.Kind() != celast.CallKind {
			return
		}
		call := expr.AsCall()
		if call.FunctionName() != overloads.Matches {
			return
		}
		args := call.Args()
		pattern := args[len(args)-1] // last argument of both standard overloads
		if pattern.Kind() != celast.LiteralKind {
			admissionErr = unsupported("finite CEL matches requires a literal regex pattern")
			return
		}
		text, ok := pattern.AsLiteral().(types.String)
		if !ok {
			admissionErr = invalid("regex pattern must be a string")
			return
		}
		if len(text) > MaxRegexPatternBytes {
			admissionErr = limit("regex pattern exceeds byte limit")
			return
		}
		re, err := syntax.Parse(string(text), syntax.Perl)
		if err != nil {
			admissionErr = invalid("invalid regex pattern")
			return
		}
		// Fail and match instructions are independent of the parsed pattern.
		const terminalInstructions = 2
		work := terminalInstructions + regexPlanWork(re, min(MaxRegexPatternWork, remaining)-terminalInstructions)
		if work > MaxRegexPatternWork || work > remaining {
			admissionErr = limit("predicate regex exceeds planning limit")
			return
		}
		remaining -= work
	}))
	return admissionErr
}

// Conservatively bound RE2 program instructions and rune tables without
// simplifying or compiling the tree. Captures need two instructions; alternate
// branches and bounded repeats can introduce splits in addition to child work.
func regexPlanWork(re *syntax.Regexp, remaining int) int {
	const instructionsPerNode = 2
	work := instructionsPerNode + len(re.Rune) + len(re.Sub)
	if work > remaining {
		return remaining + 1
	}
	for _, child := range re.Sub {
		work += regexPlanWork(child, remaining-work)
		if work > remaining {
			return remaining + 1
		}
	}
	if re.Op == syntax.OpRepeat {
		copies := re.Max
		if copies < 0 {
			copies = re.Min + 1
		}
		work *= max(1, copies)
	}
	return work
}
