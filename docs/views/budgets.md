# Source view budgets

The budgets of the composable views plan (section 12) that the host's source sessions and their delivery to windows are held to (phase V2), with what the host measures beside each. A row that is a count says which test asserts it. A row that is a time or a size says which benchmark leaf measured it. A row that nothing measures says so, and holds no number that was not measured.

## Where the numbers come from

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Machine | A Docker container limited to 2 CPUs (`--cpus 2`; the leaves ran with `GOMAXPROCS` 2), image `ci2-linux-arm64` (Go 1.27.4, linux/arm64, kernel 7.0.14-linuxkit), on an Apple M5 Max host. The host ran other work while the leaves ran: its load average was 13.7 when the run began and 9.1 when it ended. |
| Commit | omniview `roadmap/v2-budgets-refresh` on `406e23397` (the byte budget, `degraded`, the counters and the refresh after a run), with the working tree of the change that adds this file and `source_delivery_bench_test.go`. Re-record after it merges. |
| Date | 2026-12-15 |
| Run | `docker run --rm --cpus 2 -v <worktree>:/src -w /src -v <module cache>:/go/pkg/mod -v <build cache>:/root/.cache/go-build -e GOWORK=off -e GOTOOLCHAIN=local -e GOFLAGS=-buildvcs=false <image> go test -run '^$' -bench SourceViewDelivery -benchmem -count=5 ./backend/pkg/plugin/resource/`, one run at a time under the shared bench lock. The default benchtime (1 s) took about 35,000 deltas in a sample of one window and 15,000 in a sample of four. |
| Statistic | 5 samples. The tables give the median of the 5 and, in brackets, the lowest and the highest. `p95-ns/op` is the 95th percentile of the time of one delta in a sample, from the upstream's frame to the dispatch to the last window that reads it; `ns/op` is the mean round of a sample, which includes handing the answer to the benchmark. |

The figures move with the load of the host: read them as an order of magnitude. The nightly run compares a candidate with a baseline measured on the same runner in the same run, and does not compare against these.

## What the leaves time

`BenchmarkViewDataDelivery` (`backend/pkg/plugin/resource/source_delivery_bench_test.go`; named `BenchmarkSourceViewDelivery` before the delivery moved into `backend/pkg/viewdata`, with the same leaves) runs the host's own coordinator, sessions, views and delivery against a provider that is a fixture, with native windows that note when they are told. It times what the host does, not what it waits for: the delivery tells at once (the interval between two batches is 0) and a window's budget is large enough to hold nothing back. A first run left the budget at its real size, 4 MiB in a second and 16 MiB in a burst. The leaves send a change as soon as the last was told, so a sample of 10,000 deltas is more than the burst holds: the mean of a delta was 1.6 ms while its median stayed at 28 µs, and the largest delta waited 252 ms, which is the widened interval of 250 ms. That is the budget working, and `source_budget_test.go` tests it with a clock that a test moves; it is not what these leaves are for.

Each delta is an upsert of one new record of the Pod type. Each upstream's snapshot is empty.

| Leaf | Dataset |
| --- | --- |
| `fanout/windows=1`, `fanout/windows=4` | One list, which is one upstream, read by 1 or 4 windows with one view each. |
| `idle/views=0`, `idle/views=1000` | One window reads a list whose changes are timed. With 1,000 views, 4 other windows of 250 views each (the cap is 256 views in a window) read the list of another connection, which is a second upstream that does not change. The leaf also watches for 300 ms, once the views have their snapshot, for the timers that the delivery and the coordinator set (`idle-timers-armed`) and the timers the delivery holds (`idle-timers-held`). |
| `state/bindings=256` | 256 bindings, each its own upstream (the namespace-scoped list of 4 connections, 64 namespaces each), read by one window with 256 views, the cap. No binding holds a row. The leaf reports the memory the bindings keep (`retained-B`: the live heap and the stacks of the goroutines that serve them, after a collection, less what the host held before) and times one sampling of the counters of the sessions and the deliveries. |

## Budgets and measurements

