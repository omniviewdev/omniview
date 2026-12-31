---
kind: fixed
area: connections
since: 0.37.0
title: A connection that works is no longer shown as disconnected
---

If a connection had left its plugin's list, came back and was connected at once, Omniview could show it as disconnected although it worked. It also no longer noticed when the server of that connection stopped answering.
