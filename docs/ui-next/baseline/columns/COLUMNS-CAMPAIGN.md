# Column workloads: campaign 1 (the BEFORE, and the four resize strategies)

2026-12-13. Worktree `/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns`, commit 9b0c1155b plus the uncommitted bench (`dirty: true` in every `identity.json`). Kit under test: `packages/kit/dist`, sha-256 `133bda8fddd15296d49647b3fe2dd9a7f23fba6f000304467710b38fd94c8092`, 1,908,260 bytes: the file BaselineBench measured. Chromium 156.0.8078.4 (Playwright 1.64.1, headless shell) and WebKit 27.2, Node v26.12.0, macOS (Darwin 27.0.0) arm64, 18 CPUs, 128 GiB, headless, software rendering, viewport 1440 x 900, device pixel ratio 1. Harness, config names and artefacts: `COLUMNS-HARNESS.md` (same directory). Raw: `results/cam1-<engine>-<workload>/trial-*.json` (one file a trial), `summary.json`, `meta.json`; logs `campaign-chromium.log`, `campaign-webkit.log`, `campaign-chromium-4x.log`.

## What was run

The pages were built once (14:59, `.dist-columns-normal` and `.dist-columns-profiling`) and frozen: the WebKit campaign loaded the same files (`NO_BUILD=1`). Sequential, nothing else of mine on the machine; the machine was shared (the load of every trial is below). Main trimmed the plan: the resize workloads run every config for 10 rounds; visibility, order and horizontal scroll run the built kit against P-B only, for 8 rounds. `+cv` is on `cr0` only. A round runs every config once in a rotating order; every trial is a fresh browser context; 120 pointer moves a drag (2 s at 60 a second), 20 presses, 5 s of wheel.

```sh
sh bench/table/columns-campaign.sh chromium cam1 > bench/table/results/campaign-chromium.log        # 14:59 to 15:43, 44 min
NO_BUILD=1 sh bench/table/columns-campaign.sh webkit cam1 > bench/table/results/campaign-webkit.log  # 15:43 to 16:28, 45 min
node bench/table/columns.mjs --engine chromium --workload cr0 --cpu 4 --rounds 6 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cr0-4x --configs r,pa,pa+sync,pb,pc,pd,pe   # 16:29 to 16:34, an extra
```

The campaign script runs, for each engine `<e>` (every one with `--max-load 30 --no-build`, `--dist bench/table/.dist-columns-normal` unless it says profiling):

| tag | command line (after `node bench/table/columns.mjs --engine <e> --workload`) |
|---|---|
| `cam1-<e>-cr0` | `cr0 --rounds 10 --configs r,pa,pa+sync,pb,pb+cv,pc,pd,pe` |
| `cam1-<e>-cr1` | `cr1 --rounds 10 --configs r,pa,pa+sync,pb,pc,pd,pe` |
| `cam1-<e>-cr0-identity` | `cr0 --rounds 10 --column identity --configs r,pa,pb,pc,pd` |
| `cam1-<e>-cv`, `-co`, `-ch` | `cv` (`co`, `ch`) `--rounds 8 --configs s,pb` |
| `cam1-<e>-cr0-net150` | `cr0 --rounds 10 --net-px 150 --configs pa,pb,pc,pd` |
| `cam1-<e>-cr0-count` | `cr0 --count --rounds 3 --dist bench/table/.dist-columns-profiling --configs r,pa,pb,pc,pd,pe` |
| `cam1-<e>-cr0-identity-count` | `cr0 --count --rounds 3 --column identity --configs r,pa,pb,pc,pd` (profiling page) |
| `cam1-<e>-cv-count`, `-co-count` | `cv` (`co`) `--count --rounds 3 --configs s,pb` (profiling page) |

`uptime` before each run (the 1-minute, 5-minute and 15-minute load), as the scripts wrote it:

```
=== 14:59:32 chromium cr0 --configs r,pa,pa+sync,pb,pb+cv,pc,pd,pe | uptime:14:59  up 12 days, 21:41, 5 users, load averages: 6.70 7.08 7.52
=== 15:08:13 chromium cr1 --configs r,pa,pa+sync,pb,pc,pd,pe | uptime:15:08  up 12 days, 21:50, 5 users, load averages: 5.55 5.81 6.69
=== 15:15:51 chromium cr0-identity --column identity --configs r,pa,pb,pc,pd | uptime:15:15  up 12 days, 21:57, 5 users, load averages: 7.69 7.36 7.20
=== 15:21:18 chromium cv --configs s,pb | uptime:15:21  up 12 days, 22:03, 5 users, load averages: 7.92 7.06 6.99
=== 15:25:24 chromium co --configs s,pb | uptime:15:25  up 12 days, 22:07, 5 users, load averages: 10.68 7.41 7.05
=== 15:29:30 chromium ch --configs s,pb | uptime:15:29  up 12 days, 22:11, 5 users, load averages: 6.79 8.30 7.70
=== 15:32:24 chromium cr0-net150 --net-px 150 --configs pa,pb,pc,pd | uptime:15:32  up 12 days, 22:14, 5 users, load averages: 6.17 7.43 7.44
=== 15:36:44 chromium cr0-count --count --configs r,pa,pb,pc,pd,pe | uptime:15:36  up 12 days, 22:18, 5 users, load averages: 12.77 9.45 8.23
=== 15:38:41 chromium cr0-identity-count --count --column identity --configs r,pa,pb,pc,pd | uptime:15:38  up 12 days, 22:20, 5 users, load averages: 9.61 9.72 8.51
=== 15:40:19 chromium cv-count --count --configs s,pb | uptime:15:40  up 12 days, 22:22, 5 users, load averages: 9.71 9.70 8.63
=== 15:41:52 chromium co-count --count --configs s,pb | uptime:15:41  up 12 days, 22:23, 5 users, load averages: 17.41 13.22 10.15
=== 16:29:03 chromium cr0 --cpu 4 | uptime:16:29  up 12 days, 23:10, 5 users, load averages: 13.53 6.69 5.88
=== 15:43:30 webkit cr0 --configs r,pa,pa+sync,pb,pb+cv,pc,pd,pe | uptime:15:43  up 12 days, 22:25, 5 users, load averages: 9.37 11.66 9.88
=== 15:52:32 webkit cr1 --configs r,pa,pa+sync,pb,pc,pd,pe | uptime:15:52  up 12 days, 22:34, 5 users, load averages: 4.24 8.25 9.42
=== 16:00:25 webkit cr0-identity --column identity --configs r,pa,pb,pc,pd | uptime:16:00  up 12 days, 22:42, 5 users, load averages: 3.62 4.99 7.26
=== 16:06:04 webkit cv --configs s,pb | uptime:16:06  up 12 days, 22:47, 5 users, load averages: 4.13 4.68 6.38
=== 16:10:15 webkit co --configs s,pb | uptime:16:10  up 12 days, 22:52, 5 users, load averages: 3.01 3.98 5.65
=== 16:14:26 webkit ch --configs s,pb | uptime:16:14  up 12 days, 22:56, 5 users, load averages: 6.26 4.95 5.65
=== 16:17:25 webkit cr0-net150 --net-px 150 --configs pa,pb,pc,pd | uptime:16:17  up 12 days, 22:59, 5 users, load averages: 4.98 4.80 5.44
=== 16:21:57 webkit cr0-count --count --configs r,pa,pb,pc,pd,pe | uptime:16:21  up 12 days, 23:03, 5 users, load averages: 7.40 5.78 5.65
=== 16:23:59 webkit cr0-identity-count --count --column identity --configs r,pa,pb,pc,pd | uptime:16:23  up 12 days, 23:05, 5 users, load averages: 5.08 5.36 5.49
=== 16:25:41 webkit cv-count --count --configs s,pb | uptime:16:25  up 12 days, 23:07, 5 users, load averages: 5.45 5.52 5.54
=== 16:27:15 webkit co-count --count --configs s,pb | uptime:16:27  up 12 days, 23:09, 5 users, load averages: 3.79 5.01 5.34
```

Load during the trials (each trial reads the 1-minute load before and after itself; `--max-load 30` was never reached, so no trial waited or was repeated, and no page reported an error):

