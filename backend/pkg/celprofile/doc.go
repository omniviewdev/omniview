// Package celprofile is the one CEL profile of the host. It holds what every
// predicate the host admits shares, whatever variables the predicate reads: the
// parser, the limits, the admission gates and the program options.
//
//   - Parser is the parse-only environment: numeric comparison across types, a
//     bounded source size (MaxSourceBytes) and nesting depth (MaxDepth), and no
//     extension library. Every environment is built from it with Extend, so every
//     predicate is read by one parser.
//   - Admit bounds a parsed predicate: the depth and the node count of its AST
//     (MaxDepth, MaxNodes), and no macro variable may reuse a name the caller
//     reserves.
//   - AdmitRegex bounds the planning work of the regex patterns of a type-checked
//     predicate, which CEL's evaluation budgets do not cover.
//   - ProgramOptions are the options for Env.Program: constant folding, cost
//     tracking, the cost limit (MaxCost) and the memory limit (MaxMemory), and an
//     interrupt check at every step of a comprehension.
//
// A profile is this package plus the variables it declares.
// omniview.resource-predicate.v1 (package query) adds the root variable
// resource and the bound parameters of a request. The profiles that follow are
// built the same way: omniview.check-predicate.v1 (the checks engine) and
// omniview.problem-filter.v1 (problem search) are this profile plus their own
// variables. Each one extends Parser with its variables, passes Admit the names
// it reserves, runs AdmitRegex on the type-checked AST and builds its program
// with ProgramOptions. None has limits or program options of its own, so a cost
// counted under one profile is the cost under every other.
//
// The package imports only the standard library, cel-go and the SDK's
// resource/v2 package (TestCelprofileImportBoundary). It declares no variable
// and knows no schema, resource or request.
package celprofile
