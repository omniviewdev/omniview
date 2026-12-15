# Status: CMS1 (the Data tab of a ConfigMap and of a Secret)

- Agent: SecretConfigData
- Goal: a "Data" tab on the page of a ConfigMap and of a Secret of the Kubernetes plugin's new UI, better than Lens: one card for each key (name, size, content type found from the key and the content, syntax colours, copy, download, binary as hex and size), Secrets covered until a per-key Reveal and covered again when the tab is left, per-key editing in the host's editor, add, rename, remove and upload a key, a diff before the save, a save that carries the version it was made against and says plainly when the object changed under it, read-only with the reason for an immutable object and for a person who may not update, and a seam for a language for each key (and later a language server) in the editor.
- Worktrees: plugin `~/Repos/omniviewdev/worktrees/k8s-secret-config-data` (branch `ui-next/secret-config-data`, base `origin/feature/ui-next` 27c6e5e2); host (this file and its assets) `~/Repos/omniviewdev/worktrees/host-secret-config-data` (branch `ui-next/secret-config-data`, base `origin/main` b8f193626)
- Does not touch: the Overview sections of the four kinds (the Used by foundation owns them: `kinds/detail/overview.ts`, `view.tsx`, `useKindDetailPage.ts`, and the Details rows of `<kind>/detail.ts`).

## Log

- 2026-12-14: read AGENTS.md (host), the plugin's `kinds/README.md`, SEC1 (the Secret projection), the kit's `CodeEditor`, `DiffEditor`, `SensitiveValue`, `SecretInput`, the runtime's `ui/v2` entry and the Go side of Reveal and the editor actions.

- 2026-12-14: finished the tests of the page source hook and of `useDiagnostics`, the README section and the Go CI set; built the plugin and the host; seeded `cms1-demo` on kind-kind; shots in browser server mode and in the native app (the Reveal confirmation cannot be approved in server mode); opened plugin PR #402. Next: host docs PR, merge the plugin PR, pin bump and the Pods check.

- 2026-12-14: plugin PR #402 merged (squash `8c425cbd7193ed793ab0ff9d9b84d592eff52ea3`, CI green: Go build and vet, Go lint, Go test (race), UI checks; the first UI run failed on a copy-confirmation timer that outlived its card, fixed in the PR with a test). Pin PR #1172 bumped `KUBERNETES_PLUGIN_REF` to it (`pin.mjs` ok; merged as `a6825f578`) and superseded #1168; the "UI next Pods cluster check" run on that branch (49442357571) succeeded. Every check of #1172 passed except `Go checks`, which failed twice on `TestHostLaunchesPluginsThroughOneClientWithAutoMTLS`: `scripts/links/estate-eks-small/plugin.go:144` (L0, #1161) builds a go-plugin client and the test allows one. The same test fails on `origin/main` 9bef28536 when run locally, so the pin PR was merged with the owner's `--admin` squash and the failure is not this row's.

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

7. **TANGENTIAL (host): browser server mode cannot approve a native confirmation.**
   - Where: `docs/actions/README.md:42` (browser/server mode cannot approve); `kubernetes.secret-value.v1` declares a confirmation.
   - Evidence: in server mode (CMS1 run, 2026-12-14) Reveal answers `UNAVAILABLE` and the card shows "Couldn't reveal" (`CMS1-assets/secret-reveal-refused.png`); in the native app the confirmation window opens and Reveal works (`native-confirm.png`, `secret-revealed.png`).
   - Interim: none needed; a Secret's reveal is proven in the native window only, so the host cluster check cannot cover it.

## Language seam (proposal)

- Each key has a language id (`languageOf` in `ui/src/kinds/data/languages.ts`: from the person's choice, the key's extension and the content). The kit `CodeEditor` gets it as its language; yaml and json use the kit's built-ins, which already have engine diagnostics, and `data-toml`, `data-ini`, `data-env`, `data-properties`, `data-pem`, `data-shell` and `data-xml` are definitions of the plugin.
- `LanguageService` (`diagnose`, `schema`, `complete`) is registered for a content type with `registerLanguageService`, and `useDiagnostics` feeds its markers to the editor. The `env`, `ini` and `toml` linters are services of that kind.
- Proposal: a language-server client, or a schema validator for a known key (for example a Prometheus or Helm values file in a ConfigMap), registers a `LanguageService` for a content type. A later step is a contribution point in the extension-points package, so another plugin contributes services without a change to this tab. The editor and the cards need no change for either.

## Result

Plugin PR: https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/402 (base `feature/ui-next`). The branch holds the Go actions `kubernetes.data-update.v1`, `kubernetes.data-access.v1` and `kubernetes.secret-value.v1` (declared on `k8s:/secrets` and `k8s:/configmaps`), the model in `ui/src/kinds/data/` and the tab.

