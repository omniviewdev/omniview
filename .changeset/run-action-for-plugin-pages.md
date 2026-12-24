---
'@omniviewdev/runtime': minor
---

`@omniviewdev/runtime/ui/v2` exports `runAction({ pluginID, request, signal? })`, `ActionOutcome` and `RunActionOptions`. A plugin page asks the host to run one of its own plugin's catalog actions on a resource or a resource type, and gets what came of it as a value, not a rejection: `{ status: 'ok', value }`, `{ status: 'error', code, message }` (the host's class and public sentence of the failure, and nothing else), `{ status: 'cancelled' }`, or `{ status: 'denied' }` (the person declined or let the confirmation expire, or the host refused permission before the request was sent). A page given another plugin's id gets `denied`. A contributor is given no copy of it.

The host runs the call as a window run started from a row menu. The person is asked in the native window when the action is destructive or declares a confirmation, and a write is recorded in the activity feed. A preview is a separate request that `runAction` does not make. A window has a small number of such runs in flight at once, the questions of all pages together hold a limited share of the confirmation line, and after the person declines the same call is answered as `denied` for a short time without asking again. The page requests and never approves: nothing it passes skips a question, names an action of the host (`omniview/…`) or reaches another plugin. The page shares its window's JavaScript realm, so `runAction` is a call that the host narrows, not a security boundary.

A plugin tests for the name, as for any addition to the entry. The surface snapshot `host/ui-runtime@2` moves to the next revision with the addition.
