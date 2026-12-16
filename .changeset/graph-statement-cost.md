---
'@omniviewdev/runtime': minor
---

The answer to `GraphQueryClient.Statement` says what the plan of the statement may cost and the budget of the caller to set it against. `GraphHistoryStatementResult.cost` (`GraphHistoryStatementCost`: `rounds`, `operations`, `anchors`, `rows`) is what the history says the plan costs at the most, before it reads anything: the same for an answer that explains the statement and one that runs it, zero for a statement that was refused. `GraphHistoryStatementResult.budget` (`GraphHistoryStatementBudget`, the same four numbers) is the most a statement may cost the caller. A request with `explain: true` is answered with the plan, its cost and the budget whatever the plan costs; a statement that is run is refused with `RESOURCE_LIMIT` when its plan costs more than the budget in any of the four numbers, before anything is read for it. The person's own window has a budget of four zeros: a zero number bounds nothing, and the history's own ceilings are the only ones. Every other caller that runs statements, an agent or a window that is not the person's own, has the guest budget. A plugin, the UI of a plugin and an automation run no statement (`FORBIDDEN`).

Both members are optional in the types, and always present in what the host sends.
