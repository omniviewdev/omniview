# Theme extensibility: requirement ledger

Source IDs: *Omniview theme extensibility plan*, 2026-12-11, T0–T7. This ledger tracks the original acceptance criteria, not just merged code. **Verified** means the stated slice has evidence. **Partial** names the missing exit condition. **Open** means no completion claim. **Deferred** means deliberately outside the requested scope. Local implementation is not a production rollout. References to `.local/` are historical observations, not committed artifacts. Native screenshots, recordings and pixel counts supported only by those paths are **unverified in this PR**.

| Milestone | Deliverable | Evidence |
|---|---|---|
| M1 | Distributable, binary-free theme pack | [Signed publish, install, select, restart, update, rollback and uninstall](theme-packs.md). |
| M2 | Reusable family colors and sibling variants | Author schema and generator, host and registry admission, palette/parent resolution, inherited tint paint, second installable family. See verification below. |
| M3 | Versioned 140-role contract and terminal migration | T1.1–T1.3 verified locally. Nine built-ins retain their paint; Fjord 1.1 overrides actual ANSI output. |
| M4 | Themed status glyphs and plugin refinements | T1.4 verified in dedicated worktrees. Signal changes seven inks and one installed plugin's crash-loop glyph paint. Kubernetes release integration remains separate. |
| M5 | Graph and chart roles in actual renderers | Signal 1.1 overrides graph structure, seven data hues, and chart guides. Both browser engines verified the installed pack and an active graph's same-ID archive update. |
| M6 | Built-in contrast audit and CI gate | All nine palettes meet the required thresholds. [KIT-CONTRAST-001](contrast-baseline.md) is resolved; any new contrast error fails the kit contracts job. |
| M7 | T2 compiler and runtime catalog | T2.1–T2.7 verified locally. Linked saves repainted mounted graph and terminal pixels in Chromium and WebKit. No production rollout. |
| M8 | T3 SDK and backend theme packs | T3.1–T3.4 verified locally. Original families, declared roles, data-only lifecycle and selected-theme cache work in the real host. T4.5 owns pre-React application and no-flash proof. |
| M9 | T4 window integration | Implemented for ui-next. Lifecycle, picker, system mode, command preview and pre-React startup verified locally. Native recordings showed no Void; capture bounds below. |
| M10 | T5 personal themes and editor | File-backed personal families, live editing and standalone export verified locally in ui-next. Native macOS export installed into clean Chromium and WebKit recipient profiles. |
| M11 | T6 author tooling | All five local acceptance checks passed across the dedicated SDK and host worktrees. Both installed author binaries rendered the shared gallery offline on Linux. The resulting data-only scaffold installed in native macOS ui-next. No release or hosted CI run. |
| M12 | T7 distribution | All four distribution requirements verified locally against the signed marketplace, the native macOS host, Chromium and WebKit. The nonroot Linux worker rendered offline with Chromium’s sandbox enabled. No production registry deployment or release. |

