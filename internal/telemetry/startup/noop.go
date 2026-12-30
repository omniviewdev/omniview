package startup

import (
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

//nolint:gochecknoglobals // stateless no-op providers for a join given none
var (
	noopMeter  = metricnoop.NewMeterProvider()
	noopTracer = tracenoop.NewTracerProvider()
)
