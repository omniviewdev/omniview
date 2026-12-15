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
