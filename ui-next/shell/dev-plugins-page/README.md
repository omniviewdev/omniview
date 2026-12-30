# `ui-next/shell/dev-plugins-page/`: Dev plugins

The host's singleton Dev plugins tab (`host:dev-plugins`, palette command "Dev plugins"). It shows the plugins a developer linked from a checkout, one card each: where it stands, what can be done to it, the problems its build left, and the output of its build and dev server. The page is host code and does not depend on any particular plugin.

**It decides nothing of what it draws.** The state of a plugin, the stages it has, the actions it offers (their order, and why one cannot run now), what failed and which problems it left all arrive in one descriptor for each plugin from the host's development service (`backend/pkg/plugin/devtools`: `List`, the `plugin/devtools/changed` event, `Start`, `Stop`, `Restart`, `Rebuild`, `Reload`, `Logs`, `Tail`). The agent tools of the MCP relay (`omniview_dev_*`, `backend/pkg/plugin/devtools/mcp.go`) read and drive the same service, so a person and an agent read the same facts and the same reasons.

## What a person sees

- **The header** names the page and says the worst state among the plugins in the words a card uses (Failed before Building, before Starting, before Stopped, before Ready), with no count.
- **A card** is one plugin: its name and version, its state, and its actions in the heading lane. The actions are the host's, in the host's order (a plugin that is stopped offers Start; one that failed to build offers Rebuild first; a running one offers Restart first), and an action that cannot run now says why in the host's words (`A build is running.`, `The plugin is stopped: start it first.`). The action this window asked shows as busy until the host answers; an action the host runs for another window or for an agent shows as busy too.
- **Its facts**: Source (the checkout, cut in the middle), Dev server (a plugin that has an interface), Last build (its age and how long it took, for a plugin with a backend), and Stages (build, interface, backend, controllers: each the host's state in its word and glyph, never a colour alone).
- **Why it failed**: the host's sentence in an error notice under the facts. An action this window asked that the host refused or that failed is a notice of its own, announced and dismissible; the next action clears it.
- **Problems**, when the build or the dev server left any: a disclosure that is open when there is an error, titled by what they come to (`2 errors, 1 warning`), drawn by the kit's `ProblemList` (severity said in words, the message wrapped and selectable, the place `file:line:column` cut at its start, the tool: Go build, Vite). The page keeps 500 at most; the card says how many more the host holds.
- **Output** (closed until opened): the kit's `LogView` over a push feed. Opening it reads the last 1,000 lines the host kept, then each line as the host sends it; closing it lets everything go. A development session that is replaced (the plugin was started again) numbers its lines from 1 again: the output reads it from its start and puts one line, `Development restarted`, where it began. A plugin that is not running shows the last output the host kept, and the feed says it ended.
- **No card**: a loading body while the first read runs; an empty state when nothing is linked; "Couldn't read the dev plugins" with Retry when the first read failed. A later failed read keeps the cards it has.
- **The Problems panel** carries one row for each problem a linked plugin's build left (a plugin that failed with no problem a tool could place has one row, worded by the host's sentence), and the row opens this page. A row goes the moment the host stops saying it: the next build ends the compiler's problems, a hot update ends the bundler's.

## Not on the page, and why

- **No Toolchain card, no Ports card and no "Rebuild all".** The mock draws them (`shell-page-devtools.js`, `dev-plugins` view); the host's descriptor carries nothing for them, and the page does not invent it. They need the host's service to say them first.
- **The wrench glyph** stands where the mock draws a hammer: the kit has none. Stop is the power glyph the Plugins page's Disable uses.
- **No developer-mode gate.** The mock gates the page on a setting; ui-next has no such setting. The page is always registered, and says what to do when nothing is linked.

## What it costs

- **It listens to the host only while it is on screen**, through a store shared with the Problems tool (`devPlugins`), so the window has **one** listener of `plugin/devtools/changed` however many things read it. There is no timer, no polling and no read on focus: it reads when it is first listened to, when the host says something changed, and when the events connection comes back.
- **A card reads its output only while its Output section is open.** The host's output event (`plugin/devserver/log`, batched every 50 ms by the host) is a second subscription held while any output reads, and it is the same one for every output.
- **A change of one plugin draws its card and no other**: the store keeps the object of a plugin that says what it said, and a card is `memo`ised on it.