| Measure | Budget | Measured | How, and what it leaves out |
| --- | --- | --- | --- |
| Plugin watches for one list open in two windows | exactly 1 | **1** | A count. `TestWindowsOfOneAudienceShareOneUpstreamAndKeepTheirViewsApart`. |
| Upstreams for 20 panels on 8 distinct bindings | exactly 8 | **8** | A count. `TestTwentyPanelsOnEightBindingsOpenEightUpstreams`. |
| Idle upstreams of the host together | 256 MiB, as the host charges them | **0** over it | A count of what the host charges: the rows of each idle upstream and 1 MiB for its stream. `TestTheIdleSessionThatWasLeftLongestAgoClosesWhenTheHostNeedsTheMemory`: the one that was left longest ago closes first, and one that grows while it is idle is counted as it grows. |
| Upstream held after the page of a list left | until the host needs the memory | **held** a day later, with no new watch when the reader returns | A count, on a clock that a test moves (`testing/synctest`). `TestASessionThatFollowsItsSourceIsJoinedWarmByAReaderThatReturns`. The runtime's own linger of the rows (300 s) is the webview's, and is not in this count. |
| Deliveries to a panel after its hidden pause (plan 12.3, "Off-screen panels after the linger") | 0 | **0** | A count in each arm, on a clock that a test moves. The view of a panel hidden for 5 s is closed and the reader is told nothing, not even that it closed; a change that comes after makes no event for it. `TestAPanelHiddenForThePauseHasItsViewClosedAndIsToldNothingMore` (source sessions), `TestAPanelThatStaysHiddenHasItsViewClosedAndTheUpstreamGoesWithItsLastView` (graph), `TestReadAPanelThatStaysHiddenHasItsViewClosedAndTheUpstreamGoesWithItsLastView` and `TestASchemaPanelThatStaysHiddenHasItsViewClosedAndTheUpstreamGoesWithItsLastView`. A panel that is hidden for less than the pause is told what changes, as any other is. |
| Timers held for panels that are shown | 0 | **0**, however many panels, and after an hour of nothing | A count. In `TestNoTimerIsHeldForAPanelThatIsShownAndAnyThatEndsWithItsViewIsStopped` three views read a list and an hour on the clock arms no timer; a panel that is hidden holds one, however often it says so, and the timer stops when the panel is shown, when the reader closes the view and when its window goes. `TestAPanelThatIsShownHoldsNoTimerHoweverManyThereAre` does the same for 1,000 panels. `idle/views=1000` below counts 0 timers armed and 0 held with 1,000 idle views. |
| Extra plugin watches for a detail page opened beside an eligible list | exactly 0 | **0** | A count. See "A detail reads its list, and `QueryOnce` reads a live session" below. |
| Plugin watches while that list hands over one detail | at most 2 | **2** | The list can stay idle while the detail opens its own watch. See the same section. |
| Additional source streams for `QueryOnce` covered by an eligible session | exactly 0 | **0** | A count. See the same section. |
| Owner change to the window's store, p95 | 150 ms (100 ms of batch and the bridge) | **Go part only:** from the upstream's frame to the dispatch to the window, p95 **40.0 µs** (38.4 to 41.2), p50 29.6 µs; with no batch interval. The host tells a window at most once in 100 ms (`viewdata.BatchInterval`), so a change that follows another by less than that is told when the 100 ms are over | `fanout/windows=1`. The Wails bridge, the runtime's listener and the store commit are not measured. |
| Fan-out of 1,000 deltas to 4 windows, Go, p95 | 1 ms | **98.5 µs** (95.2 to 99.4), p50 67.1 µs, p99 215 µs; 462 allocations and 47,081 B for a delta told to 4 windows (250 and 20,376 B for 1) | `fanout/windows=4`, about 15,000 deltas in each sample. One sample's largest delta took 2.7 to 8.7 ms, so the budget holds for the p95 and the p99 and not for every delta. Before V2, 4 windows were 4 sessions with 4 plugin streams (2 watches for one list in two windows); V0 measured the nearest operation, 4 views of one session in one window, at p95 124 to 131 µs (`docs/ui-next/optimisations.md`, section 17.2). |
| Wakeups with 1,000 idle bindings and no changes (source sessions only) | 0 | **0** timers set in 300 ms and **0** held, with 0 views and with 1,000 | `idle/views=1000` and `idle/views=0`. Counts the timers that the delivery and the coordinator set through their own clocks, which is where the host's batch, linger and recovery timers are made. Goroutine wakeups and CPU use are not measured. |
| Cost of 1,000 idle bindings per change elsewhere | under 1 ms | p95 **40.0 µs** (38.4 to 41.3) with 1,000 idle views and 40.1 µs (38.8 to 41.7) with none: the difference is below the noise of the samples | `idle/views=1000` against `idle/views=0`. V0 measured p95 44 to 78 µs with 1,000 idle views on another binding in one window, against 44 to 94 µs with none. The 1,000 views are in 4 windows here. |
| Data plane memory at 256 bindings, excluding the owners' own data (source sessions only) | 16 MiB | **8.58 MiB** (8,997,360 B; 8.3 to 8.9 MiB), 35.1 kB for each binding: 4.15 MB of live heap and 4.85 MB of stacks | `state/bindings=256`. The bindings hold no row, which is what "excluding the owners' own data" is read to mean: a binding that holds rows also holds what its rows cost, which `BenchmarkHostSourceSnapshot20KPods` measures for 20,000 Pods. Sampling the counters of all 256 takes 4.8 µs (304 B, 3 allocations). |
| Runs of a `read` binding under a burst of 50 nudges inside one `MinInterval` | one run now and one owed | **1 now and 1 owed**: 3 runs in all with the first, 0 timers while nothing is owed, and the same 3 after an hour of nothing | A count, on a clock that a test moves (`testing/synctest`), not a timing. `TestReadABurstOfFiftyNudgesInOneIntervalMakesOneRunNowAndOneOwedAndNothingPolls`: the 49 nudges that come while a run is in flight make no run of their own, the run that is owed starts when the interval that began with the last run is over (999 ms is too soon, 1 ms more is not), and one timer exists only while it waits. The plugin and the graph hub are fixtures: the cost of a real run is not in the count. |
| Dropped deliveries | 0, always | **0** | A count that the delivery keeps (`dropped`), read by the counters. A native window is told what it is given, and a window over its budget is told late and in order: the tests of `backend/pkg/viewdata/budget_test.go` and `diagnostics_test.go` and of `source_budget_view_test.go` assert 0. A page of a browser whose socket is lost is the one case that counts a drop: it is built again when it returns. |
| Sustained bytes per window on the bridge | 4 MiB/s, 16 MiB burst | **Held**, not measured on a bridge | The budget is charged at the window's delivery queue with the bytes that the queue already counts. `backend/pkg/viewdata/budget_test.go` runs it on a clock that a test moves: a window is told no more than its burst and what the time fills. |
| A snapshot of 5,000 Pods | paced, never `degraded` | The window is charged **92,181,990 B (87.91 MiB)** for whole records and **5,137,635 B (4.90 MiB)** for five columns. Only the five-column view fits the 16 MiB burst. | `TestViewsBaselineProjectedSnapshotBytes` counts the charge. `TestASnapshotWithinTheBurstIsToldAtTheInterval` and `TestASnapshotThatIsLargerThanTheBurstIsPacedAndDoesNotMarkTheWindow` exercise pacing on a test clock with synthetic charges of 10.7 and 44 MiB, not Pod measurements. |
| Snapshot bytes for a 5-column list of 5,000 Pods against full objects | at most 25% | **47.5%: not met.** A reader whose projection names five columns is told 5,134,127 B (1,027 B a Pod) where a reader of whole records is told 10,809,640 B (2,162 B a Pod). With the columns cut by the test, as V0 cut them, the ratio is 36.9% (V0 measured 39.2%) | The JSON of the view events the host emits, not the charge or a timing. `TestViewsBaselineProjectedSnapshotBytes`, under `OMNIVIEW_VIEWS_BASELINE`. See "After the record changed (V3, PR 9)" below. |
| Calls for a schema that a row of a list waits for | exactly 0 | **0** | A count (MNR-E3). `TestAListOpenStartsOneSchemaReadThatHoldsNoRow` opens a list while the schema read is held. An open of a type whose presentation names a value starts one read beside itself, shared by every reader; one of a type with no such member starts none (`TestOpeningAListOfATypeWithNoValueHintReadsNoSchema`). `TestAListOpensNoSchemaAndTheSchemaArmReadsOnlyForTheViewsThatAskForIt` asserts that the view service reads nothing for a list and one schema for the view that asks. |
| First visit of a list of a type with column hints, to its Age and Status columns | none set | **Not recorded** | The rows do not wait: `TestAListOpenStartsOneSchemaReadThatHoldsNoRow` holds the read and opens the list. |
| Admission of the hints of 500 types | none set | **Not recorded** | Judged once for each published reading of a schema; a catalog read compares what was kept. |
| Resolutions of a schema for two readers of one binding | exactly 1 | **1** | A count. `TestTwoWindowsOfOneAudienceShareOneUpstreamAndOneRead`; a change of the catalog's revision makes one more (`TestACatalogRevisionChangeReadsAgainAndAnEqualAnswerIsToldToNobody`). |
| Delay the data plane adds to a graph answer, p95 | 20 ms | **2.91 ms** (2.75 to 3.68) from the release of the arm's read to the dispatch to the window, p50 1.09 ms. The hub's own find of the same request is p95 0.58 ms and p50 0.24 ms, so the arm adds about 2.3 ms at the p95 and 0.85 ms at the median | `BenchmarkGraphViewDelivery` (below), 200 rounds in each of 5 samples, on a host with a load average of 27 to 33. |
| Delay the data plane adds to problems and telemetry, p95 | 20 ms | Not measurable | No data plane exists to add one. |

