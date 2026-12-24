---
"@omniviewdev/runtime": minor
---

The curated runtime moves from `@omniviewdev/runtime/ui/v1` to `@omniviewdev/runtime/ui/v2` for the breaking action descriptor and schema changes. Change imports and rebuild plugins for the matching host. There is no alias for the old curated entry. The extension menu contract stays at `@omniviewdev/runtime/ui/extensions/v1`.

`@omniviewdev/runtime/ui/v2` exports `callAction({ pluginID, request, signal? })` for a finite instance or type action. Pass the current descriptor unchanged as `request.expectedDescriptor` when running a discovered action. The host action service returns the result to the caller. The helper does not cache the result, invalidate queries, raise notifications, or retry. The host leaves quiet reads out of Activity and records admitted changes. The host still enforces any required native confirmation.

The connection must be ready (the call never starts it) and its generation is fenced: no request is sent on a connection that changed after the call was made, and an answer that arrives after it changed is dropped. A rejection is an `Error` that holds the host's public problem and nothing else (`parseAppError` returns it): not the request, not the answer, not the text of a transport failure, no `cause`. An aborted `signal` rejects with its reason at once, cancels the host call in flight and delivers nothing that arrives afterwards.

Only a plugin's own page receives `callAction`. It can call only its own backend, and its access ends with the page's load. An extension contributor cannot call it directly. A contributor can offer `{ kind: 'action', id }` in a menu to let the host resolve and run the contributor's own plugin-scoped action.
