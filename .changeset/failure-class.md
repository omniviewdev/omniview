---
'@omniviewdev/runtime': minor
---

**BREAKING for code that builds a `DataState`.** The `error` of a `DataState` has a `class`: `denied`, `offline`, `retrying`, `busy`, `invalid` or `internal`. It says what the failure asks of the reader, where `code` says what happened. `AppError` has it too, for a failure of the resource service.

A view asks a busy host again by itself, for about 16 s, and keeps the rows it has meanwhile. That holds for the first open of a view, for an open after a reconnect and for a graph read that the host was too busy to answer. A page is no longer told to narrow its scope for a limit that has nothing to do with it.
