# Graph page

The Graph page shows how the resources of a connection, and the relationships between them, changed over time: a resource and its neighbourhood on a canvas, a time axis under it, and the details of what is selected. It reads the host's graph history (`GraphHistoryClient`, `backend/pkg/graphhistory`); it does not record anything.

It is a host page (`plugins/host/hostPages.ts`): `PluginHost` registers `graphPage` (`index.ts`), the palette's command "Graph" opens a new tab each time, and a tab is named for the resource it shows (`titleOf`).

## Layout of the area

| Path | What it is |
| --- | --- |
| `route.ts` | The route's parameters, read and written. |
| `offer.ts` | Whether this build has a graph history at all (temporary, see below). |
| `kinds.ts` | The names of a connection's kinds, from its plugin's catalog. |
| `authority.ts` | Reading with the authority that is current: a saved tab or a link carries the authority of the session it was made in (see below). |
| `words.ts` | Every string of the page. |
| `core/` | Framework-free: the model (`model.ts`), what it reads and in what order (`lane.ts`), and the pure mapping from what the host answered to what is drawn (`scene.ts`, `inspector.ts`, `history.ts`, `present.ts`, `time.ts`, `problem.ts`). The instants, the data a time axis is given (range, bars, observed stretches) and the keys a resource has in the history are not the page's: they are the kit's (`parseInstant`, `presetRange`, `observedBandsOf`, … in `@omniviewdev/kit`) and the runtime's (`scopeKeyOf`, `unobservedSet`, … in `@omniviewdev/runtime/ui/v1`), which a plugin's own history views use as well. |
| `view/` | React that only draws: the page, the three panes, the states of the history. |
| `testing.ts` | Fakes of the host for the tests: every call waits for the test to answer it. |

## The route

`{ plugin: 'host', contribution: 'graph', params }` with text parameters, so a link can carry them and the tab can be restored:

| Parameter | Meaning |
| --- | --- |
| `plugin`, `connection` | The connection the page is about (as the plugin names them). |
| `resource` | The resource at the centre: the host's canonical address key (`HostRecord.addressKey`). |
| `at` | The instant the graph is shown as of, in decimal microseconds since the epoch. Absent: now, and the graph follows live. |
| `depth` | Steps around the centre, 1 to 5. Absent: the person's setting (`graphHistory.neighbourhoodDepth`, through `Info`). |
| `view` | The view of the page: `history`. Absent: Explore, which the route does not write. |
| `compare` | The later end of a comparison, an instant in decimal microseconds or `live`; `at` is then the earlier end. Absent: no comparison. It is ignored without `at`; ends given the wrong way round are swapped. |

A parameter that cannot be read is left out, and the page says so in a notice. The model is the source of truth for the request and mirrors its changes into the route (the entry is replaced for a change of time or steps, a new entry is made for another resource, connection or view); a route that changes some other way (Back, Forward, a link) is adopted by `setRoute`. What the person chose that is not the request (filters, whether the graph is drawn or listed, zone, range, the selection, whether the axis shows) is kept in the tab's own memory, for as long as the window lives; there is no preference store across restarts yet.

## Availability

The page is always registered and is offered only in a build that has a graph history: `HostPageDefinition.unavailable` is answered by `graphHistoryOffer`, which asks `Info` for the history as a whole once as the window starts (`PluginHostScreen` waits for it, bounded). A build without an implementation says `notInBuild`; then the palette leaves the page out, a route that names it is refused, and a saved tab (or a history entry) of it is dropped on restore. Any other answer, a failure and a host that does not answer in time leave the page offered, because the page has states for them. With an implementation but nothing recorded, the page opens and says so, with the way to Settings.

## What it reads

