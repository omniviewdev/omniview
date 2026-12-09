# Status: K-sensitive-in-table (a SensitiveValue in a DataTable row is the row height)

- Ask (lead; review of plugin #370, P2): `SensitiveValue` in a `DataTable` cell broke the table's fixed 24 px row height: the covered part is 24 px and the cell's 4 px block padding made the row 32 px, and a shown value of several lines wrapped to about 120 px, so the virtualized rows drifted from where the table places them.
- Worktree: `~/Repos/omniviewdev/worktrees/kit-sensitive-table`. Branch: `fix/kit-sensitive-in-table`, from `origin/main` `2a5a894e3`.

## Change

1. `DataTable.module.css`: the padding exception `.cell:has(> button)` is `.cell:has(> button, > [data-ov-part='sensitive-value'])`, so a cell that holds the part gives back its block padding as one that holds a command does.
2. `DataTable.module.css`: in a cell, a shown value is one line (`white-space: nowrap`, an ellipsis, no seven-line bound, no vertical scroll). Copy has the whole value; a tip never does (the part is `data-ov-sensitive`). No new prop: the part is unchanged.
3. `DataTable.module.css`: a flexible cell that holds the part does not clip (`overflow: visible`): in a row as tall as the button, the cell's clip cut the 2 px focus ring (2 px off the button) of Hide, Reveal and Copy to two vertical bars (WebKit, plugin #370). The part is at most as wide as its cell and cuts its own value, so nothing passes the cell's edge.
4. Example `SensitiveValue/InTable` (thirty rows, covered and shown, one-line and several-line values) and the geometry check `sensitiveInTable` (rows, and the focus ring of Hide and Copy reached by keyboard: its box lies inside every clipping ancestor) in `packages/kit/probes/kit-probe.mjs` (section `ONLY=container`, and the full run).

## Log

- 2026-12-09: red commit (probe + example): on Chromium 1280x800 a covered row is 32 px, a shown one 128 px, and the table 1177 px tall for 745 px of rows. Fix: probe green in WebKit and Chromium at 1440x900 and 1280x800.
- 2026-12-09: lead asked for the focus ring: red probe assertion (ring cut at top and bottom by the cell, both engines), then the cell rule; green in both engines at both viewports.

## Verification

Run at the head of the branch, macOS arm64, load average about 5 to 7 (rule 27); results in the PR description.

## Dev tools

- `packages/kit/probes/kit-probe.mjs`, `ONLY=container` (VIEWPORTS=1440x900,1280x800): the new section `sensitiveInTable`.

## Not verified

- The plugin's own table (plugin #370) against the new kit: the plugin keeps its own margin fix until it takes this kit release.
