---
"@omniviewdev/runtime": minor
---

`@omniviewdev/runtime/ui/v2` exports the finite metric hooks, so a page of the new UI can draw the measurements the host collects for its records: `useMetricCatalog`, `useMetricObservation` and `useTableMetricObservation`, with their types in the runtime's own terms (`MetricTarget`, `MetricSource`, `MetricCatalog`, `MetricDescriptor`, `PreparedMetricResult`, `PreparedMetricPoint`, `PreparedMetricUnit`, `MetricObservation`, `TableMetricObservation`). They are the main entry's own functions; the generated wire classes the previous UI passes stay assignable to the new types, and the hooks no longer import `@omniviewdev/base-ui`.

`useTableMetricObservation` takes `shape`, `durationMs` and `stepMs`, so a table can ask for each row's trend over a moving window instead of its latest value. A cell that a request answered without a sample loads again when the window changes. A contribution's copy of the entry names the contributor as the owner of every metric request.
