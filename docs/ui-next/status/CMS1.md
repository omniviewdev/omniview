# Status: CMS1 (the Data tab of a ConfigMap and of a Secret)

- Agent: SecretConfigData
- Goal: a "Data" tab on the page of a ConfigMap and of a Secret of the Kubernetes plugin's new UI, better than Lens: one card for each key (name, size, content type found from the key and the content, syntax colours, copy, download, binary as hex and size), Secrets covered until a per-key Reveal and covered again when the tab is left, per-key editing in the host's editor, add, rename, remove and upload a key, a diff before the save, a save that carries the version it was made against and says plainly when the object changed under it, read-only with the reason for an immutable object and for a person who may not update, and a seam for a language for each key (and later a language server) in the editor.
- Worktrees: plugin `~/Repos/omniviewdev/worktrees/k8s-secret-config-data` (branch `ui-next/secret-config-data`, base `origin/feature/ui-next` 27c6e5e2); host (this file and its assets) `~/Repos/omniviewdev/worktrees/host-secret-config-data` (branch `ui-next/secret-config-data`, base `origin/main` b8f193626)
- Does not touch: the Overview sections of the four kinds (the Used by foundation owns them: `kinds/detail/overview.ts`, `view.tsx`, `useKindDetailPage.ts`, and the Details rows of `<kind>/detail.ts`).

## Log

- 2026-12-14: read AGENTS.md (host), the plugin's `kinds/README.md`, SEC1 (the Secret projection), the kit's `CodeEditor`, `DiffEditor`, `SensitiveValue`, `SecretInput`, the runtime's `ui/v2` entry and the Go side of Reveal and the editor actions.

## Findings that changed the plan

