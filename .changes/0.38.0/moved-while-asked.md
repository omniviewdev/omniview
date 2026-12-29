---
kind: fixed
area: connections
title: Nothing is sent to a cluster that was swapped
since: 0.37.0
---

If a connection starts pointing to a different server while an action, terminal or port forward is starting, Omniview now stops and tells you. Before, it could still go through.
