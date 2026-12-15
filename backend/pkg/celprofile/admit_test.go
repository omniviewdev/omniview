package celprofile_test

import (
	"strings"
	"testing"

	"cel.dev/cel-go/cel"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/celprofile"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func requireRefusal(t *testing.T, code, message string, err error) {
	t.Helper()
	var operation *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &operation)
	require.Equal(t, code, operation.Code)
	require.Equal(t, message, operation.Message)
}

func parse(t *testing.T, env *cel.Env, source string) *cel.Ast {
	t.Helper()
	ast, issues := env.Parse(source)
	require.NoError(t, issues.Err())
	return ast
}

func TestAdmitBoundsTheASTAfterMacroExpansion(t *testing.T) {
	env := checkedEnv(t)
	reservesNothing := func(string) bool { return false }

	// A list literal is one node, and one more for each element.
	list := func(elements int) string { return "[" + strings.Repeat("0,", elements-1) + "0]" }
	require.NoError(t, celprofile.Admit(parse(t, env, list(celprofile.MaxNodes-1)), reservesNothing))
	requireRefusal(t, "RESOURCE_LIMIT", "predicate AST exceeds node limit",
		celprofile.Admit(parse(t, env, list(celprofile.MaxNodes)), reservesNothing))

	// Each macro adds a comprehension to the AST, so a source that the parser
	// reads can still be deeper than the profile allows.
	exists := func(depth int) string {
		return strings.Repeat("[1].exists(i, ", depth) + "true" + strings.Repeat(")", depth)
	}
	require.NoError(t, celprofile.Admit(parse(t, env, exists(20)), reservesNothing))
	requireRefusal(t, "RESOURCE_LIMIT", "predicate AST exceeds depth limit",
		celprofile.Admit(parse(t, env, exists(40)), reservesNothing))
}

func TestAdmitRefusesMacroVariablesThatShadow(t *testing.T) {
	env := checkedEnv(t)
	shadows := func(name string) bool { return name == "self" || name == "params" }
	for _, tc := range []struct {
		name, source string
		refused      bool
	}{
		{"a free name", `[1].exists(item, item > 0)`, false},
		{"a reserved name", `[1].exists(self, self > 0)`, true},
		{"a reserved name in a nested macro", `[1].all(a, [2].exists(params, true))`, true},
		{"a reserved name in a later macro", `[1].exists(a, true) && [2].filter(self, true) == []`, true},
		{"a name only another caller reserves", `[1].exists(resource, true)`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := celprofile.Admit(parse(t, env, tc.source), shadows)
			if tc.refused {
				requireRefusal(t, "INVALID_REQUEST", "CEL macro element shadows a reserved name or binding", err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAdmitRegex(t *testing.T) {
	env := checkedEnv(t, cel.Variable("name", cel.StringType), cel.Variable("pattern", cel.StringType))
	checked := func(t *testing.T, source string) *cel.Ast {
		t.Helper()
		ast, issues := env.Compile(source)
		require.NoError(t, issues.Err())
		return ast
	}
	matches := func(pattern string) string { return `name.matches("` + pattern + `")` }

	for _, tc := range []struct {
		name, source, code, message string
	}{
		{"a dynamic pattern in a member call", `name.matches(pattern)`, "UNSUPPORTED",
			"finite CEL matches requires a literal regex pattern"},
		{"a dynamic pattern in a global call", `matches(name, pattern)`, "UNSUPPORTED",
			"finite CEL matches requires a literal regex pattern"},
		{"a malformed pattern", matches("("), "INVALID_REQUEST", "invalid regex pattern"},
		{"a pattern past the byte limit", matches(strings.Repeat("a", celprofile.MaxRegexPatternBytes+1)),
			"RESOURCE_LIMIT", "regex pattern exceeds byte limit"},
		{"a repetition that expands past the planning limit", `false && ` + matches("(?:abcdefgh){200}"),
			"RESOURCE_LIMIT", "predicate regex exceeds planning limit"},
		{"patterns that together pass the planning limit", strings.Repeat(matches("a{40}")+" || ", 20) + "false",
			"RESOURCE_LIMIT", "predicate regex exceeds planning limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireRefusal(t, tc.code, tc.message, celprofile.AdmitRegex(checked(t, tc.source)))
		})
	}

	for name, source := range map[string]string{
		"no regex":                    `name == "a"`,
		"both standard overloads":     `matches(name, "^a{2}$") && ` + matches("a+"),
		"a pattern at the byte limit": matches(strings.Repeat("a", celprofile.MaxRegexPatternBytes)),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, celprofile.AdmitRegex(checked(t, source)))
		})
	}
}
