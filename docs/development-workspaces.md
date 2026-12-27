# Development workspaces

The host-owned CLI manages independent Git worktrees, one pnpm workspace per feature, isolated development profiles and persistent launch supervisors. Commands below replace manual developer-settings dialogs and global links. Runtime/platform acceptance is recorded separately; source implementation is not proof that every native, plugin and HMR combination has passed.

The browser development-status banner stays above the bottom status bar and does
not intercept input. Notification history, terminal controls, and underlying
application actions remain usable while development status is visible.

The [workspace roadmap](development-workspaces-roadmap.md) records research decisions, repository routing, ordered parallel work packets, exercised evidence and remaining acceptance gates.

## Check launch prerequisites

Creating a workspace without `--start` remains useful for source editing and does
not require launch evidence. Before launching, run:

```sh
"$DEV" workspace preflight FEATURE --root "$COLLECTION" --json
```

Preflight reports all missing launch inputs together and exits 3 when blocked.
Supply `--link-evidence /path/to/probe.json` with a successful pinned protocol
probe, or leave it to `workspace up` and `workspace create --start`, which derive
it when none is supplied, saved or stored (the evidence paragraph below).
Saved launch options and retained protocol evidence are reused.
Selecting `--repo plugin-sdk` is optional. Without it the workspace is in
published SDK mode: the host and each plugin build against the plugin SDK release
their own `go.mod` declares (a released tag at or above the controller's pinned
SDK; see the CLI guide), and preflight reports each consumer's declared
requirement as `unresolved` in its `sdk` object. Select `--repo plugin-sdk` to
build every consumer against explicit SDK source instead; native mode requires it.

Preflight runs no installs, no network, no writes and no process; in published
mode it reads the Go environment file (`GOENV`, default `<user config dir>/go/env`)
and reports a non-empty `GOFLAGS` there, so the refusal appears at preflight as
well as at launch; module-cache integrity, checksums and capability are verified
only at launch. A ready report covers
launch inputs only; launch still validates source identity, strict peer dependencies,
and runtime compatibility.

## Bootstrap the local CLI and sources

Use the bootstrap-aware Task entry point. Ordinary bootstrap consumes the published SDK version declared by the host's `go.mod`. For local SDK development, `SDK_SOURCE` is explicit: there is no inferred sibling replacement, global `go.work`, global `GOFLAGS`, package upgrade or canonical-source mutation.

Task first runs a standard-library-only bootstrap entry. It selects explicit SDK source, or the exact SDK repository linked by an enclosing workspace whose canonical host directory matches this checkout; otherwise it uses the declared published module. Local-source preparation uses a private temporary module and refuses ambiguous, escaping or conflicting selections. The full CLI independently validates the manifest, profile and source/cache authority. Temporary preparation is removed after bootstrap exits; the immutable CLI and its owned cache remain managed by the full bootstrap.

Current host/UI/plugin/probe manifests pin **pnpm 12.14.0**. Install the native executable on PATH, or explicitly export `OMNIVIEW_PNPM_EXECUTABLE=/canonical/absolute/native/pnpm` when an existing agent process still sees an older shell/Corepack installation. The managed launcher validates the actual version and does not downgrade the global installation. Node is still needed by application build scripts; native pnpm itself is not a Node entry point.

An installed Homebrew formula can be available even when an already-running agent has no `pnpm` command on PATH. Select its canonical executable without installing another version or changing global links:

```sh
export OMNIVIEW_PNPM_EXECUTABLE="$(realpath "$(brew --prefix pnpm)/bin/pnpm")"
export PATH="$(dirname "$OMNIVIEW_PNPM_EXECUTABLE"):$PATH"
```

The pnpm12 workspace policy retains 24-hour release-age protection (`minimumReleaseAge: 1440`), with immediate registry updates exempted only for `@omniviewdev/*`. Managed composition rejects conflicting release-age settings rather than silently disabling protection. Linked source worktrees do not require newly published registry versions. Strict peers, exact manager pins, frozen-lockfile verification and managed `--ignore-scripts` remain. Non-auth `.npmrc` settings live in workspace YAML; native12 lockfile metadata remains package-manager-owned.

Standalone installs allow the reviewed `esbuild` and `protobufjs` lifecycle
scripts. Like the Kubernetes frontend, the host explicitly denies
`unrs-resolver`'s fallback installer: its pinned optional platform package ships
the native ESLint resolver binding. Do not disable ignored-build failures or
approve every dependency script; managed installs still use `--ignore-scripts`.

Choose source refs that satisfy the actual peer contracts: compare the host's `packages/omniviewdev-runtime/package.json` with the selected UI's `packages/base-ui/package.json`. A checkout can lag an existing compatible release tag. Select compatible released source while preserving feature changes; do not invent a package version or weaken peer validation to make an older source pass.

The frontend cohort consumes `@omniviewdev/base-ui` `~0.15.0`, `@omniviewdev/ai-ui` `~6.1.9`, and `@omniviewdev/editors` `~6.2.0`. Runtime `0.30.2` supports base-ui peers `~0.14.0 || ~0.15.0`, allowing existing plugins to remain compatible during staged upgrades; the host and updated consumers select `0.15.0`. Its Vite-plugin cohort shares the standalone `@omniviewdev/base-ui/metrics` entry. Keep React 19.3 and TanStack Table 9 compatible across host and plugins.

Canonical E2E and whole-app profiling consume UI packages from the host lockfile.
Previous `0.14.x` base-ui source cannot satisfy this frontend cohort. Keep each
branch's package dependencies compatible with its actual package contracts.

The owned `e2e/fixtures/workspace-probe/ui` frontend is also a public registry
consumer. Its manifest and pnpm12 lockfile must select the released base-ui,
runtime and Vite-plugin cohort; source linking during canonical E2E does not
prove those public versions exist. Regenerate its lockfile from the registry
only after publication succeeds, without workspace links or local package
overrides. Keep the frozen producer source unchanged when updating this fixture.

Runtime UI preflight checks the host, selected plugin frontends, and linked shared
packages. Other discovered workspace packages, such as standalone comparison or
benchmark apps, retain their own dependencies; their private UI libraries do not
become host-shared dependencies. Selected runtime consumers must still migrate
legacy UI, MUI, and Emotion dependencies to the supported base-ui contract.

The generated package root is `$COLLECTION/workspaces/<feature>`, above its host/UI/plugin worktrees. Managed native12 commands keep the actual consumer cwd/argv while enforcing this root through `PNPM_CONFIG_WORKSPACE_DIR`. Source configs/lockfiles remain standalone; compatible policies and locked registry resolutions are reconciled explicitly, and conflicts refuse mutation. Do not hand-edit generated root files or run independent plugin installs inside a managed feature.

Changing a source patch declaration can require regenerating that source
workspace's standalone lockfile before managed refresh. A stale scalar-patch
refusal identifies the exact lockfile and prints a lockfile-only repair command.
Use the canonical native pnpm version selected by `OMNIVIEW_PNPM_EXECUTABLE`, not
the managed launcher. The printed command verifies the pinned version, selects
the exact standalone directory, overrides inherited workspace-directory aliases,
and uses `--lockfile-only --ignore-scripts --no-frozen-lockfile`. This explicit
source-lock reconciliation does not install or reset managed dependency trees.
Run managed refresh after reviewing the resulting source lockfile change.

The host workspace includes its packages and E2E tooling; host TypeScript projects own `ui/` and `packages/`, not external plugin repositories. Each plugin's own project owns its dependencies, aliases and tests. Managed features add only explicitly selected plugin repositories; unrelated checkouts must not change host compilation or dependency resolution.

For standalone frontend checks, build providers, runtime, then the Vite plugin
before type-aware linting; workspace imports need the runtime's declarations.
The host declares its own interaction-test dependencies rather than relying on
the UI repository's managed install. The `UI checks` check aggregates parallel
jobs; component tests run in the job `UI component tests`, which has its own
frozen install and builds the workspace packages first.

Workspace Probe's independent bootstrap pins select published base-ui `0.15.0`
and runtime/Vite plugin `0.30.2`. Regenerate its manifest and lock together only
after the target runtime/shim cohort publishes, then verify a standalone frozen
install and production build. Managed composition still resolves actual UI/runtime
imports from selected source; linked builds do not prove registry compatibility.

