---
'@omniviewdev/runtime': minor
---

A read of changes returns the runs of the actions that touched what its changes are of, as a second kind of change. `GraphHistoryChanges.runs` lists them with `at`, the instant the history recorded each run at (`GraphHistoryChangeRun`), and a page is a stretch of the order of the window: every entry of a page comes before every entry of the page after it, by instant and, at one instant, the changes before the runs. `GraphHistoryChangesReadRequest` is a read around one resource (`GraphHistoryChangesRequest`, as before) or of populations (`GraphHistoryPopulationChangesRequest`): `connections` name the connections a watch names, each narrowed to some types, and none reads every connection the caller may read.

`GraphQueryClient.actionRuns` takes a `GraphHistoryActionRunsRequest`: the request of one resource's runs (`GraphHistoryRequest`, unchanged, and what `HistoryHostV1.actionRuns` takes) or `GraphHistoryPopulationRunsRequest`, the runs that touched resources of the populations of a connection, oldest first, narrowed by `units` and read over a window. A run of populations tells its resources in `GraphActionRun.links`, leaves `role` empty (the union of `role` gains `''`) and the answer carries `settled`.
