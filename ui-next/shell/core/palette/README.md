# The command palette model

The palette's state and its rules, as pure TypeScript: no React, no DOM (`purity.test.ts` fails the build if one is imported), no timer but the scheduler it is given. Rules come from the design lab: chapter 16 section D (S63 to S73), SE1, S142, and `shell-search.js` (the mock's matcher, runner and composition, ported). Step C1a wrote it as logic and tests; `../../palette/` draws it (C1b) and `../../plugins/host/palette.ts` wires the host's own sources and, since C1c, the providers the plugins declare (`../../plugins/contract/v1.ts`, `palette`).

| File | What |
| --- | --- |
| `types.ts` | The contract: provider, candidate, row, section, snapshot, seam, limits. |
| `match.ts`, `rank.ts` | The mock's matcher (whole 100, prefix 88, word start 76, substring 58, letters inside one word, initials), title 6 / keywords 3 / context 1, AND over the words; and (C1e) **aliases**, the one thing the mock does not have: another NAME for a row (a short name the title does not hold), where a word that is a whole alias scores as an exact title match (100 x 6) and one an alias begins with as a title prefix (88 x 6), the rest of an alias as a keyword (x 3), never loosely, never drawn (ch16 SE1: an exact or prefix match on a name outranks a substring or loose match in a title; keywords keep the mock's weight, since the host's own carry its plugins' names). A bounded top-K with a deterministic tie-break (score, order, shorter title, title and key by code unit, never by locale). |
| `results.ts` | A candidate becomes a row only here: validated, copied, frozen; a row is data (label parts with ranges, tile, route or command, availability). |
| `runner.ts` | The asynchronous half: 150 ms debounce, 5 s timeout, 4 in flight, a superseded request aborted and its answer never delivered. |
| `compose.ts`, `status.ts` | Sections, caps, order, the 50-row bound, empty and no-result states; the runs of the status band, the Sources list, the footer's keys, the sentence. |
| `store.ts` | The store: one immutable snapshot, `subscribe`, `subscribeTo`, the operations, the keyboard. |
| `recents.ts`, `saver.ts` | The last eight destinations, a versioned document with `migrate` (the tab model's), repaired on read; written by the shell's saver. |
| `testing.ts` | Test support: a manual clock and the fixture. Nothing in the model imports it. |

## The provider contract (the plugin-facing form is `palette` in `contributionV1`: ../../plugins/contract/v1.ts)

A provider is a source of results with an `id`, the `plugin` that owns it, a section, and **exactly one** way to answer:

```ts
match(query, scope): Candidate[]                      // SYNCHRONOUS: a small set already in memory (tabs, pages, commands, settings)
search(query, scope, signal): Promise<Candidate[] | { rows, limited?, partial?, live?, message? }>   // ASYNCHRONOUS, cancellable: a set too large to hold
```

`match` returns the candidates that could answer; the model scores, filters and ranks them (a provider may return its whole list and ignore the query; it runs on every keystroke and must be cheap; at most 50,000 candidates are read). `search` does its own matching and returns the best candidates in order; the model never ranks them again, only bounds them (20 rows), checks them and groups them. `scope` is `{ plugin, chips, scope, kind }`: the plugin the palette is narrowed to, the chips under it (connection, type, resource), the kind filter. Only that plugin's providers and the host's are asked while narrowed (S69); `supports(scope)` lets a provider opt out.

A **candidate** is plain data: `id` (unique in the provider, stable: it keeps a row focused), `kind` (`tab page home scope type resource command setting tool`), `title`, `context`, `keywords`, `icon` and `tone` (the kit's `KindTile`), a `route` (and `reveal`, never part of the route) **or** a `command` (a registry id with plain `arg` and `target`, never code) **or** a `tab`, `into` (the step `→` takes inward), `unavailable` (a reason), `shortcut` (the host's chord: never invented, A9), `order`. A candidate that is not valid data is dropped and counted against its provider.

**Aliases are not keywords (C1e), and why.** A candidate may carry `aliases` (words apart by spaces): other NAMES for the row, the short name a tool gives a thing and its title does not hold (`ws` for Workshops). Ch16 SE1 ranks a name: "an exact or prefix match on an object name outranks a substring or loose match in a command or page title", so a word that is a whole alias scores as an exact title match (100 x 6) and one an alias begins with as a title prefix (88 x 6); any other match of an alias is a keyword's (x 3); an alias never matches loosely and is never drawn (the mock draws no keyword: a word that matched only a keyword is drawn nowhere). **`keywords` keep the mock's weights (3) on purpose:** the mock has no aliases and its code is the oracle (`match.test.ts`), and the keywords the host writes are its own, not a plugin's names: a tab's carry its plugin's name. Weighed as names, typing a plugin's name would make its open tab tie with the plugin's own home row (600 each), and the Tabs section, which leads equal sections, would then put the tab ahead of the home: a plain Enter would activate a tab where the mock opens the home. An alias is a name a plugin chose for a page on purpose, so only it is ranked as one (`rank.test.ts` holds the `ns` case that made the rule: a loose match in a title (DaemonSets-like, 348) used to outrank a whole-word keyword (228)).

An asynchronous provider's rows always form a section of its own (`{ id, title }`, prefixed with the plugin's id): a late answer must not move a row that is already actionable (S68). A plugin's providers are registered when it loads (`registerProvider`) and withdrawn when it leaves (`removePlugin`), together with its pending requests, its rows and the chips that narrowed the search to it (PO1).

