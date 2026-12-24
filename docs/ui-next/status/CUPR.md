# CUPR · Plugin-declared presentation reaches the Credentials page (the host half, P6, and the page half, P7)

Worktree `~/Repos/omniviewdev/worktrees/p6-host`, branch `feat/sdk-v0.35-credential-presentation` (the host half, merged as #1053) and `feat/sdk-v0.35-credential-presentation-ui` (the page half, #1054).

plugin-sdk v0.35.0 adds the feature `credential.presentation.v1`: a title, description, category and glyph for a type, an issuer and a slot, and a label, help, placeholder, group, default, choices and order for a field and an issuer parameter, plain text within limits, omitted toward a host that does not offer it, and `CanonicalTypes()` with English presentation for the eight core types.

## The host half (P6)

| Where | What |
|---|---|
| `go.mod`, `go.sum`, `internal/devsdk/policy.go` | Pin v0.35.0 and raise `FloorVersion`; the reviewed row carries the checksums that sum.golang.org gives (`h1:QoeHWeGbWnmqm0Poo8x+9b8VfolbARKOwqB+ILo293M=`, go.mod `h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=`). `e2e/fixtures/fakevault` moves with the floor. Plugins bump later: a development workspace now refuses a plugin pinned below v0.35.0. |
| `credential_bind.go` | The host offers `credential.presentation.v1`. A plugin names it in answer to an offer whatever it declares, and one built before v0.35.0 names nothing, sends nothing and loads as it did. |
| `credential_schema.go` | The host's copy of the canonical schemas and its two guard tests are deleted; `credential.CanonicalTypes()` is the table. The host keeps its own merge of a subtype's fields (the SDK exports none) and now merges presentation as the SDK does. |
| `credential_declarations.go`, `credential_service_types.go`, `credential_service_issued.go` | `GetCredentialDeclarations` and `ListCredentialIssuers` carry presentation of types, fields, groups, slots, issuers, issuer parameters and inputs, with the type's `origin` (`core` or `plugin`) and `owner`. Lists are never null. A secret or multiline field never carries a default or choices. |

Tests: a real plugin process that declares all of it reaches the service intact; the same process, whose client does not offer the feature (what a v0.34.0 plugin does), loads and is told with the SDK's words for canonical types and none of its own; a hand-written plugin that sends markup in a title, or presentation it did not negotiate, is refused at the bind; the inheritance rules, a secret never un-secreted, no default or choices on a secret field, no list that is null, and no member of a declaration type that could hold material.

## The page half (P7)

The entry form of a credential reads what a plugin declares before it falls back to words of its own: a type is called by its declared title, else the page's word for the host's types, else its id read as words (`core/titles.ts`); a field by its declared label, else its name read as words, and by the name itself where two fields would read alike.

| Where | What |
|---|---|
| `core/entry.ts` | `declaredOf` reads the presentation, every text cleaned and bounded to the SDK's own limits; a secret or multiline field is kept without a default or choices whatever the host said. `origin` is `plugin` unless the host says `core`, so the owner is never hidden by a host that says nothing. `sectionsOf` draws the type's own sections (loose fields first), else what must be entered and what may be left empty. `originOf` says whose a type is. |
| `EntrySheet.tsx` | Every row of the Type list says whose the type is: the mark of the plugin that declares it and `From <plugin>`, or the type's own glyph and `Built in`; the chosen type's help line says it again after the list closes. A field draws its help, its example and, where it offers values, a select that also holds the value a credential already has; choosing a type starts the fields from the defaults it declares. |
| `core/words.ts`, `testing.ts` | The words of the origin and of the sections; the twin tells whose each type is, as the host does. |
| `probes/credentials-probe.mjs`, `credentials-page/testing.ts`, `scripts/ci/probe-units` | The scene `presented` (a plugin's own type with its words, and another titled like the SDK's AWS type), the section `presented` and its negative control `origin-hidden`. The Type list is read and chosen by rows that say whose each type is, and the rhythm of the form leaves out a field that carries a help line, which is taller by it. Run in Chromium and WebKit at 1440 x 900: entry, polish, presented, multiline and delete pass; `origin-hidden`, `rows-uneven`, `raw-type` and `raw-label` are detected. |

Tests: the precedence (declaration, the page's own words, the id or name read as words), the bounds, the secret rule, the sections, whose a type is, and, over the page, the type list of a plugin type titled like a built-in one (told apart by words and mark), the defaults a type starts from and what is sent, and the held value of a choice.

Not drawn from the presentation yet: the list, the detail, the slots, the issuers and the bind sheet still name types, slots and issuers as they did. They need the declarations read once for each plugin in the store. The SDK's `collapsed` hint of a section ("hints that a form shows the section folded") is carried (`EntrySection.collapsed`) and not drawn: the kit's `SectionCard` unmounts a collapsed body, and the secret fields are uncontrolled, so a secret typed in a section that was then folded would stay in the form's state and be sent while its box, once the section is opened again, is empty; a required field in a folded section would also hide why Create is off. It needs a secret input that holds what it draws, or a fold that keeps its body mounted. Not run: the page over a real host with the fakevault fixture in a development workspace (the scene `presented` draws the same kind of declarations over the in-memory service).

## Backend catalog

| Class | Where | Evidence | Interim |
|---|---|---|---|
| TANGENTIAL (plugin SDK) | `pkg/credential/manager.go`, `TypeDeclaration`; `manager_schema.go` `mergeFields` | The SDK exports no effective, inherited presentation of a plugin's subtype: `Declarations()` returns each type's own fields, and the effective schema is `materialSchema`, private. Every host has to re-implement the member by member merge (the review of plugin-sdk #116, F4). | `credential_schema.go` merges in the host (`mergeCredentialFields`, `inheritPresentation`, `mergeCredentialGroups`), tested against the SDK's rules. It goes when the SDK exports the effective fields and groups of a declared type and the check of a material. |

## Log

- 2026-12-09 the host half done and pushed; the page half not yet.
- 2026-12-09 the host half merged (#1053); the page half rebased onto main after the visual polish (#1045): origin in every row of the Type list, the sheet tests, the docs lines that claimed a run nobody made.
