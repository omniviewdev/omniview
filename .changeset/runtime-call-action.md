---
"@omniviewdev/runtime": minor
---

The curated runtime moves from `@omniviewdev/runtime/ui/v1` to `@omniviewdev/runtime/ui/v2` for the breaking action descriptor and schema changes. Change imports and rebuild plugins for the matching host. No v1 alias is provided; `@omniviewdev/runtime/ui/extensions/v1` is unchanged.

`@omniviewdev/runtime/ui/v2` exports `callAction({ pluginID, request, signal? })` and the types its signature mentions (`CallActionOptions`, `ActionRequest`, `TypeActionTarget`, `ActionDescriptor`, `ActionScope`). It runs one action of a plugin's backend through the host's finite `Action` call and answers the value to its caller, once: nothing is kept in the query client (the main entry's `useExecuteAction` keeps the result in its mutation cache), nothing is invalidated, a failure raises no notification and no activity record is made. A value that must not outlive the press that asked for it, such as a stored secret shown on request or a credential typed into a form, is therefore held by the component that asked and by nothing else. Each call asks the host: none is shared with another, retried or remembered.

The connection must be ready (the call never starts it) and its generation is fenced: no request is sent on a connection that changed after the call was made, and an answer that arrives after it changed is dropped. A rejection is an `Error` that holds the host's public problem and nothing else (`parseAppError` returns it): not the request, not the answer, not the text of a transport failure, no `cause`. An aborted `signal` rejects with its reason at once, cancels the host call in flight and delivers nothing that arrives afterwards.

An extension contributor is given no copy of `callAction`. A plugin's own page is given one that runs only for its own plugin and stops when the page's load ends.
