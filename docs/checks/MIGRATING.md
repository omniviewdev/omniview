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
- `check.DecodePack` holds every member to the shape of the format. It refuses a param that is null, a binding that does not declare exactly one kind and a count that is written with a fraction, which the typed YAML decoder took. Its refusals name a line and a path of the format, and never a name or a value from the file.
