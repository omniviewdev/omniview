# VIS: three older chart and section defects

`../worktrees/vis-treemap`, `fix/vis-chart-leftovers`. Found during the chart work of 2026-12-24 and left out of those PRs. No API change.

- 2026-12-25: The time axis used the UTC offset of its start for every tick, so dates after a clock change stood an hour off and read the day before. Steps longer than an hour are now counted on the wall clock.
- 2026-12-25: `Legend` lost the colours of its marks under forced colours while the plot kept them. The marks opt out, as the plot and its event marks do.
- 2026-12-25: Two sections of one id on a detail page left a card of old data after a refresh. Each gets a key of its own; `data-detail-section` keeps the plugin's id.
