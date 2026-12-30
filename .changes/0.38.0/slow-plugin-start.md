---
kind: fixed
area: connections
title: A slow list of connections
since: 0.37.0
---

A plugin that was slow to list its connections, or never did, delayed the first window and the connections of all other plugins. The window now waits one second at most for each such list.
