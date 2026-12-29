---
kind: improved
area: sdk
title: Page hooks are told the connection
audience: plugin-author
---

A page's hooks now always get the connection Omniview resolved, even when the tab names none. They are no longer called with a connection that isn't listed, so remove any fallback that picks the first one.
