# VIS-07: events on the charts of a detail page

Worktree `../worktrees/vis-treemap`, branch `feat/detail-events`. An Overview gives `events` (`DetailEvent`) beside `sections`, and each of its charts draws the ones in its time with the kit's annotations.

- 2026-12-25: On the Overview and not on a chart: an event is about the object, so every chart shows the same ones, and the one a person chooses is alone on all of them. An older host does not read the member and draws the charts without it.
- 2026-12-25: The page checks a plugin's data and leaves out an event it cannot draw, since the kit refuses the whole set for one. The rest is the kit's: the window, the latest 12 by when they ended, the time before the words, and which one is alone. A first draft had these in the page, and its window and words differed from the chart's: a clock change gave a span that ran backwards, two years read as one hour, and a chosen event could be cut.
- 2026-12-25: This changes the kit's `annotations`, which no screen used: a label no longer has its time, more than 32 are no longer refused, and a chart whose window does not hold the chosen event draws none.
- 2026-12-25: Labels follow Grafana as far as they can: a line on every chart, few words. Grafana gives the words on hover alone; here the latest three stand under each plot and a button shows the others, so touch, keys and a screenshot have them too.
- Not here: a plugin that sends events (AWS releases and how a Pod's containers ended are next), and naming an event at the pointer.
