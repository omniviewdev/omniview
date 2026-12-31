---
kind: fixed
area: topology
title: Connections that start together no longer invent deletions
since: 0.37.0
---

When two or more connections to the same cluster connected at the same time, the history could record resources that still existed as deleted and then made again. That is fixed, with one case left: an object created while a second connection is still listing can be told as deleted and at once as new. History that was already recorded this way is not changed.
