---
kind: fixed
area: topology
title: Resources are no longer recorded as deleted by mistake
since: 0.37.0
---

When two or more connections to the same cluster connected at the same time, the history could record resources that still existed as deleted and then made again. History that was already recorded this way is not changed.
