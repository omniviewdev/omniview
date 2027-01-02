---
kind: removed
audience: plugin-author
area: sdk
breaking: true
title: openLogSession, log and log.v2 are gone
action: Serve the log as a signal and open it with openSignalLogs.
instead: openSignalLogs
---

Logs are read as signals: serve yours with `pkg/signals/logs` of the SDK, and open it with `openSignalLogs` from `@omniviewdev/runtime/ui/v2`. A plugin that imports `openLogSession` is refused until it is updated. One that only declares `log` or `log.v2` in `plugin.yaml` still runs, without that capability, and its page under **Plugins** says so. `docs/contract/MIGRATING.md` has the names before and after.
