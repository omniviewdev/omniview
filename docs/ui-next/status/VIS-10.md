# VIS-10: trends with a readings table

Worktree `../worktrees/vis-treemap`, branch `feat/kit-line-table`. The trend plot is the kit's `LineChart`: series, fixed domains, gaps, events and the time cursor are there (#1131, #1587, #1888). This slice adds what was missing, the text alternative: `view="table"`, controlled as the view of a `GraphCanvas` is, drawn with `DataTable`. No second renderer and no aggregation.

- 2026-12-24: Table of every instant of the window; latency quantiles and daily cost as examples. Two independent reviews. Fixed: instants that read the same across a clock change, two years or parts of a second; the difference between a gap and no sample was for screen readers only; a figure was cut in a narrow column; the sort was lost with an empty answer or a look at the chart; the cost example drew a forecast that ignored its own history.
- 2026-12-24: Chart output is the same HTML as main for 6,000 random sets of props. 10 series of 1,440 instants in Chromium with a production React, script and layout, median, on a busy machine: switch to the table 5.9 ms, 41.6 ms at 6x CPU throttle; new data 4.1 ms and 28.0 ms (UTC). Measured before the last fixes. Not paint, not WebKit, not a budget.
- Left to `DataTable`: an identity column narrower than 160 px of text, a row header cell for screen readers, and keeping the row in view when a live window moves.
