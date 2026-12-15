package celprofile

import (
	"sync"

	"cel.dev/cel-go/cel"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The limits of the profile.
const (
	// MaxSourceBytes is the size limit of a predicate's source text. A caller
	// counts bytes. The parser counts characters, which are never more.
	MaxSourceBytes = 16384
	// MaxDepth is the nesting limit of a predicate: the parser's recursion limit
	// and the depth limit of the AST after macro expansion.
	MaxDepth = 64
	// MaxNodes is the node limit of a predicate's AST after macro expansion.
	MaxNodes = 4096
	// MaxCost is the limit of one evaluation, in CEL cost units.
	MaxCost = 100000
	// MaxMemory is the limit of one evaluation, in the aggregate element counts
	// of the values it observes.
	MaxMemory = 65536
	// MaxRegexPatternBytes is the size limit of one literal regex pattern.
	MaxRegexPatternBytes = 256
	// MaxRegexPatternWork is the planning limit of one regex pattern, in RE2
	// program instructions and rune tables.
	MaxRegexPatternWork = 512
	// MaxRegexWork is the planning limit of all the regex patterns of one
	// predicate.
	MaxRegexWork = 4096
)

//nolint:gochecknoglobals // The one parse-only environment of the profile: immutable, built on first use and shared by every caller.
var parser = sync.OnceValues(func() (*cel.Env, error) {
	env, err := cel.NewEnv(
		cel.CrossTypeNumericComparisons(true),
		cel.ParserRecursionLimit(MaxDepth),
		cel.ParserExpressionSizeLimit(MaxSourceBytes),
	)
	if err != nil {
		return nil, resourcev2.NewError("INTERNAL", "predicate parser initialization failed")
	}
	return env, nil
})

// Parser returns the parse-only CEL environment of the profile, with its parser
// recursion and size limits. Authoring parses drafts with the same environment
// that admits saved queries and checks, so there is one parser configuration.
// The environment is immutable and shared: build a checking environment with
// Extend, and never change the one returned.
func Parser() (*cel.Env, error) { return parser() }

// ProgramOptions returns the options a profile passes to Env.Program: constant
// folding, cost tracking, the cost limit (MaxCost), the memory limit
// (MaxMemory), and an interrupt check at every step of a comprehension, so that
// a cancelled context stops a long evaluation. The cost an evaluation reports
// depends on these options, so a caller that counts it builds its program with
// them. The slice is the caller's, to append the options of its own.
func ProgramOptions() []cel.ProgramOption {
	return []cel.ProgramOption{
		cel.EvalOptions(cel.OptOptimize, cel.OptTrackCost),
		cel.CostLimit(MaxCost),
		cel.MemoryLimit(MaxMemory),
		cel.InterruptCheckFrequency(1),
	}
}
