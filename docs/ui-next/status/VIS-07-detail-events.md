# VIS-07: events on the charts of a detail page

Worktree `../worktrees/vis-treemap`, branch `feat/detail-events`. An Overview gives `events` (`DetailEvent`) beside `sections`, and each of its charts draws the ones in its time with the kit's annotations.

- 2026-12-25: On the Overview and not on a chart: an event is about the object, so every chart shows the same ones, and the one a person chooses is alone on all of them. An older host does not read the member and draws the charts without it.
- 2026-12-25: The page leaves out an event it cannot draw, since the kit refuses the whole set for one, and puts the time before its words. A chart draws the latest 12 in its window.
- 2026-12-25: Labels follow Grafana as far as they can: a line on every chart, few words. Grafana gives the words on hover alone; here the latest three stand under each plot and a button shows the others, so touch, keys and a screenshot have them too.
- Not here: a plugin that sends events (AWS releases and how a Pod's containers ended are next), and naming an event at the pointer.
