---
kind: new
area: sdk
title: Pages can cancel a connection attempt
audience: plugin-author
---

`ConnectionsHostV1` has a new optional `cancel` method. Check that it exists before you call it, since 0.37.0 doesn't have it. `connect` and `open` now return `cancelled` when someone cancels the attempt.
