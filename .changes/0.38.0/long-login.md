---
kind: known
area: connections
title: A login that takes over a minute
---

If a login takes longer than the connection timeout, usually 60 seconds, Omniview stops waiting and doesn't connect by itself. Finish the login, then select **Start over**. Some login tools ask you to log in again. To allow more time, raise **Connection timeout** in the Kubernetes settings, up to 300 seconds. It applies to all clusters.
