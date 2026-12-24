---
'@omniviewdev/runtime': minor
---

`HostSourceStatus` gains an optional `degraded` flag. A window has a budget of 4 MiB a second for the events of its views, with a burst of 16 MiB. When a flood uses the burst up, the host tells that window's events in larger batches further apart (every 250 ms, then every second), and the status of each view the window holds says `degraded: true` until the window has been quiet. Nothing is dropped: the events are told late, in order.

The flag is on the status of a view the window itself holds and on no other, so one window never learns that another is over its budget. Nothing in the runtime reads it yet, and nothing exported changes beyond the optional field.