| Original task | Status | Coverage or remaining acceptance |
|---|---|---|
| T0.1 Decisions | Verified | Portable packs remain data-only. Personal theme storage, editing and export were added back to scope for T5. |
| T0.2 Scope | Verified | [Written boundary](../../new-ui-scope.md); no old UI migration. |
| T1.1 New role groups | Verified | The kit generates six new groups for all nine palettes. Validation, root-write checks and existing story screenshot comparisons passed. |
| T1.2 Contract selection | Current contract only | Families use contract 3; the nine built-ins are authored in its vocabulary. No earlier family contract shipped. |
| T1.3 Terminal roles | Verified | The emulator reads all 22 terminal roles. Nine built-in ANSI strips matched before/after; Fjord's ANSI override changed real output. |
| T1.4 Status | Verified locally | Seven roles, plugin-owned refinements, scheme defaults, parent glyph and status tint. Pinned Kubernetes source audited and mapping unified in its dedicated worktree. See M4 verification and pin limitation. |
| T1.5 Data and graph | Verified locally | SVG graph and alternate-engine palette use the dedicated roles. Installed-theme browser checks cover live/past surfaces, rings, edges, selection, seven node hues, chart series and guides. |
| T1.6 Built-in contrast | Verified locally, no exceptions | All nine palettes pass required and advisory targets: 0 errors, 0 warnings and 21 informational exemptions across 1,512 applicable evaluations. All three color-vision simulations report zero warnings. All nine lossless DTCG copies pass strict plugin lint. |
| T2.1 Schema and types | Verified locally | Kit, SDK and apex site share the generated schema. Schema tests include ten-role and complete four-variant families plus invalid cases. Go host and marketplace structural checks passed. Public deployment remains external. |
| T2.2 Compile variants | Verified locally | The pure compiler resolves parents, palette references, role derivations, syntax, shape and material. Tests cover complete roots, tint recomputation, provenance, failure codes and strict contrast. All four shipped example variants passed admission. |
| T2.3 Accessibility checker | Verified locally | WCAG ratios, layered alpha, CIE76 separation, normal/high policies and severity. Built-in audit uses the same checker. Advisory protanopia, deuteranopia and tritanopia simulation is tested separately. Required admission is tracked under T2.2/T2.4; author CLI and in-app editor are not T2 exit criteria. |
| T2.4 Catalog | Verified locally | `ThemeCatalog.register(compiledDefinition, owner)` validates ownership, rejects duplicate IDs and returns a disposer. Tests cover stable snapshots, stale disposers, last-good replacement and lifetime boundaries. |
| T2.5 Scoped sheets | Verified locally | Both browser engines adopted Signal's sheet, painted it, removed it on disposal and restored Void. No `html` inline style writes. Catalog tests cover unsafe IDs and duplicate registration. |
| T2.6 Provider | Verified locally | The provider subscribes to the catalog. Selection falls back without losing the requested ID. Appearance tests cover invalid edits, native policy confirmation, and returning themes. |
| T2.7 Repaint | Verified locally | A linked source save changed a mounted graph edge and existing ANSI terminal cells without navigation or remount. Chromium and WebKit also rendered Signal's Monaco comment style and shape preset. |
| T3.1 SDK and decoder | Released and pinned | [plugin-sdk v0.39.0](https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.39.0) owns manifest admission (`pkg/config`), capability classification and the strict family decoder (`pkg/theme`). Plugin manifests accept `accent`, not `theme`. Only host-owned inventory and recovery files from older releases migrate their stored branding. Journal proof checks use the original bytes. There is no host decoder copy. |
| T3.2 Process-free start | Verified locally | Arctic archive reached Running and reloaded with no backend, negotiated protocol or UI registration. All 17 OS samples found zero host children. Composed `[themes, visuals]` also installed as data only. |
| T3.3 Load/watch/remove | Verified locally | Archive install, stop, reload, oversized/malformed/missing named members, rollback, two-owner isolation, linked save and stale publication are covered by targeted race tests. |
| T3.4 Host binding | Verified locally | Generated `ThemeService.ListThemeFamilies` returns original JSON with owner, revision and lifetime fences. `themes/changed` drives start, stop and linked edits. Cache bindings persist only verified selected paint; tampered colors and retired sources return no cache. |
| T4.1 Window lifecycle | Verified locally | Chromium/WebKit: installed Lagoon into an open Appearance picker, selected Day, replaced it with Dawn, uninstalled to Light, reinstalled to Day. No preference rewrite. Rejected variant appeared in Lagoon’s plugin log. |
| T4.2 Appearance picker | Verified locally | Chromium/WebKit: nine built-ins first, installed family, five resolved swatches, keyboard focus and checked radio in accessibility tree. Unavailable selection announced as checked and disabled. Yours appears only with user themes. No manual screen-reader session claimed. |
| T4.3 System mode | Verified locally | Migration and appearance tests cover fixed defaults, dark/light slots and contrast. Real Chromium/WebKit switched between installed Lagoon Day and Void as OS media changed, preserving the fixed selection. |
| T4.4 Command palette | Verified locally | Both engines: keyboard and pointer highlights changed computed paint, without replacing the stored theme or cache. Escape restored latest committed appearance; confirm made one settings commit. |
| T4.5 First paint | Verified locally within capture resolution | 17 Chromium/WebKit cases: pre-React pixels, recorded cold start, forged/missing cache, retired owner, system slots, same-ID handoff. macOS window-only recordings showed Signal in 70 cached and 117 uncached frames. First CoreGraphics samples saw Signal within 39.1 ms and 33.2 ms of visibility, respectively; a shorter flash cannot be excluded. Real Void control detected in 67 frames. Closing stayed effective past the 12-second reveal timeout. Artifacts: `.local/t4-proof/native/` and `.local/t4-proof/screenshots/`. |
| T5.1 User storage | Verified locally | Race-enabled Go tests cover file-backed create, edit, delete, stable-ID rename, restart, imported files, concurrent revisions, symlinks, host authorization and the distinct `plugin:user` namespace. Personal-theme catalog and boot tests cover parent retirement and restoration. |
| T5.2 In-app builder | Verified locally | Chromium and WebKit edited Fjord Dusk, repainted the gallery by the first animation callback, repaired a contrast failure and left the installed file byte-identical. Both exercised save, reopen, rename, stale-client rejection, parent removal/restoration, nested Escape and delete. The kit, app and test TypeScript checks passed. Screen sampling is offered only where the platform exposes it; no native eyedropper session was verified. |
| T5.3 Editor export | Verified locally | The macOS editor exported a data-only plugin through the native directory chooser. `omniview-dev theme lint` reported zero errors and 17 nonblocking findings. Clean Chromium and WebKit profiles installed it without Fjord; all 140 colors and paint metadata matched the native producer. Unauthorized/stale writes, existing destinations and symlinks are refused. |
| T6.1 Gallery | Verified | The checked-in Chromium/WebKit probe perturbs each of the 141 current roles and requires a visible pixel witness. Both engines passed at both viewports; the unpainted-axis and missing-axis-witness controls each failed their named assertion. |
| T6.2 Author CLI | Released and pinned | Both `ov-theme` and `omniview-dev theme` import `pkg/theme/cli` from [plugin-sdk v0.39.0](https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.39.0). The release includes six standalone author binaries; installed theme packs contain no executable. |
| T6.3 Headless preview | Verified locally on Linux | Both installed binaries rendered matching 1280×1067 PNGs for four variants in a network-disabled Linux ARM64 container. The check rejected unsafe input and a changed interior pixel. Preview smoke is available locally; this PR introduces no scheduled preview job. Artifacts: `.local/t6-proof/linux-preview/`. |
| T6.4 Offline interchange | Verified locally | DTCG export/import preserved all colors, including alpha, for all nine built-ins. Monokai and Solarized Light JSONC imports passed strict lint. SDK `docs/theme-interchange.md` publishes the VS Code mapping and lists how omitted or rejected input is reported. |
| T6.5 Examples/docs | Verified locally | Generated SDK reference covers 140 roles, their derivations and consumers. The freshness check detects stale output. Icebound uses a palette and ten overrides; Windward supplies four complete variants. Both pass author lint. |
| T7.1 Registry | Partial: publish action still requires architecture keys | `submit-theme` accepts one platform-neutral archive. The action does not accept a neutral target. Marketplace published Windward 0.1.0; a second clean submission received automatic signed publication without human approval. Executable, script and contrast-error submissions were rejected. Chromium/WebKit showed four 1280×1067 images matching published SHA-256, compiled swatches, per-variant warnings, contract and all three search filters. A substituted PNG was refused without hiding the three valid variants. |
| T7.2 Try before install | Verified locally | Chromium and WebKit previewed signed Windward variants on the real host. No installed files, preferences, browser storage or paint cache changed. Closing or restarting restored Signal. Focused Go checks rejected stale trust, invalid signatures, oversized downloads and mismatched manifests. |
| T7.3 Private registries | Verified locally | Native macOS used an authenticated second registry and showed its source at install. The signed two-source test checks restart, removal without fallback, and token/referrer isolation across redirects. Native Keychain rotation passed. Linux and Windows vaults cross-compiled; neither OS vault was exercised live. |
| T7.4 Integrity | Verified locally | Native macOS showed blocked tampering, verified private install and “Unsigned (local)” on a chooser install. Chromium/WebKit preserved Fjord after refused updates. Race tests covered wrong or missing signatures, cross-registry substitution, revoked trust and preservation of installed bytes, revision and receipt. Reviewed data-only releases and unattended updates cannot silently introduce code. |

