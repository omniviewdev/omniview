---
'@omniviewdev/runtime': minor
---

An activity record says with `run` that its producer told how the work stands: `revision`, the `phase` the work is in, how many parts `failed`, and whether a part is `blocked` or `unknown`. `activityClient.readRun(id)` answers the whole of it (`ActivityRun`): phases, groups, items and the last lines of the log. `revision` changes with every new run, so a page reads it again when it does. The log lines are for the window only: do not store, log or send them.
