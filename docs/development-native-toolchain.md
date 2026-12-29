# Isolated native WebView toolchain

Omniview uses unmodified Go/native Wails `v3.1.0`. Native isolation uses application identity and stock platform options; cleanup and workspace policy belong to Omniview. The genuine npm `@wailsio/runtime` remains exactly `3.1.0`, with the explicit checked-in dependency patch described below; no framework fork or patched Go-source build path is used.

Native workspaces require explicit SDK source: a workspace that selects no `plugin-sdk` repository builds against the published SDK in browser mode only, and `--mode native` is refused with `sdk_published_native_unsupported` (exit 2) until the native host build supports published modules.

Use Task entry points, or prepare an effective host module when selecting a local SDK:

```sh
GO_MODFILE="$(GOWORK=off GOFLAGS= go run ./scripts/hostmod/main.go \
  --root "$PWD" --sdk-source "$SDK_SOURCE")"
GOWORK=off GOFLAGS= go build -modfile="$GO_MODFILE" .
GOWORK=off GOFLAGS= go test -modfile="$GO_MODFILE" ./... -count=1
```

`SDK_SOURCE` must name the explicitly selected companion SDK checkout. Existing local SDK replacements are preserved; conflicting selections refuse. Pass `--host-modfile "$GO_MODFILE"` when an existing effective graph is the input. Never export host `GOFLAGS` to plugin builds: each plugin uses its own module and `GOWORK=off`.

Standalone effective mod/sum files live under ignored `.local/hostmod`; managed workspaces use their ledger-owned `toolsrc/hostmod` capability. Preparation does not copy framework sources. It refuses Wails replacements, unsafe output paths, and foreign output ownership. CLI caches separately hash immutable module templates and executables before reuse. `task host:prepare SDK_SOURCE="$SDK_SOURCE"` prints the effective modfile.

