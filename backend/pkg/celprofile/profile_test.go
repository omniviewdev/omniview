package celprofile_test

import (
	"context"
	"strings"
	"testing"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/interpreter"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/celprofile"
)

// checkedEnv is the environment a profile builds: the parser, plus the
// variables of the profile.
func checkedEnv(t *testing.T, options ...cel.EnvOption) *cel.Env {
	t.Helper()
	base, err := celprofile.Parser()
	require.NoError(t, err)
	env, err := base.Extend(options...)
	require.NoError(t, err)
	return env
}

func TestParserLimits(t *testing.T) {
	env, err := celprofile.Parser()
	require.NoError(t, err)

	// The source limit is MaxSourceBytes characters. The nesting limit is
	// reached by the MaxDepth-th open bracket.
	_, issues := env.Parse("true" + strings.Repeat(" ", celprofile.MaxSourceBytes-len("true")))
	require.NoError(t, issues.Err())
	_, issues = env.Parse("true" + strings.Repeat(" ", celprofile.MaxSourceBytes-len("true")+1))
	require.Error(t, issues.Err())

	nested := func(depth int) string { return strings.Repeat("(", depth) + "1" + strings.Repeat(")", depth) }
	_, issues = env.Parse(nested(celprofile.MaxDepth - 1))
	require.NoError(t, issues.Err())
	_, issues = env.Parse(nested(celprofile.MaxDepth))
	require.Error(t, issues.Err())
}

func TestParserComparesNumbersAcrossTypes(t *testing.T) {
	env := checkedEnv(t)
	for _, source := range []string{"1 < 1.5", "1u < 2", "2.5 > 1u"} {
		ast, issues := env.Compile(source)
		require.NoError(t, issues.Err(), source)
		program, err := env.Program(ast)
		require.NoError(t, err, source)
		out, _, err := program.Eval(cel.NoVars())
		require.NoError(t, err, source)
		require.Equal(t, types.True, out, source)
	}
}

func TestProgramOptions(t *testing.T) {
	env := checkedEnv(t, cel.Variable("xs", cel.ListType(cel.IntType)))
	program := func(t *testing.T, source string) cel.Program {
		t.Helper()
		ast, issues := env.Compile(source)
		require.NoError(t, issues.Err(), source)
		program, err := env.Program(ast, celprofile.ProgramOptions()...)
		require.NoError(t, err, source)
		return program
	}
	list := func(n int) map[string]any {
		xs := make([]int64, n)
		for i := range xs {
			xs[i] = int64(i)
		}
		return map[string]any{"xs": xs}
	}
	stoppedBy := func(t *testing.T, err error) interpreter.CancellationCause {
		t.Helper()
		var stopped interpreter.EvalCancelledError
		require.ErrorAs(t, err, &stopped)
		return stopped.Cause
	}

	t.Run("counts the cost of an evaluation after constant folding", func(t *testing.T) {
		// The count depends on the options: without constant folding the same
		// comprehension costs 26 units. A caller that budgets in cost units
		// measures under these options, or its numbers are not the profile's.
		out, details, err := program(t, `[1, 2, 3].all(n, n > 0)`).Eval(cel.NoVars())
		require.NoError(t, err)
		require.Equal(t, types.True, out)
		require.NotNil(t, details.ActualCost())
		require.Equal(t, uint64(16), *details.ActualCost())
	})

	t.Run("stops an evaluation past the cost limit", func(t *testing.T) {
		_, _, err := program(t, `!xs.all(a, xs.all(b, xs.all(c, a+b+c >= 0)))`).Eval(list(64))
		require.Equal(t, interpreter.CostLimitExceeded, stoppedBy(t, err))
	})

	t.Run("stops an evaluation past the memory limit", func(t *testing.T) {
		out, _, err := program(t, `size(xs) > 0`).Eval(list(100))
		require.NoError(t, err)
		require.Equal(t, types.True, out)
		_, _, err = program(t, `size(xs) > 0`).Eval(list(2 * celprofile.MaxMemory))
		require.Equal(t, interpreter.MemoryLimitExceeded, stoppedBy(t, err))
	})

	t.Run("stops a loop at its first step when the context is cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, err := program(t, `xs.all(n, n >= 0)`).ContextEval(ctx, list(3))
		require.ErrorIs(t, err, context.Canceled)
	})
}
