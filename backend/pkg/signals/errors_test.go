package signals_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The table holds each class to the status of a frame row and to the reason of a check, so these are the answers that the plan names for each of the eight classes.
func TestTheErrorTableHoldsEachClassToItsStatusAndItsReason(t *testing.T) {
	want := map[hub.Class]struct {
		status signals.Status
		reason check.Reason
	}{
		hub.ClassUnsupported: {signals.StatusUnsupported, check.ReasonMissing},
		hub.ClassDenied:      {signals.StatusDenied, check.ReasonForbidden},
		hub.ClassNotFound:    {signals.StatusMissing, check.ReasonMissing},
		hub.ClassInvalid:     {signals.StatusInvalidContext, check.ReasonInvalid},
		hub.ClassUnavailable: {signals.StatusFailed, check.ReasonUnavailable},
		hub.ClassDeadline:    {signals.StatusFailed, check.ReasonUnavailable},
		hub.ClassTooLarge:    {signals.StatusFailed, check.ReasonOverBudget},
		hub.ClassFailed:      {signals.StatusFailed, check.ReasonUnavailable},
	}
	table := hub.Table()
	require.Len(t, table, len(want))
	for _, row := range table {
		expected, found := want[row.Class]
		require.True(t, found, "class %q is not one of the eight", row.Class)
		require.Equal(t, expected.status, row.Status, row.Class)
		require.Equal(t, string(expected.reason), string(row.Reason), row.Class)
		require.Equal(t, row.Status, row.Class.Status())
		require.Equal(t, row.Reason, row.Class.Reason())
	}
}

func TestEveryStatusThatIsNotOKHasAReasonAndTheTableAgreesWithIt(t *testing.T) {
	for _, status := range signals.Statuses() {
		reason, found := hub.ReasonOf(status)
		require.Equal(t, status != signals.StatusOK, found, status)
		if found {
			require.Contains(t, []check.Reason{check.ReasonMissing, check.ReasonForbidden, check.ReasonOverBudget, check.ReasonUnavailable, check.ReasonInvalid}, check.Reason(reason))
		}
	}
	for _, row := range hub.Table() {
		reason, _ := hub.ReasonOf(row.Status)
		if row.Class == hub.ClassTooLarge {
			require.Equal(t, hub.ReasonOverBudget, row.Reason)
			continue
		}
		require.Equal(t, reason, row.Reason, "the class %q", row.Class)
	}
}

func TestEveryReasonOfTheTableIsAReasonOfACheck(t *testing.T) {
	reasons := []check.Reason{check.ReasonMissing, check.ReasonForbidden, check.ReasonOverBudget, check.ReasonUnavailable, check.ReasonInvalid}
	for _, row := range hub.Table() {
		require.True(t, slices.Contains(reasons, check.Reason(row.Reason)), "%s: %q is not a reason of a check", row.Class, row.Reason)
	}
}

func TestClassOfTellsAnErrorOfTheHubFromOtherErrors(t *testing.T) {
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(hub.NewError(hub.ClassTooLarge, "too many interests")))
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(fmt.Errorf("while polling: %w", hub.NewError(hub.ClassTooLarge, "too many interests"))))
	require.Equal(t, hub.ClassDeadline, hub.ClassOf(fmt.Errorf("provider: %w", context.DeadlineExceeded)))
	require.Equal(t, hub.ClassFailed, hub.ClassOf(errors.New("anything else")))
}

func TestAnErrorOfTheHubMatchesByClass(t *testing.T) {
	err := hub.NewError(hub.ClassDenied, "a sentence")
	require.ErrorIs(t, err, hub.NewError(hub.ClassDenied, ""))
	require.NotErrorIs(t, err, hub.NewError(hub.ClassInvalid, ""))
}
