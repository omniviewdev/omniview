---
kind: new
area: sdk
title: The log view asks your feed about a line
audience: plugin-author
---

`LogView` shows the details of a line and the lines over time. A session of `openSignalLogs` has both with nothing to do. A `LogFeed` of your own gives them with `readLine` and `countLines`, and the view has neither strip nor fields without them. `histogram={false}` leaves the strip out.