| run | trials | 1-minute load during the trials: min / median / max | repeated | with a page error |
|---|---|---|---|---|
| cam1-chromium-ch | 16 | 6.06 / 6.57 / 7.2 | 0 | 0 |
| cam1-chromium-co | 16 | 6.79 / 10.68 / 16.11 | 0 | 0 |
| cam1-chromium-co-count | 6 | 9.84 / 12.36 / 17.41 | 0 | 0 |
| cam1-chromium-cr0 | 80 | 4.1 / 5.35 / 12.23 | 0 | 0 |
| cam1-chromium-cr0-4x | 42 | 6.29 / 9.11 / 19.94 | 0 | 0 |
| cam1-chromium-cr0-count | 18 | 9.61 / 12.41 / 13.89 | 0 | 0 |
| cam1-chromium-cr0-identity | 50 | 3.69 / 5.57 / 9.41 | 0 | 0 |
| cam1-chromium-cr0-identity-count | 15 | 9.05 / 9.42 / 10.5 | 0 | 0 |
| cam1-chromium-cr0-net150 | 40 | 5.87 / 7.33 / 13.77 | 0 | 0 |
| cam1-chromium-cr1 | 70 | 4.14 / 7.09 / 16.6 | 0 | 0 |
| cam1-chromium-cv | 16 | 5.34 / 6.1 / 10.68 | 0 | 0 |
| cam1-chromium-cv-count | 6 | 9.71 / 20.05 / 23.36 | 0 | 0 |
| cam1-webkit-ch | 16 | 4.18 / 4.88 / 6.26 | 0 | 0 |
| cam1-webkit-co | 16 | 2.99 / 4.78 / 7.19 | 0 | 0 |
| cam1-webkit-co-count | 6 | 3.52 / 3.73 / 4.31 | 0 | 0 |
| cam1-webkit-cr0 | 80 | 4 / 9.37 / 17.04 | 0 | 0 |
| cam1-webkit-cr0-count | 18 | 4.86 / 5.4 / 7.4 | 0 | 0 |
| cam1-webkit-cr0-identity | 50 | 3.62 / 4.61 / 5.61 | 0 | 0 |
| cam1-webkit-cr0-identity-count | 15 | 5.08 / 5.61 / 6.73 | 0 | 0 |
| cam1-webkit-cr0-net150 | 40 | 4.1 / 5.39 / 7.4 | 0 | 0 |
| cam1-webkit-cr1 | 70 | 3.42 / 4.35 / 7.04 | 0 | 0 |
| cam1-webkit-cv | 16 | 3.01 / 3.79 / 4.86 | 0 | 0 |
| cam1-webkit-cv-count | 6 | 3.79 / 4.76 / 5.45 | 0 | 0 |

## What the configs are

`s` the built kit's `DataTable` (the BEFORE; it has no resize handle, so the resize workloads have no `s`); `r` the old table (`@omniviewdev/base-ui`, TanStack's own column state and resizing): the old-UI reference; `pa` P-A, widths are React state set once per frame; `pa+sync` the same with `flushSync` inside the frame; `pb` P-B, the planner runs outside React and writes `<col>` and `<table>` `style.width` once per frame, one commit at the release; `pb+cv` P-B with `content-visibility: auto` on the rows; `pc` P-C, TanStack v9 sizing and resizing, no state subscribed, widths as CSS variables on the `<table>` written by a layout effect; `pd` P-D, a guide line only, one commit at the release; `pe` P-E, the naive caller (a new `columns` array every step). The wide set: 16 columns, 1,634 px of table in a 1,117 px region (517 px of sideways scroll in the kit's table, 1,459 px in the old one), 28 rows mounted (40 in the old table).

How to read the columns. `commits (drag + release)`: React commits of the profiling build in the count run, those between the press and the release plus the rest. `rows rendered`: identity cell calls (a row rendered). `move to frame`: from the page's listener to the end of the first frame after the pointer move (pooled over every move of every round, 1,200 a config); it closes before a commit that React schedules after that frame, so it does NOT compare P-A and P-E with the others: `follow` does. `follow`: from the move to the first frame in which the dragged header cell was as wide as the pointer asked (per-trial median of the per-trial p50 or p95), the visual lag. `frames over 20 ms` and `interval`: the frames of the drag (pooled). `frame work`: the rAF callback to the next macrotask (it does not see React's own task). `style`, `layout`, `script` ms: Chromium's `RecalcStyleDuration`, `LayoutDuration`, `ScriptDuration` over the whole trial (per-trial median); they include the recorder's own rAF loop and observers, about 4.4 ms a second.

## Results

### Chromium

#### chromium: cr0, the Namespace column, +400 / -400 px over 2 s at 60 moves a second, the table at rest

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 | style ms | layout ms | script ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 213 (211 + 2) | n/a | 22.3 | 8.9 | 17.5 | 0.6 % | 16.7 | 50 | 13.2 | 661.9 | 56.3 | 217.6 |
| pa | 121 (120 + 1) | 0 | 3.8 | 17.2 | 17.7 | 0 % | 16.7 | 16.7 | 2.8 | 105.6 | 32 | 27 |
| pa+sync | - | - | 6.6 | 2.1 | 4.8 | 0 % | 16.7 | 16.7 | 3.3 | 117.1 | 35.9 | 28.7 |
| pb | 1 (0 + 1) | 0 | 2.9 | 0.9 | 1 | 0 % | 16.7 | 16.7 | 1.9 | 7.6 | 42.8 | 15.1 |
| pb+cv | - | - | 3.3 | 0.9 | 1 | 0 % | 16.7 | 16.7 | 1.8 | 7.8 | 43.6 | 15.5 |
| pc | 1 (0 + 1) | 0 | 5 | 2 | 2.2 | 0 % | 16.7 | 16.7 | 2.7 | 135.7 | 38.1 | 27.5 |
| pd | 1 (0 + 1) | 0 | 3 | end only | end only | 0 % | 16.7 | 16.7 | 0.6 | 3.3 | 0.1 | 14.5 |
| pe | 121 (120 + 1) | 3388 | 2 | 17.1 | 17.7 | 0 % | 16.7 | 16.7 | 2.5 | 134.2 | 38 | 291.1 |

#### chromium: cr1, the same drag during the sparse live updates

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 | style ms | layout ms | script ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 213 (211 + 2) | n/a | 21.7 | 8.7 | 17.2 | 0.2 % | 16.7 | 33.3 | 12.8 | 653.6 | 56.5 | 248.2 |
| pa | 121 (120 + 1) | 0 | 3.4 | 16.7 | 18.6 | 0 % | 16.7 | 16.7 | 2.8 | 128.3 | 37.4 | 86.1 |
| pa+sync | - | - | 3.1 | 2.1 | 2.2 | 0 % | 16.7 | 16.7 | 3 | 134.1 | 37.2 | 87.3 |
| pb | 1 (0 + 1) | 0 | 5.2 | 0.9 | 1 | 0 % | 16.7 | 16.7 | 1.8 | 6.9 | 38 | 73.1 |
| pc | 1 (0 + 1) | 0 | 6.2 | 2 | 2.3 | 0 % | 16.7 | 16.7 | 2.8 | 134.2 | 36.9 | 87.3 |
| pd | 1 (0 + 1) | 0 | 3 | end only | end only | 0 % | 16.7 | 16.7 | 0.6 | 2.6 | 0.1 | 89.1 |
| pe | 121 (120 + 1) | 3388 | 3.6 | 17.1 | 18.8 | 0 % | 16.7 | 16.7 | 2.8 | 127.2 | 35.5 | 325.5 |

#### chromium: cr0 on the pinned identity column (Name)

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 | style ms | layout ms | script ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 221 (219 + 2) | n/a | 22.5 | 8.7 | 17.5 | 0.2 % | 16.7 | 33.3 | 13.6 | 655.2 | 55 | 212.2 |
| pa | 121 (120 + 1) | 0 | 1.5 | 17.2 | 17.7 | 0 % | 16.7 | 16.7 | 1.5 | 134.7 | 43.5 | 28.9 |
| pb | 1 (0 + 1) | 0 | 4.9 | 1 | 1.1 | 0 % | 16.7 | 16.7 | 2 | 5.9 | 33.5 | 14.1 |
| pc | 1 (0 + 1) | 0 | 4.7 | 2.1 | 2.3 | 0 % | 16.7 | 16.7 | 2.7 | 135.1 | 42.4 | 27.8 |
| pd | 1 (0 + 1) | 0 | 3.7 | end only | end only | 0 % | 16.7 | 16.7 | 0.6 | 2.8 | 0.1 | 12.1 |

