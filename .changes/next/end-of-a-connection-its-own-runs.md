---
kind: fixed
area: connections
audience: plugin-author
since: 0.37.0
title: Disconnecting stops what runs on that connection alone
---

A plugin can run an action on another plugin's connection. Where it had a connection of its own with the same ID, disconnecting that one also listed the other run, and ended it. A run that went on could end with an error although it was done, and a new one could be refused for a moment.