- `Info` for the connection: recording on or off, whether the connection is connected and has an environment, what is recorded kind by kind (and what is kept of the labels and facts of each: `details`), which relationships are not recorded, the history's start and the depth setting. Asked again when the connection connects or recording is turned on, and every few seconds while the history is starting or while none of the kinds can be recorded (every kind the host planned is one it will not record, so no environment is ever named: the page lists each kind with the reason instead of waiting).
- `Neighbourhood` around the centre, up and down as far as the depth, as of the instant, at most 250 resources.
- `Coverage` for the kinds and scopes in view, and `Changes` for the range, for the time axis.
- `Find` for the finder: the resources of the chosen kind whose names begin with what is typed, as of the instant, 50 to a page, with the resources that were removed when the switch "Include removed resources" is on.
- `History` (limit 1) for the selected resource, at the instant, and its newest version when it is gone; and for the resource the graph is centred on when the graph says it no longer exists, its newest version, which says when it was removed (the banner over the graph says so). A label the history holds by key alone (`withheldLabels`) is drawn as its key, under a sentence that says its value is not kept, and never as no label; a kind the plugin declares sensitive is drawn as identity and relationships only, and one whose details are undeclared says they are as of the last recorded change.
- The History view reads, for the resource it is about and only while it is shown, the versions (`History`, 50 to a page, the next page added to the list by its cursor) and the gaps of its kind (`Coverage` for that population, from the start of the history to now). It reads nothing of the graph. A version carries no relationships, so the page says that and points to the graph at that time; the neighbourhood is not read to fill them in.
- The plugin's catalog (`ResourceClient.Catalog`) for the names of kinds.

Every read is cancellable; each part of the page has a lane with one read in flight, a newer read ends the one before it, and an answer that arrives for a read that was ended is dropped. A failed read is a state with a way to ask again and is never drawn as an empty graph; a read is not asked again by itself after it failed.

## Saved routes and the authority

A resource is named in the route by an address, and the address carries the authority that was current when the link or the tab was made. The host issues a new authority each time it starts, and refuses a read whose address carries another (409 `RESET_REQUIRED`), so a saved tab would be refused after every restart. The reads that name a resource therefore go through `withCurrentAuthority` (`authority.ts`): it asks the connection's plugin for the authority that is current for the kind (`ResolveTarget`, as `useResolvedResourceTarget` does), keeps it for every read of that kind, and resolves once more, and reads once more, when the host answers `RESET_REQUIRED` to the resolution or to the read. Any other answer, and a second `RESET_REQUIRED`, are the read's own. The route keeps the address it was made with.

## The time axis

- The range is the preset (24 h, 7 d by default, or everything since the history started) or, when the history is younger than the preset, the history's own age: from a lead-in before its start (a twentieth of its age, between a minute and a day) to now, never shorter than five minutes. A preset that would show what a shorter one shows is not offered, and "All" says the age of the history while it is under a week.
- The width of a bar is the shortest of 1 minute, 5 minutes, 15 minutes, an hour, 4 hours, 12 hours, a day and a week that keeps the range to about 200 bars.
- Bands come from `Coverage`: observed, partly observed (naming the kinds), not observed, and the time before the history starts. When there are too many gaps to name, no bands are drawn and the page says so; unknown time is never drawn as observed.
- Bars come from `Changes`, up to four pages of a thousand; when the range holds more, the page says the bars cover the earlier part and offers no step-by-change.
- A change or a version the host noticed only after a gap in what it observed carries the start of that gap (`atGap`, `fromGap`, `toGap`): it happened some time between that instant and the one the host noticed it. The bars draw such a change apart from the dated ones (the axis as a list says "found after a gap, time unknown"), and the details say "some time between X and Y" in place of one moment. A read that names the bound on its work (`scan`) may leave the mark out of a change that was found after a gap, and the page says so, above the axis and in the details.
- A time inside a gap shows the last known state and says so; a time before the history starts says that history starts later. Both are read from the bands, so they hold after a tab is restored.

## Following live

The host has no event for a recorded change yet, so a graph that shows now is read again on a timer, no more often than every 30 seconds (`FOLLOW_MS`): recorded changes reach a read in batches, so asking faster would mostly read what it just read. The last graph stays drawn while the next is read; a read that fails says so and keeps the graph. When the host has such an event the timer is replaced by it. A page that is hidden holds no timer and no read.

## The finder

