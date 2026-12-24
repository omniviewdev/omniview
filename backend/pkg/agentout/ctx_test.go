package agentout

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A context that carries no size, or a size that is not one, is a bug of the caller, and the smallest reply is the safe one.
func TestResponseBytesFromIsTheLeastWhenNothingIsSet(t *testing.T) {
	require.Equal(t, MinPersonBytes, ResponseBytesFrom(context.Background()))
	require.Equal(t, MinPersonBytes, ResponseBytesFrom(WithResponseBytes(context.Background(), 0)))
	require.Equal(t, MinPersonBytes, ResponseBytesFrom(WithResponseBytes(context.Background(), -5)))
}

func TestResponseBytesFromClampsToWhatAPersonCanSet(t *testing.T) {
	for _, tc := range []struct{ set, want int }{
		{1, MinPersonBytes},
		{MinPersonBytes - 1, MinPersonBytes},
		{MinPersonBytes, MinPersonBytes},
		{100_000, 100_000},
		{MaxResponseBytes, MaxResponseBytes},
		{MaxResponseBytes + 1, MaxResponseBytes},
		{math.MaxInt, MaxResponseBytes},
	} {
		require.Equal(t, tc.want, ResponseBytesFrom(WithResponseBytes(context.Background(), tc.set)), "set %d", tc.set)
	}
}

type ctxKey struct{}

func TestResponseBytesSurvivesADerivedContext(t *testing.T) {
	ctx := WithResponseBytes(context.Background(), 64<<10)
	derived, cancel := context.WithCancel(context.WithValue(ctx, ctxKey{}, "other"))
	defer cancel()
	require.Equal(t, 64<<10, ResponseBytesFrom(derived))

	// The nearest value wins, and the parent keeps its own.
	narrower := WithResponseBytes(derived, MinPersonBytes)
	require.Equal(t, MinPersonBytes, ResponseBytesFrom(narrower))
	require.Equal(t, 64<<10, ResponseBytesFrom(ctx))
}

func TestTooLargeIsWhatFitAnswersForAValueThatIsNotAListAndDoesNotFit(t *testing.T) {
	for _, asked := range []Budget{{ResponseBytes: MinResponseBytes}, {ResponseBytes: 300, ItemLimit: 3}, {ResponseBytes: 0}} {
		big := map[string]string{"description": strings.Repeat("x", 2*MaxResponseBytes)}
		want, wantTrunc := Fit(big, asked)
		got, gotTrunc := TooLarge(asked)
		require.Equal(t, want, got)
		require.Equal(t, wantTrunc, gotTrunc)
		require.Nil(t, got.Structured)
		require.Equal(t, Truncation{Truncated: true, Omitted: 0, Budget: asked.effective()}, gotTrunc)
		require.Equal(t, noticeOf(t, 0, asked.effective()), got.Text)
		require.LessOrEqual(t, len(got.Text), asked.effective().ResponseBytes)
	}
}

// Whatever the person's size, a list is cut to whole entries that fit it, the notice
// included, and the entries kept are the first ones.
func TestFitKeepsWholeEntriesAtTheSizesAPersonCanSet(t *testing.T) {
	list := paddedRows(20_000) // 30 bytes each: more than 256 KiB
	for _, size := range []int{MinPersonBytes, DefaultResponseBytes, MaxResponseBytes} {
		res, trunc := Fit(list, Budget{ResponseBytes: ResponseBytesFrom(WithResponseBytes(context.Background(), size))})
		require.LessOrEqual(t, len(res.Text), size)
		require.True(t, trunc.Truncated)
		require.Equal(t, size, trunc.Budget.ResponseBytes)
		shown, ok := res.Structured.([]row)
		require.True(t, ok)
		require.Equal(t, list[:len(shown)], shown)
		require.Equal(t, len(list)-len(shown), trunc.Omitted)
		require.Equal(t, compact(t, shown), strings.SplitN(res.Text, "\n", 2)[0])
		// Entries are 30 bytes and the notice is short: almost the whole budget is used.
		require.Greater(t, len(res.Text), size-len(shown[0].Name)-len(noticeOf(t, 0, trunc.Budget))-len(`{"name":"","size":1},`))
	}
}
