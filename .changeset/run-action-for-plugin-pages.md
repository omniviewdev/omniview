---
'@omniviewdev/runtime': minor
---

`@omniviewdev/runtime/ui/v2` exports `runAction({ pluginID, request, signal? })`, `ActionOutcome` and `RunActionOptions`. A plugin page asks the host to run one of its own plugin's catalog actions on a resource or a resource type, and gets what came of it as a value, not a rejection: `{ status: 'ok', value }`, `{ status: 'error', code, message }` (the host's class and public sentence of the failure, and nothing else), `{ status: 'cancelled' }`, or `{ status: 'denied' }` (the person declined or let the confirmation expire, or the host refused the request before it was sent). A page given another plugin's id gets `denied`. A contributor is given no copy of it.

The host runs the call as a window run started from a row menu. The person is asked in the native window for the confirmation a write or a destructive action needs, the run is recorded in the activity feed, and a window has a small number of such runs in flight at once. The page requests and never approves: nothing it passes skips a question, names an action of the host (`omniview/…`) or reaches another plugin. The page shares its window's JavaScript realm, so `runAction` is a call that the host narrows, not a security boundary.

`callAction` stays the quiet lane for reads, and now refuses an action that is not a read, before anything is asked: it rejects with `FORBIDDEN`. A page that called `callAction` to run a write or a destructive action moves to `runAction`. The plugin tests for the name, as for any addition to the entry. The surface snapshot `host/ui-runtime@2` moves to the next revision with the addition.
