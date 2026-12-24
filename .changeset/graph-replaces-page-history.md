---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': patch
---

A plugin's pages read the graph of their plugin's connections through `ctx.graph` (`GraphHostV1`: `info`, `neighbourhood`, `linked`, `history`, `changes`, `find`, `path`, `diff`, `explain`, `dependents`, `coverage`, `catalog`, `actionRuns` and `show`), and `useBinding({ source: 'graph' })` also follows `history` and `changes`, as feeds. `ctx.history` and everything that was only its own (`HistoryHostV1`, its request and answer types, `createHistoryDouble`) is removed, as are the window's follower of the host's signal (`graphHistoryFollower`, `createGraphHistoryFollower`, not part of a plugin's entry). A plugin's tests of a view make a stand-in with `createGraphDouble` from `@omniviewdev/runtime/ui/testing`. A plugin built against `ctx.history` finds the member absent, as on a host with no history, and offers no view of it (docs/graph/MIGRATING.md).
