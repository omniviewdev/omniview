# Plugin checks: testing a pack

A plugin ships checks as pack files. The SDK's `checktest` runs them against fixtures with the evaluator the host runs. The sample pack in the SDK, `templates/checks/`, is the thing to copy.

## Add the CEL library to `go.mod`

A module that evaluates checks, in its tests included, adds the SDK's `replace` line to its own `go.mod`:

```
replace cel.dev/cel-go => github.com/omniviewdev/cel-go v0.33.2-0.20261028172556-d7bb038d8c7b
```

Go does not inherit a dependency's `replace`. Without the line, `checktest.Run` fails and prints it. Upstream cel-go compares some integers with some doubles wrongly, so a check could pass in a test and give another answer in the host.

Use the version in the `go.mod` of the SDK you build with.

## Test the pack

```go
checktest.Run(t, []check.Pack{pack}, ".")
```

Every check names a fixture for each of `fires`, `clears` and `unknown` under `tests`. The fixture format is in the documentation of `pkg/check/checktest`.

## What the host runs today

An installed plugin's checks may read their subject's facts, its body (`needs: [body]`) and the clock (`clock`). A body is read without its sensitive values, and only under a schema the host can tell them from. A type that withholds label values has no body.

A pack runs on its own plugin's connections, and each check on those whose provider is its `target.provider`. A check that targets a provider no connection of the plugin serves never runs on them: the host warns of it in its log once a connection is read, and lists the check with the refusal `provider`.

A pack also runs on the connections of a plugin that yours asks for in `requires.connections`, for the types that plugin lends to it with `enumerate`. See [Checks on another plugin's connection](#checks-on-another-plugins-connection).

The host computes `metric` and `events` bindings (`bind`), from the signals that the plugin of the connection serves, and from a source that a person saved for the connection while it is connected. A check with a binding of another kind is refused, which refuses the one check, not its pack. `checktest` runs one with the values its fixture gives.

## Checks on another plugin's connection

A check with `target.provider` of the other plugin judges each type of its target that is lent to your plugin, with that connection's settings, and its finding names your plugin. A type that is not lent is not judged. A type that only checks of other plugins target, none of which runs, reads as not checked. A type marked sensitive or hidden from agents is never lent. When the grant, your plugin or the connection goes, the findings go with it.

Such a check reads less than on your own connections:

- **Facts:** only those the host derives from any object: `name`, `type`, `labels` and one for each scope dimension. A check that reads another is refused for the type.
- **Body:** as your plugin's windows are lent it: without write-only values, without what a page would cover as a secret, and without copies of the object kept as text.
- **No `bind`:** a check with a metric, events or other binding is refused for the type.
- **No action fixes:** manual steps are shown. A fix that calls an action is offered as not supported.

**Only what is already read.** A lent check runs on a type only where all of this holds: your plugin asks for the type and is lent it, a check of the connection's own plugin, or one of the person's, reads the type already, a check that reads a body finds one that such a check reads, and the check reads no signals and no fact that is not lent. It opens no source and asks for no schema of its own.

**A check that does not run is not counted.** It adds nothing to what is said of an object: not to the number of checks, not to the ones that could not judge, and not to the Problems list. The one exception is a type that only checks of other plugins target, none of which runs: since nothing looks at it, it is listed as not checked, on the Problems list too. The Checks page of the connection lists it, with why (`not-asked`, `not-lent`, `not-followed`, `reads-signals`, `reads-facts`). When the connection's own checks stop reading a type, the findings of lent checks on it are withdrawn.

## Metric bindings

- The host reads a window at whole steps that are multiples of the signal's `MinInterval`, ending at the newest step that is over. A grid may overrun the window by under one step: `avg` over `6m` of a signal that is read every 5 minutes reads 10 minutes.
- A window shorter than the signal's `MinInterval` has no value, and its source is `unsupported`.
- `min`, `max` and `avg` are over a grid of at most 32 points. `rate` is the slope from the first to the last point: it does not correct for a counter that started again, and has no value where the last point is under the first.

## Event bindings

- An event is seen by a check of the object that it is about, and of no other: an event about an object that another one owns is not seen by a check of the owner. An event that names no incarnation is matched by the object's address. One from before the object was made is left out, where the source of the object says when it was made.
- The count rule: `count` is the source's total of how often the event has happened, which is not how often it happened inside the `window`. An event whose source gives no count has a `count` of 1. Events are not added up: two events of three each are not one of five.
- The events of the last hour are kept, up to 10,000 events or 16 MiB of them for a connection, past which the oldest are dropped and a list whose `window` reaches them is unknown. A list is unknown, never empty, while the host cannot say that it is following every part of the source, and when more than 256 events match.
- Some sources record a repeated event again only every 30 minutes, so a check with a shorter `window` clears and fires again while the problem lasts. Where the object has a fact that says the same, such as its phase, use the fact.

## When values are read

The host reads in the background, in a round every minute, and a check reads from what the last rounds brought. A signal with a `MinInterval` over a minute is read that seldom. A new event, or one that grew, has the checks that read events judge again, at most once in ten seconds. A round reads the values of at most 12,288 objects, over every connection; past that the first by key are read.

A value is not used once it is old: the read of it after two cadences, the last point of a window two cadences behind the window's end, and a current value three cadences old. A cadence is a minute, or the signal's `MinInterval` where that is longer.

## When a binding says nothing

A binding that the host cannot answer is unknown, and a live finding of the check goes stale. Silence never resolves a finding. The evaluation says why with one of these words:

| Reason | Metric | Events |
| --- | --- | --- |
| `missing` | The source has no value for the object, or too little of the window, or no source serves the signal | |
| `forbidden` | The source refuses the read | |
| `invalid` | The source could not map the object, answered twice for it, or gave a unit that the aggregate has no answer for | |
| `unavailable` | Not read yet, too old, cut short, or the source could not be read | Every cause: the list is not known to be whole, or more than 256 events match |

A signal read never answers `over-budget`.

The connection's coverage says which source keeps a check from its values:

| Source reason | What it says |
| --- | --- |
| `waiting` | Nothing has been read yet |
| `unsupported` | No source serves the signal, or not the way the check reads it |
| `denied` | The source refuses the read |
| `unavailable` | The source could not be read |
| `over-limit` | There are more types, objects, or signals than the host reads |
| `no-provider` | The plugin of the connection serves no signals |
| `incomplete` | A list of events may lack some |
| `not-connected` | A source that a person saved for the connection is not connected |

What was refused is tried again. A metric signal is asked for in every round. A session of events that was refused, or whose source said that it failed, is opened again once a round, and one that ended on its own is opened again after a wait that grows. A source that itself says `denied` in what it sends is left until something changes: what the checks ask of it, or its connection.

## When a fault began

A check that explains others, or that can be explained, gives the time its fault began as the evidence `since`. A problem whose fault began more than a minute before its cause's is not put under it. A problem with no `since` counts from when it opened. Under a cause with no `since`, the time is not looked at.

## What a finding names

A check can say, in its evidence, what its finding hangs on. The list then draws those problems under it, with no read of the graph.

- `causeType`, `causeName` and `causeState` name a thing that the subject names and that is not there: a type of the plugin, a name of at most 253 bytes, and `missing` or `incomplete`. The thing is in the scope of the subject. It becomes a head where two rows or more name it, and is named by the type's display name.
- One thing that subjects in several scopes name is one thing in each scope.
- `ownerKind` and `ownerName` name what owns the subject. Where the owner has a problem of its own, above `info`, the finding is under it. The owner is matched by scope, display name of the type and name: where two types of the connection have the display name, nothing is linked.

A value that the host withholds names nothing.