## After the record changed (V3, PR 9)

The record that a view tells a window lost its `route` and `targetId` (the view tells them once), and the host cuts each reader's body to the fields its projection names (`docs/views/MIGRATING.md`, "The record"). The same fixture was read before and after: 5,000 Pods of `hostSourceProfilePod` (the Pod of the delivery benchmarks), one list, one window. Before is `a139618fc`, run with `TestViewsBaselineSnapshotBytes`. After is the view record change, measured with `OMNIVIEW_VIEWS_BASELINE=1 go test -count=1 -cpu 2 -run '^TestViewsBaseline(Projected)?SnapshotBytes$' -v ./backend/pkg/plugin/resource/`.

| | Before | After |
| --- | --- | --- |
| Whole records, bytes told for 5,000 Pods (a Pod) | 11,219,558 (2,244 B) | 10,809,640 (2,162 B) |
| The same records with five columns cut by the test (V0's reducer: a flat map of name, namespace, node, IP and Ready) | 4,394,558 (879 B): 39.2% | 3,984,640 (797 B): 36.9% |
| Five columns cut by the host from a projection of pointers (`/metadata/name`, `/metadata/namespace`, `/spec/nodeName`, `/status/podIP`, `/status/conditions/0/status`) | not cut: a projection took effect only for a detail served from a list | 5,134,127 (1,027 B): **47.5%** |
| A record without its body, bytes (whole, five columns cut) | not measured apart; 82 B more | 558, 614 |
| Window budget charged for 5,000 Pods (whole, five columns cut) | not measured | 92,181,990 B, 5,137,635 B |

The 82 B that a record lost are the two members and their names (`"targetId":"…"` 50 B, `"route":{"connection":"…"}` 31 B). The five columns that a real projection keeps are larger than the flat map that V0 cut, because the body keeps its nesting: each of `metadata`, `spec`, `status` and the list `conditions` is a tagged value that costs its own 22 to 28 bytes.

One five-column record, in bytes: `key` 70, `addressKey` 113, `reference` 187, `representation` 31, `coverage` 59 (partial, with its reason), `projectedFrom` 10 (the original coverage kind), `sourceRevision` 10, `body` 421, and the names and separators between them. A record's identity alone (`key`, `addressKey`, `reference`) is 370 B, and it holds the address twice. The budget of 25% allows 540 B per record, so **the budget is out of reach by moving the route and the label alone**: the identity and the five columns are 791 B. Moving repeated identity fields to the view or flattening the tagged body would change what a page reads of a record.

The window budget is not the wire size. `TestViewsBaselineProjectedSnapshotBytes` freezes the delivery clock, enlarges the bucket to prevent waiting, and measures the change in used bytes through each `snapshotEnd`. Whole records are charged at a conservative estimate, including up to six bytes per input byte of text. Their **87.91 MiB** charge exceeds the **16 MiB** burst, even though their JSON does not. The rest is paced at **4 MiB/s**. For five columns the host reserves queue space for the selected fields, then charges the window for the encoded record events after the cut, plus the usual control charges. These **4.90 MiB** fit the burst.

## After the body became plain JSON

The host tells a body as the JSON it is (`docs/views/MIGRATING.md`, "A record's body is the JSON it is"). The same fixture and command as above, before and after:

| | Before | After |
| --- | --- | --- |
| Whole records, bytes told for 5,000 Pods (a Pod) | 10,804,064 (2,161 B) | 5,869,235 (1,174 B) |
| Five columns cut by the host (a Pod) | 5,128,551 (1,026 B) | 3,783,551 (757 B) |
| The body of a five-column record | 420 B | 150 B |

The five columns are a larger share of a record that is smaller, 64% of it. The identity of a record is most of what is left.

## After the delivery moved into the data plane (V3, PR 3)

The delivery and its byte budget moved from `backend/pkg/plugin/resource` into `backend/pkg/viewdata` with no change of behaviour (`docs/views/MIGRATING.md`). The same leaves ran before and after, one after the other on the same machine.

| | |
| --- | --- |
| Status | **Host numbers**, not the 2-CPU container the other tables use: the shared bench lock was held by another run for the whole 20 minutes this run waited for it, so the run took the host (Apple M5 Max, macOS, `GOMAXPROCS=2`, `nice`, other work running). Re-record under the lock. |
| Before | omniview `e4b0fee59` (V2's last change), `BenchmarkSourceViewDelivery`. |
| After | omniview `dd9396b13` with the working tree of this change, `BenchmarkViewDataDelivery` (same leaves). |
| Run | `go test -run '^$' -bench <name> -benchmem -count=5 ./backend/pkg/plugin/resource/`. Median of 5, and in brackets the lowest and the highest. |

| Leaf | p95 of a delta, before | p95 of a delta, after | B/op before | B/op after | allocs/op before | allocs/op after |
| --- | --- | --- | --- | --- | --- | --- |
| `fanout/windows=1` | 45.8 µs (37.0 to 48.0) | 39.5 µs (38.9 to 45.0) | 24,006 | 24,162 | 312 | 311 |
| `fanout/windows=4` | 122.1 µs (105.7 to 139.3) | 125.0 µs (123.4 to 162.0) | 62,118 | 63,494 | 715 | 717 |
| `idle/views=0` | 39.2 µs (37.9 to 49.4) | 42.0 µs (40.6 to 46.1) | 23,903 | 24,276 | 311 | 312 |
| `idle/views=1000` | 45.2 µs (40.1 to 46.8) | 46.0 µs (39.9 to 48.5) | 23,982 | 24,245 | 312 | 312 |

The p95 moves by less than the spread of the samples in each leaf. Bytes for each delta grow by 0.6% to 2%: an event now carries four more optional members (the payloads of the arms that do not exist yet and the state) and is copied once more when it is handed to the delivery. Idle timers are 0 set and 0 held with 0 and with 1,000 views, before and after. `state/bindings=256`: 4.50 µs (4.47 to 4.56) after, 4.52 µs (4.38 to 4.54) before; the memory the bindings keep is 9.41 MB (9.28 to 9.43) after and 9.04 MB (8.72 to 9.41) before, which is the spread of the before samples.

## A detail reads its list, and `QueryOnce` reads a live session (V3, PR 5)

A detail page's `object` binding is read from a list that already holds the object, and a finite query is read from a synced session that holds its rows. The rows below are counts. A test asserts each with a clock that it moves, and nothing here is a time or a size.

| Measure | Budget | Measured | How, and what it leaves out |
| --- | --- | --- | --- |
| Extra plugin watches for a detail page opened beside an eligible list | 0 | **0** | A count of the streams that the plugin is asked to open. `TestADetailFollowsItsObjectInTheListThatIsHeld` opens a list of two objects and the detail of one in two windows: the plugin opens one stream, and there is one session. `TestADetailOfATypeThatIsReadByNameFollowsItsObjectInTheList` does the same for a type that is read by name, as every Kubernetes type is. |
| Additional source streams for `QueryOnce` covered by an eligible session | 0 | **0** | `TestAFiniteQueryIsAnsweredFromTheLiveListOfAWindowAndAsksThePluginNothing`: the query opens no stream and no session. Catalog, schema and grant checks still apply. |
| A query refused for repeated resets on a session that keeps changing | 0 | **0** | `TestAFiniteQueryOfASessionThatKeepsChangingDeliversItsPinnedRevisionEveryTime` changes and refreshes the session after the query read its rows, three times in a row. Each query delivers the revision it pinned. |

A detail is a view of any list of its audience that follows its source, holds the object and says that no row is missing. The list may be one that no page has open. It is for a window alone: a reader that a policy may refuse the object reads it by itself, admitted for that record at every frame (`TestADetailThatTheListCannotServeAsksThePlugin`). The list stays open for the detail when its own page closes. If the list fails, the detail opens a read of its own (`TestADetailLeavesAListThatFails`). A detail that opens before a list keeps its own read.

A finite query can reuse a synced list only if the calling window has a view on it (`TestQueryOnceNeverUsesAnotherWindowsCover`). Its audience, route, authority, plugin generation, representation and binding epoch must match and its scope must contain the query. The snapshot must be complete and point-in-time. The scan limit counts only rows in the query's scope (`TestFiniteQueryCoverChargesOnlyTheSelectedTeamForScannedRows`). A following session also needs gap-free continuity. A pending action refresh, a lingering list or `delivery.fresh: true` rules out reuse. `TestQueryOnceRefusesCoverOwedRunRefresh`, `TestQueryOnceRefusesBestEffortCoverAfterChanges`, `TestQueryOnceLeavesAnIdleListIdle` and `TestQueryOnceFreshSkipsEvenExactSnapshotSession` each assert one new enumeration.

A list does not cover an object when it is filtered. A dimension that the identity of an object names is compared by the values it holds. A dimension that no identity names (a selector that the plugin applies itself) must be the very constraint the object's scope has, so a list that the plugin filtered never serves an object, and an object is never told that it is gone because it left a filter. `TestAListThatIsFilteredOrNarrowerThanAnObjectNeverServesIt` and `TestAScopeCoversAnotherByTheIdentityItHoldsAndNotByASelectionOnlyDimensionItDoesNot` assert it.

## The graph arm (V3, PR 6)

`BenchmarkGraphViewDelivery` (`backend/pkg/plugin/resource/view_graph_bench_test.go`) holds the host's own graph hub over the reference history, the graph arm and a native window that notes when it is told. A window holds a view of a find of the pods of a connection, and each round gives the connection one more pod. The find asks for the largest page (250 resources), so that every round's pod is on it, and the answer a round tells grows from one pod to about 200 (about 70 KB) over the 200 rounds of a sample. The arm keeps an upstream for each window and key and reads the hub as that window does, so the numbers are of one window's read. The hub's nudge wakes the arm, and its read of the hub waits at the boundary's gate. The round is timed from the release of the gate to the dispatch of the answer to the window: the read of the hub, the comparison with the last answer, the event and the delivery. `p95-ns/op` and `p50-ns/op` are that time. `hub-p95-ns/op` and `hub-p50-ns/op` are the same find read straight from the hub's service with nothing held, so the delay the arm adds is the first less the second. `ns/op` is the mean round, which includes the commit of the pod to the history and is not the delay.

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Machine | The container of the V2 run above (`--cpus 2`, image `ci2-linux-arm64`, Go 1.27.4, linux/arm64) on an Apple M5 Max host. The host ran other work while the leaf ran: its load average was 32.8 (1 minute), 27.4 (5 minutes) and 26.8 (15 minutes) when the run ended. |
| Commit | omniview `roadmap/v3-6` on `9dd9f022f`, with the working tree of the change that adds the leaf. Re-record after it merges. |
| Date | 2026-12-16 |
| Run | The command of the V2 run, with `-bench GraphViewDelivery -benchtime=200x -benchmem -count=5`, under the shared bench lock. |
| Statistic | 5 samples of 200 rounds. The tables give the median of the 5 and, in brackets, the lowest and the highest. |

| | p95 | p50 |
| --- | --- | --- |
| Arm, from the release of its read to the dispatch to the window | **2.91 ms** (2.75 to 3.68) | 1.09 ms (1.04 to 1.20) |
| Hub, the same find read from its service | 0.58 ms (0.54 to 0.60) | 0.24 ms (0.23 to 0.24) |

A round is 11,058 to 11,086 allocations and 7.5 to 7.8 MB, with the commit to the history in it and the page of up to 250 resources that the hub reads and the arm encodes. The first sample's p95 (3.68 ms) is the spread of a loaded host: the others are within 2.75 to 2.93 ms. The budget (20 ms) holds by a factor of 6. The leaf does not time the plugin, the ingest that gives the history the change, the interval of the hub's own watch (`graphquery.WatchInterval`, which a fake clock passes here), the Wails bridge and the runtime's store.

## Visibility, and what a list that was left keeps (V3, PR 10)

A list that its page left is held by two clocks and one bound: the hidden pause (`viewdata.HiddenPause`, 5 s: the host closes the view of a panel that stayed hidden), the runtime's own linger of the view's rows (`VIEW_LINGER_MS`, 300 s: the webview keeps them, as stale, so that a page that returns sees them at once), and the memory of the host's idle upstreams (`maxIdleBytes`, 256 MiB for the whole host: an upstream with no reader keeps its rows for one that returns until the host needs the room, and the one left longest ago goes first). A released view counts as hidden, so the host closes the view 5 s after the page left. `BenchmarkViewDataLinger` (`backend/pkg/plugin/resource/source_idle_bench_test.go`) opens one list of 5,000 Pods in a window, tells the host that the panel is hidden, and moves the clock of the host by hand (nothing waits on the machine's clock). After each step it reports what the host holds for the list: the live heap and the stacks of the goroutines that serve it, after a collection, less what the host held before the list was opened. It runs two passes in one host and reports the second, so that what a host builds once and keeps (its catalog, its encoders, the stacks that grew) is not charged to the list.

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Machine | The container of the V2 run above (`--cpus 2`, `GOMAXPROCS=2`, image `ci2-linux-arm64`, Go 1.27.4, linux/arm64) on an Apple M5 Max host. The load average of the container was 5.4 when the run began and 6.6 when it ended. |
| Commit | omniview `roadmap/v3-10` on `a139618fc`, with the working tree of the change that adds the leaf. Re-record after it merges. |
| Date | 2026-12-16 |
| Dataset | One list of 5,000 Pods (`hostSourceProfilePod`, the fixture of `BenchmarkHostSourceSnapshot20KPods`; V0 measured 11,219,045 B of JSON for 5,000 Pods) in one window. |
| Run | The command of the V2 run, with `-bench ViewDataLinger -benchmem -benchtime=1x -count=5`, under the shared bench lock, one run at a time. |
| Statistic | 5 samples. The table gives the median of the 5 and, in brackets, the lowest and the highest. |

| Time since the panel was hidden | What the host holds | Retained by the host for the list |
| --- | --- | --- |
| 0 s (the list is open and its snapshot is told) | the upstream's rows, the window's view | **9.44 MB** (9.41 to 9.51), 1.9 kB for each Pod |
| 4.99 s | the same: the panel has been hidden for less than the pause | **9.44 MB** (9.41 to 9.51) |
| 5 s, and for as long as the host has the memory | the view is closed and the window has its place back; the upstream is idle with its rows, and the host charges 15.6 MB for it | **9.68 MB** (9.65 to 9.75) |
| the host needed the memory, or the connection stopped | the upstream is closed: no stream, no session | **0.03 MB** (-0.03 to 0.07), which is the noise of the sampling around zero |

The step of 0.24 MB at 5 s, when the view closes, is in every sample and was not attributed. A forgotten tab holds its watch of the plugin and its rows until newer lists need the room: the charge is above what the host holds (the rows are charged as the ledger of the session counts them, and 1 MiB is charged for a stream that costs the host about 45 kB, for the plugin holds one too). The webview keeps the rows for its own clock (300 s), which this table does not hold: it needs a webview. A page that returns within the 300 s sees the rows it held at once, as stale (`phase` `loading`, `freshness` `stale`), and the host's current snapshot replaces them. When the upstream is still open, the new view joins it and is told its rows at once, with no new watch of the plugin.

In a fresh host the first list leaves 9.3 MB behind it after the upstream closed (a run of the leaf on the host, before the first pass was made a warm-up of the second). A second list of the same Pods does not add to it. It was not attributed: the host keeps data of the rows beyond the session in stores that have caps of their own (the search of observed resources and the history), and those are owners' data, which the data plane's rows exclude [INFERENCE].

The idle leaves were run again, the base (`a139618fc`) and the change in turn in one container (`BenchmarkViewDataDelivery/idle` and `fanout/windows=1`, two rounds of three samples, so six for each side): **0 timers armed and 0 held in 300 ms, with 0 views and with 1,000 idle views, in all 12 samples of each side**. The p95 of a delta, median of six (lowest to highest), is 73.2 µs (53.8 to 84.8) at the base and 62.1 µs (42.8 to 72.0) with the change for `fanout/windows=1`; 69.1 µs (67.0 to 76.4) and 60.6 µs (41.6 to 78.3) for `idle/views=0`; 72.9 µs (57.9 to 99.7) and 64.7 µs (50.3 to 74.5) for `idle/views=1000`. The change is inside the spread of the base in each leaf, and 1,000 idle views cost no more than none (the budget is 1 ms). The container was busier than in the V2 run (its p95 was about 40 µs): read the two sides against each other and not against that table.

## Every arm together (V3, PR 14)

The two rows above, "Data plane memory at 256 bindings" and "Wakeups with 1,000 idle bindings", were measured when only the source arm existed. V3 added the graph, read and schema arms. `BenchmarkViewDataArms` (`backend/pkg/plugin/resource/view_arms_bench_test.go`, over the rig in `view_arms_rig_test.go`) opens bindings of every arm over one controller and one delivery, wired as `main.go` wires them, with a plugin that is a fixture and a graph hub with no history.

| Leaf | Dataset |
| --- | --- |
| `state/bindings=256` | 256 bindings in one window, each its own upstream: 60 `resources`, 60 `object`, 60 `graph` (a find with a limit of its own), 60 `schema` (a connection of its own) and 16 `read` (the most that a window may hold for a plugin). A source session answers with an empty snapshot, and the one of an `object` binding with its object. The hub has no history, so a `graph` binding answers `unavailable` and holds no answer. The leaf reports `retained-B`, `retained-B/binding` and `retained-stack-B` as the source leaf does, and times one sampling of the counters. |
| `idle/bindings=1000` | 1,000 views of every arm in 4 windows of 250 (60 `resources`, 59 `object`, 59 `graph`, 60 `schema`, 12 `read`), which read 427 upstreams: the `resources`, `object`, `schema` and `read` upstreams are shared by the person's windows (60, 59, 60 and 12), and a `graph` upstream is one for each window and key (4 windows of 59, so 236). It watches the host for 300 ms once every view is told, and reports `idle-timers-armed` and `idle-timers-held` (the timers the delivery, the coordinator and every arm set through their own clocks, and the timers the delivery holds), and the number of `views`. |

| Measure | Budget | Measured | How, and what it leaves out |
| --- | --- | --- | --- |
| Timers set by 1,000 idle bindings of every arm, in an hour of nothing | 0 | **0** | A count, on a clock that a test moves (`testing/synctest`): `TestNoArmSetsATimerForShownBindingsThatNothingChanges` opens the 1,000 views on the host's own delivery (its batch interval and budget, over a virtual clock), moves the clock until each view has been told the phase it settles in, then lets an hour pass. The count is of the timers that the delivery, the coordinator and the graph, read and schema arms set (`viewdata.WithReadClock`, `viewdata.WithSchemaAfter`), and the delivery's own held count. |
| The count sees every arm | one timer for each hidden panel | **5 of 5** | `TestEveryArmSetsOneTimerForAHiddenPanel` hides one view of each of the five arms and counts the timers set around each hide (one each), then shows them again within the pause and finds every view open after an hour. A count of zero is only worth something if the counter reaches each arm. |
| Data plane memory at 256 bindings with every arm | 16 MiB | **Not recorded** | `state/bindings=256` of `BenchmarkViewDataArms`. It needs the 2-CPU container under the shared bench lock, median of five; the leaf is written and runs, and no figure from another machine is recorded here. |
| Idle wakeups with 1,000 bindings with every arm | 0 | **Not recorded as a time** | `idle/bindings=1000` of `BenchmarkViewDataArms`. The count above is the proof that the budget holds; the leaf's 300 ms watch on a real clock is to be recorded in the container with the memory. |

What is left out: the owners' data (the answers a graph, read or schema binding holds are small here because the hub has no history and the plugin's schema and action are fixtures), goroutine wakeups and CPU, and the webview.