#### chromium: cr0 ending 150 px wider than it began (the commit at the release has a width to lay out)

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 | style ms | layout ms | script ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| pa | - | - | 2.8 | 17.2 | 17.4 | 0 % | 16.7 | 16.7 | 2.7 | 135.8 | 39.9 | 30.1 |
| pb | - | - | 3.6 | 0.9 | 1.1 | 0 % | 16.7 | 16.7 | 1.8 | 9.6 | 41.4 | 14.3 |
| pc | - | - | 5.2 | 2 | 2.3 | 0 % | 16.7 | 16.7 | 2.7 | 135.6 | 38.2 | 23.5 |
| pd | - | - | 2.9 | end only | end only | 0 % | 16.7 | 16.7 | 0.6 | 3.9 | 0.4 | 11.8 |

#### chromium: cr0 at 4x CPU throttle (6 rounds)

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 | style ms | layout ms | script ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | - | - | 249.5 | 40.4 | 79.4 | 39.8 % | 100 | 116.7 | 175.6 | 1046.4 | 97.4 | 397.9 |
| pa | - | - | 13.8 | 20.7 | 26 | 0.5 % | 16.7 | 33.3 | 12.8 | 416 | 126 | 96.5 |
| pa+sync | - | - | 23.4 | 8.6 | 12.8 | 0.1 % | 16.7 | 33.3 | 13.5 | 445.2 | 136.9 | 89.9 |
| pb | - | - | 9.5 | 3.8 | 4.7 | 0.1 % | 16.7 | 33.3 | 8.1 | 24.6 | 148 | 34.9 |
| pc | - | - | 21.2 | 9 | 14.8 | 0.5 % | 16.7 | 33.3 | 12.8 | 459 | 138.9 | 83.3 |
| pd | - | - | 3.9 | end only | end only | 0 % | 16.7 | 16.7 | 2.1 | 8.5 | 0.1 | 30.8 |
| pe | - | - | 32.7 | 25 | 40.6 | 1.3 % | 33.3 | 33.3 | 33.6 | 336.4 | 107.8 | 845.1 |

#### chromium: cv, one column hidden and shown 20 times, 500 ms apart

| config | commits a press | rows rendered a press | cells rendered a press | press to frame p50 | p95 | p99 | max | frames over 20 ms | interval max | layout ms a press | style ms a press | script ms a press |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 1 | 28 | 434 | 8 | 16.8 | 20.5 | 21.2 | 0 % | 16.7 | 0.6 | 1.1 | 4.7 |
| pb | 1 | 28 | 434 | 8.6 | 19.9 | 21.1 | 21.1 | 0 % | 16.7 | 0.6 | 1.1 | 4.9 |

#### chromium: co, one column moved 5 positions and back, 20 presses

| config | commits a press | rows rendered a press | cells rendered a press | press to frame p50 | p95 | p99 | max | frames over 20 ms | interval max | layout ms a press | style ms a press | script ms a press |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 1 | 28 | 448 | 7.1 | 17 | 21.2 | 21.8 | 0 % | 16.7 | 0.8 | 0.3 | 4.6 |
| pb | 1 | 28 | 448 | 5.8 | 20.5 | 21 | 21.1 | 0 % | 16.7 | 0.8 | 0.3 | 4.7 |

#### chromium: ch, horizontal wheel at 1,200 px/s for 5 s

| config | frames | interval p50 | p95 | p99 | max | over 20 ms | frame work p95 | p99 | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|
| s | 2400 | 16.7 | 16.7 | 16.7 | 16.7 | 0 % | 0.1 | 0.1 | 27.7 | 133 |
| pb | 2399 | 16.7 | 16.7 | 16.7 | 16.7 | 0 % | 0.1 | 0.3 | 27.7 | 56 |


### WebKit

#### webkit: cr0, the Namespace column, +400 / -400 px over 2 s at 60 moves a second, the table at rest

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 |
|---|---|---|---|---|---|---|---|---|---|
| r | 207 (205 + 2) | n/a | 58.9 | 16.4 | 17.4 | 24.5 % | 26 | 39.3 | 41.3 |
| pa | 120 (119 + 1) | 0 | 16.6 | 18.2 | 20.3 | 1.2 % | 20.4 | 28.3 | 3.1 |
| pa+sync | - | - | 22.5 | 4 | 17.4 | 0.3 % | 18.6 | 22.5 | 6.6 |
| pb | 1 (0 + 1) | 0 | 19.3 | 4.3 | 14.8 | 0.4 % | 19.1 | 28.1 | 3.7 |
| pb+cv | - | - | 17.4 | 2 | 3.7 | 0.6 % | 19.5 | 30.4 | 3.6 |
| pc | 1 (0 + 1) | 0 | 21.3 | 4.7 | 12.5 | 0.3 % | 18.8 | 21.6 | 6.3 |
| pd | 1 (0 + 1) | 0 | 17 | end only | end only | 0.3 % | 18.6 | 21.1 | 1.6 |
| pe | 91 (90 + 1) | 2548 | 14.4 | 18.1 | 20.2 | 0.7 % | 19.3 | 86.1 | 3.3 |

#### webkit: cr1, the same drag during the sparse live updates

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 |
|---|---|---|---|---|---|---|---|---|---|
| r | 207 (205 + 2) | n/a | 57.1 | 16.3 | 18.2 | 19.9 % | 26.4 | 37 | 40.6 |
| pa | 120 (119 + 1) | 0 | 14.3 | 18.1 | 20.4 | 0.1 % | 18.1 | 20.8 | 3 |
| pa+sync | - | - | 17.1 | 4.5 | 6.5 | 1.1 % | 20.1 | 28.9 | 6.4 |
| pb | 1 (0 + 1) | 0 | 17.8 | 3 | 4.3 | 0.1 % | 18.2 | 20.4 | 3.6 |
| pc | 1 (0 + 1) | 0 | 20.5 | 3.3 | 4.1 | 0.3 % | 18.9 | 23.2 | 5.9 |
| pd | 1 (0 + 1) | 0 | 17.4 | end only | end only | 0.2 % | 18.9 | 24.1 | 1.1 |
| pe | 91 (90 + 1) | 2548 | 8 | 18.2 | 20.5 | 1.4 % | 20.3 | 23 | 3.2 |

#### webkit: cr0 on the pinned identity column (Name)

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 |
|---|---|---|---|---|---|---|---|---|---|
| r | 173 (171 + 2) | n/a | 40.2 | 16.9 | 28.8 | 39.1 % | 36.8 | 47.2 | 38.4 |
| pa | 120 (119 + 1) | 0 | 14.2 | 17.8 | 20.1 | 0.2 % | 18.4 | 22.3 | 3.2 |
| pb | 1 (0 + 1) | 0 | 8.4 | 2 | 4.1 | 0.1 % | 18.9 | 20.4 | 3.7 |
| pc | 1 (0 + 1) | 0 | 21.4 | 4.3 | 14.6 | 0.4 % | 18.9 | 20.4 | 6.1 |
| pd | 1 (0 + 1) | 0 | 17.4 | end only | end only | 0 % | 18.4 | 18.8 | 1.4 |

#### webkit: cr0 ending 150 px wider than it began (the commit at the release has a width to lay out)

| config | commits (drag + release) | rows rendered | move to frame p95 | follow p50 | follow p95 | frames over 20 ms | interval p99 | interval max | frame work p95 |
|---|---|---|---|---|---|---|---|---|---|
| pa | - | - | 17.3 | 18.4 | 23 | 0.5 % | 19.1 | 44.5 | 3.2 |
| pb | - | - | 17.6 | 2.6 | 4.4 | 0.3 % | 18.6 | 30.9 | 3.7 |
| pc | - | - | 21.9 | 3.6 | 4.5 | 1.4 % | 20.4 | 21.3 | 6 |
| pd | - | - | 17.5 | end only | end only | 0.6 % | 18.8 | 24.6 | 1.3 |

#### webkit: cv, one column hidden and shown 20 times, 500 ms apart

| config | commits a press | rows rendered a press | cells rendered a press | press to frame p50 | p95 | p99 | max | frames over 20 ms | interval max |
|---|---|---|---|---|---|---|---|---|---|
| s | 1 | 28 | 434 | 14.5 | 16.8 | 17.8 | 17.8 | 0 % | 19.9 |
| pb | 1 | 28 | 434 | 15.5 | 17.6 | 18.6 | 19.4 | 0.2 % | 20.1 |

