# VIS-09: bars on a detail page, and limits for charts

Worktree `../worktrees/vis-treemap`, branch `feat/detail-buckets-section`. The section kind `buckets` draws the kit's `BarChart` (#1910) on an Overview, with the switch and the shared time of a `chart` section.

- 2026-12-24: A kind and not a member of `chart`: an older host leaves out a kind it does not know, but would draw a line through the amounts. Not `bar`, which is the stack bar.
- 2026-12-24: Limits, which the rows of the other sections had and charts did not: 24 series, the latest 10,000 points of each, 250,000 points in a view, past which a chart says that it is not drawn. A cut line chart draws what it has and says what it left out. A stack with too many parts is not drawn, since its bars would be shorter than the amounts.
- A `bucketMs` that is not above zero fails in its own card. Not here: events, a time zone and opting out of the shared time, for both kinds.
- 2026-12-24: The contract index refused the new kind: it lists the members of a union as one as well as by branch, so a member that only a new branch requires read as a new demand on every plugin. It now lets a member through when only branches that the union did not have require it; a branch it had is still refused.
- 2026-12-24: Independent review, four defects fixed: a series that cannot be read took the whole page down and not its card; a stack cut to its latest points could lose some of its parts and not others; a chart past the points of the view went without a word; the contract index let through a type that was one shape before.
- 2026-12-24: Real page, Chromium and WebKit, 1440 and 760 px: the bars share the time with a line chart, the card keeps its height as a table, and each limit says what it left out. Invented data; no plugin sends the kind yet.
