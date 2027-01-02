---
kind: removed
audience: plugin-author
area: sdk
breaking: true
title: The log view shows lines as its feed gives them
action: Give lines in order, with their level and without escape sequences.
instead: openSignalLogs and createPushLogFeed
---

Omniview orders and colors a log that you open with `openSignalLogs`, and `createPushLogFeed` reads the colors and the level of each line you push. Only a feed of your own has to do both itself. `SignalLogRequest.opening`, `LogSession.continuation`, `LogLine.replay`, `droppedBySource`, `maxBufferedLines`, `maxBufferedChars` and `showAsWritten` are gone. `docs/contract/MIGRATING.md` has what to use instead.