## Schema pages and writes (V5)

The V5 rows of section 12.3 of the plan, and the two V5 adds. None has a figure here. A budget is recorded from the 2-CPU container under the shared bench lock, median of five, and no V5 run was made there.

| Measure | Budget | Measured | What exists to measure it |
| --- | --- | --- | --- |
| Schema list of 1,000 objects, first paint, schema cached, p95 | 150 ms | **Not recorded** | No leaf or probe of the page. |
| Schema detail page, first paint, schema not cached, p95 | 600 ms | **Not recorded** | No leaf or probe of the page. |
| `resourcecatalog.Navigate` per tier, p95, with annotations, before and after | 5 ms | **Not recorded** | `BenchmarkNavigatePodSpec` times one tier and gives a mean, not a p95. |
| `ObjectTree` with 10,000 nodes: scrolling, and expand | 60 fps; under 16 ms | **Not recorded** | No probe of `ObjectTree` exists. |
| `SchemaForm` with 500 fields, first render | 50 ms | **Not recorded** | No probe of `SchemaForm` exists. |
| Dry-run review, without the plugin's own call: time to draw the diff | 100 ms | **Not recorded** | `BenchmarkApplyLocalDiff` times the host's diff, not the drawing. |
| Apply, added cost over a plain update for a 50 KiB object: time, bytes, allocations | none set | **Not recorded** | `BenchmarkApplyLocalDiff` times the diff alone. |
| Memory the Kubernetes plugin keeps for its wider watch of 500 definitions | none set | **Not recorded** | No leaf in the host; the plugin owns the watch. |

