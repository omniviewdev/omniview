package report

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

// pprofBytes makes a gzip profile of n functions: function i has i+1 own samples of 10 ns, and calls the function main.root.
func pprofBytes(t *testing.T, n int) []byte {
	t.Helper()
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		PeriodType: &profile.ValueType{Type: "cpu", Unit: "nanoseconds"}, Period: 10,
	}
	root := &profile.Function{ID: 1, Name: "main.root"}
	rootLoc := &profile.Location{ID: 1, Line: []profile.Line{{Function: root}}}
	p.Function, p.Location = append(p.Function, root), append(p.Location, rootLoc)
	for i := 0; i < n; i++ {
		fn := &profile.Function{ID: uint64(i + 2), Name: fmt.Sprintf("pkg.f%02d", i)}
		loc := &profile.Location{ID: uint64(i + 2), Line: []profile.Line{{Function: fn}}}
		p.Function, p.Location = append(p.Function, fn), append(p.Location, loc)
		p.Sample = append(p.Sample, &profile.Sample{Location: []*profile.Location{loc, rootLoc}, Value: []int64{int64(i + 1), int64(i+1) * 10}})
	}
	var buf bytes.Buffer
	require.NoError(t, p.Write(&buf))
	return buf.Bytes()
}

func TestProfilePreviewIsTheTop20FunctionsByOwnCost(t *testing.T) {
	var pf PreviewFile
	profileTable(&pf, pprofBytes(t, 30))
	require.Equal(t, KindTable, pf.Kind)
	require.Len(t, pf.Rows, topFunctions)
	require.Equal(t, 31, pf.Total)
	require.True(t, pf.Truncated)
	// The default sample type is the last one, cpu: function 29 owns 29+1 samples of 10 ns.
	require.Equal(t, []string{"pkg.f29", "300", "300"}, pf.Rows[0])
	require.Equal(t, "pkg.f10", pf.Rows[topFunctions-1][0])
	for _, row := range pf.Rows {
		require.NotEqual(t, "main.root", row[0], "a caller that owns nothing is not in the top 20 of 30 owners")
	}
}

func TestProfilePreviewSaysWhenItCannotRead(t *testing.T) {
	var pf PreviewFile
	profileTable(&pf, []byte("not a profile"))
	require.Equal(t, KindText, pf.Kind)
	require.Contains(t, pf.Text, "cannot be read")
}

func slowService(t *testing.T, calls *[]*bundle.Bundle) (*Service, *bundle.Capture) {
	t.Helper()
	now := time.Now()
	capt := &bundle.Capture{ID: "ovc_1", Mode: bundle.CaptureRecord, TakenAt: now, Window: 10 * time.Second,
		Profiles: []bundle.CaptureFile{{Name: "host-cpu", Data: pprofBytes(t, 3)}}}
	s := newService(t, state(t, "secret-x", now), now)
	s.cfg.Capture = func() *bundle.Capture { return capt }
	s.cfg.ReportCreated = func(_ context.Context, b *bundle.Bundle) { *calls = append(*calls, b) }
	s.cfg.OpenURL = func(string, int) error { return nil }
	return s, capt
}

func TestSlowDraftHoldsTheCaptureAndReportCreatedIsToldOncePerReport(t *testing.T) {
	var calls []*bundle.Bundle
	s, _ := slowService(t, &calls)
	ctx := context.Background()
	d, err := s.Begin(ctx, Launch{Category: "slow"})
	require.NoError(t, err)
	var profiles ItemView
	for _, it := range d.Items {
		if it.ID == "profiles" {
			profiles = it
		}
	}
	require.True(t, profiles.On, "the capture's profiles start on for a slow report")
	require.Contains(t, previewText(t, s, "profiles"), "pkg.f02")

	// A preview and a rebuild tell nothing.
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "slow"})
	require.NoError(t, err)
	require.Empty(t, calls)

	form := Form{Category: "slow", Description: "it was slow"}
	res, err := s.SaveBundle(form)
	require.NoError(t, err)
	require.True(t, res.Saved)
	require.Len(t, calls, 1)
	require.Equal(t, d.ReportID, calls[0].ReportID)
	require.NotNil(t, calls[0].Capture)

	// The same report leaving another way is not told again.
	_, err = s.OpenIssue(form)
	require.NoError(t, err)
	require.Len(t, calls, 1)

	// A new draft is a new report: opening its issue tells once.
	_, err = s.Begin(ctx, Launch{Category: "slow"})
	require.NoError(t, err)
	_, err = s.OpenIssue(form)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	require.NotEqual(t, calls[0].ReportID, calls[1].ReportID)
}

func TestClosedSaveDialogTellsNothing(t *testing.T) {
	var calls []*bundle.Bundle
	s, _ := slowService(t, &calls)
	s.cfg.SaveDialog = func(string) (string, error) { return "", nil }
	_, err := s.Begin(context.Background(), Launch{Category: "slow"})
	require.NoError(t, err)
	_, err = s.SaveBundle(Form{Category: "slow", Description: "x"})
	require.NoError(t, err)
	require.Empty(t, calls)
}

func TestNewCaptureTurnsItsItemsOnAgain(t *testing.T) {
	var calls []*bundle.Bundle
	s, capt := slowService(t, &calls)
	ctx := context.Background()
	_, err := s.Begin(ctx, Launch{Category: "slow"})
	require.NoError(t, err)
	_, err = s.SetItem("profiles", false)
	require.NoError(t, err)
	d, err := s.Rebuild(ctx, RebuildRequest{Category: "slow"})
	require.NoError(t, err)
	for _, it := range d.Items {
		if it.ID == "profiles" {
			require.False(t, it.On, "the person's switch stays for the same capture")
		}
	}
	capt2 := *capt
	capt2.ID = "ovc_2"
	s.cfg.Capture = func() *bundle.Capture { return &capt2 }
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "slow"})
	require.NoError(t, err)
	for _, it := range d.Items {
		if it.ID == "profiles" {
			require.True(t, it.On, "a new capture's items start on")
		}
	}
}
