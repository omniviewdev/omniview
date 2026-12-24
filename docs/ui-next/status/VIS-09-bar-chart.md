# VIS-09: amounts per bucket of time

Worktree `../worktrees/vis-treemap`, branch `feat/kit-bar-chart`. `BarChart` in the kit, for restarts, errors or deployments per span. It is `LineChart`'s own drawing with a bucket length, not a second time-series renderer: axes, thresholds, events, the time cursor, the key and the table are the same code. The buckets come made: nothing is binned or added up over time in the browser.

- 2026-12-24: One path for each series, whatever the number of buckets. Zero is a mark on the baseline, `null` a dashed band, no sample nothing. A stack with a reported gap in one part has the band too, since its height is not the whole. The cursor takes a whole bucket and its words are the span.
- 2026-12-24: Independent review. Fixed: false times under one or two daily bars, a wrong date and a week cut short after a clock change, and a tip that named the neighbour of a bucket the window cuts. A linked bar chart shows the bucket that holds the shared time.
- 2026-12-24: Bug hunt. Fixed: the day after one of 23 hours could not be inspected, and two series whose buckets start milliseconds apart hid one another.
- Not here: buckets of unequal length (months), and amounts below zero.