Standalone bindings remain `task bindings SDK_SOURCE="$SDK_SOURCE"`. In an
already-linked managed workspace, use `omniview-dev workspace bindings` while
stopped; it runs that canonical task through the owned graph producer, preserving
the selected SDK and build context. Direct standalone generation can invalidate
managed output receipts; use the explicit preserve-first reconciliation described
in [the CLI guide](development-cli.md#managed-bindings-and-explicit-producer-reconciliation)
instead of adopting or deleting changed output. Tasks select the Wails CLI from
the root Go pin rather than trusting an ambient `wails3`. Never run raw binding
generation or build the Vite plugin before the runtime package.

## Linking a history provider

The graph history (`backend/pkg/graphhistory`) has no implementation in this repository. A build records and reads history only when it links a **history provider**: a Go module whose root package registers an implementation with `graphhistory.Provide` from its `init`. A build without one works as it always did (no history, and the pages and Settings say so). Linking one records every connection while it is connected, with no visit to Settings: **Settings → Resource history → Recorded connections** has a mode (**All**, the default, or **Chosen**, which records only the connections turned on) and a switch for each connection (in All it leaves one out), and a profile that chose connections before the mode existed keeps recording only those. **Settings → Resource history → Enabled** (drawn by the new UI, as is the page) turns the whole history off, whatever else is set: nothing is recorded or read, the history files are left alone, and the switches of the connections are drawn off. It is on until a person turns it off, and it is the only way to turn the history on again.

No tracked file names a provider (`internal/repolayout/history_provider_test.go` holds the tree to it), so a clone with nothing configured builds, tests and lints exactly as it always did. A build that wants one names it, and `scripts/hostmod` links it from outside the tree.

| Variable | Meaning |
| --- | --- |
| `OMNIVIEW_HISTORY_PROVIDER_DIR` | The absolute path of a checkout of the provider module. Its `go.mod` names the module. The `replace` directives of that `go.mod` that point at local directories (a provider developed beside its libraries) apply too, because Go ignores them outside the main module; one that replaces the framework, the plugin SDK, a module this host replaces, or a module this `go.mod` requires (unless this `go.mod` replaces it by the same directory) is refused. |
| `OMNIVIEW_HISTORY_PROVIDER` and `OMNIVIEW_HISTORY_PROVIDER_VERSION` | The module path, and the version, commit or branch to download with the Go toolchain's own settings and credentials: `GOPRIVATE`, `GONOSUMDB` and `GONOPROXY` for a private module, and your git configuration and agent for SSH. The module's own `go.mod` must resolve without its `replace` directives. |

Name them in the environment of the build, or write `KEY=value` lines in the untracked file `.local/history-provider.env` of the host checkout. `scripts/hostmod` and the development supervisor read that file, and only those three keys of it: nothing else in it reaches a task, a build or a test. A variable of the environment wins over the file, and an empty variable is a choice: `OMNIVIEW_HISTORY_PROVIDER_DIR= task build` builds without the provider the file names. With none named nothing changes. The builds that link one are `task build` and the tasks built on it (`task package`, `task dev:native-next`) and `task dev`. The checks (`task check:*`) and the bindings never link one. A build that links one says so in a line of its output, for example `hostmod: history provider: linking the checkout /path/to/provider`, and ends with two proofs about the binary it made: that it lists the provider among its dependencies, and, when this machine can run it, that the provider registered itself. For the second the binary is run once with `OMNIVIEW_HISTORY_SELF_CHECK=1`, which makes `main` print `history-in-build=true` or `history-in-build=false` and end before it starts anything. `go run ./scripts/hostmod/main.go --root "$PWD" --verify-binary bin/Omniview` makes both proofs for any binary, with the same variables in its environment.

A development workspace builds the host in a checkout of its own (a Git worktree of the collection). The file is read from that checkout, and a file there makes `workspace remove` refuse the checkout for its ignored changes: for a workspace, name the provider in the environment of `task dev`, which the supervisor and everything it starts inherit, and keep the file for the checkout you run `task build` in.

How it is linked, and what that means for you:

- `go run ./scripts/hostmod/main.go --root "$PWD" --link-history-provider` writes `history-provider.mod`, `.sum`, `.overlay.json` and `.go.txt` beside the plain files in `.local/hostmod` (or the output directory of the workspace) and prints the module file. A build passes it as `-modfile` and the overlay beside it, under the same stem, as `-overlay`; the overlay adds one file to the root package, a blank import of the provider. Nothing is written into the tree, `go.mod` and `go.sum` stay as they are, and `GOFLAGS`, `GOWORK` and the tags are left alone. A tree that holds a file `history_provider_link.go` at its root is refused: that is the place of the link.
- `go mod tidy` runs with the overlay in view, so the requirements and checksums cover every platform: the build is `-mod=readonly` and cross-compiles as the host does. A provider may add modules to the build and may not change the version of one this `go.mod` requires, nor its Go version, nor the code of one: the host is tested in public with exactly that set. If the provider needs a newer module, require it here.
- The provider is compiled against the seam of **this tree** (`backend/pkg/graphhistory`), not against the commit of the host its own `go.mod` was developed with: that requirement names the main module, and Go ignores it. A change of the seam that the provider has not followed fails the build of whoever links it, and nobody else's.
- A provider from a checkout, or from a version that can move (a branch), is not fingerprinted by the supervisor, so `task dev` builds the host again each time it starts instead of reusing the last binary; the Go build cache decides what that costs.

### Official desktop releases

Stable, nightly and promoted feature builds require graph history. The shared desktop workflow checks out a pinned provider after frontend generation, links it into the desktop only, and verifies the dependency before packaging. Native binaries must also pass the registration self-check. On macOS the workflow inspects both slices and runs the native one. Local builds, bindings, the developer CLI and public PR checks do not need private access.

The `desktop-history` GitHub environment restricts access to approved release refs. Set `HISTORY_REPOSITORY` to the owner/repository, `HISTORY_COMMIT` to the full commit SHA, `HISTORY_ADAPTER` to the adapter module directory, and `HISTORY_CHECKOUT_KEY` to a dedicated read-only deploy key. Approve only trusted release branches and version tags. A missing pin, checkout, overlay or registration must block publication; do not retry without the provider. When rotating the pin, keep the previous revision available until running builds finish.

The environment `telemetry-build-credential`, which only the signing job uses, holds `INGEST_BUILD_CREDENTIAL_KEY`, an Ed25519 seed that signs the telemetry build credential (`build/credential/sign.mjs`) and nothing else, and the variable `INGEST_BUILD_CREDENTIAL_PUBLIC_KEY`. Every desktop build needs both. Give this environment the same deployment refs as `desktop-history`. The telemetry gateway must list the public key before a build that uses it is released. See `docs/homelab.md` in `omniviewdev/telemetry-ingest-transport-service` for the rotation.

## CI image maintenance and runner choice

`.github/ci/Dockerfile` owns the system package recipe. `ci-image.yml` rebuilds
it weekly, on recipe changes to main, and on manual dispatch. Only trusted
publication jobs can write GHCR; pull requests only build and smoke the image.
Consumer jobs authenticate with their read-only `GITHUB_TOKEN`; no stored
registry secret is required. The package must inherit Actions access from this
repository, including read access for PR jobs. The initial image must be
published before consumer jobs can start. Public visibility is optional and
allows anonymous local pulls; GHCR packages are private on first publication.

Container jobs use shell `$GITHUB_WORKSPACE` and `$RUNNER_TEMP`, not the host
paths from expression contexts. Before root-level checkouts, native jobs align
the fresh checkout mount's owner with the container user. This retains Git's
ownership checks and normal VCS stamping without wildcard `safe.directory`
exceptions or recursive ownership changes.
Docker's `--init` reaps orphaned compiler/browser children. Without it, the
runner's keepalive process becomes PID 1 and zombie processes can keep owned
process groups present after teardown. Do not weaken group-exit assertions.

The tag `ubuntu24-v1` is no longer rebuilt. New images carry an immutable tag `ubuntu24-<yyyymmdd>-<sha7>`, are rebuilt weekly and when their inputs change (`.github/workflows/ci-image.yml`), and `.github/ci/image.lock` records the digest in use. Job setup logs
record the resolved digest; retain that digest when comparing timings or
diagnosing image regressions. Change the major image tag for incompatible
toolchain changes. Update the image's Playwright pin with the root `package.json`;
the publisher checks the versions agree. A failed rebuild leaves the previous
published image available. Do not cache APT databases or installed system paths.
The image includes `zstd` so Actions caches use their normal fast compressor
instead of a gzip fallback. Changing compression also changes the cache version,
so the first image-backed run may need a cold population.

Standard hosted containers preserve a clean VM boundary without owning runner
patching, registration, autoscaling, cleanup or idle capacity. Image pulls and
Go/pnpm linking still cost time; no speedup number is assumed without job data.
If container pulls become the bottleneck, GitHub's
[larger-runner custom images](https://docs.github.com/en/actions/how-tos/manage-runners/larger-runners/use-custom-images)
can preinstall the same recipe in a VM. They require organization setup and
paid runner/storage capacity.

Self-hosting is an alternative only with disposable, one-job runners created
from a patched immutable image. Never run public PRs on a persistent runner
with secrets or access to internal services. GitHub documents the
[self-hosted runner security risks](https://docs.github.com/en/actions/reference/security/secure-use).
Use separate trusted image builders and untrusted PR runner pools, deny access
to cloud metadata and internal networks, and destroy each VM after its job.
That operational cost is not justified by the supplied package-install failure
alone.


## Declared npm Call settlement patch

`pnpm-workspace.yaml` declares `patches/@wailsio__runtime@3.1.0.patch` for the exact published npm package. The patch makes its Call response callbacks settle only their own still-registered resolver record. Cancellation removes that ownership while still sending the existing native CancelCall request; a later response cannot reject an already-canceled promise or touch a newly reused call ID. Ordinary errors and successful void results remain unchanged. The generic CancellablePromise late-rejection policy is not weakened. Cancellation also hangs up on the cancelled call's own request: the default transport's `fetch` takes the call's `AbortSignal`, which is aborted after the CancelCall has been sent (the host cancels a call only on that CancelCall; a hung-up request does not cancel it). The host answers a cancelled call with an error, HTTP 422 with code CANCELLED, that nothing reads, and a browser reports an answered 422 as a response and a console error. An aborted fetch is neither a response nor a console error, but it is a `requestfailed` event (`net::ERR_ABORTED` in Chromium, `cancelled` in WebKit), so a 422 CANCELLED that an audit sees is not an answer to a call the page cancelled, and an audit that counts `requestfailed` for `/wails/runtime` meets the page's own cancellations there. None of ours does: the seam and the Pods check read `response` events, and the application e2e fixture only records `requestfailed` into its attached `browser-errors.json`.

Native pnpm 12.14.0 generates and verifies the patch hash in `pnpm-lock.yaml`. Managed composition rebases and fingerprints the declared patch through its existing policy/source-hash path; never edit installed packages, caches or generated receipts. The post-install `node --test scripts/wails-call.test.mjs` regression imports the actual resolved package and uses strict isolated processes, not a Call clone or global rejection filter. Keep the patch until a genuinely corrected upstream release is selected and verified.

Managed source fingerprints bind the raw patch bytes; native scalar-lock hashes use CRLF-to-LF-normalized patch bytes. Raw-byte changes still invalidate source ownership even when their normalized native hash is unchanged.

This npm package owns application binding calls in development and production. The Go-embedded `/wails/runtime.js` used by separate MCP/dev surfaces is not modified by this patch and is not claimed fixed. Go/native Wails pinning, replacement refusal, native cancellation and cooperative cleanup remain stock. P04 still requires its integrated Wails cancellation/cleanup acceptance; this declared patch alone does not certify it.

Stock macOS startup uses the immutable `CFBundleIdentifier` and WebKit's default persistent store, not a UUID-store option. The removed UUID-selection requirement no longer imposes macOS14; older operating systems still need their own runtime verification. Windows retains stock `Windows.WebviewUserDataPath`.

Plain Go commands do not automatically select an unpublished companion SDK or consume generated alternate modfiles. Use the explicit module commands above or SDK-aware Tasks while developing against local SDK source. Ordinary published-dependency builds do not require framework preparation.

Implementation ownership: `backend/host` composes startup and retains profile-lock ordering; `internal/hostruntime` owns Wails/platform configuration, native-store removal and server asset policy; `internal/devcontrol/host` owns control-service registration, lifecycle and observed endpoints. `internal/instance` remains native-independent so the workspace CLI can share profile policy. The descriptor is held by `instance.Live`, which is not bound to the page; control receives its snapshot callbacks rather than an exported mutation API.

macOS release, nightly and feature channel artifacts are built by `build/darwin/build-universal.sh`; a pull request has no macOS build. The script builds CGO-enabled arm64 and amd64 executables, combines them, and verifies both slices before publishing the output. Bundle metadata is stamped in the staged app before signing: the numeric SemVer core becomes `CFBundleShortVersionString`, and the workflow run number becomes Apple-valid `CFBundleVersion`. Source plists are not rewritten by CI.

Homebrew publication uses named macOS release symbols, such as
`depends_on macos: :monterey`, rather than deprecated comparison strings.
The updater migrates legacy lower bounds, keeps supported stricter major-release
policies, and refuses constraints it cannot represent without weakening eligibility.
Patch-level minima at or above macOS 12 require explicit tap-policy review.
Actual install, upgrade, CLI-link, and uninstall checks run on disposable macOS
CI machines before desktop publication; do not run them against a user's Homebrew.

## Stock native storage

This unreleased feature has no legacy transition or compatibility path. Every development instance uses the current stock storage model. Display-name edits preserve the workspace UUID and native application identity.

macOS `workspace remove --delete-state` uses the verified complete original same-ID application bundle and an Omniview-owned Apple bridge to clear that application's default store. Cleanup runs on the main queue after `ApplicationStarted`, retains inherited profile/state guard descriptors through completion, and records no success after timeout or refusal. Completion returns off the native main queue so shutdown cannot deadlock it. No guessed WebKit paths or Wails source patches are used.

Browser runtime preparation creates runtime/temp resources without creating native storage roots. Production channel singleton and development root/profile locks are unchanged.

Linux uses `dev.omniview.workspace.w<UUID-without-hyphens>` for both stock application and program identity. Only the native host's **pre-exec** environment selects `XDG_DATA_HOME=<UUID profile>/webview/data` and `XDG_CACHE_HOME=<UUID profile>/webview/cache`. Direct native execution must carry the complete managed startup environment, including valid original-root restore metadata; supplying isolated roots alone would lose plugin/tool credential contexts and is refused. Use `workspace up --mode native`; the app never sets XDG isolation after native initialization. HOME, XDG_CONFIG_HOME, XDG_RUNTIME_DIR and desktop/session variables remain unchanged. Original absent/empty/populated data/cache values are restored for plugin, Go/Node build-tool and terminal children; malformed metadata refuses those launches. Supervisor and source-tool environments remain unchanged.


## Managed plugin Unix transport

General plugin `TMPDIR`/`TMP`/`TEMP` remain UUID-profile-private. Managed go-plugin RPC uses a separate short `PLUGIN_UNIX_SOCKET_DIR`, because Unix socket pathname limits can be exceeded by a valid long HOME plus UUID runtime path. The supervisor selects canonical OS temporary storage when it fits, otherwise a short canonical `/tmp` namespace; it exclusively creates the `0700` directory rather than adopting a developer-supplied path.

A private generation record and matching marker bind the namespace to the workspace UUID, generation, captured supervisor identity, UID and directory identity. Cleanup waits for managed and host process groups to be disposed; unresolved, malformed or foreign ownership proof blocks destructive profile removal. Missing-root cleanup must finish external-parent synchronization before retiring the durable reference. Production/direct hosts do not gain a dependency on a managed-supervisor record.

The plugin launcher passes the complete sanitized child environment with go-plugin's `SkipHostEnv: true`. This is required: go-plugin otherwise appends the raw host environment after `cmd.Env`, allowing inherited socket-directory/group or process-bridge values to override validated selections. Ordinary environment entries and UUID-private general temporary-directory settings remain available; go-plugin still injects its handshake/protocol variables. Do not shorten HOME or substitute a shared general temporary directory to fix RPC socket length.

Darwin and non-root Linux component checks exercise real Unix socket nonce exchanges with long HOME paths, independent profiles, foreign-replacement refusal and durable cleanup retry. Linux also exercises the actual exclusive-rename kernel boundary; Windows cross-compilation is not runtime proof. Managed native plugin RPC readiness is a separate integration claim; the direct native boundary below does not establish it.

## Stock native host verification

On macOS27 arm64, two actual named Omniview workspaces ran concurrently against the pinned stock revision. Authenticated MCP reached both `wails://localhost/` shells and actual `AppService.GetInstanceInfo` bindings, matching workspace UUIDs, generations and display names.

Independent localStorage, IndexedDB and durable settings survived Alpha restart with the same UUID and a new generation. A duplicate native profile launch was refused. Stopped display-name rename preserved profile/storage identity. Public `down`/`remove --delete-state` removed Alpha while live Beta retained its state; both owned workspaces and state roots were retired.

This full-host check selected no plugins and used native MCP JavaScript/binding roundtrips, not native pixel capture or user-input automation. It did not rerun the production singleton channel or establish cookie persistence, older-macOS, Windows or full Linux host behavior. Linux engine-mechanism evidence and browser/plugin integration have separate verification boundaries.

### Linux engine-mechanism verification

Disposable Linux arm64/Xvfb runners exercised real GTK3 and GTK4 WebKit engines: concurrent profiles and two windows per profile, localStorage/IndexedDB restart, stopped Alpha purge with live Beta intact, reset persistence, actual data/cache placement, and unchanged HOME/config/runtime/desktop sentinel paths. The runner used Go 1.26.9 and WebKit 2.54.0.

GTK3 passed with WebKit sandboxing enabled. The container prohibited bubblewrap user namespaces for GTK4; an explicit test-container-only sandbox-disabled run passed both engines. That exception is not an application configuration or a production sandbox claim. These are mechanism checks, not full Linux Omniview, Wayland, GPU, native pixel or Windows runtime proof.

## Stock browser host verification

An actual server-mode Omniview host reached build, Vite, RPC and controller readiness for both Kubernetes and Workspace Probe against the stock pin. Chromium rendered the named development chip/title, host-confirmed instance details with UUID/generation/state/repositories/endpoints, and both plugin status indicators. The Workspace Probe page rendered and its increment button visibly changed the local count to `1`; browser screenshots captured the actual surface.

## Framework boundary

Application names, UUID derivation, bundle/desktop identity, ownership, profile locks, production single-instance behavior, request policy, and purge authorization stay in Omniview. Do not add framework APIs to encode workspace policy.

Stock Wails wraps the server mux with its Host guard and checks runtime/WebSocket origins. Omniview's existing asset middleware adds stricter document/RPC provenance and framing policy, followed by boot identity and plugin/default asset dispatch. Outer health, custom.js and event/stream WebSocket routes do not pass through asset middleware. MCP and control have independent listeners and authentication. Loopback browser provenance is not authentication of arbitrary local clients.

The old `ServerOptions.Middleware`, UUID-store selection, and Linux explicit-session additions are removed rather than maintained as compatibility paths. Linux cookie persistence remains the stock default; isolation does not enable it incidentally.

### Stock-Wails feasibility probe

Before cutover, disposable applications exercised both stock beta.29 and the current pinned revision on macOS27 arm64. Two signed bundles used the same executable basename, Wails application name, and `wails://localhost` origin. Separate localStorage/IndexedDB markers survived independent restarts. Application-owned public default-store cleanup worked both with and without a window; Alpha reset while live Beta retained its marker.

The pinned stock server passed 17 HTTP/WebSocket checks, including bound-method mutation/read, rejected foreign-Origin mutation with unchanged state, hostile-Host rejection, real upgrades, and binary stream echo. Chromium exercised the bound counter and captured its surface. The beta.29 comparison accepted the foreign mutation and hostile Host; removing browser policy while retaining beta.29 is unsafe.

These are mechanism probes, not proof of every full-host lifecycle or platform. Event upgrade alone is not event-delivery evidence. No native pixels, cookie persistence, older-macOS runtime, or Windows runtime claim follows from them. Full migration evidence belongs to the implementation plan's verification record.

### Future upstream work

No Wails-native extension is required for this workspace model. If a new native requirement genuinely exceeds stock capabilities, first demonstrate that gap independently of Omniview policy. Wails requires a [proposal-only WEP draft PR](https://github.com/wailsapp/wails/blob/a90f7e7f50bf3d7db5552fcaf9eeec6fd3d4e626/v3/wep/README.md), at least two weeks of feedback, and recorded acceptance before an implementation PR. Follow its [contribution guidance](https://github.com/wailsapp/wails/blob/a90f7e7f50bf3d7db5552fcaf9eeec6fd3d4e626/CONTRIBUTING.md); do not add native framework patches to implement workspace policy. The declared npm Call bug fix above does not add a native workspace-policy API.

### Native API references

- Apple: [default persistent store](https://developer.apple.com/documentation/webkit/wkwebsitedatastore/default()) and [public website-data management](https://developer.apple.com/documentation/webkit/wkwebsitedatastore).
- GLib: startup-selected [data](https://docs.gtk.org/glib/func.get_user_data_dir.html) and [cache](https://docs.gtk.org/glib/func.get_user_cache_dir.html) roots.
- Wails: [server routing](https://github.com/wailsapp/wails/blob/a90f7e7f50bf3d7db5552fcaf9eeec6fd3d4e626/v3/pkg/application/application_server.go) and [stock options](https://github.com/wailsapp/wails/blob/a90f7e7f50bf3d7db5552fcaf9eeec6fd3d4e626/v3/pkg/application/application_options.go).

