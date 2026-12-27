package main

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	appdiagnostics "github.com/omniviewdev/omniview/internal/diagnostics"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

func TestQuitEndClosesTheCrashMarkerFirstAndOnce(t *testing.T) {
	dir := t.TempDir()
	capture, err := crashcapture.Start(dir, crash.Meta{SessionID: "quit1"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = capture.Close() })
	marker := filepath.Join(dir, "quit1.running")

	var order []string
	var options application.Options
	end := installQuitEnd(&options, capture)
	end.closeDiagnostics = func() {
		require.NoFileExists(t, marker)
		order = append(order, "diagnostics")
	}
	end.confirm = func() { order = append(order, "supervisor") }
	require.FileExists(t, marker, "a hang or a kill while the services stop must still be reported")
	options.PostShutdown()
	// Where app.Run returns, main runs it again after Wails has.
	end.run()
	require.Equal(t, []string{"diagnostics", "supervisor"}, order)
}

// silentExporter never answers, whatever its context says.
type silentExporter struct{ release chan struct{} }

func (silentExporter) Temporality(k sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(k)
}

func (silentExporter) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}

func (e silentExporter) Export(context.Context, *metricdata.ResourceMetrics) error {
	<-e.release
	return nil
}

func (e silentExporter) ForceFlush(context.Context) error {
	<-e.release
	return nil
}

func (e silentExporter) Shutdown(context.Context) error {
	<-e.release
	return nil
}

func TestQuitEndDoesNotWaitForAnExporterThatNeverAnswers(t *testing.T) {
	directory := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		service, err := appdiagnostics.New(appdiagnostics.Options{Directory: directory})
		require.NoError(t, err)
		exporter := silentExporter{release: make(chan struct{})}
		service.SetRemote(exporter)
		confirmed, closed := false, make(chan struct{})
		end := quitEnd{
			closeDiagnostics: func() {
				defer close(closed)
				_ = service.Close()
			},
			confirm: func() { confirmed = true },
		}
		start := time.Now()
		end.run()
		require.Equal(t, diagnosticsCloseLimit, time.Since(start))
		require.True(t, confirmed)
		close(exporter.release)
		<-closed
	})
}