```sh
# Run from the host checkout containing the workspace implementation.
DEV="$(task --silent dev:cli:build)"

"$DEV" workspace init --root "$COLLECTION" \
  --source "omniview=$HOST_SOURCE" \
  --source "ui=$UI_SOURCE_OR_BARE_REPOSITORY" \
  --source "plugin-sdk=$SDK_SOURCE" \
  --source "plugin-a=$PLUGIN_A_SOURCE" \
  --source "plugin-b=$PLUGIN_B_SOURCE" \
  --source-ref "plugin-sdk=v0.15.0" --json
```

Each source is an explicit local normal or bare Git repository. Use repeatable `--source-ref ID=REF` and `--source-directory ID=DIRECTORY` when defaults differ. Plugin IDs are read from committed `plugin.yaml` at the selected ref, never inferred from a directory name. Selected host refs must contain the tooling; creating a worktree does not copy uncommitted host changes from another checkout.

Register every repository/plugin source needed by the collection up front. Registry source mappings are deliberately immutable: repeating the same initialization is allowed, but changing or adding mappings returns `registry_exists` with conflict exit4 and leaves the existing registry intact. Initialize another collection for a different source set; `workspace edit --add-plugin` selects an already registered plugin, not a new repository registration.

Selecting the `plugin-sdk` repository is optional. With it the workspace is in source mode (required for native): select a source compatible with the host's declared SDK dependency; workspace builds observe the checkout's HEAD and source digest, including dirty edits, to bind artifact provenance to the actual source. This identification is not a sandbox. Without it the workspace is in published SDK mode (browser mode only) and builds against the released SDK each consumer's `go.mod` declares.

Local package linking requires the actual successful pinned pnpm protocol probe report, not manually asserted booleans: the *link evidence* (`protocol`, `versions`, `atomicDist`, `peers`, `runtime`), each field earned by a real native pnpm run. `workspace up` and `workspace create --start` derive it. With no `--link-evidence` they use, in this order, the evidence the workspace was launched with, the collection's `$COLLECTION/.omniview-dev/link-protocol.json`, and otherwise they run the probe once for the pinned pnpm (8 to 11 s where it was measured; it installs React from the npm registry into a private store in a throwaway collection), say so, and store the report in that file, which every later workspace of the collection reuses. A new pnpm pin is a new probe. The probe's only network access is the npm registry: with the registry unreachable the command fails in seconds with one sentence that says so. The probe gives up after 90 s, at `--timeout` and at SIGINT or SIGTERM, and its processes and temporary directory are gone on each of those ends. `--link-evidence FILE` still names a report explicitly, and is then the only one used (a host that cannot reach the registry takes a report from a machine that can: copy it to `$COLLECTION/.omniview-dev/link-protocol.json`, or pass it, as below). `workspace link` and `workspace refresh` do not derive it: they are not on the new-UI one-command path. To run the probe by hand on the integrated host source with its effective SDK-aware module selection, then pass the report explicitly (or place it at `$COLLECTION/.omniview-dev/link-protocol.json`):

```sh
PROBE_DIR="$(mktemp -d)"
mkdir "$PROBE_DIR/hostmod" "$PROBE_DIR/module"
HOST_MODFILE="$(GOWORK=off GOFLAGS= go run ./scripts/hostmod/main.go \
  --root "$PWD" --sdk-source "$SDK_SOURCE" \
  --output-directory "$PROBE_DIR/hostmod")"
cp "$HOST_MODFILE" "$PROBE_DIR/module/probe.mod"
cp "${HOST_MODFILE%.mod}.sum" "$PROBE_DIR/module/probe.sum"
GOWORK=off GOFLAGS= A11_PROTOCOL_PROBE=1 A11_PROTOCOL_REPORT="$LINK_EVIDENCE" \
  go test -modfile="$PROBE_DIR/module/probe.mod" -tags server ./internal/devworkspace \
  -run '^TestLinkPinnedProtocolProbe$' -count=1
rm -rf "$PROBE_DIR"
```

The probe performs real native12 recursive peer, singleton, live-export and atomic-dist checks across one aggregate workspace. A failed installer/audit is not converted to missing-dist success; install exit0 alone does not attest warm peers. Bootstrap composes/installs once, audits recursively, then builds missing exports in dependency order and verifies actual resolution.

## Create and start, then run a second profile

```sh
"$DEV" workspace create feature-a --root "$COLLECTION" \
  --repo ui --repo plugin-sdk \
  --plugin "$PLUGIN_A_ID" --plugin "$PLUGIN_B_ID" \
  --start --mode browser \
  --link-evidence "$LINK_EVIDENCE" --json

# The same plugin ID can run independently in another profile.
"$DEV" workspace create feature-b --root "$COLLECTION" \
  --repo ui --repo plugin-sdk --plugin "$PLUGIN_A_ID" \
  --start --mode browser \
  --link-evidence "$LINK_EVIDENCE" --json

"$DEV" workspace inspect feature-a --root "$COLLECTION" --json
"$DEV" workspace paths feature-a --root "$COLLECTION" --json
```

`create --start` creates sources, safely seeds an optional new profile, applies/installs selected links, generates bindings through `task bindings`, builds packages in order, bootstraps the pinned native patch, compiles the actual selected host and starts every selected managed plugin. Native Darwin builds also run the real development app-bundle Task. Only the owned processes' actual identity/protocol readiness produces `launchPhase: "ready"`.

The persistent supervisor outlives the short CLI. `--timeout` bounds the caller/build/readiness wait; timeout does not turn unfinished work into success or authorize a PID kill. Inspect/down remain available for that recorded supervisor. The supervisor owns the actual host and Node/Vite commands and their process trees. On Darwin, it retains unreaped child leaders until owned group cleanup; detached numeric-PID termination is never used as a fallback.

The host Vite process runs the Node executable selected by the workspace's Node
launcher, not the launcher script itself. This preserves process identity when
version-manager shims exec Node after startup. Process identity mismatches fail
closed and report the recorded and observed kernel identities without arguments
or environment variables.

Browser mode starts the real Wails server. Use `instance.endpoints.browser`, **not** the asset-only Vite URL. `--live-frontend=false` serves built assets instead of launching host Vite. `--watch=false` disables the supervisor build graph; otherwise its lifetime owns serial source rebuilds and real managed-generation waits. Runtime/shim changes restart actual consumers; a successful compiler exit alone is not plugin readiness.

The development footer polls Vite's status middleware only when the confirmed host descriptor reports a Vite endpoint. Static frontends show **Static**, report the host's explicit backend readiness, and mark live status observations/HMR as unsupported and source freshness as unobserved. This does not certify that built assets match current source. Live Vite retains its independent build, HMR, and source-provenance observations. Switching capabilities retires the previous polling request and snapshot; a failed live observation never becomes a static-mode readiness fallback.

### Archive plugin runtime

`--plugin-runtime managed` (default) links each selected plugin as a managed
source. `--plugin-runtime archive` instead publishes every selected plugin as a
static installed archive and requires `--mode browser --watch=false
--live-frontend=false`. Incompatible combinations are refused with
`archive_runtime_options` (exit 2) before any output, worktree or process is
touched. The choice is saved with the launch options, so omitted flags, `restart`
and `down` then `up` keep it and never relink sources; an explicit
`--plugin-runtime managed` is the only way back.

The supervisor builds the selected composition through the normal ownership-
checked producers, so the destination workspace records its own build evidence.
For each plugin it then joins the actual published backend binary and frontend
`dist/assets` into `.local/archive/PLUGIN/plugin.tar.gz` under the generated
output ledger (symlinks, missing, changed, foreign and duplicate paths are
refused; the backend must pass the host build record and match the ledger digest of its recorded publication, assets must still match their recorded publication after packaging), installs it
through the `plugin.install-archive` operation and waits for that operation.
No `plugin.dev.link`, Vite allocation or dependency watcher exists in this
runtime. Readiness requires the plugin to be installed (not dev-linked), and for
backend plugins Running with every declared backend capability negotiated; it is
not inferred from install success. `inspect` reports the cohort as
`archivePlugins` (archive digest, backend digest, asset count, install operation).
In-place source updates are refused in this runtime; stop the workspace first (`workspace down`), update it stopped, then `workspace up`.

