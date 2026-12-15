// Package checks is the check engine of the host: a Go library that takes
// checks (package check of the plugin SDK) and the objects they apply to, and
// says for each pair whether the check fires, clears or cannot tell, and why.
// It has no window, no Wails service and no plugin call. It imports the
// standard library, cel-go, the SDK, the schema catalog and the CEL profile of
// the host (TestChecksImportBoundary), and nothing else.
//
// # What this part holds
//
// This part evaluates one subject. Loading, compiling and evaluating are here;
// the findings store, the coverage, the sink and the clock come beside it, and
// the engine (index, scheduler, workers, quarantine) on top of both.
//
//   - A library loads packs. Each check becomes a compiled check or a LoadError
//     that names the check and the field, and a load error never stops the other
//     checks of its pack.
//   - A check compiles to CEL programs under the one profile of package
//     celprofile (the check predicate profile is that profile plus the variables
//     below), once for each check and schema revision. The programs are cached
//     by the content key of the schema environment of package celtypes.
//   - A binding offers one subject to the checks evaluated on it. It converts
//     each fact and the body to CEL values at most once for all of them.
//   - An evaluation ends in a check.Result: fire, clear or unknown, with a
//     check.Reason from the closed set when it is unknown.
//
// # What a check reads
//
// A predicate is one CEL expression over these variables, and over nothing else:
//
//   - self.facts holds the facts of the subject by name: the host facts (name,
//     type, labels and one fact for each scope dimension) and then the plugin's
//     own. A check reads a fact by a literal name, self.facts.name or
//     self.facts["name"], and a computed name is refused when the check loads:
//     the set of facts a check reads is known before it runs.
//   - self.body is the admitted resource value, typed by its schema. It is
//     there only for a check that lists body in Needs, and never for a subject
//     that is marked sensitive.
//   - params holds the parameters of the check, the defaults and then the
//     overrides, typed by their schemas.
//   - the variable named by Each.As holds one element of the list that
//     Each.In names. The check is judged once for each element, and the
//     element is the part of the finding.
//   - now is the clock, rounded down to the step in Check.Clock. It is there only
//     for a check that sets Clock.
//
// # Absent means unknown
//
// A fact that a check reads and does not test with has() (or with the in
// operator against a literal name) is required. When a subject lacks it, the
// result is unknown, with the reason missing and the name of the fact, and CEL
// does not run. Absence never reads as healthy, and it never reads as the
// problem. A check says it handles absence by testing the fact first.
//
// # Budgets
//
// The work of an evaluation is counted in CEL cost units, as the evaluator
// reports them with the options of celprofile. One CEL run may not pass
// celprofile.MaxCost, and the runs of one evaluation (the list of Each.In, the
// key, the predicate and the evidence of every element) may not pass it together.
// A stop is an unknown result with the reason over-budget. Time is never the
// budget, so that whether a check is stopped does not depend on the machine.
//
// # Determinism
//
// The same subject, check and parameters give the same result, byte for byte:
// the evidence is sorted by name, every value is encoded as canonical JSON, and
// no map iteration reaches a result. The time of an evaluation is an input.
package checks
