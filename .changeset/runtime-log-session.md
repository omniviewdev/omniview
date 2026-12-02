---
"@omniviewdev/runtime": minor
---

`@omniviewdev/runtime/ui/v1` exports `openLogSession(request, options?)` and the types its signature mentions (`LogSession`, `LogSessionOpenRequest`, `LogSessionSnapshot`, `LogSessionSource`, `LogSourceSelection` and the rest of the `LogSession*`, `LogSource*` and `LogFacet*` types). It reads log contract v2: the logs of a set of sources, such as the pods that a workload owns, with a limit on how many stream at once, a selection of which, and the state of each source. `openLogStream` and everything it uses are unchanged; they serve contract v1.

The session is a kit `LogFeed` as it is and the contract's `LogFeedV1`, so it can be handed to the log view directly. It reserves its id and subscribes to both topics before it makes the create call, resolves each line to the id of its source through a table that the host sends once and that is kept outside the line buffer, bounds that buffer as `openLogStream` does (100,000 lines, 32 Mi characters, the oldest dropped and counted) and adds the host's own drops to its own for each source (`droppedBySource` on a batch). Its snapshot lists the sources with their state, labels and replay, the counts of the session, the dimensions and options that the resource declares, and the failure class when every source failed; changes to those reach subscribers at most every 50 ms. `sources.list`, `sources.facetValues` and `sources.select` page the catalog and change the selection. An event or a value that the runtime does not know is ignored.

A host that predates the entry has no `openLogSession`: a plugin that needs it tests for the name. The copy of the entry that a contributor of an extension is given binds it to the contributor's own plugin and closes its sessions when the contributor's load ends.
