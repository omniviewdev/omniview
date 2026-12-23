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

A pack runs on its own plugin's connections only, and each check on those whose provider is its `target.provider`. A check that targets a provider no connection of the plugin serves, such as another plugin's, never runs: the host warns of it in its log once a connection is read, and lists the check with the refusal `provider`.

The engine also refuses a check that declares a binding (`bind`), until it can compute that kind. That refuses the one check, not its pack. `checktest` runs one with the values its fixture gives.

## Metric bindings

These rules hold once the host computes `metric` bindings.

- The host reads a window at whole steps that are multiples of the signal's `MinInterval`, ending at the newest step that is over. A grid may overrun the window by under one step: `avg` over `6m` of a signal that is read every 5 minutes reads 10 minutes.
- A window shorter than the signal's `MinInterval` is `unsupported`.