## M2 verification

- `packages/kit/tokens/familySchema.test.ts` exercises 46 invalid and two valid inputs against the generated Draft 2020-12 schema. The checked-in [kit schema](../../../packages/kit/schema/theme/v1.json) and SDK `schema/theme/v1.json` matched byte-for-byte. The kit generation check, typecheck and 63 focused schema, tint, provider and variant tests passed.
- `internal/themepack` exercises palette resolution, chain depth (including cached parents), forward/missing parents, cycles, scheme mismatch and limits. Marketplace structural checks passed independently. `backend/pkg/plugin:TestThemeFamilyArchiveResolvesBeforePublishing` installed the real Fjord family, rejected a cyclic update and retained both old variants and the installed version.
- The registry CLI produced `bin/fjord-1.0.0.tar.gz` with just the manifest and family JSON. On the rebuilt ui-next server, Chromium and WebKit both selected Night and Dusk in Settings. Both rendered the child's accent override and the inherited link. No new native-desktop or production marketplace run was claimed for M2.

## M3 verification

- Host compiler and archive admission, marketplace structural checks, 114 kit tests and 305 terminal tests passed. Kit typecheck, generation freshness, API check and ui-next server build passed. Host and worker vocabularies matched byte-for-byte, as did kit and SDK schemas.
- Chromium and WebKit compared pre- and post-migration screenshots. The seven-hue Avatar story and a real terminal's 16 ANSI backgrounds matched for every built-in. Seven additional Chromium story screenshots matched: Meter, SwatchPicker, SourceChips, Timeline, TimeAxis, LogView and GraphCanvas.
- Both browsers installed or used the installed Fjord 1.1 pack, selected Dusk and printed an ANSI red background in a real shell. Each terminal screenshot contained 2,520 pixels of the overridden `#B48EAD`. The archive contains only `plugin.yaml` and family JSON.
- This verifies the token vocabulary, not every consumer. Status glyph refinements, graph/chart migration, focus/diff adoption and contrast auditing are not claimed here.

