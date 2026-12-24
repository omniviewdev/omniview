# Host catalog phase budgets

The costs that the host catalog phase added or must not change, the benchmark or counting test that guards each, and what has been measured. A row holds no number that was not measured in the container described below, and no test asserts a number. The counting tests are the regression guard: they count plugin calls, renders and records, and they run on every pull request.

## Where the numbers come from

| | |
| --- | --- |
| Status | **No number is recorded.** Every figure in this phase is owed to a 2-CPU container. A row is filled in a container labelled "local approximation, 2-CPU container on Apple arm64", with the dataset, the backend and the commit named, as the median of five. |
| Run | The compiled benchmark binary with `-test.short -test.run=^$ -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`, one benchmark at a time. |
| Why no figure here | A figure from the machine that built the change is not a figure of the container and is not recorded. Where a row says "Not recorded", the measurement is owed, not done. |

## What is guarded, and by what

| # | Cost | Benchmark | Counting guard | Measured |
| --- | --- | --- | --- | --- |
| 1 | The host catalog's list is a copy of a slice under a lock, with no allocation for an entry once it is warm. A read after a family changed re-reads that family. 200 family entries and 5 hub entries. | `backend/pkg/actions` `BenchmarkHostCatalogList`, `BenchmarkHostCatalogObserve` | `TestOneCallListsTheHubsDeleteAndEveryFamilysTools` in the same package, which holds that one call lists both | Not recorded |
| 2 | The registry did not get slower for a plugin action: lookup, list and admission of a catalog, before and after the id cutover, the host catalog and the one target. | `BenchmarkRegistryLookup`, `BenchmarkRegistryList`, `BenchmarkCatalogAdmit/64-types`, `BenchmarkCatalogAdmit/512-types` (already in the nightly gate) | `TestActionBaselineRPCDispatch` in `backend/pkg/plugin/resource` counts every plugin call of a warm dispatch in each lane, and a warm menu makes none. `TestRunOfAnActionWithoutTheArmMakesNoAccessCall` (`backend/pkg/actions`) holds that a run of an action with no provider arm makes one plugin call and no access call | Not recorded, before or after |
| 3 | The command palette with 10,000 candidates, the warm row menu and header menu projection, and the render count of a row menu. | None. These are Vitest timings: `ui-next/shell/core/palette/perf.test.ts` (10,000 local candidates including 2,000 host actions), `ui-next/plugins/host/PluginHost.pageMenus.test.tsx` (`warm-row-menu-projection`, `warm-header-menu-projection`) and `ui-next/plugins/host/actions/project/projectionBaseline.test.tsx` (`warm-palette-projection`) | `PluginHost.pageMenus.test.tsx` counts window commits, list cell renders and row menu calls | Not recorded. The tests that print the timings run in the nightly validation, not on a pull request |
| 4 | A connection action that an agent calls: plugin calls of a warm call with and without a `ConnectionOwner`, the cost to begin and retire a grant, and the bytes of a tool list of 50 connection actions. | None exists. A benchmark for this row is not written. | `TestAnActionThatBorrowsAConnectionRunsWithAGrantForOneCall` (one grant begun, one retired and one dispatch for a call) and `TestTheGrantEndsOnErrorAndOnCancellation` in `backend/pkg/actions` | Not recorded. No benchmark exists |
| 5 | The provider arm: a menu asks one access call for each group of up to 32 arm-declaring items (a menu of 129 armed ids is five groups, and at most four calls run at once), and the cost of the second question at run time against a run of an action that has no arm. | `BenchmarkAccessBatch/ids=1`, `ids=8`, `ids=32`. It reports `calls/op`, which stays at one for one request of up to 32 ids. It does not measure the grouping. | `TestAccessAsksOnceForTheArmedItemsOfAMenu` and `TestRunOfAnActionWithoutTheArmMakesNoAccessCall` (`backend/pkg/actions`); in `ui-next/plugins/host/actions/storeAccess.test.ts`, a menu of 20 items makes no call when none declares the arm and exactly one when 3 do, ids are sent in requests of at most 32, and a menu of 129 armed ids is answered in full within the bound of four calls | Not recorded. The run-time recheck has no benchmark against an unarmed run |
| 6 | The dependents count in a destructive window run's confirmation: the latency the read adds at 50, 5,000 and 50,000 dependents, against the same run without it. | None exists. A benchmark for this row is not written. | `TestACounterThatIgnoresItsContextDoesNotHoldTheQuestion` and `TestCountsThatNeverReturnCannotTakeThePoolOfTheViews` (`backend/pkg/actions`): the question never waits past its bound, and the slow reads that are still out are capped at 2 for a window and 4 in all | Not recorded. No benchmark exists |
| 7 | The Preview step: the round trip of a dialog's preview against the Kubernetes plugin. | `backend/pkg/plugin/resource` `BenchmarkPreview` measures the host's preview call against a fixture provider and reports the wire calls of it | `ui-next/plugins/host/actions/ActionPreviewStep.test.tsx` and `TestPreviewRPCDispatch` (`backend/pkg/plugin/resource`) | Not recorded. The round trip against the real plugin is a hand run that was not made (see [the proof](p9-proof.md)) |

## Owed

Each of these needs the 2-CPU container and the shared benchmark lock, and none was made for this change:

- Rows 1, 2 and 5 from the benchmarks named. Row 2 needs a run before the first change of the phase and one after the last.
- Row 3 from the three Vitest timings named, in the nightly validation.
- Rows 4 and 6 need a benchmark first. Neither is written.
- Row 7 needs a kind cluster and a person at the dialog.

## Nightly rows

For the one later change that moves the nightly pin. This change does not edit `scripts/ci/action-benchmarks.sh`. Paste under the existing `backend/pkg/actions` package, whose rows are `BenchmarkRegistryLookup`, `BenchmarkRegistryList` and `BenchmarkCatalogAdmit`:

```text
github.com/omniviewdev/omniview  backend/pkg/actions
BenchmarkHostCatalogList
BenchmarkHostCatalogObserve
BenchmarkAccessBatch/ids=1
BenchmarkAccessBatch/ids=8
BenchmarkAccessBatch/ids=32
```

The nightly validation takes five samples of every selected benchmark from both snapshots, and it fails a package whose run does not have five samples of each (`got 0 samples, want 5`). The baseline snapshot has none of these benchmarks, so adding the rows first would fail the validation. A candidate-only run (no baseline) or an update of the baseline pins to a commit that holds the benchmarks has to come first, and the rows follow.