**The order of the plugins' sections is not the model's to decide.** Sections that match equally keep the order their providers were registered in (SE1), and what a plain Enter opens is the first row. The host registers the plugins' providers in the rail's order, whatever order the plugins finished loading in (`ui-next/plugins/host/palette.ts`, `syncProviders`): a plugin that arrives ahead of others in the rail has them registered again after it, and a plugin that leaves disturbs nobody's place. Without that, two plugins that load at the same time would take turns leading, and the same Enter would open a page of one plugin on one run and of the other on the next (found by the seam check of C1c, where it opened a tab beside the one on screen in some runs of a loaded machine, in either engine).

**Failure is per provider.** A provider that throws, rejects, answers what is not a list, never answers (5 s) or answers in part is contained: the others answer, the palette stays usable, and the status band says which source failed (`runs`, a Retry where retry helps; more than three fold into `+N` and the Sources list).

## Very large clusters: query on demand, not a registry of everything

The palette never holds the objects of a connection. A plugin does **not** register "every workload" as commands or entries: that is a registry whose size is the cluster's, rebuilt when the cluster changes, and ranked by the host on every keystroke. It answers `search(query, scope, signal)` instead: the question is asked after 150 ms of quiet, the request is aborted when the query moves on (the signal), the plugin returns the best 20, and the model says how many there were (`limited`: "first 20 of 5,000"). The chips narrow the question (connection, then type, then resource) so the plugin queries one list, not all of them. The same rule decides the deferred **log target picker** (decision A20: a session starts from the resource): a picker that lists every target is a registry; "Open logs" is a command row on the resource's own row (`command` with a `target`), found by the same query. Ranking stays local only for what is small and static, where ten thousand commands rank in a few milliseconds (`perf.test.ts`).

### Resources observed by this window

In All or Go to, type a resource name to search observations already admitted to this window. Connection and plugin chips narrow the search. Use `kind:` or `scope:` to filter by resource kind or scope value. The host searches public names, or the unmodified resource identifier when a provider supplies no name. Typing does not start a connection, list resources, or open a watch. A missing result is not evidence that the resource does not exist.

Use double quotes around a name or filter value to keep it together. Inside quotes, enter `\"` for a literal double quote and `\\` for a literal backslash. For example, `"\"edge"` searches for a name that starts with a double quote.