## M4 verification

- `Signal` is a binary-free pack containing only `plugin.yaml` and family JSON. Both Chromium and WebKit installed or used it on the real ui-next host. All seven `Status` and `PluginIcon` inks changed. A summary badge used the overridden ink and its parent tint.
- The independently bundled `fixture-a-ok` contribution declared `status-crashloop` as a refinement of `status-error`. Its actual list cell rendered Signal's `#F3A6E8`, then the plugin's light and dark defaults after switching themes. SVG path geometry stayed identical. The gallery also verified fallback to the parent ink when no default or override exists.
- 844 focused kit tests and 394 host UI tests passed. Host compiler/archive tests and marketplace admission passed; kit and SDK schemas matched. Typecheck (kit), API extraction, CSS lint, generation check and ui-next build passed.
- The separate `SEAM_PHASES=healthy` run passed the new installed-plugin glyph assertion, then failed its module-identity assertion: global `System.get(entry)` returned `undefined` at `seam.check.mjs:1275`. The dedicated two-engine smoke verified installed-plugin behavior independently. No full seam pass is claimed.
- Kubernetes base: `8a92d07bb905ee27bcb5f0bdcf131b5363b2b00a`. In the adjacent `theme-packs-kubernetes` worktree one mapping covers 41 native words across 12 lists. Lists and details preserve queued, active-progress and unknown-state behavior. The status-paint audit found no hard-coded status colors; legacy avatar color aliases are unrelated. 759 tests across 23 files, typecheck and host-pin compatibility passed. No live-cluster run.
- The host's Kubernetes pin is unchanged. Merge and vendor the host's new contribution contract before shipping a Kubernetes-specific named refinement. The pinned plugin's generic `CrashLoopBackOff` state still uses error paint.

