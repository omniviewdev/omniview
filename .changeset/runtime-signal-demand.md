---
"@omniviewdev/runtime": minor
---

`@omniviewdev/runtime/ui/v2` exports `useTableSignalDemand(options)`: the signals of the rows of a table that are in view, watched as one request, with the shape that `useTableMetricObservation` answers. A new demand replaces the watch, and the values of rows that stay are shown until the new one answers. A host that predates the entry has no name: a plugin that needs it tests for it.
