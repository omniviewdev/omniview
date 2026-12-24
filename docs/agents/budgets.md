# Agent reply budgets

The budgets that what an agent receives from the MCP relay is held to, and the benchmarks that measure them. A row says what is measured and by which benchmark. It holds no number that was not measured in the container described below, and none is asserted in a test.

## Where the numbers come from

| | |
| --- | --- |
| Status | **Not recorded.** No row below holds a measured figure. Each is filled in a 2-CPU container, labelled "local approximation, 2-CPU container on Apple arm64", with the dataset, the backend and the commit named, as the median of five, one benchmark at a time under the shared bench lock. A figure from the host machine is never written here. |
| Run | The compiled benchmark binary with `-test.short -test.run=^$ -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`, one benchmark at a time. |
| Who | The container and the bench lock are Main's. The rows are owed: AC1's PR text lists them, and the pin-bump PR that adds the nightly rows fills this table. |

Every benchmark below is a Go benchmark in `internal/mcprelay` unless the row says another package. None is a test: no number is asserted. What the tests assert is shape (a reply is at most the person's size as written, a larger size keeps more, a cut keeps whole entries), never time or bytes of a benchmark.

## Targets

| Quantity | Target (from the plan) | What holds it today |
| --- | --- | --- |
| Reply overhead (redact, fit, quote, provenance) | At most 0.2 ms and 3 percent more bytes for a reply | Not recorded. The 3 percent cannot be met for a whole reply: the body is written twice (text and structured content), and the envelope and the provenance are added. `MIGRATING.md` says what the smallest replies cost. |
| Compose the instructions, 20 plugins at 1 KiB each | At most 1 ms and 8 KiB | Not recorded. The 8 KiB is the composer's own bound (`TestComposeKeepsTheWholeAndEachPluginInTheirBudgets`). |
| `BenchmarkMCPProjection` | At most 5 ms | `scripts/ci/action-budgets.mjs` holds the row. It is not edited. Not recorded for AC1. |
| Making a generation, four live generations | No target in the plan beyond the 5 ms projection row | Not recorded. |
| `list_changed` to 32 sessions across four generations | At most the existing 1 ms row of `resources/updated` | No benchmark of it exists yet: see the row below. |
| The relay idle | Nothing beyond today's | Not recorded. |

## Rows

| # | What | Benchmark | Measured |
| --- | --- | --- | --- |
| 1 | The reply of the catalog of 500 tools with a resource type named, at 8, 32 and 256 KiB: time, B/op, allocs/op, `result-B/op` (the whole result as written, which the size bounds), `text-B/op` | `BenchmarkReply/catalog of 500 tools/<size>` | Not recorded |
| 2 | The same for a list of 200 records of about 600 bytes | `BenchmarkReply/list of 200 records/<size>` | Not recorded |
| 3 | The same for a read of 5,000 log lines | `BenchmarkReply/read of 5000 log lines/<size>` | Not recorded |
| 4 | The reply of a graph answer that the family cut already, of about half of what each size holds | `BenchmarkHostReply/graph answer/<size>` | Not recorded |
| 5 | What the relay does to the text of any reply: credentials removed, and for plugin text, quoted | `BenchmarkShownReply` | Not recorded |
| 6 | The lists of the providers | `BenchmarkProviderLists` | Not recorded |
| 7 | Compose the instructions, the 8 KiB whole with 20 plugins of up to 1 KiB each | `BenchmarkComposeInstructions` | Not recorded |
| 8 | Make a generation with 500 published tools and 20 providers of 5 entries each: time, B/op, allocs/op. The heap held by four live generations is not reported by this benchmark: it needs a heap profile of the container run | `BenchmarkMakeGeneration` | Not recorded |
| 9 | Publish one tool when 1 and when 4 generations are live (the cost of `AddTool` fanned out) | `BenchmarkAddToolToLiveGenerations/<n> live` | Not recorded |
| 10 | The projection of the 500-action catalog | `BenchmarkMCPProjection` | Not recorded |
| 11 | `resources/updated` to 32 sessions on one generation (the existing 1 ms row) | `BenchmarkResourceUpdatedFanout` | Not recorded |
| 12 | `list_changed` to 32 sessions across four generations | **No benchmark yet.** `BenchmarkAddToolToLiveGenerations` measures the publish; the delivery to sessions is not measured | Owed: a benchmark, then a figure |
| 13 | The relay idle for three windows of 65 seconds with four live generations: CPU and discoveries | `BenchmarkRelayIdleCPU` (run once, by hand: `-test.bench=RelayIdleCPU -test.benchtime=3x`) | Not recorded. It runs one generation: it is not a measure of four |

## What the rows measure and what they do not

- **Row 1 to 3** make the reply from a value that is in memory. They do not include the call of the plugin, the read of the source or the write to the client.
- **Result bytes at each size** (`result-B/op`) are reported by rows 1 to 4. How many entries each size keeps is asserted as an order (`TestReplyKeepsMoreAtALargerSize`), not as a number, so no row holds it.
- **Row 8** builds the server and gives it every published tool and every projected provider entry. It does not hold sessions.
- **Row 13** is the relay alone, over the catalog of `newCatalogBenchmarkRelay`: no host, no plugins, no windows. The relay has no timer, so nothing should run in the window beyond today's.

## Owed to the owner

The rows that need the container, in the order of the plan: 1 to 4 (the reply path, which the plan asks to be at most 0.2 ms), 7, 8 (time and heap for four generations), 9, 10, 12 (needs the benchmark first), 13. Until they are recorded this file says "Not recorded" and the AC1 proof (`ac1-proof.md`) says so too.

## Page context (AC4)

The budgets of the page that an agent reads are counts of calls and bytes, held by tests. Times are **Not recorded**: none was measured in the 2-CPU container.

| Path | Bound | Held by |
| --- | --- | --- |
| Record held | At most 8,192 bytes a window, 64 windows | `TestDecodeRefusesARecordOverTheByteBoundBeforeReadingIt`, `TestTheSixtyFifthWindowIsNotHeldAndNothingIsRefused` (`backend/pkg/agentcontext`) |
| Publishes of a window | None while sharing is off; none without a change; one in flight; none for a new version of the object on the page | `publisher.test.ts`, `PluginHost.resourcePoints.test.tsx` |
| A publish in the host | No plugin call, no read of a signal | `TestContextUpdatesCoalesce` |
| Answer | At most 8 KiB and the room of the call | `TestAnAgentReadsNoMoreOfAPageThanItShows`, `TestAPageAtTheLeastReplySizeIsCutAndNotRefused` |
| `resources/updated` | At most 1 a second for a subscription; none for what the subscriber may not see; no read of a signal | `TestContextUpdatesCoalesce`, `TestWhatIsKeptFromAnAgentLeavesNoTrace` |
| One read with signals | For the subject and the focus: one catalog of each, one read of current values of each source, one read of events. 2 s deadline for all | `TestTheRowsOfEventsAreReadOnceInAStep` (`backend/pkg/signals/contextsource`) |
| The same read again within its 15 s step | No call to a source, whether it answered, refused, failed or timed out. A read that passed a limit of the hub is not kept | `TestTheRowsOfEventsAreReadOnceInAStep`, `TestAReadOfEventsThatWasNotAnsweredIsAskedOnceInAStep`, `TestASourceIsAskedOnceInAStepWhateverItAnswers`, `TestWhatALimitStoppedForOneAgentIsNotKeptForAnother` |
| A source that fails the list of its signals | Asked for it once in a step; twice where it is the resource's own and another source is read, because the hub asks again as it reads that one | `TestAListThatFailsIsNotAskedAgainInTheStep` |
| Health | From memory: no plugin call. A change of the checks is told once, after the list of problems has taken it up | By construction: `backend/pkg/checks/healthsource` reads the registry and the check host; `TestANewFindingIsToldOnce` |
| Reads kept | At most 32 reads (one of a resource for each set of permissions), each at most 6 values and 5 events, for one 15 s step | `TestWhatIsKeptIsDroppedAtTheEndOfItsStep`, `TestTheTextsOfKeptEventsAreRedactedAndCut`, `TestAgentsWithOtherRightsKeepTheirOwnReads` |
| Idle | No publish, no update, no periodic timer. A read that is kept sets one timer of at most 15 s, which drops it | `TestContextUpdatesCoalesce`, `TestWhatIsKeptIsDroppedAtTheEndOfItsStep` |

| Benchmark (`backend/pkg/agentcontext`) | Bytes, the same on every machine | Time |
| --- | --- | --- |
| `BenchmarkPublish`: one record of a detail page | record 391 B | Not recorded |
| `BenchmarkRead`: subject, focus and one of everything that a source says | answer 1,939 B | Not recorded |
| `BenchmarkWatched`: one watch looking at one change | | Not recorded |

