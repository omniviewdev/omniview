# Log engine: decisions

| # | Question | State | Answer |
|---|----------|-------|--------|
| 1 | Through what does a log leave the host? | Decided Jan 1, 2027 (owner) | The signals hub, for a window, an agent and the audit browser alike. Logs v1 and v2 go, with no adapter. |
| 2 | Who may an agent's log read be for? | Decided Jan 1, 2027 (Y0) | What it was: the telemetry group of the relay, for the one connection of the call. The read carries that as its rules, since the hub's own policy for agents is the graph's. A source that a person bound to the connection, a log store for one, is another plugin's connection and is not read for an agent. |
| 3 | Which log does an agent's tool read? | Decided Jan 1, 2027 (Y0) | The first logs signal that the plugin's catalog lists for the type. No id is known to the host. |
| 4 | How does an agent name one source of a log? | Decided Jan 1, 2027 (Y0) | `target` is the id of a source, or the value of one of its labels, as it was. It is offered where the signal says that it selects rows, and refused as unsupported otherwise: lines of other sources would mislead. |
| 5 | What does the answer of an agent's log read say? | Decided Jan 1, 2027 (Y0) | The lines as before, without `session_id`, as there is no session. `truncated` now says that the source has more than the lines given, so `source_may_be_truncated`, which was always true, went. |
| 6 | May the audit browser read logs through signals? | Decided Jan 1, 2027 (owner) | Yes, on the terms it had ([signals, row 77](../signals/decisions.md)). |