The finder asks the history (`Find`) for the resources of one kind whose names begin with what is typed (byte for byte: no wildcard, and capitals count), as of the instant the page shows or now. A page is 50 matches; the next is asked for with the cursor the history gave and is added to the list, up to 500, after which the person narrows the name. When the instant is a past one, a match that no longer exists says so ("removed since"). What the history says of how far to trust the list (part of the kind not observed, a time before the history starts) is said under the matches. The history gives no list of the scopes of a kind that the page could offer as a choice, so the finder looks in every scope the person may read, and each match shows its place.

**Removed resources.** The switch "Include removed resources" asks the history for the resources that were removed before the instant as well (`includeRemoved`): each is listed with when its last state ended ("some time between" two moments when the history noticed the removal only after a gap), and opens the graph at the last instant it existed, with a banner over the graph that says it was removed and when. The history says that such a search has to consider every resource of the scope it looks in, so a whole kind is the widest search it is asked and may meet its bound on the work often, and a name narrows it: the switch is therefore on by default while a name is typed (at least one character) and off for the whole kind, until the person turns it on or off, which the tab keeps. A resource removed before the history started is not found, and the page says so when the history says it reaches before its start.

**A page that was cut.** A page may hold few matches, or none, and still have a next, when the bound on the history's work ended it (`scan`): an empty page is not the end of the list, and the page never says that nothing matches then. The finder reads the next page by itself while the pages hold fewer matches than a page does, up to 8 pages (`FIND_ROUND_PAGES`) for one search, and says "Still looking" with how many pages it has read; then it stops, says how many pages it read, and offers "Keep looking", which reads on for another 8. A page that was full, or that the bound did not end, waits for "Show more".

## Temporary

`offer.ts`, the `notInBuild` reads (`core/model.ts`, `view/States.tsx`, `words.ts`) and `graphHistoryOffer` carry the comment `graph-history: remove at publication`: when the history is part of every build they are deleted and the page is always offered.

## The views

The page body is one model (`core/model.ts`) read by panes. A strip of views (`view/ViewTabs.tsx`, the kit's `Tabs`) chooses what the centre shows, and the choice is the route's `view`, so a link opens on a view and Back returns to the one before. The lanes, the time axis and the states are shared and are not copied; a view reads only what it draws, so the History view stops the graph's reads and Explore stops the list's.

- **Explore** (`view/Centre.tsx`): the canvas, the time axis and the inspector of what is selected.
- **Compare two times** (`core/compare.ts`, `view/Compare.tsx`), a mode of Explore that a switch in its toolbar turns on (it starts at the start of the history at the earliest, and ends where the graph was shown): the graph around the centre read at both times and drawn as one, the resources and relationships added, removed and changed between them marked in the kit's canvas, and the changes between the two times listed in the kit's `ChangeList` in the left pane in place of the finder. The kit's `TimeRange` chooses the two ends; a changed resource says how it stands at both in the kit's `DiffView` (the versions it had at each time). What it says is only what the reads let it say: a resource is there at a time when the read of that time holds it (the state a read gives a resource says how it stands now, not then); one that is not in the read at one time because what it is was not observed then is drawn with no mark and counted as unknown, never as added or removed; a time before the history starts marks nothing; a change found after a gap says between which moments it happened; the list is the first pages of the `Changes` read (it has a documented limit, said on the page with the way out) and says when it was cut; and it says that nothing changed only when every population was observed throughout the window and nothing was cut.
- **History** (`core/history.ts`, `view/HistoryCentre.tsx`, `view/VersionPane.tsx`): the versions of the resource at the centre, or of the one selected on the graph when History is chosen, in the kit's `HistoryList`, newest first. A version found after a gap has no time and says between which moments it began (and the end of a comparison that is such a version draws no time, and says why); a removal, a return and a recreation are rows of their own; the stretches in which the kind was not observed are gaps in line (one that ended before the resource was first seen, or began after it was removed, says nothing of it and is left out), and a gap that could not be read is a banner (unknown, not absent) and never an absence of gaps. Choosing a version says it in full beside the list: when it began and ended and why, a `DiffView` of what changed from the version before it (labels the history holds by key alone are compared as "Recorded by name only"; the first version has nothing to compare with; a version whose older neighbour has not been read says so and offers to read more; a kind that records only identity and relationships says that once), and what was recorded in it. "Show the graph at this time" moves to Explore at that instant (for a removal, the last instant before it).
