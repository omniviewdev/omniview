# Graph migration notes

What a graph phase renamed, moved or removed, and what a caller does now. Each change has one entry. Nothing is kept under its old name: no alias, no
deprecated wrapper, no second path.

## Redactor

### One redactor for logs and for agents (G1)

The rule of the plugin log redactor, to redact a text one line at a time, is `devdiag.RedactLines`. It was `redactLines` in `backend/pkg/plugin/pluginlog`, which
could not be called from anywhere else, and the package it sits in imports OpenTelemetry. The plugin log and the new agent output package now call the one function.

| Before                                                   | Now                                                                      |
| -------------------------------------------------------- | ------------------------------------------------------------------------ |
| `pluginlog.redactLines(p []byte) []byte` (unexported)    | `devdiag.RedactLines(text)`, for a `string` or a `[]byte`, of that kind  |
| `pluginlog.Stream.Write`, `pluginlog.RedactingWriter`    | call `devdiag.RedactLines`; their output is the same                     |
| none                                                     | `agentout.Redact(text string) string`, which calls `devdiag.RedactLines` |

A text of more than one line goes through `RedactLines`, never through `devdiag.Redact` as a whole: a pattern would reach across a newline and take the first word of
the next line for the value of a key at the end of this one. Text for an agent goes through `agentout.Redact` before it is sized with `agentout.Fit` and wrapped with
`agentout.Quote`, so that a cut never leaves part of a credential without the shape that identifies it. `RedactLines` returns its text itself, uncopied, when no line
changes.

## Caller rules

### `Origin` is `Kind` (G1)

`invocation.Origin` is `invocation.Kind`, and `Principal.Origin()` is `Principal.Kind()`. A kind is one of six: `host`, `window`, `plugin-ui`, `plugin`, `agent`
and `automation`. `Kind.Valid()` says whether a value is one of them. A zero `Principal` has no valid kind, and admission refuses it.

| Before                                          | Now                                          |
| ----------------------------------------------- | -------------------------------------------- |
| `invocation.Origin`                             | `invocation.Kind`                            |
| `Principal.Origin()`                            | `Principal.Kind()`                           |
| `invocation.Host` (`"host"`)                    | `invocation.KindHost` (`"host"`)             |
| `invocation.TrustedUI` (`"trusted-ui"`)         | `invocation.KindWindow` (`"window"`)         |
| `invocation.ExternalAgent` (`"external-agent"`) | `invocation.KindAgent` (`"agent"`)           |
| none                                            | `invocation.KindPluginUI` (`"plugin-ui"`)    |
| none                                            | `invocation.KindPlugin` (`"plugin"`)         |
| none                                            | `invocation.KindAutomation` (`"automation"`) |
| `newWindowScope` (unexported)                   | `invocation.ForWindow`                       |
| none                                            | `invocation.ForPluginUI(plugin, window)`     |
| none                                            | `invocation.ForPlugin(plugin)`               |
| none                                            | `invocation.ForAgent(session)`               |
| `requireTrustedUI` (`plugin/resource`)          | `requireWindow`                              |

`Principal` gains two facts, `Plugin()` and `Session()`, beside the window it already held (`WindowLifetime()`). Each constructor sets its kind and its own facts and
nothing else: `ForWindow` the window, `ForPluginUI` the plugin and the window it is mounted in, `ForPlugin` the plugin, `ForAgent` the session. A `Principal` stays
comparable.

`NewScope(kind)` stays as the one primitive. It panics for a kind that is not valid and for `KindAutomation`, which has no constructor until action phase P11 adds
`ForAutomation`. `ForPluginUI` and `ForPlugin` have no caller until the graph phases G8 and G7 add them.

`Boundary.Admit` admits every valid kind. A caller that is neither the host nor one of its windows needs the host's authorizer, and a boundary with none refuses it.
That was the rule for `ExternalAgent`; it now holds for every kind but `host` and `window`. `ForPluginUI` panics unless the window principal it is given is a
window's and has a lifetime.

The places that had a rule for the window or the agent alone are allowlists of the three kinds that have one. What an agent was refused, `plugin-ui`, `plugin` and
`automation` are refused (tracked and streamed actions, scoped actions); a step that only a window took (the action consent and the recheck before dispatch, the
recording of a person's action, the consent of a delete) is refused to them, not skipped as for the host; and the owner's authority that an agent must hold is
held by every kind but `host` and `window`.

Not renamed, because they are not caller kinds: activity's stored actor kinds `you` and `agent`, the graph edge `Origin`, log line and source origins, plugin record
origins and credential type origins.

### The consent window reads `kind` (G1)

`actions.Confirmation.Origin` is `actions.Confirmation.Kind`. The consent window receives it as `kind` (it was `origin`) with the values `window` (was `trusted-ui`) and
`agent` (was `external-agent`), and refuses a request with any other value. `consent-ui/` and `ui-next/consent/` read the new key and values.

### `Session.RequesterID` carries the kind (G1)

The host sends the caller's kind to plugins as `Session.RequesterID` on a resource call. The values are now the kind strings: `host` as before, `window` where it said
`trusted-ui`, `agent` where it said `external-agent`. The SDK reads the field as a diagnostic label and never as a grant; no plugin of the Kubernetes or AWS repositories
reads it.

### What an existing install sees

Nothing stored holds a kind, so nothing in an install needs to change or is reset.

- The consent request lives in memory for at most two minutes. The host serves it to the consent page embedded in the same binary, so no request is in flight across an
  update, and the person sees the same prompt.
- Plugin logs and call metadata show `window` where they showed `trusted-ui`, and `agent` where they showed `external-agent`.
- The authoring completion token (`AccessGeneration`) is a digest of the call's kind and owner. Its value is different for the same window, and it is held only for the
  life of the process.
- Activity records are not touched: they hold the actor kinds `you` and `agent`. The relay's audit events carry no kind.
