---
"@omniviewdev/runtime": minor
---

Remove `openLogStream` and its types from `@omniviewdev/runtime/ui/v2`; read logs with `openLogSession`.

Breaking, for a plugin's new-UI bundle only: `openLogStream`, `LogStream`, `LogStreamRequest`, `LogStreamOptions`, `LogStreamSnapshot`, `LogStreamCause`, `LogStreamMarkers`, `LogSourceInfo` and `LogSourceState` are no longer exported, and the contributor's copy of the entry no longer has `openLogStream`. `openLogStream` read the lines of one source through the host's earlier log controller; `openLogSession` replaces it with the log contract v2 of the host, which reads a set of sources and hands back the same kind of store (`subscribe`, `getSnapshot`, `read`, `stats`, `pause`, `resume`, `close`), so it is a kit `LogFeed` and the contract's `LogFeedV1` as `openLogStream`'s stream was. Open a session with `{ plugin, connection, origins: [{ resourceKey, resourceId, resourceData, reference, route }] }` where the stream took `{ plugin, connection, resourceKey, resourceId, resourceData, reference, route }`; `target` becomes the request's `selection`, `tailLines` becomes `tailBudget` (the lines wanted for the whole view), `follow`, `sinceSeconds` and `previous` keep their names, `params` has no counterpart, and the second argument (`maxBufferedLines`, `maxBufferedChars`) is unchanged. `LogLine`, `LogBatch`, `LogLevel`, `LogLineOrigin`, `LogSourceReplay`, `LogStreamState` and `LogStreamStats` stay, with the shapes they had. A host that predates this release still has `openLogStream` in its entry.

The old shell and the hooks of `@omniviewdev/runtime` (`useLogStream` and the log controller calls) are unchanged.
