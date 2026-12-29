---
kind: fixed
area: problems
title: Repaired failures leave Problems
since: 0.37.0
---

Failed operations stayed in the list after a later operation on the same resource succeeded, if you had reconnected in between.
