---
kind: changed
area: sdk
title: busy while a login waits
audience: plugin-author
action: Use `state`, which is `connecting`. MIGRATING.md says more.
---

While a connection attempt waits for a login, `busy` of `ConnectionV1` is no longer set.
