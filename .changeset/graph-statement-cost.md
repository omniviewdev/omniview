---
'@omniviewdev/runtime': minor
---

`GraphQueryClient.Statement` returns the admitted plan's `cost` (`rounds`, `operations`, `anchors`, `rows`) and the caller's `budget` (the same four limits and `unbounded`). A refusal with a diagnostic has zero cost. Use `explain: true` to see the plan and budget without running the statement, even when a run would be refused with `RESOURCE_LIMIT`.

The person's own window has `budget.unbounded: true`: only the history's ceilings apply. For agents and other windows each guest limit applies, including zero. Plugins, their views and automations cannot run statements (`FORBIDDEN`).

Both members are optional in the types, and always present in what the host sends.
