package actions

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The run of a delete says what became of its objects, as nothing else does: which were left, and why.
func TestTheRunOfADeleteNamesWhatWasLeft(t *testing.T) {
	said := func(total int, left ...[2]string) string {
		reasons := deleteReasons{total: total, names: nil, order: nil}
		for _, one := range left {
			reasons.add(one[0], one[1])
		}
		return reasons.String()
	}
	require.Empty(t, said(3))
	require.Equal(t, "It is protected.", said(1, [2]string{"alpha", "It is protected."}), "the title names the only one")
	require.Equal(t, "alpha, gamma: It is protected. beta: gone.",
		said(3, [2]string{"alpha", "It is protected"}, [2]string{"beta", "gone."}, [2]string{"gamma", "It is protected"}))
	require.NotContains(t, said(1, [2]string{"a", strings.Repeat("x", 2980) + " Bearer abcdefghijklmnopqrstuvwxyz0123456789"}), "abcdefgh", "redacted before it is cut")
	require.Equal(t, "a, b, c and 2 more: gone.",
		said(9, [2]string{"a", "gone."}, [2]string{"b", "gone."}, [2]string{"c", "gone."}, [2]string{"d", "gone."}, [2]string{"e", "gone."}))
}

// A server's reason often names its object, so each object has its own: the text is still one that a record takes.
func TestTheRunOfABigDeleteKeepsItsReasons(t *testing.T) {
	for _, tc := range []struct{ total, bytes int }{{50, 120}, {50, 4000}, {1, 4096}} {
		var tally batchTally
		reasons := deleteReasons{total: tc.total, names: nil, order: nil}
		for i := range tc.total {
			tally.unknown++
			reasons.add(fmt.Sprintf("widget-%d", i), fmt.Sprintf("widget-%d is protected ", i)+strings.Repeat("é", tc.bytes/2-15)+".")
		}
		tally.reason = reasons.String()
		said := tally.presentation("Delete")
		require.NoError(t, resourcev2.ValidateActivityPresentation(said))
		require.Contains(t, said.Message, "widget-0 is protected")
		require.Contains(t, said.Message, fmt.Sprintf("%d unknown", tc.total))
		require.Equal(t, tc.total > 1, strings.Contains(said.Message, "and 47 more."), said.Message)
	}
}
