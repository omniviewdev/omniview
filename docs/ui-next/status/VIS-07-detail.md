# VIS-07: one inspected time on the charts of a detail page

Worktree `../worktrees/vis-treemap`, branch `feat/detail-linked-inspection`. First screen of the linked time cursor (#1888). Every `chart` section of an Overview shares one time, with its readings above each plot. The page owns it: no plugin and no contract changes.

- 2026-12-24: `inspection` needs only the time and its callback; the kit reads each instant from the series, in the words of the table, and nothing sampled. `summary` and `stops` stay for a caller that words its own. The time sits beside the sections in a context, so a move draws the charts and no other section.
- 2026-12-24: The time goes when the pointer leaves a chart, and stays while a chart's cursor has the focus (a click, or the keys). After that it stays until a pointer leaves a chart. A chart with no sample at that exact time shows no reading: nothing is moved to the nearest one or filled in.
- 2026-12-24: Chromium and WebKit, 1440 and 700 px: one line at the same x on three charts, "no data" in a gap, nothing on the page moves. Native macOS app with the AWS plugin and a local emulator: three charts of a load balancer follow one time, driven through accessibility. Each chart is 20 px taller, for the line of the reading.
- 2026-12-24: Independent review: ship. Focus in a card's table no longer holds the time.