## A view in a file (step 10, V6)

| Measure | Budget | Measured | How |
| --- | --- | --- | --- |
| Turning one view and one object into sections, at 100 rows | 1 ms | **0.16 ms** (100 rows of 4 columns, mean of 300, jsdom on an Apple M5 Max under load) | A leaf written for the measurement and not kept. |
| Reads that a view in a file adds on the host's page | 0 | **0**; one read of the schema for a plugin that is linked to its source folder | `PluginHost.schemaPages.test.tsx`, "with a view file of its plugin". |
| Movement after the first frame of a view in a file, but for rows that come and go | 0 px | **0 px** at windows of 580, 700, 1440 and 1600 px in WebKit, and at 1440 px in Chromium: a real server build with a fixture plugin, its values judged after the first frame | Positions of every section and label, read in WebKit and Chromium before and after the values are judged. |

## Not measured

- The Wails bridge, the runtime's listener and the store commit: the owner-change row is the Go part and the 100 ms interval.
- Wakeups as goroutine wakeups or CPU: only the timers the delivery and the coordinator set are counted.
- The webview's memory for the rows of a released view over the runtime's 300 s linger: the runtime keeps them, as stale, whatever the host does (the JSON of 5,000 Pods is 11,219,045 B, V0), and no webview runs in the container. The host's side is measured in "Visibility, and what a list that was left keeps (V3, PR 10)".
- Bytes and time of a snapshot on a real clock and a real bridge, and the peak rate per second on one.
- The idle rows put the 1,000 views in 4 windows on one other upstream.
- A real plugin: the provider is a fixture in the process, so the plugin's transport is not in the numbers.
- The reference machine: these figures are from a container on a laptop that was busy with other work.

