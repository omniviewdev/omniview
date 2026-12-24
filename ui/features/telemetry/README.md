# ui/features/telemetry (frozen)

This directory serves the legacy shell (`ui/`). It is frozen: fix bugs only, add no features.
New telemetry code goes in `ui-next/telemetry`. The legacy shell retires with `ui/`.

`tracing.ts` sends batched version 1 envelopes to `TelemetryBinding.IngestFrontend`, the same entry
point as `ui-next`. Only span names declared with `sources: [frontend]` in `telemetry/registry.yaml`
are accepted by the host. The contract fixture `internal/telemetry/testdata/legacy_exporter_envelope.json`
ties this exporter to the Go validator.
