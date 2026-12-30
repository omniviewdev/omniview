package window

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnlyLiveReportPageMayAccessDraft(t *testing.T) {
	h := newTestHarness(t, "", 0)
	ctx := callFrom(ReportWindowName)
	require.False(t, OwnsReportPage(ctx, h.service))
	_, err := h.service.OpenReport(ReportLaunch{})
	require.NoError(t, err)
	require.True(t, OwnsReportPage(ctx, h.service))
	require.False(t, OwnsReportPage(callFrom(MainWindowName), h.service))
	require.False(t, OwnsReportPage(t.Context(), h.service))
	require.NoError(t, h.service.Close(ReportWindowName))
	require.False(t, OwnsReportPage(ctx, h.service))
}

func TestOpenReportKeepsOneWindowAndTellsItTheLaunch(t *testing.T) {
	h := newTestHarness(t, "", 0)
	name, err := h.service.OpenReport(ReportLaunch{Category: "plugin", Plugin: "demo"})
	require.NoError(t, err)
	require.Equal(t, ReportWindowName, name)
	again, err := h.service.OpenReport(ReportLaunch{Category: "slow"})
	require.NoError(t, err)
	require.Equal(t, ReportWindowName, again)

	reports := 0
	for _, info := range h.service.List(t.Context()) {
		if info.Kind == KindReport {
			reports++
			assert.Equal(t, ReportWindowName, info.Name)
		}
	}
	assert.Equal(t, 1, reports)
	assert.Equal(t, ReportLaunch{RequestID: 2, Category: "slow"}, h.service.GetReportLaunch())
}

func TestOpenReportRejectsUnknownCategoryAndOpenRefusesTheKind(t *testing.T) {
	h := newTestHarness(t, "", 0)
	_, err := h.service.OpenReport(ReportLaunch{Category: "bogus"})
	require.Error(t, err)
	_, err = h.service.Open(OpenRequest{Kind: KindReport})
	require.ErrorIs(t, err, ErrInvalidKind)
}

func TestReportWindowIsNotSavedAndCallsBackWhenClosed(t *testing.T) {
	h := newTestHarness(t, "", 0)
	closed := make(chan struct{}, 1)
	h.service.reportClosed = func() { closed <- struct{}{} }
	_, err := h.service.OpenReport(ReportLaunch{})
	require.NoError(t, err)
	for _, w := range h.service.snapshotSession().Windows {
		assert.NotEqual(t, KindReport, w.Kind)
	}
	require.NoError(t, h.service.Close(ReportWindowName))
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("the report window's close was not announced")
	}
	for _, info := range h.service.List(t.Context()) {
		assert.NotEqual(t, KindReport, info.Kind)
	}
}
