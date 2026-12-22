---
'@omniviewdev/runtime': patch
---

What a plugin's bundle imports to read or open something of a plugin now acts for the bundle's plugin, whatever it is passed: `useBinding` (every source, not only `graph`), `useResourceTypes`, `useConnections`, `listConnections`, `useConnectionReadiness`, `useConnectionMetadata`, `useResolvedResourceTarget`, `useMetricCatalog`, `useMetricObservation`, `useTableMetricObservation`, `openLogSession` and `pluginData`. `useBinding` takes a binding and a projection as data alone (own enumerable members), so a getter, a `toJSON` or a member of a prototype says nothing of them, and answers a binding that lacks what its open reads as unsupported instead of throwing.
