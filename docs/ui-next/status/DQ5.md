# Status: DQ5 (plain rows)

- Goal: a list wrapped every value of an object with its type, so an object was more than twice as long on its way to the page, and the page unwrapped it again. The host sends the object as the JSON it is. It also measured every row while it held the lock of the session, and the graph waited for it.
- Worktree: `../worktrees/dq5`
- Branch: `perf/dq5-plain-rows`, here and in the Kubernetes plugin. The two land together: nothing reads both forms.
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-23: the plan was a plain body for lists and the tagged tree for the source of one object. One form serves both: `bodyKinds` names the values that JSON cannot say, so the exact body is always there (`viewdata/plain.go`, `resource/v2/value.ts`), and an editor asks for it with `exactBody`. No editor starts from a body that lost anything.
- 2026-12-23: what a view tells of a record besides its body is measured once, when the record is admitted (`sourceMemberHeader.headerOutput`). A snapshot adds up numbers under the lock. Bodies were encoded outside the lock already.
- 2026-12-23: the size of a body is counted from its packed form, by the code that counts a cut body (`projectedBound`). A query of a record of up to 64 KiB is refused less often: the old count was several times the record.
- 2026-12-23: an independent review (rule 36) sent 5,682 bodies through both ends and found none that changed, and no size below what is sent. It found a benchmark page that still read the tagged form, a count of member names that refused records it had not, and tests that would not have seen a withheld name in `bodyKinds`. All three are fixed.
- Removed in the plugin: `bodyOf`, and the unwrapping by hand of Pods, Secrets, role bindings, data entries and filters.

## The readers of a record's body

| Reader | Reads |
|---|---|
| The host's schema pages: cells, detail, overview | the JSON |
| The host's schema editor: draft, comparison, save | `exactBody` |
| Conditions of an action (`actions/availability.ts`) | `exactAt` |
| The plugin's rows, filters, details, Data tab, related objects | the JSON |
| The plugin's editor, log sessions | `exactBody` |
| The plugin's forwards | `exactAt` for the four members they send |
| The old app's exec | `exactBody` |

## Measured

Linux, 4 cores, load average 1 to 2. A Pod of 5.2 KB.

| | Before | After |
|---|---|---|
| A Pod on its way to the page | 12.0 KB | 5.8 KB |
| 300 Pods after a minute, in the app (two runs) | 463 and 475 ms | 241 and 275 ms |
| 60 Nodes after a minute, in the app (two runs) | 251 and 246 ms | 180 and 149 ms |
| Host CPU for those 300 Pods | 0.40 s | 0.15 and 0.19 s |
| The session's lock, for a snapshot of 5,000 rows | 20 ms | 1 ms |
| 1,000 Pods the host holds, one visit, no page | 0.44 to 2.4 s | 0.34 to 0.42 s |
| 5,000 Pods the host holds, first visit, no page | 10.4 s | 3.0 s |
| 5,000 Pods, visits right after it | 13.8 s | 6.4 s |

The app: the host in browser server mode with the graph store, the Kubernetes plugin, Chromium, and a local API server with 300 Pods, 60 Nodes and 60 custom resource types. Visits right after another wait for the window's allowance (16 MiB at once, then 4 MiB a second).

## NOT verified

- The desktop app on macOS.
- A plugin other than the Kubernetes plugin.
