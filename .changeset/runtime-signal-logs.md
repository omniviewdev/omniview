---
"@omniviewdev/runtime": minor
---

`@omniviewdev/runtime/ui/v2` exports `openSignalLogs(request, options?)` and `SignalLogRequest`: the log of one subject as a logs signal. It hands back the same `LogSession` as `openLogSession`, so a log view or a log target takes either. A line's time is the number `atUs`, its level is the severity the source gave, and `summary.unlisted` says how many sources the catalog leaves out. A session that ends does not open again by itself. `openLogSession` is unchanged. A host that predates the entry has no `openSignalLogs`: a plugin that needs it tests for the name.