## The nightly run

The leaves are not rows of the nightly `action-performance` run, and `scripts/ci/action-benchmarks.sh` is not changed. That run times every listed row at the pinned baseline (`BASELINE_HOST_SHA` in `.github/workflows/pr.yml`) as well as at the candidate, and the pin does not contain these benchmarks, so a row listed before the pin moves would fail the run. The rows join the host's list in `scripts/ci/action-benchmarks.sh` (and `scripts/ci/action-benchmarks.test.mjs`) in the change that moves the pin. They are:

Import path `github.com/omniviewdev/omniview/backend/pkg/plugin/resource`:

```
BenchmarkViewDataArms/state/bindings=256
BenchmarkViewDataArms/idle/bindings=1000
BenchmarkViewDataDelivery/fanout/windows=1
BenchmarkViewDataDelivery/fanout/windows=4
BenchmarkViewDataDelivery/idle/views=0
BenchmarkViewDataDelivery/idle/views=1000
BenchmarkViewDataDelivery/state/bindings=256
BenchmarkViewDataLinger/pods=5000
BenchmarkGraphViewDelivery
```

The nightly run compares `ns/op` (and allocations) between the candidate and the pin; the p95 and the memory of a leaf are read from its output (`p95-ns/op`, `retained-B`) by hand.