Checks run on the plugin branch (load average 9 to 28 on a shared laptop):
- `pnpm test` 268 files, 7,956 tests (237 in `ui/src/kinds/data`, and the page source hook `useDataSource.test.tsx`, the tab lists in `detail/page.test.ts` and the asynchronous path of `useDiagnostics.test.ts`); `pnpm lint` 0 errors; `pnpm typecheck` clean; `pnpm test:scripts` 46 pass; `hack/package.sh` builds the bundle and the Go binary.
- `go vet ./...` clean; `go test ./pkg/...` green (resource package 31 s); `go test -race -run TestData ./pkg/plugin/resource` green. The plugin's CI lint (golangci-lint on the changed lines) could not run here: the local binary was built with go1.26 and the module targets 1.27.
- A fault the new tests found: `detailPage(kind, resolve, withEditor)` listed the Data tab of a kind that also asked for the Editor, whose page has one source hook, so the tab would have had no content. The Data tab is listed only without the Editor.

### On the real host

Surfaces: **browser server mode** (Chromium through Playwright, 1440x900; host `OMNIVIEW_UI=next task build:server` from `origin/main` 2634d36e, a clean `HOME`, `OMNIVIEW_CHANNEL=feature-ui-next`, the plugin from `hack/package.sh`) and the **native macOS app** (`task dev:native-next`, WKWebView, window set to 1440x900 and captured with `screencapture -l`; the confirmation window pressed by a System Events click). Cluster: kind `kind-kind`, node v1.34.0, namespace `cms1-demo` (deleted at the end), seeded with ConfigMaps `storefront` (`app.yaml`, `config.json`, `.env`, `limits.toml`, `motd`), `assets` (text and a 96-byte binary), `release-info` (immutable) and Secrets `db-credentials` (opaque), `storefront-tls` (PEM pair made with `openssl`), `registry-auth` (`kubernetes.io/dockerconfigjson`), `pinned-token` (immutable).

| Shot (`CMS1-assets/`) | Surface | What it shows |
|---|---|---|
| `configmap-data.png` | browser | ConfigMap `storefront`: a card for each key, its type chip, size, lines, value in the colours of its type |
| `configmap-binary.png` | browser | text key and a binary key as a hex dump with its size |
| `configmap-edit.png` | browser | `app.yaml` in the host's editor, edited, with the unsaved bar |
| `configmap-review.png` | browser | the review sheet: the key, `108 B -> 109 B`, the editor's comparison, Back and Save |
| `configmap-saved.png` | browser | after Save: "Saved", the new text on the card; `kubectl get cm storefront` holds `port: 9090`, `timeout: 45s`, `level: debug` |
| `configmap-changed-under-draft.png` | browser | a `kubectl patch` of the same key under an open draft: "Edited" and "Changed in the cluster" on the card, Keep mine and Use cluster's |
| `configmap-conflict-review.png`, `configmap-conflict.png` | browser | Save pressed against the changed key: nothing written (the cluster kept the other writer's `port: 7000`, `level: warn`), the page says "Changed in the cluster, 1 key marked" |
| `configmap-immutable.png`, `secret-immutable.png` | browser | "Immutable, Read-only": Add key and Upload file disabled, Edit and Remove disabled on each card |
| `secret-hidden.png`, `secret-tls.png`, `secret-dockerconfig.png` | browser | every value covered, with its size; PEM chips on the TLS pair |
| `secret-replace.png` | browser | a key replaced without reading it: the masked field, which holds no copy |
| `secret-reveal-refused.png` | browser | Reveal in browser server mode: "Couldn't reveal" (the host cannot approve a native confirmation here, catalog item 7) |
| `native-confirm.png` | native | the host's Action Confirmation window: "Reveal a value from Secret db-credentials?" |
| `secret-revealed.png` | native | after the confirmation: `username` reads `shop_app`; `password` and `url` stay covered (Download of the covered keys is disabled) |
| `secret-recovered-after-tab.png` | native | after Overview and back to Data: `username` is covered again |

Also checked: the saved write landed (`kubectl` read after Save), and the conflict wrote nothing.

### Not verified

- Download in the native window (the icon is disabled by design, catalog item 4); Edit of a Secret key after Reveal, and the Secret review, in the native window (the browser run covers the blind replace only); Reveal of the TLS and dockerconfig keys.
- Windows and Linux; WebKit in browser mode (Chromium was used); Firefox.
- The Data tab itself in the Pods cluster check: that check does not open it.
- CodeRabbit: skipped on the plugin PR (auto review is off for a base other than the default branch), did not answer the `@coderabbitai review` request in 10 minutes (0 reviews, 0 comments), and was rate limited on this PR.
- The certificate viewer link (catalog item 6): no viewer exists.

## Dev tools

`/tmp/cms1-run/` (not committed): `seed.sh` (delete and recreate `cms1-demo` from `fixtures/` and `pki/`), `start.sh` (start and stop the server-mode host on a throwaway `HOME` with the plugin installed by directory; the pid is recorded), `lib.mjs` and `shots.mjs` (Playwright: open an object through the sidebar and the list search, the Data tab, edit one line of an editor with keys and no newline so that the editor's auto-indent does not alter it, review, save, conflict by `kubectl patch`, each scenario to its own PNG), `n.sh` (native window by System Events: click, key, `screencapture -l` of the window and of the confirmation window).