## M5 verification

- Installed the binary-free `bin/signal-1.1.0.tar.gz` on the rebuilt ui-next host. Chromium and WebKit verified actual SVG strokes, fills, and backgrounds across all seven hues in GraphCanvas, Sparkline, Meter, LevelMeter, Timeline and Avatar. Chart grid and axis paint were checked independently from series paint.
- Graph checks covered live and historical canvas colors, step rings, normal, weak and dimmed connections, selected nodes and edges, and the weak connection's missing arrow. Replacing Signal with a test archive that kept its variant ID changed the mounted graph's edge and blue node without reselecting the theme.
- The shipped graph renderer is SVG. Component tests separately checked the optional engine's resolved palette and theme-revision notification. This is not a production WebGL or native-desktop test.
- 921 focused kit tests and 198 host UI tests passed. Kit typecheck, CSS lint, generator freshness, API checks and ui-next server build passed. No release or legacy UI changes.

## M6 verification and T1 closure

**Current:** The 141-role contract produces **zero errors and zero warnings** across all nine built-ins under 177 policies. The 21 informational findings are exemptions, not unresolved warnings. The separate protanopia, deuteranopia and tritanopia simulations also report zero advisories, down from 113. CI now rejects regressions in either set for built-ins. Warnings do not block third-party theme admission. [Resolution and reproduction](contrast-baseline.md).

