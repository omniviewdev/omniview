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
		reasons := batchReasons{total: total, names: nil, order: nil}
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
		reasons := batchReasons{total: tc.total, names: nil, order: nil}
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

// A server's refusal often names the object it made for the run: refusals that differ by that name alone are one reason, said once with the objects it holds for, and a count that the headline says is
// not said again.
func TestABatchSaysARefusalThatDiffersByTheObjectsNameOnce(t *testing.T) {
	reasons := batchReasons{total: 4, names: nil, order: nil}
	for _, name := range []string{"report", "sync", "purge", "index"} {
		reasons.add(name, `jobs.batch "`+name+`-manual-x2v9k" is forbidden: exceeded quota: "shop-quota", used: 5, limited: 5`)
	}
	tally := batchTally{failed: 4, reason: reasons.String()}
	require.Equal(t, `report, sync, purge and 1 more: jobs.batch "…" is forbidden: exceeded quota: "shop-quota", used: 5, limited: 5.`, tally.presentation("Run Now").Message)

	only := batchReasons{total: 1, names: nil, order: nil}
	only.add("report", `jobs.batch "report-manual-x2v9k" is forbidden`)
	require.Equal(t, `jobs.batch "report-manual-x2v9k" is forbidden.`, only.String(), "one object keeps every word")

	mixed := batchTally{succeeded: 3, failed: 7, reason: "a: gone."}
	require.Equal(t, "a: gone. 3 succeeded, 7 failed.", mixed.presentation("Restart").Message)
	require.Empty(t, batchTally{failed: 2}.presentation("Restart").Message, "nothing left to say beside the headline")
	require.Equal(t, "2 denied.", batchTally{denied: 2}.presentation("Restart").Message)
}
