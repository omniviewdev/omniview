package signals_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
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
		require.NotEmpty(t, row.Sentence)
		require.LessOrEqual(t, len(row.Sentence), signals.MaxMessageBytes)
		require.NotContains(t, row.Sentence, "\n")
		err := hub.NewError(row.Class)
		require.Contains(t, err.Error(), row.Sentence)
		require.Equal(t, row.Sentence, err.GRPCStatus().Message())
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
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(hub.NewError(hub.ClassTooLarge)))
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(fmt.Errorf("while polling: %w", hub.NewError(hub.ClassTooLarge))))
	require.Equal(t, hub.ClassDeadline, hub.ClassOf(fmt.Errorf("provider: %w", context.DeadlineExceeded)))
	require.Equal(t, hub.ClassFailed, hub.ClassOf(errors.New("anything else")))
}

func TestTelemetryAttributesTheHubErrorToItsClass(t *testing.T) {
	for class, code := range map[hub.Class]string{
		hub.ClassDenied:      "FORBIDDEN",
		hub.ClassTooLarge:    "RESOURCE_LIMIT",
		hub.ClassDeadline:    "TIMEOUT",
		hub.ClassUnavailable: "UNAVAILABLE",
		hub.ClassNotFound:    "NOT_FOUND",
		hub.ClassUnsupported: "UNSUPPORTED",
		hub.ClassInvalid:     "INVALID_REQUEST",
		hub.ClassFailed:      "INTERNAL",
	} {
		t.Run(string(class), func(t *testing.T) {
			err := fmt.Errorf("read: %w", &hub.Error{Class: class})
			require.Equal(t, code, telemetryutil.ErrorClass(err))
		})
	}
}

func TestProviderCannotDeclareAHostDenial(t *testing.T) {
	err := fmt.Errorf("provider: %w", &hub.Error{Class: hub.ClassDenied})
	require.Equal(t, hub.ClassFailed, hub.ProviderClassOf(err))
	require.Equal(t, hub.ClassDenied, hub.ClassOf(err))
	require.Equal(t, hub.ClassDeadline, hub.ProviderClassOf(fmt.Errorf("query: %w", context.DeadlineExceeded)))
}

func TestClassifiesProviderStatusesWithoutUsingTheirText(t *testing.T) {
	for _, test := range []struct {
		code  codes.Code
		class hub.Class
	}{
		{codes.DeadlineExceeded, hub.ClassDeadline},
		{codes.InvalidArgument, hub.ClassInvalid},
		{codes.PermissionDenied, hub.ClassDenied},
		{codes.Unimplemented, hub.ClassUnsupported},
		{codes.Unavailable, hub.ClassUnavailable},
		{codes.NotFound, hub.ClassNotFound},
		{codes.ResourceExhausted, hub.ClassTooLarge},
		{codes.Internal, hub.ClassFailed},
		{codes.Unknown, hub.ClassFailed},
	} {
		t.Run(test.code.String(), func(t *testing.T) {
			err := fmt.Errorf("query: %w", grpcstatus.Error(test.code, "provider diagnostic"))
			class := hub.ProviderClassOf(err)
			require.Equal(t, test.class, class)
			require.NotContains(t, hub.NewError(class).Error(), "provider diagnostic")
		})
	}
}

func TestAnErrorOfTheHubMatchesByClass(t *testing.T) {
	err := hub.NewError(hub.ClassDenied)
	require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
	require.NotErrorIs(t, err, hub.NewError(hub.ClassInvalid))
}