**Informational findings reviewed:** All 21 come from inactive control text: NumberInput, form fields and menu items in seven standard palettes. No high-contrast pair is exempt. Both high-contrast palettes exceed 4.60:1 on all three surfaces. See the [policy rationale and measured ranges](contrast-baseline.md#informational-exemption-review).

The consumer review also found two uses outside this exception. Waiting and pending source chips now use normal selection ink. FilterList paints a label as disabled only when the control actually has `aria-disabled="true"`; a blank disabled reason does not dim an enabled control.
Chromium and WebKit passed the state checks at both supported viewports. A real Go-host Chromium session verified clock marks, readable labels and Space/click toggles with the installed fixture. Evidence: `.local/exemption-review/real-browser.json`. No new native or live-cluster run was performed for this review.

**Inheritance:** The TypeScript compiler and Go first-paint resolver preserve a curated built-in swatch until its derivation inputs change. All nine sparse plugin copies passed author CLI lint with no warnings. Setting running and healthy to identical ink triggered ordinary and simulated separation warnings in every palette.

**Warning-pass render checks:** All 49 previously failing pairs passed on native macOS WKWebView and in Chromium and WebKit at both supported viewports. Each run passed 116 pixel checks. Solarized Light ANSI black in the Settings gallery measured 9.11:1 after correcting inheritance, up from 1.59:1. Evidence: `.local/contrast-visual/warnings/corrected/summary.json`. These were settled opaque surfaces; terminal and syntax witnesses used the gallery, not live xterm or Monaco.

**Prior error-pass render checks:** Chromium and WebKit each passed 49 cases at 1440×900 and 29 at 1280×800. Native macOS WKWebView passed 37 cases across five themes, including 604 required contrast measurements and 229 pixel checks. Selected plugin logos retained their silhouettes in both high-contrast themes; inactive logos retained their brand colors. Results and screenshots: `.local/contrast-visual/final/`. These measurements cover settled opaque surfaces, not first-frame timing.

**Historical:** The following bullets record the original M6 baseline. After adding diff checks and before palette remediation, the audit reported 69 errors and 64 warnings.

- [Pair inventory](../../../packages/kit/tokens/contrastPairs.ts): 157 reviewed rules in 11 groups. One scheme-specific ANSI exclusion per palette leaves 1,404 evaluations across nine built-ins. The raw audit reports **71 errors, 62 warnings and 21 informational exemptions**. No built-in value or third-party admission rule was changed.
- The original gate recorded each pre-existing error. A negative control set Void text and control border to its island color. The gate rejected both the new 1:1 text error and the worsened, previously tracked border error. The exception inventory has since been removed.
- The checker measures unrounded WCAG 2.x ratios and CIE76 distances on opaque backing surfaces, including alpha layers. Chromium and WebKit rendered a custom form focus outline and inner border with independent theme colors. The invalid state retained its error ring.
- **T1 scope complete:** M3 verified role generation, contract upgrades and terminal output (T1.1–T1.3); M4 verified status refinements and audited the Kubernetes worktree (T1.4); M5 verified graph and chart paint (T1.5); M6 verified contrast measurement and regression tracking (T1.6). Completion means measured and gated, not that every palette meets every contrast target, or that a production release has shipped.

## M7 verification

- The generated kit, SDK and website schemas matched byte-for-byte. The website serves the schema locally as JSON; no production deployment was made.
- `@omniviewdev/kit/theme` runs without a DOM. Explicit author overrides inherit, including explicitly set tints; automatically derived colors recompute after source changes. Existing Solarized tint shares remain unchanged.
- The registry CLI packaged Arctic, Fjord and Signal 1.2.0. Each archive contains only `plugin.yaml` and one family JSON. The pure compiler accepted all four variants without built-in contrast exemptions.
- Real Chromium and WebKit computed styles matched audited alpha compositing over the window in opaque and forced-opaque modes.
- Native and server-tag material tests passed. A rejected same-ID edit cannot grant or revoke native glass. Revision tokens and per-installation lifetimes fence stale confirmations; native settings retain the requested material.
- The host retains the existing `data-ov-theme-revision` spelling. It serves the plan's `data-ov-theme-rev` purpose without introducing a second observer contract.
- `node ui-next/plugins/e2e/theme-live.check.mjs` verified graph edge `#8EACC8 → #F4CE70` and existing ANSI cells `#F57E84 → #FFC0DE`. The same canvas and terminal remained mounted. Both engines rendered bold italic Monaco comments and a 6px round control radius, then removed the installed sheet and returned to Void with zero root style writes.

## M8 verification

- Chromium and WebKit exercised `ListThemeFamilies`, compiled Signal in the host window, observed its linked save and removed it on disable. Both drew manifest `derive` and `refines` roles through pack overrides, light defaults and Void fallback.
- The live Wails cache was empty before selection. After selection and a linked edit, the cache matched the graph and ANSI paints. A forged, syntactically valid hex color was rejected. Disabling the owner invalidated the cache.
- Wails bindings were generated through `task bindings` against the host's pinned SDK. The runtime, Vite plugin, kit, API reports and ui-next server built. Remote audit policy tests verified binding and event coverage; cache mutation and material confirmation remain denied to view-only clients.
- The CLI packaged Signal as six byte-identical target archives, each containing only `plugin.yaml` and `themes/signal.theme.json`. CLI and marketplace tests also verified combined theme/visual packs and rejected undeclared, executable and oversized members. Building the CLI from source requires Go 1.27; data-only plugin authors do not need Go when using the built CLI.
- T3 delivered storage and bindings; T4.5 subsequently recorded cold starts. SDK publication remains a release step.

## Full-plan reconciliation

The numbered tasks and the narrative specify different levels of detail. The following checks supplement the milestone rows above:

- **T1/T2:** `shadow-color` is optional in contract-3 input. Existing complete 140-color packs still compile; generated palettes always have 141 colors. Chromium and WebKit showed unchanged shadow pixels across the nine defaults and repainted mounted DiffView and Monaco comparisons on override. Shadow geometry and opacity multipliers remain kit-owned.
- **T4/T5:** Rejected linked edits appear in Problems and the plugin log. Repair clears Problems and preserves last-good paint. Native macOS captures: `.local/author-reconciliation/native-linked-{syntax,contrast,repaired}.png`. Browser checks verified picker focus after variant removal, live high-contrast switching and editor repaint on the first animation callback. A blocked export names the failing contrast pairs.
- **T2/T6:** Both browsers painted all 141 roles. Both author binaries produced identical offline Linux previews across four variants. Seeded scaffolds preserve palette references; lint produces deterministic diagnostics and has a public schema asset.
- **T3/T7:** Both packagers, host install and preview, and marketplace validation reject executable or script content disguised as README or LICENSE. Registry previews are rendered from submitted colors, not trusted publisher screenshots. Direct submission, private sources and offline folder linking are documented in the [distribution guide](../theme-packs.md).
- **Scope:** The registry display surface is the ui-next marketplace. No separate storefront or legacy UI was changed. Team profiles share stable appearance IDs; they do not grant trust, distribute credentials or enforce a settings policy.

### SDK cutover: rendering evidence

Chromium and WebKit passed the targeted focus, ANSI, chart and gallery checks at both supported viewports. The broader log mock comparison still reports 34 color or geometry differences. The error-edge color predates the SDK change; the cause of the 8 px WebKit width difference is unverified. The table probe matched all 252 paint checks but also reported the [known fixture icon and observer errors](CV1.md). These are not passing full-page comparisons. No visual threshold was changed.

## Next dependency

The host implementation and exemption review [merged in #1078](https://github.com/omniviewdev/omniview/pull/1078). That merge did not release the desktop app or publish the companion repositories.

T1–T7 local evidence and capture limits are listed above. Native T6 captures are under `.local/t6-proof/screenshots/`. Native T7 captures are under `.local/t7-proof/screenshots/`: `09-private-verified-install.png`, `12-local-unsigned-install.png`, `14-final-verified-gallery.png`, and `16-final-changed-image-blocked.png`. The same native session recovered after valid bytes were restored. Browser controls and publication receipts are under `.local/t7-proof/`.

### Marketplace rollout

| Deliverable | Evidence and promotion gate |
| --- | --- |
| Theme decoder and author CLI | [SDK v0.39.0](https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.39.0) published. |
| Marketplace API and worker | [Marketplace #24](https://github.com/omniviewdev/marketplace/pull/24) is a rollout candidate, **not deployed**. Its ARM64 worker rendered offline as UID/GID 10001 without capabilities or privilege escalation. The default profile refused the render. The public health and plugin endpoints responded before rollout; neither proves theme support. |
| Registry CLI | [v0.0.4](https://github.com/omniviewdev/registry-cli/tree/v0.0.4) published from [registry-cli #1](https://github.com/omniviewdev/registry-cli/pull/1). Installed from the public Go proxy and verified `submit-theme --help`. The [candidate proof](https://github.com/omniviewdev/registry-cli/pull/1#issuecomment-7661036346) packaged six identical archives and submitted both supported packagers’ outputs to a loopback API. This is not evidence of production approval. |
| Desktop and private registries | A desktop release and live Linux/Windows credential-store verification remain separate. |

The released registry CLI packaged the host’s Fjord fixture into six identical archives (SHA-256 `a787de11a1335fd2fc073a052ce23dc51b132dc18c4a7ec65ac073dd9e6b1952`). Each contains only `plugin.yaml` and `themes/fjord.theme.json`.

**Hosted CI:** API and worker tests and lint, generated API contracts, UI tests, and test-report publication passed. The only failed check was the [Linux Worker Sandbox job](https://github.com/omniviewdev/marketplace/actions/runs/49036395111/job/150832373589), which never started. GitHub reported an account billing or spending-limit issue. Restore hosted runner access and rerun the gate; the local Docker result does not replace it.

**Production gates:** A cluster operator must approve and install `omniview/chromium.json` under the kubelet seccomp root on eligible nodes, then label those nodes `omniview.dev/chromium-sandbox=true`. The cluster render must succeed before replacing the worker. Dokploy needs its own sandbox canary before promotion. After deployment, submit through an authorized publisher, approve through normal review, then fetch and verify the signed gallery and image against the published archive. No production submission or approval has been made.
