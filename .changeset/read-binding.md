---
'@omniviewdev/runtime': minor
---

`useBinding` reads a `read` binding: the output of one read action, kept current by what the action follows.

`useBinding({ source: 'read', plugin, action, target, params })` answers `{ data, state, refresh }`. `data` is the action's output, as the tagged resource value that every action output is (`Value`), and nothing until the first run ends. The types `ReadBinding` and `ReadActionTarget` are exported from `@omniviewdev/runtime/ui/v2`, and `BindingData` gives a `read` binding's data as `Value | undefined`.

The host runs the action once for every reader of the binding, and again only when something the action follows changes (the action's `follows` and `minIntervalMs` of the SDK), or when a reader asks for a refresh, at most once in 5 s. Nothing runs on a timer. An answer equal to the one a reader holds is not delivered, and a failed run keeps the answer of the one before and says it failed in `state`. The host refuses an action that is not a finite read that asks no confirmation (`UNSUPPORTED`, naming `action`).