Literal names outrank weaker matches. You can type separate words instead of a punctuated identifier, or make a single spelling error in a sufficiently long word. Enter verifies the selected identity before opening its read-only snapshot; it never retries by name against a replacement.

The ranking comparison lives in `bench/resourcenamesearch`. From that directory, `GOWORK=off GOMAXPROCS=2 go run -mod=readonly . -short` compares the host index, an exhaustive scan, and an in-memory Bleve index against identical queries. Bleve is not a desktop dependency.

## What the snapshot says, and the rules it keeps

- **Sections** in the order Recent, Tabs, Go to, Commands, Settings, then one per plugin source; with a query the section that holds the best match leads (SE1: `cart` before Helm Charts), equal sections keep the order, rows of an earlier query do not lead. At most 50 rows, taken from the longest section one at a time; "N more in X" opens the kind.
- **Query publication:** The input reflects each edit immediately. Debouncing controls when providers start; settlement controls when results become visible. Rows, selection and footer hints stay together until every participating source for the current query has answered, failed or timed out. Superseded answers cannot replace that frame. Retained results are not executable while the new query is pending. Scope and authority changes must not retain results from a previous access boundary.
- **Kinds** All, Go to, Tabs, Commands, Settings; the first character of an empty input `# @ > /` selects one (S67); **chips** (S69) `→`, `←`, Backspace, Home, End, named; **empty** (S73): Recent without the place the user is on, then the plugin homes (suggestions when narrowed), never a row that cannot open; **no result**: `No results for "…"`, Search everywhere when narrowed, suggestions.
- **Opening** (S64): `activate(row, event)` calls the tab model with `source: 'search'` (a preview tab, the setting "Open search results"), the disposition from the modifiers (`dispositionOf`); a command runs on Enter and ignores them. Unavailable rows refuse with their reason and stay; degraded rows open their recovery page; a tab that closed since is "closed".
- **The sentence** ("4 results", "No results. 1 source didn't answer") is told to the live region once, when the results have been still for 450 ms (S86); **hints** are the real keys of the active row (S70). **A key that does nothing is not said**: the footer has the four open keys (Enter, Alt+Enter, Mod+Shift+Enter, Mod+Enter) and says New window (Shift+Enter) only when the host passes `windows: true`, the default being that it cannot open one; without it Shift+Enter is refused with the reason and the tab model is not called.

## What the host wires in the UI step

`PaletteSeam`: `open` is the tab store's `open`, `activate` its `activate`, `availability` and `describe` the plugin host's `Contributions`, `announce` the live region, `run` the command registry (which revalidates: the host's own commands, and a plugin's, looked up again immediately before they run). `refresh()` when tabs or health change; `record(route)` when a tab is switched to; recents are restored with `restoreRecents` and saved with `createPaletteSaver` through the session. The option `windows` says whether the host can open a window of its own (the plugin host says so where the app has native windows). A plugin's providers are registered when the plugin is ready and `removePlugin` takes them away, with their pending requests and rows, when it is loading again, failed or gone (`../../plugins/host/palette.ts`, `paletteProviders.ts`); what a plugin hands over is read by `../../plugins/contract/paletteRows.ts` row by row before the model sees a candidate.

## Tests, and the oracle

`match`, `rank`, `results`, `recents`, `runner` (a manual clock: a provider that takes 300 ms costs no time), `store`, `async`, `activate`, `oracle`, `perf`, `purity`. **The design lab's harness has no unit of its own for the palette**; `oracle.test.ts` lists the harness cases it ported (the modifier mapping, preview tabs, availability, the singleton reveal, a plugin that throws, the persist rules, hints only for bound commands, QA-SF-09) with file and line, and the ones it did not (the chord router, the menus, the window session) with the reason.

## Not built, on purpose

The `+` menu and All tabs (they share the row, not this step); the command registry and keymap; a live-update channel (`live` is a flag a provider reports); structural sharing of rows between snapshots (a view keys by `row.id`); the native sheet mirror.
