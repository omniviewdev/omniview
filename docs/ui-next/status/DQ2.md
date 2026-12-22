# Status: DQ2 (one session for each collection that follows its source)

- Goal: graph ingest and every page of an audience read one session of a collection. The key of the session held the reader's own binding, so a page never joined the session graph ingest keeps: it read the list from the plugin again and took a second of the connection's 64 sessions.
- Worktree: `../worktrees/dq2-shared-collections`
- Branch: `perf/dq2-shared-collections`
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-22: failing tests first. `TestGraphIngestAndTwoWindowListsShareOneSessionWhateverLeavesFirst` opened its windows without a binding, which no page does, so it passed while real pages did not share.
- 2026-12-22: the binding key is the view's (`sourceView.viewKey`). A session that follows its source has no selection in its key (`sessionSelection`); a list that is read once and an object session keep theirs.
- 2026-12-22: an independent review (rule 36) found that sharing let a page disturb what the graph records. Each case has a test now:
  - A page's refresh, and a catalog revision that only search cares about, closed the stream the graph records. The stream stays (`recordedLocked`): the page is told the rows the session holds again, and its search keeps them.
  - A session that failed stayed failed while a page held it. A reader that joins it has the source read again (`restartFailed`), so the graph's next try brings the page back too.
  - A binding whose recovery failed was never tried again. The reader that opens the collection next tries it, and an open during a recovery waits for it instead of failing.
  - A one-time listing of the graph could be answered from a page's old finished list. Lists that are read once are not shared.
- 2026-12-22: a second independent review found no deadlock, race or restart storm, and three gaps, fixed with a test each: a page that opened after a catalog revision was not in its window's search (`adoptSearchCatalogLocked`); a type whose contract changed was refused while a page held the old session, and now the next reader opens its own; an open that waited for a recovery outlived its caller.

## Measured (host only, no cluster; Linux, 4 cores, load average 0.7 to 1.5)

- A page on a type the graph holds: 0 more streams, 1 session (before: 1 more stream, 2 sessions).
- Lists one window can open beside 0, 30, 48 and 63 types the graph holds: 64 each (before: 64, 34, 16 and 1).
- Together with DQ1, coming back to 300 whole Pods the graph holds: 0.12 to 0.19 s (before: 3.6 to 6.0 s). 1,000 Pods: 0.53 s at the first visit; the third visit within the same few seconds waits for the window's allowance (2.4 s).
- A view that is built from 5,000 held rows holds the session's lock for at most 19 ms.

## NOT verified

- The native app on macOS, and a real cluster: the numbers are the host's alone.
- While the graph's first listing of a type is still being read, a page's refresh starts that listing again, as it did for a page's own session. Nothing recorded is lost; how much a page can delay it is not measured.
