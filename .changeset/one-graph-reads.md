---
'@omniviewdev/runtime': minor
---

`@omniviewdev/runtime/api` (the host's entry) exports `createGraphReads()` and the type `GraphReads`: the reads of the graph history that a window makes (`info`, `neighbourhood`, `changes`, `coverage`, `history`, `actionRuns`, `find`, `statement` and `catalog`), each the call of `GraphQueryClient` that carries its name and answering the client's own promise that can be cancelled, with the authority that is current applied to every read that names a resource.

It takes no principal: the window is the caller, and the host attributes the call to the window. The host's Graph page and its history source make their reads with it, so that there is one copy of the wiring. `@omniviewdev/runtime/ui/v2` is unchanged.
