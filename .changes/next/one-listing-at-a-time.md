---
kind: fixed
area: topology
title: Two connections to one cluster no longer invent deletions
since: 0.37.0
---

With several connections to the same cluster, the history could record resources that still existed as deleted and then made again: when the connections connected at the same time, or when a resource was created while one of them was still connecting. A resource deleted or changed in that time could also show as it was before. History that was already recorded this way is not changed.
