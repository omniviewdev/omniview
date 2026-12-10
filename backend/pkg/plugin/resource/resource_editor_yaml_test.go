package resource

import (
	"context"
	"math"
	"strings"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
)

func TestEditorYAMLStructuralBudgetRejectsBeforeTaggedValues(t *testing.T) {
	for _, tc := range []struct {
		name  string
		draft string
		nodes int
	}{
		{name: "mapping width", draft: "a: 1\nb: 2\nc: 3\n", nodes: 3},
		{name: "sequence width", draft: "a: [1, 2, 3]\n", nodes: 4},
		{name: "aggregate siblings", draft: "a: [1, 2]\nb: {c: 3, d: 4}\n", nodes: 6},
		{name: "refuse before invalid payload conversion", draft: "a: !!float .nan\nb: [1, 2]\n", nodes: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := parseEditorYAMLWithin(t.Context(), tc.draft, tc.nodes)
			require.ErrorIs(t, err, errResourceReviewLimit)
			require.Empty(t, value)
		})
	}
}

func TestEditorYAMLAdmitsExactBudgetAndKeepsTypedContent(t *testing.T) {
	const draft = "a: [true, {long: 18446744073709551615}]\nb: 'a: [nested?, still text]' # [not a node]\nc: -0.0\n"
	value, err := parseEditorYAMLWithin(t.Context(), draft, 7)
	require.NoError(t, err)
	want, err := resourcev2.ValueFromNative(map[string]any{
		"a": []any{true, map[string]any{"long": ^uint64(0)}},
		"b": "a: [nested?, still text]",
		"c": math.Copysign(0, -1),
	})
	require.NoError(t, err)
	require.Equal(t, want, value)
	require.True(t, math.Signbit(value.Map["c"].Double), "negative zero must survive parsing")
}

func TestEditorYAMLRefusesDepthAndCanceledDecode(t *testing.T) {
	depth := resourcev2.MaxValueDepth + 1
	draft := "x: " + strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth)
	_, err := parseEditorYAML(t.Context(), draft)
	require.ErrorIs(t, err, errResourceReviewLimit)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = parseEditorYAML(ctx, "x: [1, 2]")
	require.ErrorIs(t, err, context.Canceled)
}