#### webkit: co, one column moved 5 positions and back, 20 presses

| config | commits a press | rows rendered a press | cells rendered a press | press to frame p50 | p95 | p99 | max | frames over 20 ms | interval max |
|---|---|---|---|---|---|---|---|---|---|
| s | 1 | 28 | 448 | 14 | 16.9 | 18.7 | 19.3 | 0 % | 19.6 |
| pb | 1 | 28 | 448 | 14.1 | 17.5 | 18.9 | 19.3 | 0.2 % | 20.3 |

#### webkit: ch, horizontal wheel at 1,200 px/s for 5 s

| config | frames | interval p50 | p95 | p99 | max | over 20 ms | frame work p95 | p99 |
|---|---|---|---|---|---|---|---|---|
| s | 2400 | 16.7 | 18.1 | 18.5 | 30.3 | 0.1 % | 0.5 | 0.7 |
| pb | 2399 | 16.7 | 18.2 | 18.7 | 25.2 | 0.3 % | 0.6 | 0.7 |



## What the numbers say

Per 120-move drag of the Namespace column, Chromium figures (WebKit's are in the tables above and are quoted where they differ; the same ordering holds for the pinned identity column and, with the live updates running, for `cr1`).

| | commits | rows rendered | main-thread ms a move (layout + style + script ÷ 120) | style ms | follow p50 | frame work p95 | frames over 20 ms at 1x | at 4x throttle: frames over 20 ms, frame work p95 |
|---|---|---|---|---|---|---|---|---|
| r (old table) | 213 | n/a | 7.8 | 662 | 8.9 | 13.2 | 0.6 % | 39.8 %, 175.6 |
| P-A `pa` | 121 | 0 | 1.4 | 106 | 17.2 | 2.8 | 0 % | 0.5 %, 12.8 |
| P-A `pa+sync` | not counted | not counted | 1.5 | 117 | 2.1 | 3.3 | 0 % | 0.1 %, 13.5 |
| P-B `pb` | 1 | 0 | 0.55 | 7.6 | 0.9 | 1.9 | 0 % | 0.1 %, 8.1 |
| P-C `pc` | 1 | 0 | 1.7 | 136 | 2.0 | 2.7 | 0 % | 0.5 %, 12.8 |
| P-D `pd` | 1 | 0 | 0.15 | 3.3 | end only | 0.6 | 0 % | 0 %, 2.1 |
| P-E `pe` (naive) | 121 | 3,388 | 3.9 | 134 | 17.1 | 2.5 | 0 % | 1.3 %, 33.6 |

- **At 1x every new strategy holds 60 fps in Chromium** (0 frames over 20 ms of 1,237 to 1,242 a config; the intervals are 16.7 ms at the 99th percentile and the maximum) and in WebKit (0.1 to 1.4 % of frames over 20 ms in `cr0` and `cr1`; P-D, which moves nothing on the screen during the drag, has 0.2 to 0.3 %). The old table is the only config that stalls: Chromium 0.6 % of frames over 20 ms (max 50 ms, 85 ms to the frame of the slowest move, 5.5 ms of style recalculation a move), WebKit **24.5 %** of frames over 20 ms with a frame work p95 of 41 ms (39 % on the pinned identity column). At 4x CPU throttle in Chromium it has 39.8 % of frames over 20 ms, an interval p99 of 100 ms, seven long tasks, and only 41 of the 120 moves are delivered as events. The strategies differ in how much of the frame they leave free, which the 4x run shows: frame work p95 P-D 2.1 ms, P-B 8.1, P-A 12.8, P-C 12.8, P-E 33.6 (of 16.7).
- **Layout is the floor of any live resize**: 0.27 to 0.36 ms a move for P-A, P-B, P-C and P-E (32 to 43 ms over the drag), because the table lays out again as the column grows. Only P-D avoids it (0.1 ms; its commit at the release lays out once: 0.4 ms with `--net-px 150`, and fits in a frame: the release closes in 16.8 ms at most, the frame interval 16.7).
- **Style recalculation is what tells P-B from P-A and P-C**: 0.06 ms a move for P-B (7.6 ms), 0.9 for P-A (106 ms), 1.1 for P-C (136 ms) and for P-E (134 ms), 5.5 for the old table (662 ms): 14 to 18 times P-B. P-B writes `style.width` of the `<col>`s and the `<table>`; the others change a custom property (`--_width`, `--_table-width`, `--col-<id>-size`) that is inherited by the table's whole subtree (about 1,200 elements). That the subtree is re-styled is the likely mechanism [INFERENCE from the difference; no trace was taken]. P-C's CSS-variable pattern costs the same as P-A in style and adds TanStack's machinery, and needs `style.setProperty`, which the kit lints against.
- **React work**: P-A is one commit a step (121) and renders no row (the rows' `memo` holds: T-30's "a drag commits 0 row renders" is met by P-A, P-B, P-C and P-D, in both engines and for the identity column); P-E is one commit and 28 rows (434 cells) a step: 3,388 rows and 54,208 cell renders a drag, 291 ms of script. P-B, P-C and P-D commit once, at the release. The old table commits 1.8 times a move.
- **The visual lag** (`follow`): P-A is one frame behind the pointer (17.2 ms Chromium, 18.2 WebKit) because React commits in a task after the frame; `flushSync` inside the frame closes it to 2.1 ms (WebKit 4.0) at the same CPU (frame work p95 +0.5 ms in Chromium, +3.5 ms in WebKit, where the commit then runs inside the frame). P-B follows in 0.9 ms (WebKit 4.3, whose pointer events are not aligned to a frame), P-C 2.0 (WebKit 4.7). P-E is as late as P-A.
- **`content-visibility` does nothing** (`pb+cv` against `pb`: style 7.8 against 7.6 ms, layout 43.6 against 42.8, follow 0.9 both; WebKit within noise): a table row is not a box the engine can skip. Not worth carrying.
- **Visibility and order (`cv`, `co`)**: the built kit and P-B's table (the fork with 16 handles) are the same within noise: one commit a press, 28 rows and 434 (448 for a move) cells rendered, a press to the first frame after it p50 8.0 / 8.6 ms (7.1 / 5.8 for a move) and p95 about 17 to 20 ms in Chromium (WebKit 14 to 16 / 17 to 18, the wait for a frame included), layout 0.6 to 0.8 ms and style 1.1 (0.3 for a move) a press, no frame over 20 ms in Chromium (one frame of 480 in WebKit's fork). The fork's 16 buttons cost 5 % more script and +230 KB of heap. Changing the columns the only way the kit takes it today re-renders every mounted row once per change; that is the cost to beat: layout, style and script add up to 6.4 ms (visibility) and 5.7 ms (order) a press, of which about 2.4 ms is the recorder's own rAF loop (4.3 ms a second, read from `ch`), so about 4 and 3 ms are the table's.
- **Horizontal scroll (`ch`)** costs the main thread nothing in either table: frame work p95 0.1 ms (Chromium) and 0.5 ms (WebKit), 0 frames over 20 ms in Chromium (WebKit: 0.1 % in the built kit, 0.3 % in the fork). It is a compositor scroll; the sticky pinned cells are free.
- **Live updates (`cr1`)** add about 60 ms of script and 4.2 MB of retained heap to every config of the kit's family (4.3 MB against 0.1 to 0.4 MB without them; the old table 0.26 MB) and change none of the rankings. The retained 4 MB is the second row model and sort state a sparse update leaves, not growth per drag [INFERENCE: one run length only]; it is the before figure for the memory item (G-T5).

What this says for the design (facts, not a decision): P-B has the lowest cost of any live strategy (0.55 ms a move, 1 commit, no row render, no style recalculation to speak of) and the most room at 4x; P-D is the cheapest of all but draws no width until the release; P-A with `flushSync` is the simplest to write inside the kit's rules (inline `--_*` properties, no `setProperty`) and costs 1.5 ms a move, which holds 60 fps here and leaves about 3 ms of a 16.7 ms frame at 4x (frame work p95 13.5 ms); P-C costs P-A's price plus TanStack's gesture and state and needs `setProperty`; P-E breaks T-30. A planner outside React (P-B) also needs the user width in the planner's inputs as a fixed width that keeps its column's kind (the fork's `planFit.ts`), which every strategy but P-E needs.