- **The plugin does not hold a Secret's values.** The brief said that if the person can read the Secret the plugin already has the data. It does not, by design (SEC1, `resourcers/projection.go`): every read (list, Get, live source, result of a mutation) sends each key's NAME and SIZE and nothing else. The one way to a value is `kubernetes.secret-value.v1` (one key, one press, a confirmation by the host). The Data tab of a Secret therefore reveals key by key through that action, never decodes anything it was not handed, and edits only the keys the person opened.
- **The new-UI runtime entry has no write.** `@omniviewdev/runtime/ui/v2` exports `callAction` and no `Mutate` (the old entry's `useResourceMutations` is not a name a new-UI plugin may import), so a page cannot send the SDK's `update` operation. The interim is a plugin backend action (a hidden editor protocol, like `kubernetes.scale-update.v1`). See "Backend catalog".

## Backend catalog

Class, where, evidence, interim. Plugin paths are in `omniview-plugin-kubernetes` at branch `ui-next/secret-config-data`.

1. **BLOCKER: the new-UI runtime entry has no write.**
   - Where: `@omniviewdev/runtime/ui/v2` exports `callAction` and no `Mutate`. `useResourceMutations` is in the main entry, which a new-UI plugin may not import (`ui/src/kinds/README.md`, import rules).
   - Interim: two hidden plugin actions, `kubernetes.data-update.v1` (`pkg/plugin/resource/editor_data_update.go:55`) and `kubernetes.data-access.v1` (`:118`), called with `callAction`.
   - Proper fix: a `ui/v2` mutate over the SDK's resource update, with the conflict result below.
2. **BLOCKER (design): the SDK update has no patch and no per-key merge.** Conflict semantics are the whole object's `resourceVersion` and nothing finer. A whole-object update needs every Secret value in the page, and the plugin sends none (item 3).
   - Interim: `dataUpdate` (`editor_data_update.go:416`) reads the live object, compares each key with the value the person saw (`base`), refuses with `status: conflict` and the key names when one differs, retries up to 3 times on an API conflict, and writes once with the typed clientset (`:331` Secret, `:366` ConfigMap; field manager `omniview`). `force` skips the compare for a key the person chose to keep.
   - Proper fix: an SDK `Patch` (merge patch per key) with a `resourceVersion` precondition and a typed conflict result that names the keys.
3. **WIRE (contradicts the brief): the plugin does not hold a Secret's values.** `resourcers/projection.go` (SEC1) projects `data` to `{key: {size}}`. The brief assumed the plugin has the data.
   - Interim: a value is read one key per press through `kubernetes.secret-value.v1` (`pkg/plugin/resource/editor_secret_value.go:36`), with the host's confirmation, and the page holds only the keys the person revealed or edited.
4. **TANGENTIAL: no save-file seam for the native window.** `SaveFileDialog` and `WriteFileContent(string, string)` are main-entry bindings (`packages/omniviewdev-providers/internal/main/App.d.ts:9,11`), and the second takes text, so it cannot write bytes.
   - Interim: a Blob download in browser mode; in the native window Download is disabled with its reason (`ui/src/kinds/data/files.ts`, `savingFiles`). Not verified in the native window.
5. **TANGENTIAL (kit): `SensitiveValue` has no highlight slot.** A revealed Secret value is plain monospace. A ConfigMap value is highlighted by the plugin's own tokenizers (`ui/src/kinds/data/tokens.ts`) and the `--ov-syntax-*` tokens.
6. **Open dependency: the certificate viewer.** `UsedByFoundation` did not build it (its PR 1 merged as plugin `ca8a8bd0`; PR 2 was not started). A PEM key shows its block chips (Certificate, Private key) and no link. No stub was added. When the viewer has an API, add a "View certificate" button on the non-private blocks that `detect.ts` returns for a key.

## Language seam (proposal)

- Each key has a language id (`languageOf` in `ui/src/kinds/data/languages.ts`: from the person's choice, the key's extension and the content). The kit `CodeEditor` gets it as its language; yaml and json use the kit's built-ins, which already have engine diagnostics, and `data-toml`, `data-ini`, `data-env`, `data-properties`, `data-pem`, `data-shell` and `data-xml` are definitions of the plugin.
- `LanguageService` (`diagnose`, `schema`, `complete`) is registered for a content type with `registerLanguageService`, and `useDiagnostics` feeds its markers to the editor. The `env`, `ini` and `toml` linters are services of that kind.
- Proposal: a language-server client, or a schema validator for a known key (for example a Prometheus or Helm values file in a ConfigMap), registers a `LanguageService` for a content type. A later step is a contribution point in the extension-points package, so another plugin contributes services without a change to this tab. The editor and the cards need no change for either.

## State at hand-off

Built, with tests:
- Go: the actions `kubernetes.data-update.v1` and `kubernetes.data-access.v1`, declared on `k8s:/secrets` and `k8s:/configmaps` when the API serves `get` and `update`. 62 subtests (`go test ./pkg/plugin/resource -run TestData`) and the package's full tests passed.
- TypeScript model in `ui/src/kinds/data/`: bytes, content, type detection and PEM blocks, tokenizers, language ids and services, entries, draft, line diff, save input and result, review, store, files.
- Components: `ValueView`, `EntryCard`, `EntryEditor`, `ReviewSheet`, `DataTab`, and the page source hook `useDataSource.tsx`. The tab is registered after Overview with `KindDetail.data` (`kinds/definition.ts`, `kinds/detail/page.ts`, `secrets/data.ts`, `configmaps/data.ts`). Overview files are untouched.
- Checks: 237 tests in `ui/src/kinds/data` (ConfigMap flows: cards, filter, copy, download, draft, add, rename, upload, review, save, conflict, live change, immutable, no access; Secret flows: covered values, reveal, re-cover on leave, edit after read, blind replace, remove, rename, conflict, refused and declined reads, required keys, immutable, no access). The whole UI suite passed (266 files, 7942 tests), `tsc --noEmit` is clean and eslint has no errors.
- Commits on the plugin branch `ui-next/secret-config-data`: `e1f2d949`, `cbe7930b`. Backup: `wip/ui-next/secret-config-data` on the plugin's origin.

Not done:
- No PR, CI run, CodeRabbit round, merge, pin bump or Pods cluster check.
- No run on the real host: no plugin build, no host server, no seeded namespace and no screenshots, so `CMS1-assets/` is empty.
- No Data tab section in `ui/src/kinds/README.md`.
- No test of the page source hook (a kind has the Editor tab or the Data tab, never both; the tab lists of the two pages) and none of the asynchronous path of `useDiagnostics`.
- The Go CI set was not run again after the last edit (`go vet ./...`, `go test ./pkg/...` without `-short`).
- The certificate viewer link (item 6).
- The native window (download, confirmation, editor) was never driven.

To resume: finish the three test and doc gaps, run the plugin's CI commands (`pnpm lint`, `pnpm test`, `pnpm test:scripts`, `pnpm build`, `go vet`, `go test ./pkg/...`), build the plugin (`hack/package.sh <version> darwin_arm64`) and the host server (`OMNIVIEW_UI=next task build:server`), seed a namespace on `kind-kind`, take the screenshots at 1440x900 into `CMS1-assets/`, then open the plugin PR against `feature/ui-next` and the host docs PR against `main`, merge the plugin first, bump `KUBERNETES_PLUGIN_REF` in `.github/workflows/ui-next-pods.yml` with `node scripts/ui-next-pods/pin.mjs`, run the Pods check and merge the host PR.