## Rules this page keeps

- **Plugin text is plain text.** A plugin's name, version, source folder and what a compiler or a bundler said about its source pass `core/text.ts` (the shell's text gate: escapes removed, control and bidirectional characters gone, bounded) before they enter the store, and are drawn only as text content or as the accessible name of a control. A line of output keeps its colours (the log view paints them) and is only bounded.
- **The readers copy named members only** (`core/read.ts`): a member of a newer host, or one a defect put on an answer, never reaches a screen. A state or an action the host did not promise is shown as it came or as `Unknown`.
- **The binding is host-private.** `service.ts` imports the generated binding by its path; it is not exported from `@omniviewdev/runtime` or any module a plugin imports. This keeps the calls out of the shared modules; it is not an access check (plugin code runs in this realm). The audit gate keeps denying `Start`, `Stop`, `Restart`, `Rebuild` and `Reload` to a remote view-only browser and allows the reads.
- **No plugin vocabulary.** The page knows tools (`go-build`, `vite`) and stages, never a plugin or its kind (the vocabulary guard of the kit enforces it).

## Files

| Path                                                                                        | What                                                                                                                                                                                                                                                    |
| ------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `core/types.ts`                                                                             | The service's answers as the page reads them (structural), the facts it keeps, the seam (`DevPluginsClient`)                                                                                                                                            |
| `core/read.ts`, `core/text.ts`                                                              | The readers (named members only, bounded, cleaned before the store) and the one rule for text that is not the host's own                                                                                                                                |
| `core/words.ts`                                                                             | The page's words: a state, a stage, an action, the sections, the tools; the host says WHICH, these only say it                                                                                                                                          |
| `core/model.ts`                                                                             | What a card draws, made from the descriptor: the stages, the actions with their reasons, the problem rows and their stable keys, the header's state                                                                                                     |
| `store.ts`                                                                                  | The framework-free store over the seam: the snapshot (a later revision replaces it, an earlier one never does), the action asked and not answered, why the last one failed, one listener for the host's events while anyone listens                     |
| `output.ts`                                                                                 | One plugin's output as a feed for the kit's log view: read by the host's cursor (`Logs` after N, `Tail` first), a gap said when the host's buffer rolled over, a new session marked, nothing read while nobody looks                                    |
| `service.ts`                                                                                | The production seam: the generated `devtools` binding, imported from here and nowhere else, and the host's two events                                                                                                                                   |
| `hooks.ts`, `DevPluginsPage.tsx`, `Card.tsx`, `OutputPane.tsx`, `DevPluginsPage.module.css` | React over the store: the page (layer `ov.shell`), a card, the output                                                                                                                                                                                   |
| `testing.ts`                                                                                | The development service in memory, for tests: the output numbered from 1 and kept up to a capacity, `Logs` and `Tail` as the host answers them, a revision that goes up by one, a call or a failure the test decides. Nothing in the product imports it |
| `index.ts`                                                                                  | `devPlugins` (the window's one store), `devPluginsPage`, registered by `ui-next/plugins/host/PluginHost.tsx` (`registerHostPage`); the host lists their problems itself (`backend/pkg/problems/sources`)                                                |

The kit parts it uses are `SectionCard`, `KeyValue`, `Status`, `Disclosure`, `Notice`, `Button`, `LogView` and two added for it: `ProblemList` and `createPushLogFeed` (`packages/kit/src/log/pushFeed.ts`, a producer-driven feed for `LogView`).

## Verification

Unit tests sit beside each file (`core/*.test.ts`, `store.test.ts`, `output.test.ts`, `DevPluginsPage.test.tsx`); `pnpm lint` holds the core to importing nothing outside itself but the text gate (`.oxlintrc.json`). The page was run in the real host in a browser (server build, linked plugins that were healthy, building and failing). No probe compares it with the mock yet.
