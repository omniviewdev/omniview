package actions

import (
	"fmt"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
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
	// The reason comes first: a place that has room for a part of the message shows why before which.
	require.Equal(t, "2 reasons: It is protected (alpha, gamma). gone (beta).",
		said(3, [2]string{"alpha", "It is protected"}, [2]string{"beta", "gone."}, [2]string{"gamma", "It is protected"}))
	require.NotContains(t, said(1, [2]string{"a", strings.Repeat("x", 2980) + " Bearer abcdefghijklmnopqrstuvwxyz0123456789"}), "abcdefgh", "redacted before it is cut")
	require.Equal(t, "gone (a, b, c and 2 more).",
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
	require.Equal(t, `jobs.batch "…" is forbidden: exceeded quota: "shop-quota", used: 5, limited: 5 (report, sync, purge and 1 more).`, tally.presentation("Run Now").Message)

	only := batchReasons{total: 1, names: nil, order: nil}
	only.add("report", `jobs.batch "report-manual-x2v9k" is forbidden`)
	require.Equal(t, `jobs.batch "report-manual-x2v9k" is forbidden.`, only.String(), "one object keeps every word")

	// The headline says how many failed of how many, and the run lists each: the message says neither again.
	mixed := batchTally{succeeded: 3, failed: 7, reason: "gone (a)."}
	require.Equal(t, "gone (a).", mixed.presentation("Restart").Message)
	rest := batchTally{succeeded: 3, failed: 7, unknown: 1, skipped: 2, reason: "gone (a)."}
	require.Equal(t, "gone (a). 1 unknown, 2 skipped.", rest.presentation("Restart").Message)
	require.Equal(t, "3 succeeded, 1 unknown.", batchTally{succeeded: 3, unknown: 1}.presentation("Restart").Message, "where none failed the headline counts nothing")
	require.Empty(t, batchTally{failed: 2}.presentation("Restart").Message, "nothing left to say beside the headline")
	require.Equal(t, "2 denied.", batchTally{denied: 2}.presentation("Restart").Message)
}

// A delete counts as its own record says it, or the run lists "11 failed" and its message adds "3 denied." for three of those.
func TestADeleteBatchCountsAsDeniedOnlyWhatWasRefusedBeforeItWasSent(t *testing.T) {
	var tally batchTally
	tally.addDelete(DeleteBatchOutcome{Status: deleteFailed, Error: &apperror.AppError{Code: actionForbiddenCode}})
	tally.addDelete(DeleteBatchOutcome{Status: deleteFailed, Error: &apperror.AppError{Code: actionForbiddenCode, NotDispatched: true}})
	require.Equal(t, [2]int{1, 1}, [2]int{tally.failed, tally.denied})
}
