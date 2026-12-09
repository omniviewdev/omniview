# CUPR · Plugin-declared presentation reaches the Credentials page (the host half, P6, and the page half, P7)

Worktree `~/Repos/omniviewdev/worktrees/p6-host`, branch `feat/sdk-v0.35-credential-presentation`, cut from `origin/main` `25ba32e6b`. The host half is the first of two stacked pull requests; the page half follows it.

plugin-sdk v0.35.0 adds the feature `credential.presentation.v1`: a title, description, category and glyph for a type, an issuer and a slot, and a label, help, placeholder, group, default, choices and order for a field and an issuer parameter, plain text within limits, omitted toward a host that does not offer it, and `CanonicalTypes()` with English presentation for the eight core types.

## The host half (P6)

| Where | What |
|---|---|
| `go.mod`, `go.sum`, `internal/devsdk/policy.go` | Pin v0.35.0 and raise `FloorVersion`; the reviewed row carries the checksums that sum.golang.org gives (`h1:QoeHWeGbWnmqm0Poo8x+9b8VfolbARKOwqB+ILo293M=`, go.mod `h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=`). `e2e/fixtures/fakevault` moves with the floor. Plugins bump later: a development workspace now refuses a plugin pinned below v0.35.0. |
| `credential_bind.go` | The host offers `credential.presentation.v1`. A plugin names it in answer to an offer whatever it declares, and one built before v0.35.0 names nothing, sends nothing and loads as it did. |
| `credential_schema.go` | The host's copy of the canonical schemas and its two guard tests are deleted; `credential.CanonicalTypes()` is the table. The host keeps its own merge of a subtype's fields (the SDK exports none) and now merges presentation as the SDK does. |
| `credential_declarations.go`, `credential_service_types.go`, `credential_service_issued.go` | `GetCredentialDeclarations` and `ListCredentialIssuers` carry presentation of types, fields, groups, slots, issuers, issuer parameters and inputs, with the type's `origin` (`core` or `plugin`) and `owner`. Lists are never null. A secret or multiline field never carries a default or choices. |

Tests: a real plugin process that declares all of it reaches the service intact; the same process, whose client does not offer the feature (what a v0.34.0 plugin does), loads and is told with the SDK's words for canonical types and none of its own; a hand-written plugin that sends markup in a title, or presentation it did not negotiate, is refused at the bind; the inheritance rules, a secret never un-secreted, no default or choices on a secret field, no list that is null, and no member of a declaration type that could hold material.

## Backend catalog

| Class | Where | Evidence | Interim |
|---|---|---|---|
| TANGENTIAL (plugin SDK) | `pkg/credential/manager.go`, `TypeDeclaration`; `manager_schema.go` `mergeFields` | The SDK exports no effective, inherited presentation of a plugin's subtype: `Declarations()` returns each type's own fields, and the effective schema is `materialSchema`, private. Every host has to re-implement the member by member merge (the review of plugin-sdk #116, F4). | `credential_schema.go` merges in the host (`mergeCredentialFields`, `inheritPresentation`, `mergeCredentialGroups`), tested against the SDK's rules. It goes when the SDK exports the effective fields and groups of a declared type and the check of a material. |

## Log

- 2026-12-09 the host half done and pushed; the page half not yet.