### A linked plugin in the new UI (`OMNIVIEW_UI=next`)

One command runs a workspace with the new UI, and runs it again after `workspace down`; nothing is built, linked, probed or restarted by hand before it. Run it in the workspace's host checkout (`$COLLECTION/workspaces/FEATURE/omniview`), the first time and every time after, `task workspace:down` included:

```sh
OMNIVIEW_UI=next task dev SERVER=true
```

`task dev` is `workspace up --mode browser` for the workspace the checkout belongs to (`SERVER=true`; without it `--mode native`, and `WAILS_MCP=1` adds `--mcp`), and what follows `--` goes to the CLI. It builds in dependency order the providers, the kit, the runtime, the Vite plugin and the plugins' UIs, then the host, starts each plugin's dev server and the host, and prints the host's browser address. The kit (`packages/kit`) is a node of the build graph under either flavour, because the runtime's declarations and checks read its built types: like every package it is built into a directory the supervisor stages and publishes as its `dist/` (`OMNIVIEW_BUILD_OUTPUT_DIRECTORY`, which the kit's declarations and dist check follow), and an edit of its sources builds it again and what imports it, the runtime and the Vite plugin among them: the host's Vite restarts and the window reloads. Give `OMNIVIEW_UI=next` to the command every time you want the new UI, because the supervisor reads it when it starts: a `workspace up` without it builds the old UI, and the host's frontend and binary of the two flavours are never reused for each other. A workspace linked under one flavour and started under the other keeps the plan it was linked with: link it again.

When no protocol evidence is supplied (`--link-evidence`), saved with the workspace's launch settings or stored in the collection, the first `up` (or `create --start`) also runs the pinned pnpm protocol probe once (the evidence paragraph above; about ten seconds with the registry in reach), says that it does, and stores the report in the collection, so every later workspace of it finds the report stored and runs no probe. With the npm registry unreachable the probe fails quickly with a sentence that names the registry, and leaves nothing behind.

A plugin needs one thing for the new UI: its `ui/vite.config.ts` lists `omniviewBundleV1()` from `@omniviewdev/vite-plugin` (a version that ships it), after its other plugins. Without it the plugin's dev server answers 404 and the window says `add omniviewBundleV1() to its vite.config`. The archive runtime (`--plugin-runtime archive`) publishes what its build emits instead of serving it from a dev server, so the behaviour below does not apply to it; but a plugin that contributes extensions (it has `ui/src/extension.ts`) needs the preset there too: the build compiles that file only through the preset, and a package built without it has no `assets/extensions.v1.json`, so the host publishes no extensions for it. With the preset on a linked plugin:

- **Its pages load from its own Vite dev server.** In serve the preset builds the page with the project's own config (`System.register`, as an installed bundle is) as a development-mode build, which imports `react/jsx-dev-runtime`, a name the window's loader serves to every bundle. The build runs in watch mode inside the dev server, and the window imports the bundle through the loader an installed bundle goes through: the same shared names (one React, one kit) and the same refusal of an import it does not serve. There is no Fast Refresh: an edit rebuilds the page and reloads it within about a second (the host asks the dev server every 750 ms), and the open tab, its route and the document stay. The workspace names a cache directory for Vite (`OMNIVIEW_VITE_CACHE_DIRECTORY`) because it owns the project's `node_modules`; the preset uses it unless the project's config sets `cacheDir`, so a plugin needs no line for it. The preset answers the native window's origin (`wails://localhost`), and the development app bundle allows local networking.
- **It is an extension source, as an owner, a contributor or both.** The same preset compiles `src/extension.ts` and its roles with the compiler the build uses, and the host reads the answer from the dev server (`GET /__omniview/extensions/v1`). Each version of the page or of the extension files is a new generation: contributions and the page are swapped in place and the old generation's reads are refused. A view of a contributor that an edit replaced is withdrawn and the new generation is mounted in its place by itself, and a contributed tab stays the chosen one, as after an update of an installed plugin; a Go rebuild reloads the plugin and does the same. A linked plugin's view that failed runs again with your next save. A view of an installed plugin whose own code failed stays with its Retry instead, so that a build that keeps failing is not run again and again; an open panel does not wait, it runs again with each new build. Nothing is installed and nothing under `plugins/<id>/assets` is read for a link.
- **A failed build is shown in the window.** The page's failure state carries Vite's message, and so does an extension source that does not compile, for a plugin that has a page (its last good contributions stay); the next good build replaces it. A route-less contributor has no page to show it on, so its compile error is in the Vite log only. A stopped dev server leaves the plugin saying that its dev server is not ready, with a Retry, and a dev server that is started again is loaded again with no action.
- **A link is held as Loading until its dev server has answered.** The host lists a link whose dev server has not answered with no page and no extension source; the window holds it as Loading and imports nothing, so a tab restored from its session waits and does not say "not installed". The first answer is waited for at most 2 s for each plugin, so a stopped dev server delays that plugin's own load, reload and crash recovery by up to 2 s and no other plugin's. A plugin whose answer says it has no page (a route-less contributor) is then forgotten by the window, as it is when its dev server stops. A dev server that answers and is not the preset's gives a page that says why it cannot be had (above). A link that is turned off has no dev server to read: nothing polls it until it is turned on.

**What stops a start.** A plugin's `ui/pnpm-workspace.yaml` must not add to `minimumReleaseAgeExclude`: the composition refuses the conflict with the host's. The supervisor owns the plugin's `node_modules` and refuses a start that finds it changed (`ownership_conflict ... node_modules changed before Vite start: PATH (KIND found, expected KIND), ... and N more`, which names the first three paths); a refused start releases the dev server's lease, so what is left is its cause: `workspace down`, then `workspace reset-modules` (explicit: it deletes the dependency trees and installs them again). The preset and `omniviewExternals()` keep Vite's cache out of `node_modules`; a project whose config sets `cacheDir` into it, as Vite's own default does, and lists neither, fails its second start this way. The text of a failed start reaches `operation get ID --unsafe-output` only while the host runs; `workspace up` itself prints `dependency_failed: plugin build or readiness failed`.

**A plugin that vendors its packages as tarballs.** A plugin may carry the kit, the runtime, the Vite plugin and its own contract package as `ui/vendor/*.tgz`: a `file:vendor/x.tgz` dependency in its `ui/package.json`, or a registry version that an `overrides` entry of its `ui/pnpm-workspace.yaml` turns into the tarball, with the sha512 of the file in its `ui/pnpm-lock.yaml`. The composition accepts a tarball only when all of these hold, and refuses the plugin with a sentence that names the tarball, the dependency and what is wrong (every string the plugin wrote is quoted in it) when one does not:

- **The file.** A regular file inside the importer's own directory, named by a relative `.tgz` path whose `/`-separated components are made of letters, digits and `._@+-` (no `..` component, no `~`, no absolute path); no symlink in it or above it; not under `.git`, `.local` or `node_modules` (in any case); at most 64 MiB, judged on the bytes that are read (a file that grows after it was looked at is refused, not read whole).
- **The name and the lock.** The `package.json` of the archive names the dependency; the file's sha512 is the integrity the importer's own lock records for it (and the record names the same tarball); and the importer's `package.json`, or an override of its own `pnpm-workspace.yaml`, names the tarball. pnpm writes the path twice in the lock: the importer's `specifier`, from the importer's directory, and the record's `version`, from the lock's directory. For a member of the importer's own workspace they differ (`file:vendor/x.tgz` and `file:widgets/a/vendor/x.tgz`) and both must name that one file; a member names the tarball in its own `package.json`, and an override is the file of the plugin's root.
- **The archive.** The plain form that `npm pack` and `pnpm pack` write: one gzip stream with nothing after it, around a ustar archive whose entries are regular files and directories and nothing else (no PAX header, GNU long name, sparse file, link or device), with plain relative paths and exactly one `package.json`, at the root of the archive or one directory down, of at most 1 MiB. Other forms are refused, not read, because pnpm and Go read them differently from one another. A file name of over 100 characters or a path of over 255 makes the packers write an extended header: shorten the name and pack again. The archive is read to its end, and it expands to at most 64 MiB.
- **What the archive asks for.** Its `dependencies`, `optionalDependencies` and `peerDependencies` must each be a registry version, range or tag, or an `npm:` alias of one: pnpm resolves them itself, from the importer's directory, so a `link:` or `file:` path there would link or copy a directory outside the tree.

The file is an input of the composition, like a manifest or a lock: an edit after planning fails the freshness gate, and the installer checks it before and after the install. After the install the composition reads the lock that pnpm wrote and adopts it only if it shows what was checked: each tarball installed as it is has the sha512 that was checked (no record, or another integrity, means the file changed in between or the package came from somewhere else); the importer that the plan assigns the tarball to resolves its dependency to that record and no other importer does; and what the tarball asks for was resolved as a registry package, as the directory the workspace builds under that name (a `link:` to exactly it) or as another vendored tarball of the plan. A `file:` or `link:` path, a URL, a git address or a directory resolution anywhere else, or no snapshot for a tarball, refuses the lock. A lock that is refused is left as it is and the link stays `applying`: neither `workspace unlink` nor `workspace reset-modules` touches unverified lock bytes. The refusal names the way out: `workspace recover` keeps the lock as a receipt (under the collection's `.omniview-dev/recovery/<workspace-id>/`) and restores the original files; `workspace unlink` then finishes the teardown (if it reports that an owned tree changed, `workspace reset-modules` deletes the trees without a reinstall, and `unlink` resumes); repair the plugin and link it again. `workspace reset-modules` alone is enough when the refused lock is the one that was already attested (pnpm wrote the same bytes, so nothing is pending and the link is `linked`): rerun it once the cause is repaired.

What the composition does with an accepted tarball depends on the name. A package that the workspace builds from selected source (the runtime, the Vite plugin, the providers, the UI libraries of a selected UI repository and, under `OMNIVIEW_UI=next`, the kit) is replaced by the workspace's own package, as a registry version is: the importer links it and an edit of the host's source reaches the plugin. An override that names such a tarball is dropped, and so is an override that makes one host package's dependency on another the plugin's own copy (`'@omniviewdev/vite-plugin>@omniviewdev/runtime': '$@omniviewdev/runtime'`), because every host package is mapped to `workspace:*` for the whole feature. The kit is such a package only when the workspace is linked under `OMNIVIEW_UI=next` and its host has a `packages/kit/package.json`. Any other package (the Kubernetes plugin's `@omniviewdev/kubernetes-extension-points`) is installed from its tarball as it is: pnpm reads a `file:` override from the feature root, so the generated `pnpm-workspace.yaml` names the file by its path from there (`file:kubernetes/ui/vendor/...`), and the lock records of the tarball are not taken over (their paths are relative to the plugin's own lock): pnpm resolves it again and records the integrity of the file the composition checked. An override belongs to the whole feature, so the composition refuses the override form when another workspace of the feature (the host, or another plugin: its manifests, or the packages its lock records) uses the same package, since the override would send it to the plugin's tarball there too; name the tarball in the importer's own `package.json` (`file:vendor/x.tgz`) instead, which only that importer sees. An override is read only from the importer's own directory, so a nested member that vendors through an enclosing root's override is refused.

A root that vendors a host package writes `autoInstallPeers: false` and `peerDependencyRules.ignoreMissing: [...]` (exact package names: the old UI library and the router, which the new UI never loads) so that its own standalone install stays quiet about the vendored runtime's peers. The feature installs that package from source, so for that root the two are accepted and not carried into the feature: pnpm applies both to every importer, and `autoInstallPeers: false` would change the host's own tree. A source lock that records `autoInstallPeers: false` for such a root no longer conflicts with the host's. `allowAny`, `allowedVersions`, a pattern in `ignoreMissing`, any other shape, and the same settings of a root that vendors no host package are as they were (refused or merged). A `file:` dependency that is not such a tarball (a directory, another archive, a tarball outside the importer, an absolute path, behind a symlink, of another name or integrity, or with no lock to vouch for it) and a `file:` override that no accepted tarball explains are refused as before, and so is a path written without a protocol in a selected manifest (`./x`, `../x`, `/x`, `vendor/../x`, `a/b/c`: pnpm reads these as a directory or tarball to install), so a specifier without a protocol must be a registry version, range or tag (or `user/repo`). `link:` and `workspace:` to a place outside the selected packages and git or http specifiers are handled as before. The plugin's files are never changed.

Managed plugins follow their declared `requires.connections` dependencies.
The supervisor links selected owners before their consumers.
A dependency cycle stops startup before the first plugin link.
The host still checks installed owners and grants.
The host retains its existing connection-start policy.

Host native build inputs, including C/cgo, C++, Objective-C, headers, Fortran,
assembly, SWIG and object files, enter the owned host rebuild path on addition,
content edit or removal, including with live frontend enabled. JavaScript and
CSS changes retain their frontend-only behavior. Cache identity continues to
use source content and ownership rather than timestamps alone.

Backend readiness is not browser-side plugin import readiness. A cold browser can render the shell before the initial plugin batch, route publication and loader resolution complete. Wait for the selected rendered plugin, not just a Vite socket or shell; live-mode inspection also exposes `window.__PLUGIN_SERVICE__.getDebugSnapshot()` with service/plugin phases and route version. After an automatic document replacement, repeat browser bootstrap before exercising its controls. A `framenavigated` event alone is not reload proof: same-URL router `history.replaceState` and fragment changes stay in the same document; compare `performance.timeOrigin` or browser protocol navigation events.

After restart, wait for the document's frozen boot identity to match the
authenticated replacement generation before testing controls. Host and plugin
Vite clients can reload the parent page, even with an optimized host; a
simultaneous same-URL `goto` can abort either navigation. The Chromium E2E
`restartApp` helper requests `Page.reload` without awaiting one particular
navigation, then verifies the replacement generation, document load and shell.

The host explicitly disables Vite's agent-detected console forwarding: its
existing diagnostics bridge owns structured forwarding, and Playwright captures
browser errors independently. Vite8.0.1's forwarding can recursively reject with
`send was called before connect` while its HMR socket is disconnected. This
does not disable browser console output, diagnostic RPCs or failure artifacts.

For a desktop window, choose `--mode native`. Native MCP additionally requires `--mcp`; it is authenticated, explicitly compiled development tooling, not a production endpoint. The private per-generation MCP token is in `<workspace>/.local/mcp-<generation>.secret`; never print/share the token. MCP is advertised only after the host confirms actual authenticated native JavaScript/binding identity. Browser/native support and required OS versions remain distinct; see [native toolchain](development-native-toolchain.md).

Use `workspace up NAME --isolated-plugin-home` to give each managed backend plugin a private home under the profile's `runtime/` directory. This setting persists across restarts; pass `--isolated-plugin-home=false` to restore inheritance. The host, discovery and build tools keep your normal home. This redirects home and user configuration directories, not an OS sandbox: explicitly set provider variables, credentials and network access remain available. Do not use runtime storage for irreplaceable files.

This optional Wails MCP inspector is separate from the [AI Tools relay](../README.md#mcp-resource-tools).
It cannot open or answer private action approvals. To exercise approval, use a native
desktop build without the inspector and answer in the **Action Confirmation** window.
Browser/server mode and inspector-enabled builds deny calls that require private approval.

### A native macOS app with plugins from checkouts, outside a workspace (`task dev:native-next`)

For a desktop window of the new UI with a plugin built from its checkout, without a workspace, run in the host checkout:

```sh
task dev:native-next PLUGIN_DIRS=~/path/to/omniview-plugin-kubernetes
```

On repeat macOS development builds, the new UI reuses Kit only when its inputs and built files still match the last successful build. Editing Kit or removing a built file triggers a rebuild. Release builds always build Kit fresh when they use the new UI.

It builds the unsigned native app (`OMNIVIEW_UI=next task darwin:build`, then the `.app` bundle), builds each plugin with its own `hack/package.sh` and installs it as its archive lays it out, then launches the app and returns when you quit it. The app runs under its own `HOME` with a channel of its own per `NAME` (`feature-nn-<NAME>`), which is also its single-instance identity (`com.omniview.<channel>`): it starts while the installed Omniview or another `NAME` runs, and nothing of the installed Omniview is read or written. A channel and its `NAME` can run only once at a time. Parameters (`task --summary dev:native-next`):

| Variable | Default | Meaning |
| --- | --- | --- |
| `UI` | `next` | `OMNIVIEW_UI` of the build; `current` builds the previous UI. |
| `PLUGIN_DIRS` | none | Plugin checkouts, space or comma separated. |
| `NAME` | `default` | Keeps several side by side; part of the default `DATA_DIR`, of the app's bundle id and of its channel. |
| `CHANNEL` | `feature-nn-<NAME>` | The app's channel (`OMNIVIEW_CHANNEL`): its single-instance identity and state root name. Must be `feature-<slug>` (a `NAME` that is not a lowercase slug, or is long, becomes `feature-nnh-<start of NAME>-<hash>`, a form a plain `feature-nn-` channel never has). `stable` and `nightly` are refused: they are the installed app's identity. |
| `DATA_DIR` | `~/.omniview-dev/native-next/<NAME>` | Holds `Omniview.app` (a copy), `home/` (the app's `HOME`; state root `home/.omniview-<channel>`, plugins in `plugins/<id>`, `.kube/config` a link to `KUBECONFIG`) and `app.log`. Refused when it is the real home, holds it, or is inside `~/Library` or a `~/.omniview*` state root. |
| `KUBECONFIG` | `$KUBECONFIG`, else `~/.kube/config` | Linked, never copied or written. |
| `LAUNCH` | `true` | `false` builds and installs only. |
| `CLEAN` | `false` | `true` replaces `DATA_DIR` once the builds have succeeded, so a failed build leaves the old instance; only a directory the task made (it holds `.native-next`). |

To delete an instance: `rm -rf` its `DATA_DIR`. The task is macOS only.

## Endpoints, ports and context

Inspection separates lifecycle phase, build stages, the authenticated `instance` descriptor and externally owned `services`. Host/control readiness is verified against the exact UUID, generation, selected state root, selected host source and captured process identity. Browser HTML must contain the selected safe boot identity. Vite/HMR require the actual owned listener plus a real authenticated websocket `connected` frame; `services.vite.hmr` retains the observed HMR path, not a guessed HTTP-to-WS conversion. Host descriptor endpoint fields remain null until their own actual observation succeeds.

Live status uses bounded, nested deadlines:

| Stage | Deadline |
| --- | --- |
| Supervisor observation | 15 seconds |
| Supervisor client | 20 seconds |
| Vite child CLI | 30 seconds |
| Browser fetch | 35 seconds |

Each caller leaves time for its inner operation and response.
A timeout never proves readiness.

Plugin RPC readiness comes from the observed managed lifecycle. Its go-plugin handshake transport can be a private Unix socket and is deliberately not a public agent target. Agents use the canonical authenticated control endpoint, never a fabricated plugin TCP address. Frontend-only or backend-only capabilities retain truthful not-applicable stages; unsupported plugins fail rather than being silently skipped.

Sticky ports are default. Explicit overrides and strict policy never silently increment:

```sh
"$DEV" workspace up feature-a --root "$COLLECTION" \
  --port-policy strict --port browser=24101 --port vite=24102 \
  --port "plugin-vite:$PLUGIN_A_ID=24103" --json
```

Available override keys are `browser`, `vite`, `mcp` and `plugin-vite:<selected-plugin-id>`; `--port ROLE=0` clears an override. Create/edit/up persist the policy through the lifecycle journal. Sticky bind-race retries are bounded and require an actual owned-child bind failure for that exact port. Occupied ports are never a reason to kill their owner. Inspect reports actual assigned endpoints, not merely reservations.

`--workspace PATH` or a positional manifest/directory is authoritative. Named/UUID targets use `--root COLLECTION` or an enclosing initialized collection. Invalid explicit context does not fall back to production, another workspace or an unrelated environment. Conflicting `OMNIVIEW_WORKSPACE_FILE`/`OMNIVIEW_STATE_DIR` selections fail closed; unset stale context before intentionally selecting another workspace.

## Update configured upstreams

The selected ref and the update policy are separate. `--ref` chooses source;
`--upstream` names the remote branch that future updates may fast-forward to.
Configure the policy explicitly while the workspace is stopped:

```sh
"$DEV" workspace edit feature-a --root "$COLLECTION" \
  --upstream omniview=origin/main \
  --upstream "plugin-a=origin/main" --json

# Fetch and inspect without changing worktrees, dependencies or the running app.
"$DEV" workspace update feature-a --root "$COLLECTION" --check --json

# Apply one selected cohort using the existing workspace lifecycle.
"$DEV" workspace update feature-a --root "$COLLECTION" --json

# Limit either check or apply to named, already-selected repository IDs.
"$DEV" workspace update feature-a --root "$COLLECTION" \
  --repo omniview --repo plugin-a --check --json
```

Use repository IDs for `--upstream` and `--repo`, not plugin IDs.
Repeat `--upstream ID=REMOTE/BRANCH` for each desired policy; branch names may
contain slashes. The manifest stores the branch as a full `refs/heads/...` ref.
An upstream-only edit changes policy without switching the selected ref.
Combined selection and upstream edits validate together before changing source.

A plain legacy selection such as `main` remains a local-ref selection. It does
not silently become `origin/main`, even when that seems likely. An
`upstream_not_configured` plan includes the explicit configuration command.
An existing explicit remote-tracking selection such as `origin/main` can migrate
to that exact named remote and branch. Commit pins and release tags stay pinned
and are reported as skipped. Configuring an upstream does not unpin them.

Only selected configured branches are fetched. The canonical source checkout,
unselected repositories, sibling workspaces and production profiles are not
update targets. Fetch/authentication failures and known cohort blockers are
reported before stopping the current app. Configure a noninteractive Git
credential helper for private sources; diagnostics do not expose remote
credentials.

The check plan reports each repository's old SHA, fetched target SHA, actual
HEAD, ancestry classification, committed-tree equality and blocker paths.
`update_available` is not an applied update; a blocked check can still complete
successfully as a diagnostic request. Apply revalidates the captured cohort
before writing source. A blocker in any selected repository blocks the cohort.

Behind branches may fast-forward. Ahead-only commits remain untouched.
Divergence requires an explicit developer decision, including when committed
trees match after a squash merge. Equal trees do not authorize history
replacement. Preserve staged, unstaged, untracked and unknown ignored files;
review the reported paths and resolve their ownership or history deliberately.
The command never automatically resets, stashes, cleans, merges or rebases.

Unchanged source and composition return `up_to_date` without reinstalling or
restarting. Dependency-changing updates use the owned aggregate refresh, not
one install per repository. Source-only updates use the existing affected build
graph. Omitted launch flags preserve saved browser/native mode, MCP, local
watch, live/embedded frontend and timeout. Explicit
`--mcp=false`, `--watch=false` and `--live-frontend=false` remain real overrides.
UUID, profile, settings and port policy remain workspace-owned and stable.
An update returns a previously running workspace to ready; a stopped workspace
stays stopped. Use `workspace up` separately when startup is intended.

If the running supervisor predates source-update support, the current CLI
refuses with `supervisor_upgrade_required` before recording a new update intent
or changing source. Run the reported `workspace restart` command once using the
current CLI, then retry the update. Restart preserves the saved launch options;
it does not replace or download a CLI executable. An already retained intent
remains preserved and receives the same actionable restart guidance.

### Follow in the foreground

```sh
# Observe only. No source changes, dependency installs or runtime replacement.
"$DEV" workspace follow feature-a --root "$COLLECTION" --interval 30s

# Explicitly authorize automatic application of safe updates.
"$DEV" workspace follow feature-a --root "$COLLECTION" \
  --repo omniview --repo plugin-a --interval 30s --apply --json
```

The default interval is 30 seconds; values below 5 seconds are rejected.
`--apply` grants trust to execute code from the named selected upstreams using
your local development permissions. This is not a sandbox. The CLI prints
the selected repository IDs and this warning on stderr. `--apply=false` is
observe-only. Consent lasts only for this foreground follower; `up` or restart
does not restore it. `--watch` still controls the local build graph, not remote
polling, and disabling follow does not remove upstream configuration.

One follower owns a workspace UUID. It schedules the same serialized update
transaction rather than another compiler, installer or supervisor. Repeated
observations coalesce; a newer cohort waits for the active transaction.
Local changes pause automatic apply without deleting authored work. Network
failures leave the runtime alone and back off, capped at five minutes.
A failed build/dependency cohort is not rebuilt on every poll; use its recovery
command or observe a new applicable target. The saved SDK review and protected
source checks still apply when an SDK branch advances.

Foreground apply consent is bound to the repository selection, upstream and
workspace policy captured when follow starts. Editing that policy revokes consent
on the next observation before automatic apply. Successful updates may advance
selected commits without revoking their own consent; changing an upstream or
selection requires a new foreground follow session.
Revocation clears the session's active-operation label and previous plan, pending
cohort and commands. It does not erase retained on-disk recovery intent.
An interrupted apply keeps its explicit recovery diagnostics.

Ctrl-C while idle stops following and leaves the app running. Cancellation
during apply retains the exact resumable operation and joins owned work.
`workspace down` cancels or fences the follower before stopping the app, so an
old follower cannot relaunch it. A stopped workspace never starts merely
because follow is enabled.

### Dependency edits and recovery

After local dependency-manifest, authoritative lockfile, patch or workspace
policy edits, use `workspace refresh feature-a --root "$COLLECTION"` to
reconcile the existing owned graph. Do not run standalone pnpm installs inside
managed worktrees or hand-edit generated aggregate metadata. Managed SDK
`go.mod` replacements are recorded overlays, not a reason to stash `go.mod`;
refresh preserves non-overlapping authored edits through three-way recovery.
Overlapping edits remain explicit conflicts with preserved evidence.

For an interrupted update, inspect first, then run the reported recovery
command against the same workspace:

```sh
"$DEV" workspace inspect feature-a --root "$COLLECTION" --json
"$DEV" workspace recover feature-a --root "$COLLECTION" --json
```

Recovery resumes the recorded targets, not a newly fetched cohort. Do not
change repository selections or launch arguments to bypass a pending intent.
A partial multi-repository checkout is not a ready cohort. Build/install/plugin
readiness failures remain failures even when old application pixels are visible.
Compare actual checkout, built and served evidence rather than assuming fetch
or compile success means the new source is running.

A repeated successful `recover` does not start another install or restart when
its private completion receipt still matches the exact source, launch options,
validated outputs, and runtime state. Changed or uncertain state is not adopted.
Missing completion proof keeps the existing recovery pipeline: a fresh workspace
or failed initial bootstrap is not silently reported as recovered.

Externally changed `node_modules`, generated files, missing receipts, symlink
redirects or uncertain writers are ownership conflicts, not disposable output.
Keep the reported private recovery evidence and preserve foreign bytes before
following the specific next command. Recovery regenerates only with exact
ownership and stopped-writer proof; otherwise it refuses. Deleting a tree or
rehashing it does not establish ownership. No blanket force-clean option exists.

## Settings baseline and custom state roots

Default state is `~/.omniview-dev/profiles/<UUID>/state`; runtime, artifacts and native/browser storage remain UUID-owned. A custom state location is a separate explicit machine-local binding:

```sh
"$DEV" workspace profile feature-a --root "$COLLECTION" \
  --state-root "$DEDICATED_CUSTOM_PROFILE/state" --json
```

`create --state-root` performs the same binding before optional seed/start. The dedicated custom container must be absent/empty or already owned by that UUID. A private binding, canonical path and matching ownership marker are required; an arbitrary environment variable cannot redirect an existing profile. Rebinding is stopped-only and uses the stable UUID/root guards.

For an initial baseline, add `--seed-from "$STOPPED_SOURCE_STATE" --seed-version "$SOURCE_VERSION"` to the first create/start or up. The source must be stopped and the destination state root absent. The launcher seeds **before** A11's stopped-profile lock can create the destination `.lock`; it never removes/replaces a held lock inode to make copying work. Only allowlisted preferences and an inactive plugin inventory are copied. Credentials, connections/autoconnect, executable/plugin data, discovery/tokens, sessions, caches and native/browser storage are excluded. Selected managed source plugins are rebuilt/linked separately; an imported inventory does not execute unknown binaries. A recorded seed intent can recognize an already-published matching baseline after interruption without overwriting settings.

Profile isolation does not isolate HOME, kubeconfig, cloud credentials, terminals or remote cluster effects. Do not treat a development badge, copied preferences or a different local plugin root as permission to mutate a production cluster.

## Edit, restart, stop and remove

```sh
"$DEV" workspace edit feature-a --root "$COLLECTION" \
  --add-plugin "$ANOTHER_PLUGIN_ID" --remove-plugin "$PLUGIN_B_ID" \
  --ref "plugin-a=$SELECTED_REF" --json
"$DEV" workspace up feature-a --root "$COLLECTION" --json
"$DEV" workspace restart feature-a --root "$COLLECTION" --json
"$DEV" workspace down feature-a --root "$COLLECTION" --json
"$DEV" workspace remove feature-a --root "$COLLECTION" --json
```

Removal reports each stage on stderr and repeats the active stage every five
seconds while waiting. With `--json`, stdout contains only the result. On macOS,
native profile cleanup has a 40-second deadline; that limit does not cover Git
checks, worktree removal, or profile deletion. A failed native cleanup names its
private log and stops before deleting worktrees or state.

Edits require a stopped supervisor and preserve UUID/profile/unaffected assignments. The orchestrator preserves exact link evidence, unlinks the old overlay, invokes A03's validated durable intent transaction and relinks the committed selection. A validation failure with unchanged intent restores previous links. A Git failure after durable intent remains explicit/resumable (`workspace resume`), not a falsely promised inverse rollback. Ref/removal/rename operations refuse dirty or foreign worktrees. `link`, `unlink`, `list`, `resume` and `rollback` are real CLI lifecycle commands too; Task `workspace:<verb>` wrappers forward the same quoted arguments.

`workspace edit --apply` validates canonical intent and the planned rename
destination before capturing authenticated running state or stopping services.
Occupied or redirected destinations are refused. Preflight also checks worktree
ownership, required cleanliness, ref history and additions before downtime.
Rename, ref changes and removal refuse authored dirt; metadata-only edits may
retain it. Completed tracked producer overlays are projected without rewriting
source files. Dirty originals, staged changes and tampered output still refuse.
The stopped edit restores outputs and repeats strict mutation checks before
refreshing the committed selection. Only a previously running workspace restarts.
A previously stopped workspace remains stopped;
`--apply` is not implicit startup consent. Missing dependency acceptance proof
or launch configuration remains an explicit refresh failure, not fabricated
readiness. Use `workspace up` separately to request startup.

After editing source dependency/peer manifests or workspace policy, use `workspace refresh` to reconcile the owned graph; do not keep a live Vite consumer on stale installed metadata or run an independent installer. Source edits remain user-owned. The completed receipt is required by host and plugin startup, and a peer-only edit invalidates it even if pnpm's warm install would skip peer resolution.

Ordinary remove retains state and feature branches. `--delete-state` and `--delete-branches` are separate deliberate destructive selections. Filesystem profile purging includes UUID runtime/webview roots even with custom state; the external custom ownership marker/claim is retained. All canonical dirty/foreign/branch/profile refusal checks run before native deletion. Before its first native launch, the supervisor retains the complete hash-verified original `.app` in private UUID-owned external storage, preserving its immutable `dev.omniview.workspace.<UUID>` bundle identifier, executable, signatures and resources. This is not a naked executable or a differently named wrapper. Removal runs that actual patched bundle's native helper under A03's inherited UUID/state lock capabilities and requires its real WebKit callback. Failure retains state/worktrees and the bundle for retry; only committed removal retires the exact validated snapshot. Slug or custom-state-root changes do not rekey native storage.

Generated config, secrets, logs and build outputs have a private external UUID ownership ledger. Cleanup validates every recorded hash/type and all nested entries before deletion. Changed/unrecorded files, redirected paths and active generations refuse cleanup. Partial controlled builds are recorded even when compilation fails. A crash before output attestation leaves a durable `generated_pending` ownership conflict: unknown compiler output is not retroactively adopted, deleted or made safe by a numeric PID. Publication that had already recorded complete output proof can be resumed through the recorded transaction. Source/state/branches are never reset to bypass these conflicts.

Ignored dependency/build/cache outputs have exact producer-scoped ownership, not blanket `.local`/`node_modules`/`dist` exemptions. One aggregate installer preserves lockfile provenance, uses strict peers and `--ignore-scripts`, then runs a recursive peer audit; the graph owns generation. Vite/cache lifetimes end only after actual process/descendant exit. Tracked generated bindings/shims still require the developer's normal commit/discard decision. Interrupted cleanup resumes only its recorded per-path progress.

Fresh tree observations use at most four file readers, bounded by available Go
parallelism. Each reader hashes actual bytes and checks file identity, size, and
modification time. All readers finish before an image can authorize a transition.
Checkpoint ordering, complete-workspace refusal checks, and fresh per-leaf
verification before deletion remain unchanged.

Managed children receive nonsecret `OMNIVIEW_DEV_CLI` from the captured supervisor executable. Bridge token references and native-removal FD capabilities remain host/helper-only. Authenticated `/v1/process` accepts only fixed selected plugin dev commands with exact composition root/version, actual frontend paths and current host leases—not arbitrary commands/cwd. Second plugin installs are rejected; startup consumes the completed aggregate receipt. The outer supervisor retains actual children independently of the desktop host for crash cleanup.

Finite repository commands validate their provenance before launch and retain the
actual `exec.Cmd` until leader exit, descendant disposal, and output draining
finish. They do not publish process identities or require a live executable
snapshot after a short-lived command exits. Published services still require
kernel-sourced identity capture; permission and inspection failures remain errors.

Linux procfs inspection treats `ENOENT` and `ESRCH` as process disappearance,
including exit between opening and reading procfs. Permission failures and other
inspection errors still refuse the operation; this does not authorize numeric-PID
fallback termination.

## Output and references

`--json` emits one machine-readable result on stdout, except foreground `workspace follow --json`, which streams one JSON diagnostic object per observation. Process/compiler output stays in the private supervisor log, and CLI warnings/diagnostics use stderr. Follow diagnostics include apply consent, owner, observation/schedule times, active operation, pending cohort, plan, result, blocker and next command. Token **values** never enter descriptors or ordinary startup output. Error responses remain JSON on stdout. Exit codes are 0 success, 2 invalid request, 3 missing target/dependency evidence, 4 identity/state/ownership/port conflict, 5 operation/build failure, 6 unauthorized and 7 timeout. A typed error keeps its code and exit across the supervisor boundary: the exit is not serialized, so the controller restores it from the code through one table (a test scans every typed constructor so a new code cannot be missed); an unlisted code is a failure (exit 5). When one failure carries several typed errors, the one reported is chosen by consequence, not join order: conflicts, ownership and trust refusals (exit 4), then failed commands (5), then any other code, with the first in chain order winning within a rank. A successful check can report available or blocked updates without claiming they were applied.

## Application E2E

Run the canonical suite from a clean, committed standalone host checkout with
Node 26.13.0, native pnpm 12.14.0 and Playwright 1.64.1. A managed feature
worktree is a source input, not a second package-install root.

```sh
export GOWORK=off
export SDK_SOURCE=/absolute/plugin-sdk
export KUBERNETES_SOURCE=/absolute/omniview-plugin-kubernetes
task e2e
task e2e -- --changed --base origin/main
task e2e -- --grep 'published consumers'
```

Full execution is the default. Change selection unions affected groups and
falls back to full for unknown/core changes, incomplete Git data or a changed
source cohort. A focused `--grep` run is diagnostic evidence, not full acceptance.
Tooling-only selections do not prepare a Go application.

The prose-only allowlist includes these approved roadmap documents under
`docs/roadmap/`: `2026-10-17-product-roadmap.md`,
`2026-10-17-resource-intelligence-baseline.md`,
`2026-10-17-resource-intelligence-contract-readiness.md`,
`2026-10-17-resource-intelligence-work-packages.md`,
`2026-10-23-resource-intelligence-remote-index.md` and
`2026-10-25-global-command-search-acceptance.md`.
Other roadmap files are unclassified and still force full execution. Prose skips
require a complete committed Git diff and an unchanged source cohort; renames
classify both old and new paths, and uncommitted changes never skip.

`task e2e-ui` opens an interactive debugging session, not a timed acceptance run.
It has no session-wide acceptance deadline; preparation and retirement commands
remain individually bounded, and closing or interrupting the session still
drains owned processes. Its report records `interactive: true` and no acceptance
budget rather than certifying the 600-second full-run gate.

One invocation-private source cohort links the selected SDK, UI and plugins
through the native package protocol. Producers build each required artifact
once; two actual runtime profiles share immutable artifacts but have distinct
HOME, state, storage, origins and authenticated instance identities. Browser
cases exercise real UI/binding persistence, plugin rendering, isolation and
owned process replacement. An explicit document reload is not automatic source
recovery or canonical supervisor-restart proof.

Producers run sequentially in canonical dependency order, followed by the plugin
Go compilers. Every command retains stopped-workspace and selected-source
admission. A failed command stops the remaining producers; owned descendant
disposal completes before returning. Plugin assets are finalized only after
every producer succeeds. The private `application/build-execution.json` records
actual stage start offsets, durations, outcomes and selected SDK identities;
`invocation.json` includes that report as `buildExecution`.

Small runtime-export/CSS producer-consumer contracts use real Vite, shim and
externalization adapters in the same Playwright invocation. The real selected-SDK
compiler/watch/settings-RPC failure-repair contract runs in the Go suite as
`TestSelectedSDKAPIRealCompileRPCAndRecovery`; it does not build the IDE.

The full acceptance budget is 600 seconds including dependency preparation,
cohort builds, profile startup, cases, replacement and teardown. Cases default to
30 seconds, with a 60-second bound for actual process replacement and no retries.
`invocation.json` and `case-timings.json` distinguish preparation, assertions and
cleanup without excluding them from the total. A listener or app shell alone
does not prove plugin rendering.

Owned child/descendant disposal precedes canonical output restoration and
cohort unlink/removal. Refused cleanup retains private state and journals;
unknown files, foreign sources and production credentials are never adopted.

### Main-scope native cache preparation

The nightly validation and trusted pushes to `main` share `.github/workflows/e2e-runner.yml`.
The nightly runs the full application suite once; change selection is local only.
The small, always-evaluated `e2e-tests` check succeeds only when that canonical
job succeeded. Failed, cancelled, missing or skipped jobs cannot make the gate
green.

Canonical E2E and whole-app profiling resolve the SDK commit from the host's
`go.mod` using Go module download metadata. The SDK checkout must match that
commit. UI packages come from the host lockfile. CI uses the latest published
Kubernetes plugin release. Locally, set `KUBERNETES_SOURCE` to a clean checkout
at your chosen commit; E2E defaults to the sibling `omniview-plugin-kubernetes`
directory if unset. Source identity registration records the selected commit.
Mandatory probes, conservative selection, and native payload cache rules remain
unchanged.

Run final acceptance from a clean, committed host checkout with clean SDK and
Kubernetes checkouts at their selected commits.
Ignored dependency/build outputs are not source evidence. A worktree containing
linked managed dependencies is not a standalone registry install root. Use
independently owned dependencies, never mutate another workspace's `node_modules`
through a symlink. Keep public-registry install/build evidence separate from
canonical linked-source E2E and interactive visual review.

The separate push-main cache primer first performs lookup-only requests for the
same exact Go and native pnpm keys used by PRs. If both payloads exist, it skips
native preparation entirely; fallback hits or missing outputs do not count.
On a miss it restores the existing same-toolchain/store fallbacks, then runs:

```sh
OMNIVIEW_E2E_TOOL_CACHE_ROOT=/absolute/owned-native-cache \
  node e2e/scripts/run.mjs --cache-only
```

This exclusive mode uses the same declared dependencies and resolved SDK checkout,
actual native composition protocol probe, SDK-aware Task-owned Wails preparation,
producer dependency order (runtime before Vite shims), source proof and canonical
workspace/private preparation retirement. It does not install Chromium, start
application profiles or run browser/application assertions. Its report records
`operation: "cache-only"` and `applicationAcceptance: false`; success is cache
preparation evidence, never application acceptance. The inclusive 600-second
clock, first-attempt failure and refusal/retained-evidence cleanup behavior remain
unchanged.

Only native Go module/compiler and pnpm content payloads are saved beneath a
fresh authenticated private cache container; ownership markers, application
outputs/binaries, managed receipts, profiles and private source cohorts are never
cached. Main saves require successful canonical preparation and retirement.
Linux APT archives retain their independent package-index/hash authentication.
No privileged `workflow_run` or PR artifact promotion is involved: main-scope
payloads are created by trusted main pushes and are then available to PRs.

### Verified local execution

The full canonical invocation on 2026-10-25 passed all 85 cases with zero retries
in **301.955 seconds**, including dependency preparation, the single source cohort
build, actual profile startup/replacement, assertions and complete retirement.
The host source was `1db293fb18867ead0fd206d2e20669f53d36365f`, SDK
`9ba88075a39e5406926a22d536722afecaab465c`, UI
`c437aca20d853aa6f65f0fa437ada3e0bcfc82f9`, and Kubernetes
`977e51e6bd51854fc7656b1eba96dce8c89d48c7`.

Environment: macOS 27 arm64, Go 1.26.1, Node 24.14.0, native pnpm 12.14.0,
Playwright 1.64.1 and its Chromium build. Native dependency/compiler payloads
were reused; application artifacts and profiles were freshly produced. This is
local evidence, not a cold-run or Linux CI timing claim.

| Measured phase | Seconds |
|---|---:|
| Sequential application producers | 135.914 |
| All case assertions and worker teardown | 63.876 |
| Owned application process teardown | 0.571 |
| Canonical cohort unlink/removal | 55.663 |
| Private preparation retirement | 0.402 |

The ownership receipt proved all five launched/replaced processes drained with
`childrenEmpty: true`. The six application journeys each completed in
0.637–10.2 seconds. Separate real SDK compiler/watch/RPC contracts and the
published runtime/CSS contracts retain their own boundary evidence.

Canonical supervisor-driven source-to-browser recovery remains a separate
[acceptance gate](https://github.com/omniviewdev/omniview/issues/124);
explicit process replacement and document reload do not certify that gate.

### Static checks

`task check:ui-lint` covers host UI, Vite-plugin source and E2E TypeScript through the flat ESLint configuration and is blocking in PR checks. E2E class declarations use erasable fields, not parameter properties, because fixtures also load through Node's strip-only TypeScript support. Parsed link evidence is validated from `unknown` and requires literal-`true` attestations. Go build/vet/test/format checks remain blocking; the existing broad Go style-lint profile remains advisory rather than weakening its rules or claiming the backlog is clean.

Native Wails capability contracts run with
`GOWORK=off node --test scripts/wails-tool.test.mjs` in the existing bindings
freshness job after Task generation. They authenticate real pinned executables
and reject altered, foreign or redirected capabilities. Fast selector contracts
remain Go/Task-free; generated-binding freshness and actual application execution
exercise generation and its consumers.

Run the backend workspace suite with `GOWORK=off go test -count=1 ./internal/devworkspace`.
Fixtures select only the repositories needed by each scenario and copy immutable
Git seed bytes into independent repositories. Refusal matrices may share a fixture
only when each case preserves its inputs or restores the exact owned inode/state
before the next case. Git, Node resolution, process ownership, and durable output
operations still execute through their real implementations. Deadline tests use a
short client policy independently of caller cancellation; production timeout and
filesystem durability remain unchanged. No CI-specific timeout or parallelism
flags are required.

Dedicated creation tests retain the complete `Manager.Create` lifecycle, including
interrupted publication. Other scenarios start with completed owned worktrees and
real profile ownership instead of replaying creation coordination during setup.
Graph fixtures stop at the stage each scenario needs: planned graphs skip Git and
installation; linked graphs retain real Git and applied links, letting installer
tests perform their own installation once. Ownership and lifecycle scenarios
retain the real operations they exercise.
Large-consumer transport tests use long shared ancestors to exceed argument byte
limits with fewer physical trees, and assert the byte-budget boundary explicitly.
Upstream fixtures register extra SDK sources only for selection-change cases.
Feedback authority and shutdown fixtures prepare only source paths and graph
metadata; their actual private-file, flush, native-handle, and process-disposal
checks still run, without unrelated Git or dependency installation.
Dependency authority scenarios keep independent repositories and parallel cases,
rather than serially resetting and revalidating one mutable remote.

Performance probes exercise real Git and filesystem paths without building
host/plugin artifacts or changing CI settings:

```bash
GOWORK=off go test -run '^$' -bench 'BenchmarkCheckoutStatuses|BenchmarkBuildSourceInputs' -benchmem ./internal/devworkspace
GOWORK=off go test -run '^$' -bench 'BenchmarkSnapshotSizes|BenchmarkCommittedOutputBaseline' -benchmem ./internal/devoutputs
```

Compare uncached suite runs separately from profiled or concurrent runs.
Snapshot reuse is limited to scratch bytes, never filesystem metadata or digests.

`task fmt` and `task check:fmt-check` select tracked and nonignored Go source through Git, preserving spaced filenames with NUL-delimited arguments. Both use `goimports` for formatting and imports; they never traverse ignored `node_modules`, prepared Wails sources or other tool caches.

See [worktree lifecycle](development-worktree-lifecycle.md), [package linking](development-package-linking.md), [build/watch graph](development-watch-graph.md), [instance profiles](development-instance-profiles.md), [sessions](development-sessions.md), [baselines](development-baselines.md) and [authenticated control](development-control.md) for producer contracts and platform evidence.

## CI dependency payload caches

Actions restores native Go module/compiler and pnpm content-store payloads using
the participating host, SDK, UI and plugin dependency inputs. UUID-owned host
compiler caches remain isolated. Installed trees, profiles, source outputs and
ownership receipts are not restored from these caches.
Go payloads use an exact dependency key with a fallback confined to the same
Linux image, architecture and resolved Go version. Native Go validates reusable
objects when dependencies change. Successfully restored/produced Go payloads
are saved independently of browser assertions; an assertion failure must not
discard dependency/compiler work. Cancellation does not publish a new cache.

PR Go jobs restore the default branch's native Go snapshot without publishing
PR-local copies. The nightly build can refresh the snapshot after build and vet,
independently of the full test results. Bindings use a fresh, authenticated Wails
installation from the same job, never a cached executable or receipt.
The jobs capture `go env GOCACHE` and pass that absolute path as `GO_BUILD_CACHE_DIRECTORY`
to every Task invocation. `task check:go-cache` verifies the effective Go cache
matches before verification starts. Standalone and workspace defaults remain
unchanged; an explicit cache override must be nonempty and absolute.

Linux development headers remain required by the pinned Wails transitive cgo
dependencies even for server builds. Linux native CI jobs use the prebuilt
`ghcr.io/omniviewdev/omniview-ci` container: most still pull the tag
`ubuntu24-v1`, which is no longer rebuilt, and the kit probe shards pull the
digest in `.github/ci/image.lock`. `ci-image.yml` rebuilds the image weekly and
when its inputs change. E2E verifies the image's native and Chromium OS dependencies
without running APT. Browser binaries retain their exact-version payload cache.
See [native toolchain maintenance](development-native-toolchain.md#ci-image-maintenance-and-runner-choice)
for image updates, bootstrap requirements and runner security tradeoffs.

The host React compiler processes owned source, including runtime and benchmark
sources, rather than reprocessing built dependency/distribution bundles. Actual
compiler/render regressions run on Linux and native Windows.
Managed live delivery scans the actual linked publication and runtime entries
before initial dependency optimization. The cold-browser journey requires one initial document,
no optimizer HTTP failures, actual plugin rendering and same-origin reconnect.