Caveats. Ten rounds a config (six at 4x, eight for `cv`, `co`, `ch`), 1,200 moves a config in the resize runs; the figures of the table above are pooled percentiles or medians of per-trial counters, with the quartiles in the full tables below. A round order rotates the configs; 8 configs in 10 rounds lead two of them once more. The load of the machine was 3 to 20 during the timing runs (medians 4 to 11, in the table above); a trial above 30 would have been repeated and none was. WebKit's 18 ms frame clock (p95 of an idle table) puts the noise floor of "frames over 20 ms" at about 0.3 %; differences below 1 % there are not findings. `--cpu 4` is Chromium's emulation of a slower main thread, not a slower machine. Native WKWebView, a real GPU, touch and keyboard resize were not measured.

## Design note (2026-12-21): the fill after a drag, and the double click

The kit ships P-B. Two rules were added to what P-B draws; neither adds work to a move (one plan and the `<col>` writes a frame, as measured above).

- **A table that fits fills its container.** A width the person gives is counted with the fixed columns (`planFit`). When the dragged column was the only flexible one (a list whose identity is its one text column), nothing was left to take the room it gave up, and the table ended short of its container. Now the last column the person can size and did not, other than the commands that end the row, takes that room; else the last one they sized; else (every one is `resizable: false`) the last of those. A column that fills the table is drawn wider than its stored width, so a key, a fit or a drag that would change nothing drawn leaves the stored width as it is and the live region says the drawn width. A width the person gave is drawn as given, the pins do not change, and the drag and the commit draw the same plan, because the drag runs the same planner. This follows Finder (`NSTableView`'s last-column autoresizing). AG Grid leaves the gap once its last flex column is resized.
- **A double click, Enter or Home on a handle fits the column to its content.** The column is the one whose end edge holds the handle. The fit reads the mounted cells of that column once, in one pass of reads. It measures what the content needs, not where it is drawn: hidden text of a clipped box is added to what stands after it, a visually hidden box takes no room, and a meter counts at its track's minimum. With no row mounted the fit changes nothing. The header is held by the column's floor, and the result is held to the floor, 800 px and the pin limits. The result is a width of the person's. A second fit finds the same width and tells nobody: it is idempotent, as in Finder, Excel and AG Grid, not a toggle.
- **The way back to an automatic width.** Delete or Backspace on a handle forgets that column's width; the column chooser's Reset column widths forgets all of them.

Status file: `docs/ui-next/status/ux-table-resize.md (UX findings 2026-12)`.

## Appendix: the full tables

`node bench/table/columns-report.mjs <tag>,...` prints them (pooled percentiles of every move and frame of every round; per-trial medians with the quartiles in brackets for the engine's own counters).


### cam1-chromium-cr0

`node bench/table/columns.mjs --engine chromium --workload cr0 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cr0 --configs r,pa,pa+sync,pb,pb+cv,pc,pd,pe`: 80 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.1 to 12.2 (median 5.4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 10 | 1174 | 12.2 | 22.3 | 32.7 | 85.1 | 8.9 (8.8-9.3) | 17.5 (17.5-17.9) | 14.5 (5.4-17.7) | 1237 | 16.7 | 16.7 | 16.7 | 50 | 0.6 | 13.2 | 18.6 | 56.3 (56.2-56.9) | 661.9 (660.2-674.3) | 217.6 (212.1-221.9) | 123 (118-131) | 180 (175-184) | 0 (0-0) | 199 (189-200) |
| pa | 10 | 1197 | 1.3 | 3.8 | 4.1 | 4.2 | 17.2 (16.2-17.2) | 17.7 (17.6-18.8) | 13.3 (11.6-13.9) | 1239 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.8 | 3 | 32 (22.4-39.1) | 105.6 (75.1-132.7) | 27 (22.7-30.6) | 95 (66-120) | 97 (68-122) | 0 (0-0) | 84 (67-89) |
| pa+sync | 10 | 1196 | 2.9 | 6.6 | 7.5 | 14.7 | 2.1 (2.1-2.3) | 4.8 (2.2-5.9) | 9.3 (9.1-13.7) | 1238 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 3.3 | 4.4 | 35.9 (28.2-40.3) | 117.1 (93.6-133.7) | 28.7 (24.5-29.7) | 105 (83-120) | 106 (85-122) | 0 (0-0) | 78 (76-103) |
| pb | 10 | 1195 | 1.7 | 2.9 | 4.5 | 5.9 | 0.9 (0.9-1) | 1 (1-3.7) | 14.3 (14.2-14.7) | 1239 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.9 | 2.7 | 42.8 (38.9-45.1) | 7.6 (6.9-8) | 15.1 (14.6-15.8) | 120 (111-120) | 122 (113-122) | 0 (0-0) | 135 (135-136) |
| pb+cv | 10 | 1200 | 1.7 | 3.3 | 3.8 | 5.4 | 0.9 (0.9-1) | 1 (1-1.1) | 14.4 (14.3-14.7) | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.8 | 2.1 | 43.6 (42.9-45.5) | 7.8 (7.6-8.2) | 15.5 (14.5-16.1) | 120 (119-120) | 122 (121-122) | 0 (0-0) | 136 (136-138) |
| pc | 10 | 1198 | 2.8 | 5 | 5.6 | 6.8 | 2 (2-2) | 2.2 (2.2-3.7) | 13.5 (13.2-13.6) | 1237 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.7 | 2.8 | 38.1 (37.7-38.6) | 135.7 (132.4-136.3) | 27.5 (23.8-28.8) | 120 (120-120) | 242 (179-242) | 0 (0-0) | 191 (185-200) |
| pd | 10 | 1200 | 0.5 | 3 | 3.8 | 5 | - | - | 16 (15.8-16.2) | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.6 | 0.8 | 0.1 (0.1-0.1) | 3.3 (2.9-3.4) | 14.5 (13.6-15.5) | 2 (2-2) | 122 (116-123) | 0 (0-0) | 135 (132-136) |
| pe | 10 | 1200 | 1.3 | 2 | 2.6 | 3.8 | 17.1 (16.8-17.2) | 17.7 (17.4-18.3) | 11.6 (8.7-12.2) | 1242 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.5 | 2.8 | 38 (37.8-38.7) | 134.2 (132.3-136.9) | 291.1 (289.2-296.3) | 120 (118-120) | 122 (120-122) | 0 (0-0) | 403 (402-405) |

### cam1-chromium-cr1

`node bench/table/columns.mjs --engine chromium --workload cr1 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cr1 --configs r,pa,pa+sync,pb,pc,pd,pe`: 70 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.1 to 16.6 (median 7.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 10 | 1193 | 11.1 | 21.7 | 26 | 34 | 8.7 (8.6-9.5) | 17.2 (9.7-17.7) | 6.1 (4.3-15.9) | 1240 | 16.7 | 16.7 | 16.7 | 33.3 | 0.2 | 12.8 | 14.7 | 56.5 (54.3-59.2) | 653.6 (648.5-673.2) | 248.2 (246.8-252.6) | 121 (119-142) | 183 (178-188) | 0 (0-0) | 259 (246-279) |
| pa | 10 | 1198 | 1.3 | 3.4 | 5.3 | 13.1 | 16.7 (16.5-17.2) | 18.6 (18.3-19.4) | 13 (11.8-14.5) | 1239 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.8 | 3.1 | 37.4 (21.9-38.9) | 128.3 (72.9-134.3) | 86.1 (84.9-90.3) | 113 (63-120) | 115 (65-122) | 0 (0-0) | 4331 (4322-4352) |
| pa+sync | 10 | 1198 | 2.8 | 3.1 | 7.4 | 8 | 2.1 (2-2.1) | 2.2 (2.2-2.3) | 13.4 (13.2-13.6) | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 3 | 3.4 | 37.2 (37.1-38.6) | 134.1 (132.1-135.4) | 87.3 (85.3-91) | 119 (119-120) | 121 (121-122) | 0 (0-0) | 4334 (4322-4344) |
| pb | 10 | 1193 | 1.7 | 5.2 | 5.9 | 8.5 | 0.9 (0.9-1) | 1 (1-4.3) | 12.4 (10.7-14.6) | 1241 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.8 | 1.9 | 38 (27.2-43.5) | 6.9 (5.1-8) | 73.1 (72.3-80.4) | 103 (74-119) | 105 (76-121) | 0 (0-0) | 4296 (4295-4322) |
| pc | 10 | 1193 | 2.8 | 6.2 | 7.4 | 12.8 | 2 (2-2.1) | 2.3 (2.2-5.5) | 13.3 (10-13.5) | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.8 | 3 | 36.9 (36.6-37.7) | 134.2 (132.4-138) | 87.3 (85.4-94.3) | 120 (120-120) | 176 (153-242) | 0 (0-0) | 4392 (4379-4400) |
| pd | 10 | 1173 | 0.4 | 3 | 3.8 | 7.8 | - | - | 15.8 (12.6-16.3) | 1242 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.6 | 0.7 | 0.1 (0.1-0.1) | 2.6 (2.2-3) | 89.1 (79.9-94.8) | 2 (2-2) | 103 (86-114) | 0 (0-0) | 4316 (4301-4319) |
| pe | 10 | 1192 | 1.3 | 3.6 | 4.1 | 9.5 | 17.1 (16.3-17.2) | 18.8 (17.8-19.8) | 11.7 (9.7-12.2) | 1238 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.8 | 3.6 | 35.5 (22.6-37.9) | 127.2 (79.7-135.5) | 325.5 (234.6-339.5) | 113 (70-120) | 115 (72-122) | 0 (0-0) | 4562 (4538-4569) |

### cam1-chromium-cr0-identity

`node bench/table/columns.mjs --engine chromium --workload cr0 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cr0-identity --column identity --configs r,pa,pb,pc,pd`: 50 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 3.7 to 9.4 (median 5.6); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 10 | 1191 | 11.4 | 22.5 | 27.5 | 38.7 | 8.7 (8.6-9.1) | 17.5 (17.1-18.1) | 4.7 (2.3-16.7) | 1239 | 16.7 | 16.7 | 16.7 | 33.3 | 0.2 | 13.6 | 15.8 | 55 (53.8-56.2) | 655.2 (651.2-665.2) | 212.2 (207.8-219.3) | 134 (126-165) | 187 (178-190) | 0 (0-0) | 196 (187-201) |
| pa | 10 | 1200 | 1.4 | 1.5 | 3.4 | 4.6 | 17.2 (17.2-17.2) | 17.7 (17.5-19.2) | 14.2 (14.2-14.5) | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.5 | 2.9 | 43.5 (40.3-44.6) | 134.7 (124.6-136.9) | 28.9 (28-30) | 119 (108-120) | 121 (110-122) | 0 (0-0) | 88 (88-95) |
| pb | 10 | 1199 | 1.8 | 4.9 | 5.6 | 5.9 | 1 (1-1) | 1.1 (1.1-4.1) | 14.3 (12.5-14.5) | 1238 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2 | 2.1 | 33.5 (31.6-47.3) | 5.9 (5.3-7.9) | 14.1 (13-14.9) | 82 (77-120) | 84 (79-122) | 0 (0-0) | 136 (136-141) |
| pc | 10 | 1200 | 3 | 4.7 | 6.5 | 7 | 2.1 (2.1-2.1) | 2.3 (2.3-2.4) | 13 (10.4-13.6) | 1241 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.7 | 2.9 | 42.4 (41.6-43.3) | 135.1 (134.4-136.7) | 27.8 (27-28.5) | 120 (120-120) | 242 (242-242) | 0 (0-0) | 192 (172-198) |
| pd | 10 | 1198 | 0.4 | 3.7 | 3.9 | 4.3 | - | - | 12.4 (12-16.4) | 1241 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.6 | 0.7 | 0.1 (0.1-0.1) | 2.8 (2.1-3) | 12.1 (11.2-13) | 2 (2-2) | 122 (79-123) | 0 (0-0) | 137 (136-140) |

### cam1-chromium-cr0-net150

`node bench/table/columns.mjs --engine chromium --workload cr0 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cr0-net150 --net-px 150 --configs pa,pb,pc,pd`: 40 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.9 to 13.8 (median 7.3); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| pa | 10 | 1199 | 1.3 | 2.8 | 3.8 | 4.2 | 17.2 (17.2-17.2) | 17.4 (17.3-19.1) | 14.2 (13.8-14.5) | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.7 | 2.9 | 39.9 (39.2-40.1) | 135.8 (135.7-136.2) | 30.1 (29.9-30.3) | 120 (120-120) | 122 (122-122) | 0 (0-0) | 86 (86-91) |
| pb | 10 | 1200 | 1.7 | 3.6 | 4 | 5.6 | 0.9 (0.9-1) | 1.1 (1-3) | 14.5 (14.3-14.8) | 1238 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.8 | 2 | 41.4 (29.8-43.9) | 9.6 (7-10.2) | 14.3 (14-15.4) | 109 (76-120) | 111 (78-122) | 0 (0-0) | 136 (134-140) |
| pc | 10 | 1200 | 2.8 | 5.2 | 5.7 | 6.7 | 2 (2-2) | 2.3 (2.2-4.7) | 13.5 (9.3-13.8) | 1241 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.7 | 2.8 | 38.2 (37.6-38.4) | 135.6 (133.8-137.4) | 23.5 (22.4-25.4) | 120 (120-120) | 183 (170-192) | 0 (0-0) | 188 (183-199) |
| pd | 10 | 1199 | 0.4 | 2.9 | 4.1 | 5.2 | - | - | 16.8 (13-16.8) | 1242 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.6 | 0.7 | 0.4 (0.4-0.4) | 3.9 (3.7-4) | 11.8 (11.6-12.7) | 2 (2-2) | 113 (95-123) | 0 (0-0) | 137 (136-139) |

### cam1-chromium-cr0-4x

`node bench/table/columns.mjs --engine chromium --workload cr0 --cpu 4 --rounds 6 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cr0-4x --configs r,pa,pa+sync,pb,pc,pd,pe`: 42 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 6.3 to 19.9 (median 9.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 6 | 249 | 75.6 | 249.5 | 426.3 | 475.9 | 40.4 (40.3-41.1) | 79.4 (79.3-84.1) | 14.7 (12.9-19.6) | 470 | 16.7 | 66.7 | 100 | 116.7 | 39.8 | 175.6 | 366.4 | 97.4 (95.6-100.1) | 1046.4 (1039.5-1069.8) | 397.9 (382.5-403.2) | 41 (41-42) | 74 (73-77) | 7 (5-10) | 175 (162-183) |
| pa | 6 | 568 | 5.3 | 13.8 | 19.4 | 26.2 | 20.7 (19.1-23.9) | 26 (25.9-26.7) | 7.1 (6.8-13) | 736 | 16.7 | 16.7 | 16.7 | 33.3 | 0.5 | 12.8 | 14.3 | 126 (118.1-152.1) | 416 (355.5-459.2) | 96.5 (96.3-102.9) | 84 (79-104) | 86 (80-106) | 0 (0-0) | 69 (69-102) |
| pa+sync | 6 | 633 | 12.1 | 23.4 | 31.6 | 44.4 | 8.6 (8.5-8.8) | 12.8 (11.2-24.3) | 4.5 (4.3-18.5) | 745 | 16.7 | 16.7 | 16.7 | 33.3 | 0.1 | 13.5 | 16.2 | 136.9 (134.9-159.8) | 445.2 (436.6-521.1) | 89.9 (89.3-104) | 94 (90-112) | 96 (92-114) | 0 (0-0) | 105 (96-117) |
| pb | 6 | 590 | 7.2 | 9.5 | 13.2 | 20.7 | 3.8 (3.7-3.9) | 4.7 (4.6-6.2) | 7.7 (5.2-9.3) | 743 | 16.7 | 16.7 | 16.7 | 33.3 | 0.1 | 8.1 | 8.8 | 148 (146.8-174.6) | 24.6 (24.4-29.3) | 34.9 (34.4-40.8) | 95 (92-116) | 97 (94-118) | 0 (0-0) | 140 (139-160) |
| pc | 6 | 561 | 12.8 | 21.2 | 33 | 35.9 | 9 (8.8-9.1) | 14.8 (14.7-16.2) | 2.6 (2.5-16.7) | 743 | 16.7 | 16.7 | 16.7 | 33.3 | 0.5 | 12.8 | 15.1 | 138.9 (107.2-154.6) | 459 (367.4-526.4) | 83.3 (68.7-90.6) | 96 (75-111) | 172 (150-211) | 0 (0-0) | 187 (170-190) |
| pd | 6 | 647 | 1.6 | 3.9 | 4.6 | 4.9 | - | - | 15.5 (13.7-15.9) | 742 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 2.1 | 2.3 | 0.1 (0.1-1.1) | 8.5 (5.6-9) | 30.8 (30.8-35.7) | 2 (2-2) | 118 (104-123) | 0 (0-0) | 139 (138-141) |
| pe | 6 | 528 | 8.4 | 32.7 | 40.1 | 48.4 | 25 (25-25.9) | 40.6 (40.5-41.4) | 15.3 (14.6-17.5) | 746 | 16.7 | 16.7 | 33.3 | 33.3 | 1.3 | 33.6 | 47.9 | 107.8 (106.2-120.5) | 336.4 (332.6-364.9) | 845.1 (791-877.9) | 74 (72-76) | 76 (74-78) | 0 (0-0) | 390 (388-400) |

### cam1-chromium-cv

`node bench/table/columns.mjs --engine chromium --workload cv --rounds 8 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-cv --configs s,pb`: 16 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.3 to 10.7 (median 6.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 8 | 160 | 8 | 16.8 | 20.5 | 21.2 | 480 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 11.6 (11.5-11.9) | 22 (20.7-22.8) | 93.7 (90.1-99.2) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 263 (263-263) |
| pb | 8 | 160 | 8.6 | 19.9 | 21.1 | 21.1 | 480 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 11.9 (11.6-12) | 22.2 (21.1-22.7) | 98.8 (95.4-108) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 492 (469-493) |

### cam1-chromium-co

`node bench/table/columns.mjs --engine chromium --workload co --rounds 8 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-co --configs s,pb`: 16 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 6.8 to 16.1 (median 10.7); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 8 | 160 | 7.1 | 17 | 21.2 | 21.8 | 480 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 15.2 (15.1-15.5) | 5.4 (5.4-5.6) | 91.2 (89.5-99.3) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 238 (237-238) |
| pb | 8 | 160 | 5.8 | 20.5 | 21 | 21.1 | 480 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 0.9 | 15 (14.7-15.4) | 5.5 (5.4-5.8) | 94.1 (93-100.6) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 472 (451-474) |

### cam1-chromium-ch

`node bench/table/columns.mjs --engine chromium --workload ch --rounds 8 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-chromium-ch --configs s,pb`: 16 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 6.1 to 7.2 (median 6.6); 0 trials repeated.

| config | trials | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 8 | 2400 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.1 | 0.1 | 0 (0-0) | 0.4 (0.4-0.4) | 27.7 (27.4-27.8) | 0 (0-0) | 1 (1-1) | 0 (0-0) | 133 (131-133) |
| pb | 8 | 2399 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.1 | 0.3 | 0 (0-0) | 0.4 (0.4-0.5) | 27.7 (26.5-28.8) | 0 (0-0) | 1 (1-1) | 0 (0-0) | 56 (55-58) |

### cam1-chromium-cr0-count

`node bench/table/columns.mjs --engine chromium --workload cr0 --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-chromium-cr0-count --count --configs r,pa,pb,pc,pd,pe`: 18 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 9.6 to 13.9 (median 12.4); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| r | 3 | 213 (211-221) | 211 (209-219) | 2 (2-2) | - | 0 (0-0) | 0 (0-0) |
| pa | 3 | 121 (120-121) | 120 (119-120) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pb | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pc | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pd | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pe | 3 | 121 (89-121) | 120 (88-120) | 1 (1-1) | - | 3388 (2492-3388) | 54208 (39872-54208) |

### cam1-chromium-cr0-identity-count

`node bench/table/columns.mjs --engine chromium --workload cr0 --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-chromium-cr0-identity-count --count --column identity --configs r,pa,pb,pc,pd`: 15 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 9.1 to 10.5 (median 9.4); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| r | 3 | 221 (217-235) | 219 (215-233) | 2 (2-2) | - | 0 (0-0) | 0 (0-0) |
| pa | 3 | 121 (121-121) | 120 (120-120) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pb | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pc | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pd | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |

### cam1-chromium-cv-count

`node bench/table/columns.mjs --engine chromium --workload cv --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-chromium-cv-count --count --configs s,pb`: 6 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 9.7 to 23.4 (median 20.1); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |
| pb | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |

### cam1-chromium-co-count

`node bench/table/columns.mjs --engine chromium --workload co --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-chromium-co-count --count --configs s,pb`: 6 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 9.8 to 17.4 (median 12.4); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |
| pb | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |

### cam1-webkit-cr0

`node bench/table/columns.mjs --engine webkit --workload cr0 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-cr0 --configs r,pa,pa+sync,pb,pb+cv,pc,pd,pe`: 80 trials, {"webkit":"27.2"}, 1-minute load during the trials 4 to 17 (median 9.4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 10 | 1069 | 52.9 | 58.9 | 60.9 | 64.9 | 16.4 (16.2-17.5) | 17.4 (17.4-20.7) | 2.3 (2.1-4.5) | 1073 | 19 | 22.3 | 26 | 39.3 | 24.5 | 41.3 | 42.7 |
| pa | 10 | 1200 | 4.4 | 16.6 | 18.2 | 20.3 | 18.2 (17.5-19.6) | 20.3 (19.7-31.9) | 15.2 (6.1-16.8) | 1234 | 16.7 | 18.2 | 20.4 | 28.3 | 1.2 | 3.1 | 3.2 |
| pa+sync | 10 | 1200 | 7.4 | 22.5 | 23.2 | 28.2 | 4 (4-5.7) | 17.4 (6.7-20.2) | 7.3 (6.2-11.4) | 1233 | 16.7 | 17.9 | 18.6 | 22.5 | 0.3 | 6.6 | 6.9 |
| pb | 10 | 1200 | 7.4 | 19.3 | 21 | 23.3 | 4.3 (2-14) | 14.8 (5.2-17.5) | 10.9 (4.4-14.2) | 1232 | 16.7 | 18 | 19.1 | 28.1 | 0.4 | 3.7 | 4 |
| pb+cv | 10 | 1200 | 4.8 | 17.4 | 20.1 | 22.7 | 2 (0.9-2.4) | 3.7 (3.6-14.8) | 5.4 (4.8-12.5) | 1231 | 16.7 | 18.4 | 19.5 | 30.4 | 0.6 | 3.6 | 4.9 |
| pc | 10 | 1200 | 7.6 | 21.3 | 22.4 | 23.9 | 4.7 (3.2-14.1) | 12.5 (3.5-18.1) | 9.7 (6.6-10.5) | 1231 | 16.7 | 18.1 | 18.8 | 21.6 | 0.3 | 6.3 | 6.6 |
| pd | 10 | 1200 | 3.9 | 17 | 17.8 | 21.2 | - | - | 3.7 (2.3-14.2) | 1231 | 16.7 | 18.2 | 18.6 | 21.1 | 0.3 | 1.6 | 1.8 |
| pe | 10 | 1200 | 4.3 | 14.4 | 16.3 | 90.2 | 18.1 (17.6-18.2) | 20.2 (19.9-31.6) | 8.6 (8.3-15.2) | 1230 | 16.7 | 18.1 | 19.3 | 86.1 | 0.7 | 3.3 | 3.9 |

### cam1-webkit-cr1

`node bench/table/columns.mjs --engine webkit --workload cr1 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-cr1 --configs r,pa,pa+sync,pb,pc,pd,pe`: 70 trials, {"webkit":"27.2"}, 1-minute load during the trials 3.4 to 7 (median 4.4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 10 | 1091 | 52.6 | 57.1 | 58.9 | 62.1 | 16.3 (16.3-16.4) | 18.2 (18.1-21.4) | 2.3 (2.3-3.4) | 1081 | 18.8 | 22.9 | 26.4 | 37 | 19.9 | 40.6 | 42.1 |
| pa | 10 | 1200 | 4.3 | 14.3 | 16.5 | 19.9 | 18.1 (17.3-19) | 20.4 (19.8-31.4) | 5.9 (5.8-6.2) | 1229 | 16.7 | 17.6 | 18.1 | 20.8 | 0.1 | 3 | 3.2 |
| pa+sync | 10 | 1200 | 7.6 | 17.1 | 22.4 | 25 | 4.5 (3.6-7.2) | 6.5 (5.4-9.5) | 7 (6.2-10.2) | 1232 | 16.7 | 18.6 | 20.1 | 28.9 | 1.1 | 6.4 | 7.1 |
| pb | 10 | 1200 | 6 | 17.8 | 20.1 | 22.8 | 3 (1.9-4.6) | 4.3 (3.4-15.5) | 5 (4.9-12.8) | 1231 | 16.7 | 17.7 | 18.2 | 20.4 | 0.1 | 3.6 | 4.1 |
| pc | 10 | 1200 | 6.3 | 20.5 | 22 | 23.5 | 3.3 (3.3-14) | 4.1 (3.7-14.8) | 3.6 (3.3-12.4) | 1229 | 16.7 | 17.7 | 18.9 | 23.2 | 0.3 | 5.9 | 6.3 |
| pd | 10 | 1200 | 2.4 | 17.4 | 18.3 | 19.5 | - | - | 3.8 (3.2-16) | 1233 | 16.7 | 18.2 | 18.9 | 24.1 | 0.2 | 1.1 | 1.4 |
| pe | 10 | 1200 | 4.5 | 8 | 15.4 | 18.8 | 18.2 (17.5-19.2) | 20.5 (19.4-22.6) | 8.4 (8.1-8.5) | 1231 | 16.7 | 18.9 | 20.3 | 23 | 1.4 | 3.2 | 4.1 |

### cam1-webkit-cr0-identity

`node bench/table/columns.mjs --engine webkit --workload cr0 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-cr0-identity --column identity --configs r,pa,pb,pc,pd`: 50 trials, {"webkit":"27.2"}, 1-minute load during the trials 3.6 to 5.6 (median 4.6); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 10 | 1193 | 27.8 | 40.2 | 55.3 | 60.3 | 16.9 (16.7-17.2) | 28.8 (28.5-29) | 19.4 (19.2-19.5) | 912 | 19.4 | 31.6 | 36.8 | 47.2 | 39.1 | 38.4 | 39.5 |
| pa | 10 | 1200 | 4.5 | 14.2 | 16.6 | 20 | 17.8 (17.5-18.9) | 20.1 (19.5-31.3) | 6.7 (6.5-16.2) | 1230 | 16.7 | 17.7 | 18.4 | 22.3 | 0.2 | 3.2 | 3.5 |
| pb | 10 | 1200 | 6 | 8.4 | 20.5 | 22.9 | 2 (1.5-3.9) | 4.1 (3.5-5.2) | 5.2 (4.6-5.9) | 1229 | 16.7 | 17.9 | 18.9 | 20.4 | 0.1 | 3.7 | 4 |
| pc | 10 | 1200 | 18.7 | 21.4 | 23 | 23.9 | 4.3 (3.2-13.8) | 14.6 (3.7-16.9) | 11.7 (3.6-14.3) | 1231 | 16.7 | 18.3 | 18.9 | 20.4 | 0.4 | 6.1 | 6.5 |
| pd | 10 | 1200 | 1.6 | 17.4 | 18.4 | 19.3 | - | - | 14.9 (2.1-16.5) | 1234 | 16.7 | 18 | 18.4 | 18.8 | 0 | 1.4 | 1.6 |

### cam1-webkit-cr0-net150

`node bench/table/columns.mjs --engine webkit --workload cr0 --rounds 10 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-cr0-net150 --net-px 150 --configs pa,pb,pc,pd`: 40 trials, {"webkit":"27.2"}, 1-minute load during the trials 4.1 to 7.4 (median 5.4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| pa | 10 | 1200 | 4.6 | 17.3 | 18.9 | 24.4 | 18.4 (17.8-20) | 23 (21-31.9) | 6.6 (5.6-14) | 1231 | 16.7 | 18.2 | 19.1 | 44.5 | 0.5 | 3.2 | 3.5 |
| pb | 10 | 1200 | 5.7 | 17.6 | 20.3 | 24.3 | 2.6 (2.1-3.6) | 4.4 (3.9-5.7) | 6.4 (6-12.8) | 1230 | 16.7 | 18.1 | 18.6 | 30.9 | 0.3 | 3.7 | 3.9 |
| pc | 10 | 1200 | 6.4 | 21.9 | 22.8 | 23.6 | 3.6 (3.4-14.1) | 4.5 (4-19.3) | 3.9 (3.1-11.6) | 1229 | 16.7 | 18.8 | 20.4 | 21.3 | 1.4 | 6 | 6.4 |
| pd | 10 | 1200 | 2.7 | 17.5 | 18.4 | 20.7 | - | - | 6.9 (6.8-9.9) | 1228 | 16.7 | 18.2 | 18.8 | 24.6 | 0.6 | 1.3 | 1.8 |

### cam1-webkit-cv

`node bench/table/columns.mjs --engine webkit --workload cv --rounds 8 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-cv --configs s,pb`: 16 trials, {"webkit":"27.2"}, 1-minute load during the trials 3 to 4.9 (median 3.8); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 8 | 160 | 14.5 | 16.8 | 17.8 | 17.8 | 480 | 16.7 | 18.3 | 19.2 | 19.9 | 0 | 3.1 | 3.3 |
| pb | 8 | 160 | 15.5 | 17.6 | 18.6 | 19.4 | 480 | 16.7 | 18.1 | 19.3 | 20.1 | 0.2 | 3.1 | 3.2 |

### cam1-webkit-co

`node bench/table/columns.mjs --engine webkit --workload co --rounds 8 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-co --configs s,pb`: 16 trials, {"webkit":"27.2"}, 1-minute load during the trials 3 to 7.2 (median 4.8); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 8 | 160 | 14 | 16.9 | 18.7 | 19.3 | 480 | 16.6 | 18.3 | 19 | 19.6 | 0 | 3.3 | 4 |
| pb | 8 | 160 | 14.1 | 17.5 | 18.9 | 19.3 | 480 | 16.7 | 18.3 | 19.2 | 20.3 | 0.2 | 3.3 | 3.6 |

### cam1-webkit-ch

`node bench/table/columns.mjs --engine webkit --workload ch --rounds 8 --max-load 30 --no-build --dist bench/table/.dist-columns-normal --tag cam1-webkit-ch --configs s,pb`: 16 trials, {"webkit":"27.2"}, 1-minute load during the trials 4.2 to 6.3 (median 4.9); 0 trials repeated.

| config | trials | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|
| s | 8 | 2400 | 16.7 | 18.1 | 18.5 | 30.3 | 0.1 | 0.5 | 0.7 |
| pb | 8 | 2399 | 16.7 | 18.2 | 18.7 | 25.2 | 0.3 | 0.6 | 0.7 |

### cam1-webkit-cr0-count

`node bench/table/columns.mjs --engine webkit --workload cr0 --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-webkit-cr0-count --count --configs r,pa,pb,pc,pd,pe`: 18 trials, {"webkit":"27.2"}, 1-minute load during the trials 4.9 to 7.4 (median 5.4); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| r | 3 | 207 (193-207) | 205 (191-205) | 2 (2-2) | - | 0 (0-0) | 0 (0-0) |
| pa | 3 | 120 (105-120) | 119 (104-119) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pb | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pc | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pd | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pe | 3 | 91 (91-109) | 90 (90-108) | 1 (1-1) | - | 2548 (2548-3052) | 40768 (40768-48832) |

### cam1-webkit-cr0-identity-count

`node bench/table/columns.mjs --engine webkit --workload cr0 --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-webkit-cr0-identity-count --count --column identity --configs r,pa,pb,pc,pd`: 15 trials, {"webkit":"27.2"}, 1-minute load during the trials 5.1 to 6.7 (median 5.6); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| r | 3 | 173 (167-177) | 171 (165-175) | 2 (2-2) | - | 0 (0-0) | 0 (0-0) |
| pa | 3 | 120 (97-120) | 119 (96-119) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pb | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pc | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |
| pd | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 0 (0-0) | 0 (0-0) |

### cam1-webkit-cv-count

`node bench/table/columns.mjs --engine webkit --workload cv --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-webkit-cv-count --count --configs s,pb`: 6 trials, {"webkit":"27.2"}, 1-minute load during the trials 3.8 to 5.5 (median 4.8); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |
| pb | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |

### cam1-webkit-co-count

`node bench/table/columns.mjs --engine webkit --workload co --rounds 3 --max-load 30 --no-build --dist bench/table/.dist-columns-profiling --tag cam1-webkit-co-count --count --configs s,pb`: 6 trials, {"webkit":"27.2"}, 1-minute load during the trials 3.5 to 4.3 (median 3.7); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |
| pb | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |
