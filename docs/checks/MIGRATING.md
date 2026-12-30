# Checks migration notes

What a checks phase renamed, moved or removed, and what a caller does now. Each change has one entry. Nothing is kept under its old name: no alias, no deprecated wrapper, no second path. Phase C10 completes this page with its plugin-facing sections.

## The CEL profile

### `query.PredicateParser` is `celprofile.Parser` (C2)

The parser, the limits, the admission gates and the program options of the CEL predicate profile were private to `backend/pkg/plugin/resource/query` (`finite.go` and `parse.go`), with one exported door, `query.PredicateParser`. They moved to `backend/pkg/celprofile`, so that the query path, the authoring service and the checks engine build on one profile. A caller of `query.PredicateParser` calls `celprofile.Parser`. The limits, the error codes and the error sentences did not change.

| Before | Now |
| --- | --- |
| `query.PredicateParser()` and the unexported `predicateParser` (`parse.go`) | `celprofile.Parser()` |
| `maxPredicateSourceBytes`, `maxPredicateDepth` (`parse.go`) | `celprofile.MaxSourceBytes`, `celprofile.MaxDepth` |
| `maxPredicateNodes`, `maxPredicateCost`, `maxPredicateMemory` (`finite.go`) | `celprofile.MaxNodes`, `celprofile.MaxCost`, `celprofile.MaxMemory` |
| `maxRegexPatternBytes`, `maxRegexPatternWork`, `maxPredicateRegexWork` (`finite.go`) | `celprofile.MaxRegexPatternBytes`, `celprofile.MaxRegexPatternWork`, `celprofile.MaxRegexWork` |
| `admitFiniteAST(ast, bindings)` with `predicateGate` (`finite.go`) | `celprofile.Admit(ast, shadows)` |
| `admitFiniteRegex(checked)` with `regexPlanWork` (`finite.go`) | `celprofile.AdmitRegex(checked)` |
| The program options written out in `FinitePlan.planProgram` | `celprofile.ProgramOptions()` |

`query` keeps what belongs to the finite window: the row, order term, field and projected value limits, and the window's cumulative cost count, which reads `celprofile.MaxCost`.

The rule for the names a macro variable may not take is a function now. `admitFiniteAST` read the bound parameters of one query and `reservedName`. `Admit` asks `shadows(name)`, so each profile says which names are its own. `query` passes its bound parameters and its reserved names (`FinitePlan.shadows`).

A profile builds on the package and does not copy it. It extends `celprofile.Parser()` with its variables, calls `Admit` on the parsed AST and `AdmitRegex` on the checked one, and passes `celprofile.ProgramOptions()` to `Env.Program`. `omniview.check-predicate.v1` (C2) and `omniview.problem-filter.v1` (C4) are built this way.

## The profile, the value conversion and the pack decoder are the SDK's (C1)

The CEL profile, the conversion of resource values and the reader of pack files moved to `plugin-sdk`, so that the host and the SDK's check harness run one piece of code. The host's copies are gone.

| Before | Now |
| --- | --- |
| `backend/pkg/celprofile` | `plugin-sdk/pkg/celprofile` |
| `celtypes.ToCEL` | `celprofile.ToCEL` |
| `decodeCheckPack` and `boundedCheckYAML` (`backend/pkg/plugin/check_pack_reader.go`) | `check.DecodePack` |
| `maxCheckPackBytes`, `maxChecksPerPack`, `maxCheckPackDepth`, `maxCheckPackChildren` | `check.MaxPackBytes`, `check.MaxChecksPerPack`, `check.MaxPackDepth`, `check.MaxPackChildren` |

`celprofile.ProgramOptions` returns an error beside the options: a build without the cel-go fork is refused by the profile, not run with other comparisons.

What a pack file may say changed in two ways.

- A check that declares a binding (`bind`) is refused at load with `unsupported binding kind <kind>`, whether or not an expression names it. Before, the engine loaded it and ignored the declaration.
- `check.DecodePack` holds every member to the shape of the format. It refuses a param that is null, a binding that does not declare exactly one kind, a count that is written with a fraction and a `rollback.none` written as `yes`, `on`, `off` or `n` (write `true` or `false`), which the typed YAML decoder took. Its refusals name a line and a path of the format, and never a name or a value from the file.

## The engine's observation and budgets (C3)

| Before | Now |
| --- | --- |
| `Inputs.Observe(ctx, connection, types []string, sink)` | `Inputs.Observe(ctx, connection, wants []Want, sink)`: each want is a type pattern and whether a check on it reads bodies |
| The budget of a plugin counts live and resolved findings | It counts live findings. Resolved ones have their own bound, `MaxResolved` of a connection, and keep no evidence |
| `resource/graph_check_{feed,subscriptions}.go` and their `graphCheck*` types | `resource/check_{feed,subscriptions}.go`, `checkFeed`, `checkTargets`, `checkSubscription`, `checkPopulation` |
| `GraphIngest.EnableChecks`: checks over the populations the graph history records | `resource.NewCheckHost`: checks over followers of their own, on every connected connection, with or without history. `resource/check_{host,connection,follow,stage,policy,coverage}.go` |
| `checks.Options.DropResolved` | Removed: a resolved finding is kept for `Retention`, without evidence, up to `MaxResolved` of a connection |
| `NewGraphQueryService(admission, hub, policy)` | `NewGraphQueryService(admission, hub, policy, checkHost)` |
| `needs: [body]` and `clock` refused when a plugin's pack is read | Both load. A check reads bodies and `now` |
| `Engine.WithdrawType(connection, type, stands)` returned nothing | It reports whether it took back what it was asked to |
| Findings reached no window | `checks/desktop.Service` (`List`, `Get`, `Explain`, `Coverage`, `ListChecks`) and the event `checks:findings` |

## The host engine runs the SDK's evaluator (C1)

The engine compiles and runs checks with `plugin-sdk/pkg/check/eval`, the code the SDK's check harness runs. `backend/pkg/checks` keeps the scheduler, the findings store and the ports.

| Before | Now |
| --- | --- |
| `checks.LoadError`; `Engine.LoadPacks` returns `[]LoadError` | `check.Issue`; `Engine.LoadPacks` returns `[]check.Issue`. An issue that is `AuthorOnly` is advice about a check that is loaded |
| `checks.Evaluation` | `eval.Evaluation` |
| `checks.MinClockStep`, `MaxEachElements`, `MaxDetailBytes`, `MaxEvidenceItems`, `MaxEvidenceBytes`, `MaxMessageBytes` | `check.MinClockStep`, `eval.MaxEachElements`, `eval.MaxDetailBytes`, `check.MaxEvidenceItems`, `eval.MaxEvidenceBytes`, `check.MaxMessageBytes` |
| `Inputs.Schema` returns `*celtypes.Environment` | `Inputs.Schema` returns `eval.Env`: the declarations of the facts and of the body, each nil when not known |

What the engine admits and finds changed in these ways.

- The rules of the check format (`check.Validate`) apply when a pack loads. A check they refuse is left out, and the other checks of its pack load. For example, a fix that is eligible for automation and has no rollback is refused.
- A check that reads a fact the resource type does not declare does not run for that type. Coverage says why, one reason for each fact, in `CoverageRow.Refused`, and the findings the check had on the type are stale. Before, every object was unknown (`missing`), and a predicate that tested the fact with `has` could fire.
- `self` is read as `self.facts` or `self.body` only. A check that reads `self` itself is refused at load.
- On a sensitive subject, an `each` list whose keys come from the subject is unknown (`forbidden`): a key names a part, and a part is stored.
- An integer given for a param is exact above 2^53 when an int64 holds it.
- A field of a map in an issue is written without the name the pack gave: `evidence.*`, `bind`.
- Literal message text, values that a message quotes and fact names in details have control, format and line separator characters written as `\uXXXX`.
- A body over the protocol's value limits is unknown (`over-budget`), and a malformed one is unknown (`invalid`).
- When the last element of an `each` list passes the cost limit, the whole list is unknown.
- An evaluation whose context has ended gives an error and no result.

## Problems and fixes (C4, C5)

| Before | Now |
| --- | --- |
| The window held the list of problems | The host holds it (`backend/pkg/problems`). The producers that are left in the window publish to it |
| Check settings had no way to be changed from a window | Every change is a host action `omniview/checks.<verb>.v1`, which a person is asked about |
| A run of an action had no origin | A fix and a rollback carry the finding they are of. Neither is retried: it is run again from the finding |
| `actions.FixRun.Notes(ctx, revision, changes)` | `Notes(ctx, preview)`: the revision, the changes and the warnings of the first dry run |

## Writing a fix (pack authors)

A fix that runs an action is offered only where all of this holds. Fixtures test the check; a host test tests the params.

- The action is one of the check's own plugin, on `self`, changes one object (a write or a destructive action, not a stream), declares a dry run and returns a revision that it enforces.
- The object has an incarnation, and its type is not sensitive.
- The params are made of evidence, check params and `self`, fit the action's schema and hold nothing that is withheld or looks like a secret. Keep the values they are made of stable: an offer whose params changed is stale.
- A rollback is declared with its own action and params, or the check says that the fix cannot be undone and why.
- The dry run lists what the write changes. Its values are what a rollback is compared with, and what the projected re-check is made of: a change without its values, or a warning, leaves nothing projected.
- A check that reads the body and nothing else (no fact, no clock, no binding) can be projected.
