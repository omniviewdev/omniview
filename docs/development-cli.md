# Development instance CLI

`omniview-dev` manages isolated development workspaces and controls their running
hosts. Workspace commands own builds, links, and supervised services; instance,
plugin, settings, credentials, and operation commands use the authenticated host API.
Marketplace publisher CLI commands are unchanged; `plugin list` here means plugins
installed in the selected instance.

On macOS, the application cask installs and updates `omniview-dev` alongside the
desktop app:

```sh
brew install --cask omniviewdev/tap/omniview
brew update && brew upgrade --cask omniviewdev/tap/omniview
omniview-dev --help
```

For source development, bootstrap the CLI through the public task, which prints
its actual immutable absolute executable path. The host consumes the published
plugin SDK declared in `go.mod`. Read `sdkFloor` from `"$DEV" version --json`
for the minimum published SDK accepted by that controller:

```sh
DEV="$(GOWORK=off task --silent dev:cli:build)"
"$DEV" instance inspect --workspace /path/to/workspace
```

For local SDK development, explicitly select its source with
`SDK_SOURCE=/canonical/path/to/plugin-sdk`. Inside a selected enclosing workspace,
the task may resolve SDK source from its canonical manifest instead; it never
guesses a sibling. Do not use an ad hoc Go replacement or install a CLI into the
feature checkout. Keep using the returned `"$DEV"` path rather than guessing a
`bin` location.

Build the CLI from the selected host worktree when switching source cohorts.
An immutable CLI built from an older checkout retains that checkout's validation
rules; selecting a newer host does not update the executable. Current UI checks
exclude comparison benchmarks while still rejecting legacy dependencies in
runtime consumers.

Source refs across repositories are not automatically compatible. The reported
host commit `187e5336f1c9a4b9d58d32890649d7db9d80d413` and Kubernetes commit
`f366018a7fac1fbd91c43bb2abb6dcfc9149a5b1` fail strict peers: Kubernetes selects
React Query 5.90.21 and Vite 5.4.21, while linked host packages require
`^5.105.0` and `^7.3.7`. Kubernetes commit
`4fab2158ad2531bdba37782567b794b5e34cf726` on
`origin/feature/frontend-upgrade-3bd7bcc6` declares those newer versions.
This is a manifest-compatible candidate, not a runtime-tested cohort. Select refs
explicitly and verify the resulting application; never disable strict peers.

Link planning reports provable conflicts between ordinary exact, caret, and tilde
manifest ranges before installation, naming both consumer and linked manifests.
Overlapping ranges are not proof that a selected lockfile resolves compatible
versions. Complex ranges and policy-adjusted peers remain the native resolver's
decision; a clean planning result does not replace strict installation.
When a peer itself comes from selected linked source, planning compares that
package's actual manifest version with the linked consumer's peer range. It names
the consumer, peer requester, and selected provider manifests. A stale dependency
range does not replace the selected provider's version. Generated `workspace:*`
overrides do not suppress this check; unrelated policy overrides still defer to
native resolution.

Commit pins must already exist in the registered source repository. A
`local_ref_missing` error names the repository and pinned object without printing
Git stderr or remote URLs. Explicitly fetch the branch containing that object in
the registered source repository, then repeat the selection. The CLI never fetches
an unknown pin automatically; explicit remote-tracking branch selection retains
its existing fetch behavior.


Go source preflight also checks direct SDK imports against non-test package source
before installation: in source mode in the selected SDK worktree, in published
mode in the verified module-cache directory of the effective release. It scans
platform/tag variants conservatively and, in source mode, accepts ordinary
uncommitted SDK source additions. This is source-presence evidence, not proof of
exported API compatibility, target-specific buildability, or future source
generation.

An owned supervisor can remain alive after a launch failure. `workspace up`
refuses to replace it and reports its launch phase and recovery command, including
the absolute manifest target. Use the reported command: failed builds normally need
`workspace refresh`, not another `workspace up`. A retained supervisor is not
evidence that the application is ready.

`workspace recover` does not require a failed supervisor to be stopped first.
For materialized workspaces, recovery validates retained intent and proof before
authenticated shutdown.
Completed manifests must still match their owned lifecycle journal before any
shutdown. Interrupted creates whose journal exists before `workspace.json` is
published can resume materialization through `workspace recover`.
An interrupted materialization is resumed only after the owned supervisor exits.
Initial launch recovery can reuse the genuine protocol evidence saved in
`launch.json`, even if linking failed before accepting a link journal. Missing
proof still requires explicit `--link-evidence FILE`; recovery never invents proof.
If a refreshed launch fails after dependency preparation has already completed,
recovery resumes its retained `start` or `verify` boundary instead of reinstalling
the captured cohort. Each launch generation is minted and recorded in the private
refresh intent before its supervisor is spawned. A UUID or environment selection
alone grants no launch authority. The controller captures its actual child before
reaping can permit PID reuse and issues a private, one-shot native launch handoff.
Only that exact process identity can claim it, before publishing supervisor state.
Recovery requires the claimed handoff to match the selected process and fences
shutdown by both generation and native identity. Different successors and direct
`supervise` replays are refused, including reuse of a known generation.

Potential attempts remain recorded across interruptions before ownership publication;
recovery never infers authority from whichever supervisor happens to be latest.
Malformed, zero, noncanonical or duplicate persisted generation identities are
rejected, never normalized into authority. Older retained intents without native handoff
proof cannot adopt or stop a live owner automatically. Inspect ownership before
an explicit transition. These private metadata and native invocation checks are
not a sandbox against a same-user actor who can rewrite metadata or executables.

`workspace restart` also starts a stopped or exited workspace using its saved
launch settings. Missing or exited supervisors are not errors by themselves.
Live ownership conflicts and generation changes remain refusals. On Darwin,
authenticated shutdown still waits for the exact supervisor's kernel exit before
starting a successor.

The target application must have been built with `devcontrol` enabled and launched
against the workspace. Release builds do not advertise a control endpoint.

## Controller and host identity

Run `omniview-dev version --json` and `"$DEV" version --json` to compare the
installed controller with the one built by the task. Each reports its own
executable, embedded revision and modified flag when known, registered commands,
protocol and schema versions, composition version, and SDK floor and policy
fingerprint. This command does not inspect a checkout or contact a host by default.

Check required capabilities before launching or verifying a plugin:

```sh
"$DEV" version --require link-evidence-auto --require vendored-tarballs --json
"$DEV" version --require 'plugin verify' --json
```

`--require` checks each exact command path or feature in `capabilities` before
contacting a host. A missing entry returns `missing_capability` (exit 4), with
the one-based requirement number. `link-evidence-auto` covers implicit proof
derivation on `workspace up` and `workspace create --start`, not offline
preflight. `vendored-tarballs` covers validated local archives, not arbitrary
`file:` dependencies. `pnpmVersion` gives the controller's pin.

Older installations may lack `version`, `--require` or the feature itself.
That alone does not explain a launch failure. Do not use `--help` as a
capability check: older binaries can show group help and exit successfully
for an unknown subcommand. Run the build task above in the
trusted host checkout and repeat the check with the printed path. Keep using
that path, not the newest cache entry or a different executable on PATH.
The task does not replace the installed CLI. For graph hints use
`"$DEV" plugin verify --path /absolute/path/to/plugin`; this reads declared
visual packs and assets locally without installing or launching the plugin.

Add `--workspace NAME --root COLLECTION` to compare the authenticated host's
executable, version, revision, generation, build mode, UI and state root. Older
hosts may report unknown build facts. These describe the host build, not which
document or plugin code has mounted. Authentication failure exits nonzero.
A successful comparison reports the authenticated control protocol and
descriptor schema. Different revisions alone are not an incompatibility;
a matching handshake does not prove artifact trust or explain a readiness
timeout.

Current controllers read both the original `ref`/`commit` repository fields and
today's `configuredRef`/`baseCommit` without rewriting discovery. Both pairs
describe workspace configuration, not the running host revision. Older
controllers may report `invalid_discovery` for current records even when file
permissions are correct. Preserve the records, check ownership and retry
`"$DEV" instance inspect --workspace NAME --root COLLECTION --json` with the
current controller and the same home and state directory used at launch.
Never edit discovery, tokens or artifact records to force acceptance.

## Target selection and authentication

Workspace-targeted commands accept `--workspace <name-or-UUID-or-path>`. An enclosing
`workspace.json` or absolute `OMNIVIEW_WORKSPACE_FILE` is also accepted. Explicit
and environment targets must agree. Multiple enclosing manifests are ambiguous.
There is no production fallback.

A registered workspace name or full UUID can be selected with
`--root /path/to/repository-collection --workspace my-feature`. Without `--root`,
name lookup searches ancestors of the current directory for the A03 source
registry, then uses its workspace identity/journal lookup. Use `./name` to select
an unambiguously relative directory instead of a registry name. Unknown or
ambiguous names fail rather than guessing.
`instance inspect [WORKSPACE]` accepts the same workspace selector positionally.
Workspace lifecycle commands apply the same rule to positional selectors and
`--workspace`. With an explicit `--root`, a simple name always selects from that
collection, even when a directory has the same name. A missing `./path` never
falls back to a registered name.
The positional selector and `--workspace` must agree when both are supplied;
plugin and operation positional IDs remain resource IDs, not workspace selectors.


From a host Git checkout, `workspace collections --json` lists reachable, validated
collections associated with that repository's registered Git worktrees. It does
not scan sibling directories, create a global index, select a profile, or fetch
refs. Invalid, redirected, and unavailable collections are omitted; an orphaned
collection without a registered host worktree still needs explicit `--root`.
Choose a returned root explicitly with `workspace list --root COLLECTION`.
Listing skips directories without a `workspace.json`; existing malformed or
unreadable manifests still cause an error.

The client reads the private per-workspace discovery record and token reference,
verifies the process start identity, then authenticates `instance.inspect` against
the actual endpoint. Its descriptor must match the manifest's UUID, isolated state
root, discovery instance UUID, complete process identity, control endpoint and
host generation. A healthy port alone is never sufficient. Tokens are not accepted
on the command line and are never included in JSON output or diagnostics.

Discovery uses the authoritative instance profile's UUID-owned runtime directory,
including when persistent state is custom-bound elsewhere. A directory beside a
custom state root is not a discovery source and cannot redirect the client.
The selected profile depends on the caller's home directory. Missing discovery
there does not prove that a host launched under another `HOME` stopped. Use the
launch account and home to inspect the host before starting another instance.

## Commands

Commands, flags, help, and shell completion use Cobra. Every group and command
supports `--help` without selecting a workspace or contacting a running host.
`help workspace up` is equivalent to `workspace up --help`. Usage failures list
valid commands without echoing private argument values.

Generate completion with `completion bash`, `completion zsh`, `completion fish`,
or `completion powershell`, then load the output through your shell's normal
completion mechanism. Completion follows the command tree and offers only flags
valid for the selected command:

```sh
source <(omniview-dev completion bash)
```

Flags accept `--flag=value` and may appear before or after positional targets
within a command. Repeat selection flags to supply multiple values. Boolean
overrides use `--watch=false`; `--` ends flag parsing for dash-prefixed targets.

`disk` commands find and reclaim the space that development writes. See
[Development disk space](development-disk.md).

### Repository and workspace lifecycle

Repository mappings belong to the collection, not to any single workspace:

```sh
"$DEV" repository list --root /path/to/collection
"$DEV" repository add my-plugin --source /path/to/plugin \
  --ref main --directory my-plugin --root /path/to/collection
"$DEV" repository remove my-plugin --root /path/to/collection
```

Adding a mapping preserves existing mappings. Removal refuses repositories still
referenced by workspaces or retained lifecycle resources; it never deletes source
repositories or worktrees. The host repository cannot be removed.

Remote-tracking selections such as `origin/main` or
`refs/remotes/origin/main` fetch the requested branch before resolving it.
The manifest retains the named base ref and records its resolved base commit.
Explicit commit pins do not fetch. Selection edits preserve committed plugin
metadata from existing worktrees.

```sh
"$DEV" workspace edit feature --add-repo my-plugin --apply
"$DEV" workspace refresh feature
"$DEV" workspace update feature --repo my-plugin
"$DEV" workspace recover feature
"$DEV" workspace evidence feature --json
"$DEV" workspace reset-modules feature [--json]
```

`workspace create` without `--start` saves launch preferences without starting
tools or claiming a successful launch. For example:

```sh
"$DEV" workspace create feature --root "$COLLECTION" --repo plugin-sdk \
  --mode native --ui next --watch=false --live-frontend=false
"$DEV" workspace preflight feature --root "$COLLECTION" --json
"$DEV" workspace up feature --root "$COLLECTION"
```

The first `up` uses those preferences, including explicit false values. Later
commands inherit saved launch settings unless overridden. For UI selection,
`--ui current|next` wins over `OMNIVIEW_UI`, then the saved choice, then
`current` (also for older settings with no choice). `launchSelection` in
create, preflight and up JSON reports the UI source, mode, watch and live
frontend choices. `--isolated-plugin-home` requests an isolated plugin home.
Native MCP cannot obtain private confirmation. Use `--mode native --mcp=false`
for actions requiring confirmation.
Plain `recover` replays an interrupted operation's recorded choices, ignoring
ambient `OMNIVIEW_UI`. Do not pass launch overrides unless they match the
recorded operation.

`--state-root` names an absolute canonical **leaf**, not its container. For
example, `/private/tmp/example/profile/state` uses the absent or empty dedicated
container `/private/tmp/example/profile`. No path component may be a symlink.
The leaf must be named `state`. Create validates this before selecting refs.
If creation stops after recording intent, use the reported workspace UUID and
`resumeArgv` instead of creating another workspace.

`workspace retained list --root "$COLLECTION"` lists resources deliberately
kept by removal. Review `workspace retained plan UUID --root "$COLLECTION"`
before `workspace retained purge UUID --root "$COLLECTION"`. Purge permanently
deletes the retained profile and branches for that UUID, not a reused slug.
Finish any rebase or bisect using those branches before purging.

New checkouts retain both directory identities and a unique Git administrative
receipt. Older checkouts retain their original path, branch and marker checks;
these cannot prove that a checkout was not recreated at the same path. Never
replace a checkout by hand. If both the checkout and its Git registration are
gone, stop and unlink the workspace, then use `workspace resume UUID --root
"$COLLECTION" --restore-worktree REPO_ID`. This restores only the recorded
commit, not uncommitted files. A restored checkout gets fresh identity checks.

`edit` persists selection/ref/name/port edits.

Linked rename validates aggregate files, producer outputs, and generated metadata
before recording intent. It tears down old-root links under the lifecycle and
stopped-profile guards, then applies strict root admission before moving anything.
Only exact validated owned paths receive temporary admission; changed bytes,
foreign neighbors, redirected paths, and unfinished producers remain refusals.
Interrupted teardown resumes at the old root; interrupted move resumes from its
persisted lifecycle journal. Link journals containing absolute roots never move.
Validated nonsecret saved launch options, including protocol evidence, survive rename.
The lifecycle journal carries that configuration across generated-output cleanup;
the new root republishes it through the generated ownership ledger. Interrupted
publication resumes without adopting foreign files.
Exact launch publication bytes are journaled before publication, so recovery can
finish ledger recording after interruption without accepting different bytes.
Validated baseline seed markers and intents also survive rename. Restart retains
the original seed receipt and disclosure instead of snapshotting the source again.
Build outputs and secrets do not move, and workspaces without saved launch options
still require explicit launch setup.
Use explicit `edit --apply` to rebuild and relink at the new root.
With `--apply`, stop owned services, relink dependencies, rebuild and restart
only a previously running workspace. `edit --apply --timeout 10m` sets a single
positive deadline across stopping, editing, refresh and readiness. Omit it to
use the saved launch timeout. Plain `edit` does not accept `--timeout`.
Canonical edit intent is validated before `--apply` stops a healthy supervisor;
the mutation repeats that planning under its lifecycle lock.
`refresh` uses the current worktree contents without advancing Git refs. `update`
fast-forwards selected repositories before refreshing; it does not discard dirty
edits or reset branches. `recover` resumes refresh work using its durable journal.
Existing `resume` and `rollback` commands handle interrupted workspace creation.

Failure recovery commands include an absolute `--workspace` manifest path. They
can be copied into a shell outside the collection without discovering or selecting
another profile. A conflicting workspace environment still refuses the command;
unset stale context explicitly rather than falling back to another target.

During a slow launch, `workspace up` prints the current wait on stderr about
every ten seconds. `workspace inspect` reports `waitStage` separately from
`lastProbeFailure`: a retry may be reconnecting to host control after an earlier
browser probe failed. These are observations, not proof that the UI mounted.

`invalid_launch_record` identifies an unreadable private record without exposing
its contents. Preserve the workspace. Use the matching controller or a fresh
workspace; do not edit the record to drop a retired SDK approval.

Supervisor inspection does not queue behind a source or shutdown operation.
During shutdown, `launchPhase: "stopping"` and `waitStage` identify the current
wait, such as `build-authority`, `plugin-control`, `host`, or `leases`. A busy
observation does not attest host readiness. A response from a replaced supervisor
generation is refused rather than reported as the current ready application.
If the same owner exits before final verification, inspection restores its saved
stopped proof or reports a crash; it never returns stale readiness.
The authenticated supervisor status request has a 20-second client deadline,
including its response body. A stalled observation returns exit 7 with
`code: "timeout"` and retains ownership; it does not mark the supervisor dead.
Canceling a queued request releases its wait without authorizing delayed
mutations. Canceling an admitted shutdown does not prove disposal: exact process
handles, output writers, and leases remain with the owner until cleanup completes.
The owner continues cleanup after the caller's deadline, joins in-flight launch
work, and releases its process and workspace lock only after confirmed disposal.
Each shutdown wait-stage transition is saved for crash inspection. Late producer
completion cannot restore readiness after shutdown has been admitted.

Removing a repository selection retires its worktree but keeps its branch
ownership record for later reselection or explicit branch deletion. Link, unlink,
refresh, and workspace removal validate only live worktrees; a deliberately
retired source is not a missing checkout. A missing or replaced selected worktree
still blocks these operations.

An externally changed dependency tree is a different failure. For example,
running an unmanaged `pnpm exec` can trigger a standalone installation and change
`node_modules` outside the recorded producer transaction. The resulting
`owned generated tree changed`, `node_modules changed before Vite start`, or
`repository output still has an active or interrupted writer` refusal protects
unverified bytes. Neither `workspace recover` nor `workspace refresh` authorizes
deleting or adopting that tree. Do not delete the tree or rewrite its ownership
record by hand to force cleanup.

`workspace reset-modules` is the explicit recovery. It requires a stopped
workspace (the same lifecycle lock and stopped-profile guard as `link`; a running
supervisor or live consumer is refused). For a complete dependency link, it
deletes every journal-owned `node_modules` tree, the TypeScript and Vite loader
caches inside it, the external Vite optimizer cache, and any `node_modules` at the
composition root or a selected package root, including trees left by an
interrupted writer. It then reinstalls through the recorded composition installer,
so the new trees are snapshotted by a recorded writer. Foreign bytes are never
adopted. Distributions, bindings, shims, the YAML worker, root-level config
timestamp files, their publications, and build reuse records stay untouched. A
target that resolves through a symlink is refused. The result lists the removed paths; `--json` returns
`{"workspaceID", "phase", "removed", "reinstalled"}`. If the reinstall fails, rerun
the command; if the lockfile was left unverified (the link stays `applying`, and `unlink`
and `reset-modules` both refuse it), run `workspace recover`, which keeps those bytes as a
receipt and restores the original files, then `unlink`, and relink.

When an `unlink` or `remove` was interrupted by such a refusal (link phase
`unlinking`), `reset-modules` only deletes the same trees and forgets their
records, without reinstalling into the partially restored overlay, and reports
`reinstalled: false`. Every other output and its pending restoration stay for the
rerun `workspace unlink` or `workspace remove`, which then completes. Other
incomplete phases are refused except `applying`: explicit reset also deletes
selected dependency trees in that phase without running an installer. Then rerun
the original `workspace up` or `workspace link` command with the same exact
workspace and protocol evidence. For first launch after an unmanaged frozen
install, follow the diagnostic's ordered `nextCommands`: inspect ownership,
stop, reset modules, preserve/reconcile any separately reported producer outputs,
then restart with saved launch settings and protocol evidence. A package
postinstall can create an ignored producer output before managed ownership exists;
module reset deliberately leaves that output untouched. Reconciliation preserves
it externally before restoring the committed baseline. If retained refresh intent
exists, the diagnostic ends with `workspace recover` instead of restart.
For an `unlinking` journal, the diagnostic instead ends with `workspace unlink`
after reset, even when launch settings exist: teardown must finish before any
new launch. It also supplies this teardown action without saved launch settings.
Preserve any wanted dependency bytes externally first.
Use the managed launcher for package commands to retain pre-run verification.
That verification does not prevent pnpm from writing task state.

### Checks without package-manager writes

Stop the linked workspace and any external watchers first. Run the installed
tools directly through `workspace check`:

```sh
"$DEV" workspace check feature --root "$COLLECTION" --package host --kind typecheck
"$DEV" workspace check feature --root "$COLLECTION" --package runtime --kind test --filter src/activity/client.test.ts
"$DEV" workspace check feature --root "$COLLECTION" --package kit --kind lint:css
```

`typecheck` (default) and `test` support the host, runtime and selected kit.
`lint:css` checks kit and `ui-next` styles. Checks use private scratch and
refuse missing tools or changed dependencies. They neither install dependencies
nor repair ownership. Run Storybook and unsupported checks in a separate checkout.

### Read-only ownership inspection and standalone reentry

```sh
"$DEV" workspace ownership feature --root "$COLLECTION" --json
"$DEV" workspace preflight feature --root "$COLLECTION" --ownership --json
```

`ownership` checks every selected composition module root (including the aggregate
store), staged producer boundary, and recorded cache. It enumerates all conflicts
without installing, starting processes, creating metadata/locks, or changing
receipts. Results are point-in-time observations, not reusable launch authority;
each real writer repeats its admission checks. Active or interrupted writers and
pending restoration are not reported ready.
Changed file/link/special-file root kinds are reported per boundary without
discarding other selected conflicts. Genuine I/O failures and cancellation remain
errors, not ownership drift. Regular-file payloads are opened without following
links, with nonblocking opens where supported; opened type and identity are
checked before hashing. Dependency links remain opaque link observations.
On Windows, metadata and identity come together from the initial metadata-only
handle; a preceding pathname-only observation is never upgraded into identity
proof. Later payload opens must still match that original handle's identity.

Ordinary `preflight` remains lightweight and reports `ownershipChecked: false`.
The explicit `--ownership` option performs the recursive ownership scan and
includes its report. Neither form certifies source trust, runtime readiness, or
the absence of a mutation after inspection.

Conflicts name the producer, consumer, absolute target, ownership state, phase,
bounded differing paths and file kinds. Publication conflicts also identify the
stage and backup. Typed ownership details survive supervised build/status
transport; arbitrary compiler output stays redacted. `inspect` and `paths` expose
separate `metadata` locations for workspace ownership, links, producer receipts,
launch status and profile state. A reserved profile path need not exist.

For standalone-to-managed reentry, inspect once before linking. Preserve **every**
reported unowned module root externally while stopped. No command silently adopts
those bytes, and `reset-modules` is not a nondestructive preservation operation.
An interrupted `applying` link can use the stopped, explicit selected-module
reset above before retrying the original launch.
Replay accepts only the same validated journal's exact original or applied bytes;
already-applied aggregate files from a failed install need not be removed.
Changed or unverified aggregate files still require preservation and explicit link
recovery; reset never adopts those bytes. Retain source/profile data and resolve
separately reported conflicts.

### Managed bindings and explicit producer reconciliation

```sh
"$DEV" workspace down feature --root "$COLLECTION"
"$DEV" workspace bindings feature --root "$COLLECTION" --json
```

Use `workspace bindings` in an already-linked managed workspace instead of
running standalone output generation there. It invokes the canonical `task
bindings` through the existing staged graph producer, holding stopped-process,
worktree and profile guards. It verifies the selected effective SDK before and
after generation, retains the saved browser/native build context (browser for a
never-launched workspace), and publishes only validated output. Standalone
checkouts still use `task bindings`; raw Wails generation is not supported.

If a standalone producer changed a journal-owned output, or a package postinstall
created an unowned output, preserve that exact boundary before restoring its
current committed baseline:

```sh
mkdir -m 700 "$PRESERVATION_DIRECTORY"
"$DEV" workspace reconcile-output feature --root "$COLLECTION" \
  --producer bindings --consumer "$HOST_DIRECTORY" \
  --preserve-at "$PRESERVATION_DIRECTORY/bindings" --json
"$DEV" workspace bindings feature --root "$COLLECTION" --json
```

The preservation directory must already be private and outside both the
collection and profile. The exact destination must not exist. Source and
destination parent directory handles are pinned to their recorded identities;
the no-replace rename is handle-relative, with no pathname fallback. This
preserves the entire output, including unknown bytes and directory identity;
cross-filesystem moves are refused rather than copied/deleted. A changed parent
namespace cannot redirect the move and causes refusal before further inspection.
Reconciliation never adopts or deletes the preserved tree, changes unrelated
outputs, or resets source/profile data. It restores only this producer's current
committed baseline through the existing publication state machine. Interrupted
reconciliation retains an intent: rerun the same command with the exact original
preservation path. Source, parent or preserved-byte changes cause refusal.
Recovery commands reuse that retained path without creating another directory.
For new preservation, guidance chooses a sibling of the collection after checking
that its parent and the producer share a filesystem. If that layout crosses
filesystems, choose a private external path on the producer filesystem explicitly;
guidance does not emit a restart that skips the blocked preservation.
Retained refresh operations resume with `workspace recover`, not `restart`, so
the original intent records and fences the successor generation.
Supported exact producers are `bindings`, `distribution`, `shims`, and
`yaml-worker`. For an unowned output, this explicit command authorizes preservation
only; it never admits existing bytes as managed producer output.

For standalone verification, place compiler build-info outside managed module
trees (for example, `tsc --noEmit --incremental false` when the project supports
it). Tools that write managed caches must use their existing managed writer
lifetime; arbitrary test/build commands do not gain cache ownership.


Managed Vite loaders use an owned, precreated `node_modules/.vite-temp` directory,
so their interrupted writer is part of the explicit dependency reset. Fresh
workspaces no longer register a separate root timestamp-file writer. Root-level
timestamp artifacts remain unmanaged and are never adopted or deleted by this
reset. A proofless live root-loader entry from an older journal remains a safe
refusal; a writer token alone cannot prove that its producer stopped.
New cache roots are created exclusively through pinned parent handles with private
protection established at creation: owner-only mode on Unix, and the current user
SID plus a protected owner-only DACL on Windows. Existing directories are never
adopted or permission-repaired by this creation path. Windows POSIX-style mode
bits are not an ACL/ownership proof; preservation directories likewise require
actual private ownership and access protection, not merely `chmod`/mode settings.

Refresh commands reuse saved launch settings and protocol evidence. Supply launch
flags for a workspace that has never launched, or override saved settings
explicitly. `workspace evidence` inspects reusable protocol proof;
`--link-evidence FILE` applies supplied proof through the normal link operation.
Refresh revalidates link state rather than treating old link freshness as current.

`workspace restart` accepts no launch overrides: it reuses saved launch settings
and protocol evidence. Use `workspace refresh` to change launch settings.
Flag errors identify registered offending names and the exact subcommand help
command, but never echo values or arbitrary unknown names.

Plain `workspace edit` requires a stopped supervisor. Its refusal includes an
exact absolute-manifest `omniview-dev workspace down --workspace MANIFEST`
command. `edit --apply` manages stopping and refresh with retained prerequisites.

A `link_conflict` identifies the dependency path and link phase. When completed
links retain valid protocol proof and saved launch settings, the diagnostic offers
the exact workspace refresh command. Refresh may stop and restart the workspace
and still refuses overlapping edits it cannot preserve safely. Missing
prerequisites or incomplete links instead point to the applicable command help;
do not edit receipts or assume that `up` will adopt changed dependency files.

### Protocol evidence

Every `--link-evidence FILE` argument is a report file path, not inline JSON.
Plain `create` rejects this one-shot flag. Pass it on `up` or `create --start`.
An explicit report must be complete on its own; invalid input never falls back
to a saved report. Before automatic probing, launch checks local SDK and option
requirements. If multiple checks fail, JSON error details include `issues` in
display order. `blockedChecks` identifies checks skipped because source selection
failed. This assessment does not establish network, build or runtime readiness.
Unlike read-only `preflight`, `create --start` fetches explicitly selected
remote-tracking refs before checking their SDK requirements. Creation uses
those exact checked commits even if a branch moves during the protocol probe.
`workspace evidence` without that flag only inspects saved proof. A fresh workspace
returns structured `evidence_missing` with `state: absent`, without creating a
link journal. Supplying the flag invokes the normal link operation; it is not a
proof-only save.

`workspace up` and `workspace create --start` derive the report when it has none and no `--link-evidence` was given: they read the collection's `.omniview-dev/link-protocol.json`, and otherwise run the probe below themselves, once for the pinned pnpm, and store the report there (a private file, replaced atomically). They print what they are doing and how long the probe took (8 to 11 s where it was measured, with the registry in reach). The probe ends at the command's `--timeout`, at its own bound of 90 s, and when the process is interrupted or terminated; on each of those ends its pnpm and node processes are gone and its temporary directory is removed. A probe that could not be had is `link_protocol_probe_failed` (exit 3) with a sentence. When the npm registry (`registry.npmjs.org`, the probe's only network access) cannot be reached, the sentence says so in seconds and not after pnpm's own retries, and nothing is stored. `workspace link` and `workspace refresh` do not derive the report, because they are not on the new-UI one-command path (`task dev`): they take the flag, the evidence the workspace was launched with, or that stored report. As in every supervised build, the check of the pnpm version (`pnpm --version`) runs under the real `HOME` and may write pnpm's own cache there.

To run the probe by hand (to name the report, or on a machine that can reach the registry, to carry the report to one that cannot: copy the file to `$COLLECTION/.omniview-dev/link-protocol.json` there, or pass it with `--link-evidence`), from the selected host source checkout:

```sh
GOWORK=off A11_PROTOCOL_PROBE=1 A11_PROTOCOL_REPORT=/absolute/path/link-protocol.json \
  go test ./internal/devworkspace -run '^TestLinkPinnedProtocolProbe$' -count=1
```

The probe uses disposable repositories, the native pinned pnpm executable, and the npm registry, which it needs to install React into a private store. It writes the report only after live distribution replacement,
recursive peer checks, and runtime checks pass. The current report schema contains
`protocol`, `versions`, `atomicDist`, `peers`, and `runtime`; the selected pin is
validated exactly. Do not construct acceptance booleans manually or reuse a report
for a different protocol or pnpm version.

Use the emitted file with `workspace preflight --workspace MANIFEST
--link-evidence FILE`, then `workspace up --workspace MANIFEST --link-evidence
FILE` after resolving reported source prerequisites. Inspection of saved proof is
not certification that installed dependency bytes remain unchanged.

### Published and source SDK modes

The workspace manifest's `links.sdkRepositoryID` is the single selector. A
workspace that selects the `plugin-sdk` repository is in **source** mode: every
Go consumer builds against that exact checkout, including dirty edits. A workspace
that does not select it is in **published** mode: the host and each selected
plugin build against the plugin SDK their own `go.mod`/`go.sum` publish. There is
no mode flag, no SDK version override, and no fallback between the two. Nothing
is cloned, fetched or added automatically, and consumer Go files are never
edited. `--reviewed-sdk-revision` stays removed.

Published mode accepts a released tag at or above the controller's own pinned
SDK (`sdkFloor` in `"$DEV" version --json`) whose module and go.mod checksums
equal a row of the controller's compiled-in reviewed-release table. Older rows
remain as review history, not permission to build below the floor.
A branch's own `go.sum` cannot attest itself: it must agree with a row the
controller already reviewed. An unknown version or a different checksum
tuple is refused with `sdk_release_untrusted` (exit 4), saying the release is not
reviewed by this controller. For a **below-floor** consumer, run these commands
in that consumer's repository, setting `FLOOR` to the exact `sdkFloor` tag
reported by the controller you will launch with:

```sh
GOWORK=off go get "github.com/omniviewdev/plugin-sdk@${FLOOR:?set FLOOR to sdkFloor}" &&
  GOWORK=off go mod tidy
git diff -- go.mod go.sum
```

Review the changes before retrying. For a newer unknown tag, rebuild the
controller from a trusted host checkout that adopts it rather than downgrading.
Investigate mismatched checksums; never bypass verification. Pseudo-versions
are not released tags. Verification against the Go checksum database
(sumdb) for tuples outside the table is not implemented. It is the way a future
extension could verify releases beyond the table, but `GOPRIVATE` and `GONOSUMDB`
commonly bypass it for `github.com/omniviewdev/*`, so it would not be a
dependable anchor today.

Each consumer is verified from its effective Go module graph with `-mod=readonly`
against a private modfile copy, never in the consumer. Go runs under the caller's
process ownership with `GOWORK=off`, `GO111MODULE=on` and an empty `GOFLAGS`
variable. An ambient `GOFLAGS` variable is therefore neutralized, but an empty
variable does not mask `GOFLAGS` set in the Go environment file (`go env -w`, the
file `go env GOENV` names): Go falls back to the file's value. A user-level
`-overlay`, `-toolexec`, `-modfile` or `-mod=vendor` there could change the SDK
source that is compiled although only `-mod=readonly` is pinned. The verifier
therefore reads the effective `go env GOFLAGS` through the same runner and
environment and refuses a non-empty value with `sdk_selection_conflict` (exit 4)
before it resolves or downloads anything. The message names the effective flags
(credential-redacted and bounded) and the fix: `go env -u GOFLAGS`, or remove it
from the file `go env GOENV` names. Refusal was chosen over `GOENV=off` so the
user's `GOPRIVATE`, `GOPROXY`, `GOMODCACHE`, `GONOSUMDB` and `GOSUMDB` settings
stay in effect. The check lives inside SDK verification, so it covers every
published path that verifies before it builds: build-graph nodes (including
bindings), the host build and a managed plugin rebuild. The read-only `workspace
preflight` reports it too, from the Go environment file, so it is not discovered
only at launch (exit 3 for the aggregate report).
Source mode is unchanged.

The other typed refusals are: any `replace` of the SDK, including a dormant
version-specific one, or a `vendor/` directory in the consumer's own files, with
`sdk_selection_conflict` (exit 4) before Go runs; missing go.sum checksums for the
SDK with `sdk_checksums_required` (exit 3); an unreachable module with
`sdk_dependency_unavailable` (exit 5); module-cache bytes that disagree with the
recorded module or go.mod checksum, including a tampered scratch or shared cache,
with `sdk_integrity_mismatch` (exit 4); an SDK that changes between the before
and after observation of a build with `sdk_identity_changed` (exit 4); a
go.mod that states no usable SDK requirement with `sdk_contract_mismatch`
(exit 3); and a release whose bytes do not provide `state-root-v1` with
`sdk_release_untrusted` (exit 4).
Missing go.sum entries of other modules are not reported as SDK checksum
problems: they surface as `sdk_dependency_unavailable`. Diagnostics from failed Go
commands are credential-redacted with one shared redactor before they are
bounded, never the reverse.

The extracted module directory is hashed in place (`dirhash`) and must provide the
`state-root-v1` capability. The built binary's Go build information must then name
exactly that version and checksum with no replacement. The shared module cache is
never repaired or deleted. Published-mode SDK import presence checks scan that
verified module-cache directory, not a checkout.

#### What the `verification` labels mean

`workspace preflight --json` and `workspace inspect --json` label each consumer:

- `unresolved`: only the consumer's declared requirement (and the refusals its
  files already prove) was read. Nothing was resolved, downloaded or
  integrity-checked.
- `verified`: in this controller's observation, (1) the extracted module-cache
  bytes hash (`dirhash`) to module and go.mod checksums that the controller
  itself reviewed (its compiled-in table), not merely what the branch's `go.sum`
  says; (2) the module provides `state-root-v1`; (3) the compiled binary's Go
  build information names exactly that version and checksum with no replacement;
  and (4) the identity was unchanged between a before and an after observation of
  the build. `verified` does not claim that the SDK's behavior was reviewed for
  safety or sandboxing, that the executable's bytes were compiled from the hashed
  bytes (build information is written by the go command and is not measured), or
  that the toolchain or environment is trustworthy.
- `historical`: a previous launch verified it. The workspace may have changed
  since; this is evidence of that launch, not a fresh observation.

A changed, refused or failed observation downgrades the consumer back to
`unresolved`.

`workspace preflight --json` and `workspace inspect --json` report an `sdk` object:
`mode`, and in published mode per-consumer `requiredVersion` (from `go.mod`),
`resolvedVersion` (only after a launch verified it), checksums and `verification`.
Preflight runs no installs, no network, no writes and no process; in published
mode it reads the Go environment file (`GOENV`, default `<user config dir>/go/env`)
and reports a non-empty `GOFLAGS` there, so the refusal appears at preflight as
well as at launch; module-cache integrity, checksums and capability are verified
only at launch. It reports the declaration and
the refusals the files already prove, never an effective resolution. `up` and
`create --start` print the mode and the resolved versions. Published mode is
browser mode only: `--mode native` is refused with
`sdk_published_native_unsupported` (exit 2); create the workspace with
`--repo plugin-sdk` for native development. To select source mode for an
existing workspace, register a trusted SDK checkout if not already registered.
Inspect the workspace owner first. If running, stop it only with authorization.
With the workspace stopped, use plain `edit` (without `--apply`) before launch:

```sh
"$DEV" repository add plugin-sdk --source PATH --ref REF --directory plugin-sdk --root COLLECTION
"$DEV" workspace edit NAME --root COLLECTION --add-repo plugin-sdk
"$DEV" workspace up NAME --root COLLECTION --mode native
```

For first launch, use plain `workspace edit` to select prerequisite repositories,
then `workspace preflight`, then `workspace up`. `preflight` reads files only (no network, no probe), so until protocol evidence is supplied (`--link-evidence FILE`), saved with the workspace's launch settings or stored in the collection it reports `link_evidence_required` and is not ready (exit 3): that is expected before the first `up`, which derives the evidence when none is supplied, saved or stored, and stores it for the collection. The
[protocol acceptance gate](development-package-linking.md#protocol-acceptance-gate)
documents how to generate genuine probe evidence. `edit --apply` requires accepted
protocol evidence and valid saved launch settings before stopping a supervisor or
changing selection. A bootstrap refusal leaves the manifest unchanged.

If an edit persists but its subsequent refresh fails, the error reports
`editApplied: true`, manifest identity, completed/pending phases, selected workspace,
and an exact `nextCommand` in its JSON details. Human output also names the
persisted edit and recovery command. Do not repeat the edit to hide an apply failure.
Partial-result identity comes from the persisted edit, including a changed slug
and manifest directory, rather than from the command's original target.

Retained refresh intent is immutable. An override mismatch names safe field paths,
captured operation and phase, and the exact command to resume saved intent without
overrides. Seed paths and protocol payload values are not included in that diff.
Complete the captured operation before requesting a different cohort.
Mismatch and partial-apply recovery commands use the shell-quoted invoking
executable, so source CLI workflows do not depend on a matching binary in PATH.

Successful stopped refresh/recovery remains stopped and not ready. It clears
current failure, wait-stage and recovery hints while retaining prior diagnostics
as `historicalError` and `historicalFailedStage`. Those fields describe history,
not an instruction to recover again.

Workspace commands print human diagnostics by default; `--json` returns structured
errors and results. Control API commands retain their JSON response envelopes,
except `credentials`, which prints for people unless `--json` asks for the envelope.

`workspace inspect` reports independent process, build, dependency, served-source,
readiness, HMR, and source-reload observations. Instance repository
`configuredRef` and `baseCommit` describe immutable workspace configuration.
Workspace `checkouts` samples the current commit, branch, dirty state, and source
digest. `readyCheckouts` samples those same fields after the last successful
readiness transition; a failed rebuild does not replace that observation.
`health.checkoutSinceReady` reports `unchanged`, `changed`, or `unknown`. Neither
checkout observation proves compiler inputs or the source served by a process.
`health.servedSource` remains `unknown` without artifact-to-source attestation.
The footer reports host readiness independently of served provenance. It shows
checkout changes since readiness and served-source evidence separately; a ready
host does not attest which source produced its artifacts.
Failures name the failed stage and a recovery command. An HMR connection alone
does not prove that an edited source module was served or executed.

`ready` describes infrastructure, not what an open tab imported. With either
shell open, run `workspace inspect feature --observe-ui --json` to request fresh
diagnostics from registered documents. Document probes share a two-second
budget and do not run on startup. `health.documents` identifies each responding
window, shell, role, boot generation, selected plugin UI phases and first failed
UI stage. A missing response is not success. A settings window does not confirm
that a workspace mounted. `health.publication` counts managed feedback
transactions within the supervisor generation. `publicationHeld` means the new
outputs have not been released; release does not acknowledge a browser reload.

To verify an actual source edit, add a unique quoted string to the module, then run:

```sh
"$DEV" workspace verify-reload feature --module /ui/path/to/module.tsx \
  --marker UNIQUE_SOURCE_EDIT_MARKER --json
```

The command authenticates the owned host and fetches the marker from its exact
owned Vite endpoint. An authenticated browser host can provide this capability
at `backend-ready`; native application readiness is a separate requirement.
Use the exact import path, including its query. The unchanged URL must serve the
marker before a cache-busted control can count as successful. Both responses
must contain the marker bounded by quotes, backticks, whitespace or the ends of
the response. For example, `reload-123-new` does not prove `reload-123`.
`responseDigest` and `cacheBustedControlDigest` are SHA-256 digests of the two
transformed responses. The CLI streams up to 64 MiB per response, including
inline source maps. This proves marker delivery, not browser execution, a
served revision, or a checkout-to-artifact binding. The included `checkouts` are separate
filesystem observations, not provenance for the response bytes.

To check mounting separately, put `data-omniview-source-marker="UNIQUE_SOURCE_EDIT_MARKER"`
on an element rendered under `#root` by that module. For each responding window,
`documents[].markerMounted` reports an exact attribute match. `false` means the
marker was absent; no document means no observation. Neither the command's exit
status nor a DOM match proves correct visual rendering. Remove temporary markers
after verification.

For control API commands, flags may appear before or after the single positional
ID/path, following the command group and action. `--id ID` can replace positional
IDs; `--path PATH` can replace positional paths. Control results are JSON, even
without `--json`, except those of the `credentials` commands (below).

| Command | Arguments | Meaning |
| --- | --- | --- |
| `instance inspect` | none | Authenticated actual instance descriptor |
| `extensions windows` | none | Discover registered diagnostic runtime names before selecting a document |
| `extensions inspect` | `[--window main] [--plugin ID] [--point ID] [--query TEXT] [--issues-only] [--include-sensitive]` | Live frontend registry, queued contributions, plugin state and captured problems |
| `extensions lookup` | `--point ID --plugin ID --resource-key KEY [--window main]` | Explicit supported resource-context resolution, without mounting components |
| `plugin list` | none | Installed plugin inventory in this instance |
| `plugin get` | `ID` | Installed plugin metadata |
| `plugin install-archive` | `--path ARCHIVE` | Install caller-owned archive without consuming the input |
| `plugin install-version` | `ID --version VERSION` | Install an explicit registry version noninteractively |
| `plugin uninstall` | `ID` | Canonical plugin uninstall transaction |
| `plugin dev link` | `--path SOURCE` | Canonical source-link/install/rebind transaction |
| `plugin dev unlink` | `ID` | Stop/unlink a managed development plugin; erases its stored credential settings like an uninstall, so linking it again asks for them again |
| `plugin dev start` | `ID` | Start canonical managed lifecycle |
| `plugin dev stop` | `ID` | Stop actual plugin backend and managed watcher/services |
| `plugin dev restart` | `ID` | Canonical restart and readiness |
| `plugin dev rebuild` | `ID --generation PLUGIN_GENERATION` | Rebuild only the expected plugin generation |
| `plugin dev status` | `ID` | Build/Vite/RPC/controller status and actual plugin generation |
| `plugin dev logs` | `ID [--cursor N] [--limit N] [--unsafe-output]` | Bounded log page; default 100, maximum 500 |
| `settings schema` | scope flags | Authoritative, redacted settings schema |
| `settings get` | scope flags, optional `--id KEY` | Redacted setting or map |
| `settings set` | scope flags, `--id KEY --value JSON` | Set one typed JSON value |
| `settings set-many` | scope flags, `--values JSON_OBJECT` | Canonical bulk settings mutation |
| `operation get` | `OPERATION_ID` | Current operation status |
| `operation wait` | `OPERATION_ID [--timeout 30s]` | Wait on an existing operation, not resubmit it |

Settings scope is `--scope host` (default), or
`--scope plugin --plugin PLUGIN_ID`. JSON values retain booleans, numbers, arrays,
objects and null; they are not converted to strings. Input must be exactly one
valid JSON value, at most 1 MiB. Bulk input must be an object. `--value -` and
`--values -` read stdin; this is recommended for sensitive input so it does not
appear in shell history/process arguments. Inputs are not echoed to diagnostics.

```sh
"$DEV" settings set --workspace /path/to/workspace \
  --id editor.wordWrap --value true --wait
printf '%s' '{"editor.fontSize":14,"editor.wordWrap":true}' |
  "$DEV" settings set-many --workspace /path/to/workspace --values - --wait
"$DEV" settings get --workspace /path/to/workspace \
  --scope plugin --plugin my-plugin
```

Setting IDs are provider-defined; inspect the schema instead of assuming the
example keys exist. Provider validation and persistence remain authoritative.
Sensitive and unknown values/defaults are always redacted at the host boundary.
This client has no secret-reveal flag or bypass of that policy.

## Extension diagnostics for agents

These commands read the shipped shell's extension registry (`ui/`). The next shell's UI extension points are not served by them: inspect those on the Extensions page and in Problems ([host reference](ui-next/slices/extension-runtime-v1.md#extensions-page-slot-overlay-and-plugins-card)).

The Extension Inspector and CLI use the same frontend diagnostic model. The CLI
asks the selected running document for a fresh capture through the authenticated
workspace control endpoint; it does not infer UI registrations from installed
plugin metadata or return a cached registry when the document is unavailable.
The default native document is `main`. Run `extensions windows` to discover
registered runtime names, then use `--window NAME` to select one. Wails browser
mode assigns names such as `browser-3`; these are not aliases for native `main`.
Discovery lists registered documents, not cached diagnostic data or a guarantee
of responsiveness. Every capture still requires a new correlated response from
the selected document's actual Wails window identity.
Wails registration stays in the host adapter, outside the standalone CLI's
pure-Go diagnostic broker and control transport.

```sh
"$DEV" extensions windows --workspace /path/to/workspace --json
"$DEV" extensions inspect --workspace /path/to/workspace --json
"$DEV" extensions inspect --workspace /path/to/workspace \
  --plugin kubernetes --issues-only --json
"$DEV" extensions inspect --workspace /path/to/workspace \
  --point omniview/resource/sidebar/infopanel --json
"$DEV" extensions lookup --workspace /path/to/workspace \
  --point omniview/resource/sidebar/infopanel \
  --plugin kubernetes --resource-key 'core::v1::Pod' --json
```

Snapshots distinguish registered contributions, pending target points, module
failures, captured crashes, and quarantine. Inventory includes every registration
in a single-mode point, not only its selected match. Point ownership and
contributing-plugin ownership are separate. The response identifies its window,
capture time, truncation, configured crash limits, and diagnostic coverage.
Crash counts prefer lifecycle and quarantine counters. Registry-only registrations
fall back to bounded captured crash evidence; that fallback is not a lifetime total.

Inventory and filtering never execute contribution values or matchers. Lookup
is explicit because a plugin's matcher or selector can execute code. Supported
resource sidebar/drawer contexts use the real context contract; other point
types report unsupported rather than guessing. A selected, non-quarantined
registration is eligible for generic rendering, not proof of a successful render.

Freeform errors and stacks are withheld by default. For deliberate local
debugging, `extensions inspect --include-sensitive` requests bounded error text
and prints a warning to stderr. **Plugin error text and stacks may contain
secrets.** Review the output before sharing it or attaching it to an issue.
This flag does not reveal arbitrary contributed values, settings, or credentials
through a separate endpoint.

The frontend must be running and responsive. A closed or unavailable document
returns an error, not an empty inventory. Agent access is JSON through the
existing CLI; it does not require a separate MCP server. The CLI exposes no
extension recovery, reload, or quarantine mutation.

## Credentials in a development instance

The `credentials` commands enter, inspect and bind the credentials that a
plugin's connections authenticate with, without the UI. They call the host's
credential service, the one the UI calls: the validation, the error codes and
sentences, and the events that refresh an open window are the same, and so is
what the service keeps. A development instance keeps its key in a private file of
its state root, not in the platform keychain.

They reach the host as every control command does: through the authenticated
control endpoint of the selected workspace, with the same target selection
(`--workspace`, `--root`), discovery and identity checks. Only a development
instance has that endpoint. A release or production instance publishes none, the
CLI has no production fallback and refuses an instance whose descriptor is not a
development one, and a host that finds a profile that is not a development one
starts no control service. The route is neither the MCP relay nor the audit
gateway: the relay has no credential tool, the gateway keeps denying credential
writes to a remote audit browser, and neither can reach the control endpoint,
which needs the instance's private bearer token. Credential writes still need
that token, as installing a plugin does.

| Command | Arguments | Meaning |
| --- | --- | --- |
| `credentials status` | none | Whether a credential can be stored now, and why not |
| `credentials declarations` | `--plugin ID` | The credential types the plugin accepts, with their fields, and the slots of its connections |
| `credentials list` | none | The credentials of the host, entered and issued: ID, kind, type, label, status, issuer, lease state and expiry (of an issued one), revision, time of the last change, the values of the issuer's typed parameters and the credentials that it reads (of an issued one), and, of an issued one, where its lease stands for each plugin that reads it (READ BY) |
| `credentials revocations` | none | The leases of issuers that revoke, newest first: ID, issuer, the plugin it was served to, the recipe's label, where it stands (serving, owed, revoked, unknown, failed, not-needed), why, how many times the issuer was asked, and when it is asked next. Nothing that the issuer gave is shown |
| `credentials types` | none | The credential types that a credential can be stored of now, with their fields: what the plugins that run declare and take |
| `credentials uses` | `--credential ID` | Where a credential is used: the bindings that name it, by plugin, connection and slot, and the issued credentials that read it as an input |
| `credentials create` | `--type TYPE --label LABEL --material-file FILE` | Store a credential |
| `credentials replace` | `--credential ID --material-file FILE` | Replace its material; a connection that runs on it reads the replacement without a restart |
| `credentials rename` | `--credential ID --label LABEL` | Give it another label |
| `credentials delete` | `--credential ID` | Delete it. A credential that was entered is not revoked at the service that issued it; the lease of a recipe whose issuer revokes is revoked by the host, and so are the leases that were made with a credential that such an issuer signs in with, before that credential is deleted |
| `credentials issuers` | none | The issuers that running plugins declare, the typed parameters and the inputs that each declares, and whether the host serves each, and why not |
| `credentials candidates` | `--issuer-plugin ID --issuer NAME` | What an issuer offers to make a credential of; nothing is issued |
| `credentials create-issued` | `--issuer-plugin ID --issuer NAME --label LABEL --parameters-file FILE [--issuer-parameters-file FILE] [--input NAME=ID]...` | Keep a recipe of a credential that an issuer makes |
| `credentials reset-recipe` | `--credential ID` | Make the host ask the issuer again for a recipe that it stopped asking for |
| `credentials bindings` | `--plugin ID [--connection ID]` | The bindings of the plugin, or of one connection; a binding whose credential is gone is shown as dangling |
| `credentials bind` | `--plugin ID --connection ID --slot SLOT --credential ID --apply now\|next-start` | Bind a credential to a slot of a connection |
| `credentials unbind` | `--plugin ID --connection ID --slot SLOT --apply now\|next-start` | Bind the slot to nothing |
| `credentials reset` | `--erase NAME --yes` | Erase every stored credential and binding of every plugin |

A list shows metadata only. The material of a credential is never returned.

A credential is the host's, and belongs to no plugin: `list` shows every one, and a
plugin reads one only through a binding that a person allowed it (see `bind`). Only the
commands that address a connection take `--plugin` (`declarations`, `bindings`, `bind`
and `unbind`).

**Issued credentials.** A plugin that declares an issuer can make short-lived
credentials, which the connections of any plugin read once a slot is bound to one. The
host serves an issuer that
takes no other credential as input, asks no person and makes leases that end of
themselves; `credentials issuers` lists the issuers of the plugins that run, and
says why the host does not serve one. `credentials candidates` asks an issuer what
it offers: the key of a candidate is the `candidate` of the parameters below.
`create-issued` keeps a recipe, with no material: the issuer, the candidate, the
longest lease and a label. Nothing is issued by it. The host asks the issuer for a
lease when a connection that is bound to the recipe starts (bind it as a stored
credential is bound, by its ID), renews the lease at a random point between 60 %
and 80 % of its life, and asks for a new one when the issuer cannot renew it. A plugin's lease ends with its last binding to the
recipe: when no connection of the plugin is bound to it and no connection that runs still holds it (a connection keeps what it was
started on until it starts again), the host stops renewing it and drops the plugin from READ BY, and a binding made later has the issuer
make a lease afresh.
`list` shows the recipe with its kind (`issued`; `stored` for one that was
entered), its issuer and where its lease stands, which is the one of the plugins
that read it that needs a person most (a recipe that two plugins read has a lease for
each: `list` shows each in READ BY, and `create-issued` as `read by PLUGIN`): `idle` (none is held), `issuing`,
`active`, `renewing`, `expired`, `needs-attention` (the issuer needed a person or
refused what it was asked, or the target rejected a lease and then its
replacement: the host stops asking until `reset-recipe` makes it ask again) or
`issuer-unavailable` (the issuer's plugin is not running). EXPIRES is when the
lease that is served ends, and how the last attempt failed is shown beside the
state; beside `needs-attention` it is why the host stopped asking: `sign-in` (the
issuer needed a person), `refused` (the issuer refused what it was asked, or what
it made, for good) or `rejected` (the target rejected a lease and then its
replacement). `delete` deletes a recipe: what the issuer made ends of itself, or, for an issuer
that revokes, the host asks the issuer to revoke it (`credentials revocations` says where it stands); `replace` and `rename` answer `CREDENTIAL_NOT_FOUND` for one.

The parameters are one JSON object of text values, from the file named by
`--parameters-file`, or from standard input when that is `-`. They are read as
material is (see **Material**, below): from a file or from standard input and from
nowhere else, at most 1 MiB, and a refusal does not quote what was read.
`candidate` is the key that
`candidates` lists. `maxLeaseSeconds` is the longest that a lease may live, from 2
to 86400, or the host's default of an hour when it is left out or `0`; the issuer
is asked to make no lease that lives longer. No other name is accepted.

```sh
printf '%s' '{"candidate":"KEY","maxLeaseSeconds":"3600"}' | "$DEV" credentials create-issued \
  --workspace W --issuer-plugin ISSUER_PLUGIN --issuer ISSUER \
  --label LABEL --parameters-file -
```

An issuer may also declare typed parameters, such as a role or a mount. `credentials
issuers` lists them under PARAMETERS, with whether each is required and the issuer's
hint of its format (`role (required, format text), namespace`). Their values are one
JSON object of text values, from the file named by `--issuer-parameters-file`, or from
standard input when that is `-` (only one of the two files can be `-`); leave the flag
out for an issuer that declares none. They are read as the parameters are, and a
refusal does not quote what was read. The credential service checks them against the
issuer's declaration, and writes nothing when it refuses: a required parameter must be
given, a name that the issuer does not declare is refused, and a value is 1 to 2048
bytes of printable text on one line. The refusal exits 2 and names the parameter when
the issuer declares it (`CREDENTIAL_ISSUER_PARAMETER_MISSING`, `_INVALID`;
`_UNKNOWN` names none, as it would echo what was typed). The recipe keeps the values,
`create-issued` and `list` show them, and the host gives them to the issuer with every
lease that it asks for. They are settings and never secrets: `list` shows them, as the
audit browser of a remote session may too. A renewal does not carry them, because the
SDK has no field for them there; an issuer keeps what a renewal needs in the lease, and
a lease that cannot be renewed is replaced by a new one, which is made with them.

```sh
printf '%s' '{"role":"view","namespace":"team-a"}' > "$VALUES"
"$DEV" credentials create-issued --workspace W --issuer-plugin ISSUER_PLUGIN \
  --issuer ISSUER --label LABEL --parameters-file "$PARAMS" --issuer-parameters-file "$VALUES"
```

An issuer may also declare inputs: credentials that the host reads for it when it
asks for a lease, such as the login that a Vault issuer signs in with.
`credentials issuers` lists them under INPUTS, each with the types that it takes
(`vault (vault.token/v1)`). `--input NAME=CREDENTIAL_ID` names the credential that
fills an input, once for each input; the ID is that of a credential that `credentials
list` shows, which a person entered (`credentials create`, from a file or standard input
as any material) and whose type the input takes. `credentials uses` says which recipes
read a credential. The credential service checks them and writes nothing when it
refuses: an input that the issuer declares must be given, a name that it does not
declare, a credential that is not there or is not one that was entered, one of a type
that the input does not take, and a chain that is too long are refused. The refusal exits
2 and names the input, except `CREDENTIAL_ISSUER_INPUT_UNKNOWN`, which would echo what was
typed (`CREDENTIAL_ISSUER_INPUT_MISSING`, `_CREDENTIAL_INVALID`, `_TYPE_INVALID`, `_DEPTH`).
The recipe keeps the IDs, `create-issued` and `list` show them (INPUTS, `inputs:`), and
the host reads each credential for the issuer with every lease that it asks for and with
every renewal. It gives the issuer a reference to each that works for that one call, and
the issuer reads the credential's material through it, as it has to in order to sign in
with it; what it is never given is the credential's ID, a handle that outlives the call,
or a way to watch or invalidate it. An issuer that was refused a credential tells the
host so: a credential that the service rejects needs attention, and the recipe waits for
a person to replace it. A credential that a recipe reads and that is deleted leaves the
recipe waiting,
which `list` shows as `needs-attention (input-gone: NAME)`, and a connection bound to it
is told that no credential is configured; replacing the credential starts a recipe that
the issuer had refused. To read another credential, make another recipe and bind the
connection to it.

```sh
"$DEV" credentials create-issued --workspace W --issuer-plugin ISSUER_PLUGIN \
  --issuer ISSUER --label LABEL --parameters-file "$PARAMS" --input vault=TOKEN_CREDENTIAL_ID
```

**Material.** `create` and `replace` read the material, the text of each field of
the credential type, as one JSON object from the file named by `--material-file`,
or from standard input when that is `-`:

```sh
TOKEN_COMMAND | jq -Rsc '{token: rtrimstr("\n")}' | "$DEV" credentials create --workspace W \
  --type TYPE --label LABEL --material-file -
```

No flag, positional argument or environment variable takes it, so it is in neither
the arguments nor the environment of `omniview-dev`, and a flag that tries to take
it does not exist. How the standard input is supplied is up to the caller: a secret
typed into a shell command (a `printf` of the JSON, for one) is kept by the shell's
history. Pipe it from the command that prints it (`TOKEN_COMMAND` above stands for
one, and `jq` wraps its output as the JSON object), read it with echo off, or keep
it in a file that only you can read and remove the file once it is stored. It is
never printed, logged or returned, by the CLI or by the host's route.
A file that is not one JSON object of text values is refused without quoting
what it holds, and the file's path is not quoted either. Read at most 1 MiB. Run
`credentials types` for the type IDs and the field names that a credential can be
stored of, and `credentials declarations` for the slots of a plugin. A plugin that is
not running with credential support has none, and says so.

**Results.** The default output is for people; `--json` prints the response
envelope that the other control commands print, with the answer in `result`.
A refusal is printed as its code and its sentence, as the service gives them
(`CREDENTIAL_TYPE_INVALID: No running plugin takes that kind of credential. ...`),
and exits with the class of the code: 2 when what was asked is not valid
(including a reset that was not confirmed), 3 for a credential that does not
exist, a plugin that is not running with credential support or an issuer whose
plugin is not running, 5 for a store that cannot be used (a locked keychain, a
damaged file, and so on) and for an issuer that runs and does not serve
(`CREDENTIAL_ISSUER_FAILED`: it did not answer, or answered with an error;
`CREDENTIAL_ISSUER_ACCESS_REQUIRED`: it needs a grant, a sign-in or a credential
that the host cannot give it; `CREDENTIAL_ISSUER_ANSWER_INVALID`: its answer was
refused), 7 for a deadline.
These commands wait for a change to finish, which is the point of them; add
`--wait=false` to get the accepted operation back at once, as the other control
mutations do, and `operation wait ID` for its end.

`bind` and `unbind` print what became of the connection: `unchanged` (it was as
asked already), `next-start` (saved; the connection takes it when it is next
started, which is also the answer of `--apply now` for a connection that was not
running), or `restarted`. The binding is saved whatever the restart comes to: a
restart that failed is printed with its code and sentence, and the command
still exits 0.

**Reset.** `credentials reset` is the way out of a store that cannot be used for a
reason that only a person ends, and a way to start again. It cannot be undone, so
it is confirmed twice: `--erase every-stored-credential-and-binding-of-every-plugin`
is the name that the service requires of every caller (anything else is refused with
`CREDENTIAL_RESET_NOT_CONFIRMED`, and nothing is erased), and `--yes` is the
command's own confirmation, a flag because the CLI never prompts. Nothing is
stopped: a connection that runs on a stored credential keeps what its plugin holds,
and finds nothing bound at its next start.

Before it erases anything the reset ends every lease of the issuers that revoke
their leases and asks each issuer to revoke it, while the logins that the issuers sign
in with and the journal that records the leases still exist, for at most fifteen
seconds; no recipe is issued meanwhile. What an issuer did not confirm by then is lost
with the store, since the journal is in it, and the command says so: `N leases of
issuers that revoke could not be confirmed revoked before the store was erased, and
nothing records them any more; the last can be valid until TIME` (`unrevoked` and
`unrevokedUntil` of the answer, which are empty when every lease was revoked or
there was none). A store that cannot be read gives no login to sign in with, so a
lease that is revoked by one is among them.

The count is of the revocations that the reset lost, so a lease that could never be
revoked is not in it: one whose issuer states that it cannot revoke it, and one that
the host gave up on (`unknown`, or `failed` in `credentials revocations`). Such a lease
can be valid until it expires all the same, so the command says them apart, even when
no revocation was lost: `N leases that could never be revoked (the issuer cannot
revoke them, or the host gave up on them) are not counted as lost, and can be valid
until they expire; the last can be valid until TIME` (`unrevocable` and
`unrevocableUntil` of the answer). They are counted from the journal, while it is
there, and a journal that cannot be read tells none.

`credentials delete` of a credential that an issuer signs in with does the same for
that credential, for at most ten seconds, before it deletes it: the leases that were
made with it are ended and revoked while it still exists. What the issuer did not
confirm by then stays in `credentials revocations` as a lease that could not be
revoked because the login was deleted (`failed`, `login-deleted`), with the instant
that it can be valid until.

```sh
"$DEV" credentials status --workspace W
"$DEV" credentials types --workspace W
"$DEV" credentials create --workspace W --type TYPE --label LABEL \
  --material-file ./material.json --json   # result.id is the credential ID
"$DEV" credentials declarations --workspace W --plugin PLUGIN   # the slots of its connections
"$DEV" credentials bind --workspace W --plugin PLUGIN --connection CONNECTION \
  --slot SLOT --credential CREDENTIAL --apply now
"$DEV" credentials uses --workspace W --credential CREDENTIAL
"$DEV" credentials replace --workspace W --credential CREDENTIAL \
  --material-file ./rotated.json
"$DEV" credentials unbind --workspace W --plugin PLUGIN --connection CONNECTION \
  --slot SLOT --apply now
```

A plugin may keep a credential capability behind its own development switch, set
in the environment of the command that starts the workspace: the host and every
plugin process inherit the environment of `workspace up` or `workspace restart`,
less the host-private variables the supervisor and the host strip, so the switch
has to be on that command, not on a plugin restart.

### Trying issued credentials

`e2e/fixtures/fakevault` is a test-only plugin that issues fake bearer tokens, shaped
as the token backend of a secrets vault is, so that the commands above can be tried
with no vault and no cloud account. It is laid out as the other fixtures are
(`e2e/fixtures/testbench`, `workspace-probe`): its own Go module, a `plugin.yaml`
that declares the `credential` capability, `pkg/main.go` and its tests. It requires the
plugin SDK at the floor that a development workspace admits (`sdkFloor` in
`"$DEV" version --json`; its `go.mod` and `go.sum` move with the floor). It starts only
in an isolated development workspace, as `testbench` does (it refuses to run
without the workspace file and state directory variables that the host sets).

**It is never part of a release.** The release builds the root package and
`./cmd/omniview-dev` and nothing else (`.github/workflows/desktop-build.yml`: the
steps `Build Omniview` and `Build universal developer CLI`, whose two binaries,
an icon and `Info.plist` are the whole app bundle, and the Linux and Windows jobs'
`go build` of the root package), and it publishes the npm packages
`packages/omniviewdev-providers`, `-runtime`, `-vite-plugin` and `packages/kit`
(`.github/workflows/npm-publish.yml`), each of which lists its `files`. Nothing
there names `e2e/`. The fixture is a module of its own (`go.mod`), so the root
module's `./...` and builds do not include it, and the root `go.mod` does not
require it.

**The issuer.** Issuer `token` of plugin `fakevault` produces `core.bearer/v1`.
A recipe names a candidate and a cap on the lease (`maxLeaseSeconds`), and the host
asks the issuer for that candidate within that cap, so the candidate chooses what a
recipe is like:

| Candidate | Asking for it |
| --- | --- |
| `renewable` | A token of 2 minutes that can be renewed: a renewal extends the same token |
| `fixed` | A token of 2 minutes that cannot be renewed: a new token replaces it |
| `fail-unavailable` | Fails as an issuer that is down (failure `unavailable`) |
| `fail-access-required` | Fails as one that needs a grant elsewhere (failure `access-required`) |
| `fail-not-configured` | Fails as one that no longer has the candidate (failure `not-configured`) |
| `fail-sign-in-required` | Fails as one that needs a person: the credential is parked (`needs-attention`) |
| `fail-refused` | Fails as one that refuses what it was asked for good: the credential is parked |
| `sign-in-once` | Needs a person the first time it is asked (parked), then makes renewable tokens |

A token never lives longer than the recipe's cap, so `"maxLeaseSeconds":"30"`
makes a renewal visible in under a minute (the host starts a renewal between 60 %
and 80 % of a lease's life). Tokens are random, are kept in the fixture's memory,
and are never logged or answered.

**The typed issuer.** Issuer `typed` of the same plugin makes the same tokens, for the
same candidates, and takes two typed parameters, which `credentials issuers` lists:
`role`, which is required, and `namespace`. The role `forbidden` is refused for good, as
an issuer refuses a role that it does not have, so a recipe made with it is parked
(`needs-attention (refused)`) when it is first asked for a lease; any other role makes
a token. The fixture's log and the presentations at `/fakevault/presented` tell the
role and the namespace of a token by its ID, so that what reached the issuer can be
read. The plugin also has two slots, with no connection to bind either to. `aws` takes the AWS
credential type: it is there so that a recipe of an issuer of AWS credentials can be made, where no
other plugin takes the type yet. `login` takes the plugin's own type, `fakevault.login/v1` (a bearer
token with the address of the server, a namespace and a secrets engine), which is there for its
words, the presentation that a plugin may declare (a title, labels, help, groups, a default and
choices, and the same for the issuers and the slots), so that the Credentials page can be tried with
a type whose words are a plugin's own. The host offers a person only the types that a plugin that
runs takes, so that a type that no slot takes could not be entered.

**The explicit issuer.** Issuer `explicit` makes the same tokens, for the same candidates, none of
which can be renewed, and declares that it revokes them (`credentials issuers` lists it as served,
on a build of the host that negotiates `credential.revocation-handle.v1`, which every build from SDK
`v0.43.0` does; a revoking issuer is not served on a bind that did not agree it). Each lease comes with
the token's ID as its revocation handle, which is all that the host writes down of the lease; the
host never keeps the issuer's private state. When the host stops using such a token it asks the
issuer to revoke it by that handle, and the issuer ends it: the
endpoint then tells the token as revoked (HTTP 401, `"revoked":true`), and `/fakevault/revoked` lists
the tokens that were revoked, by ID and time. `credentials revocations` says where each lease stands
on the host's side: `owed` until the fixture confirms, then `revoked`. A candidate that fails
(`fail-unavailable`, say) is never made, so that nothing is owed for it.

**The verification endpoint.** The fixture serves TLS on `127.0.0.1:18200` and
nowhere else (`FAKEVAULT_PORT` sets another port, `0` any free one), with a
certificate that it makes at each start: it is served at `/fakevault/ca.pem`, and
written to the file that `FAKEVAULT_CA_FILE` names when that is set. Any request
that carries `Authorization: Bearer TOKEN` is answered with whether the fixture
issued the token, whether it expired, and its ID, candidate, expiry and number of
renewals (HTTP 200 for a token that is good, 401 for any other), and never with the
token. `/fakevault/presented` lists what was presented, by ID, and `/fakevault/revoked` the tokens that
the explicit issuer revoked. A consumer whose
cluster is this endpoint therefore shows which credential it presented. The
Kubernetes plugin sends a token only over TLS and not to a cluster that skips
verification, so its kubeconfig names the endpoint and its certificate file.

**A fixture token cannot authenticate to a real cluster.** It is random text that
only the fixture knows. What this proves is the path: the host asked the issuer,
served the lease to the consumer, renewed it, and the consumer presented that
token, which the fixture's endpoint tells by ID.

The steps below were run against a host built from this change, in a workspace of the
host, the Kubernetes plugin (`origin/feature/ui-next` of `omniview-plugin-kubernetes`,
whose `docs/credentials.md` describes its credential slot and its development switch)
and the fixture. Each says whether it was run and what it showed. `$DEV` is the
`omniview-dev` built from this change, `$COLLECTION` an empty directory for the
collection, `$W` the directory of the workspace and `$CA` the file that the fixture
writes its certificate to.

Steps 1 to 11, and the run of the Vault plugin after them, were made when a recipe, and the list of
credentials, belonged to one plugin: `create-issued` and `list` named it with `--plugin`, and an
empty list said `for plugin kubernetes`. A credential is the host's now: those commands name no
plugin (they are written so above), an empty list says `no credentials, stored or issued`, and the
answers quoted below are as they were. Step 12 was run on the host-wide service.

1. **Run.** Register the sources, with the fixture as a repository of its own, and
    create the workspace. A workspace builds and links only the plugins that it
    selects (`plugin dev link --path` of one that it does not select is refused, and
    `operation get ID --unsafe-output` gives the cause), so the fixture is selected as
    `workspace-probe` is, from a repository that holds its directory
    (`e2e/scripts/prepare-workspace-probe.mjs`):

    ```sh
    cp -R e2e/fixtures/fakevault/. "$SRC"   # $SRC is a new directory
    git -C "$SRC" init -q -b main && git -C "$SRC" add -A && git -C "$SRC" commit -q -m "fakevault fixture"
    "$DEV" workspace init --root "$COLLECTION" \
      --source omniview="$HOST" --source-ref omniview="$BRANCH" \
      --source kubernetes="$KUBERNETES" --source-ref kubernetes=origin/feature/ui-next \
      --source fakevault="$SRC" --source-ref fakevault=main
    "$DEV" workspace create tryit --root "$COLLECTION" --plugin kubernetes --plugin fakevault \
      --mode browser --live-frontend=false --watch=false
    ```

2. **Run.** Start it, with the plugin's development switch and the fixture's
    certificate file on the command that starts it (a plugin inherits the environment
    of that command). The workspace built the host and both plugins, and reported
    each against the SDK that it requires, and `plugin list` showed `fakevault` and
    `kubernetes` running:

    ```sh
    OMNIVIEW_KUBERNETES_CREDENTIALS=1 FAKEVAULT_CA_FILE="$CA" \
      "$DEV" workspace up tryit --root "$COLLECTION" --mode browser --live-frontend=false --watch=false
    #   omniview: requires v0.34.0, resolved v0.34.0 (verified)
    #   fakevault: requires v0.34.0, resolved v0.34.0 (verified)
    #   kubernetes: requires v0.34.0, resolved v0.34.0 (verified)
    ```

    That was recorded while the floor was `v0.34.0`. For plugins below the
    controller's `sdkFloor`, follow the [published SDK upgrade steps](#published-and-source-sdk-modes).

3. **Run.** `credentials issuers` and `credentials candidates`, and `candidates` for a
    plugin that does not run:

    ```sh
    "$DEV" credentials issuers --workspace "$W"
    # PLUGIN     ISSUER  PRODUCES        SERVED  WHY NOT
    # fakevault  token   core.bearer/v1  yes     -
    "$DEV" credentials candidates --workspace "$W" --issuer-plugin fakevault --issuer token
    # the eight candidates above, each with the target claim origin=https://127.0.0.1:18200
    "$DEV" credentials candidates --workspace "$W" --issuer-plugin nosuch --issuer token
    # CREDENTIAL_ISSUER_NOT_RUNNING: The plugin that issues this credential is not running, so ...   (exit 3)
    ```

4. **Run.** `create-issued` of a recipe of the type that the Kubernetes plugin's slot `access` takes,
    with the parameters from a file (the recipes below were made with them on standard input,
    `--parameters-file -`):

    ```sh
    printf '%s' '{"candidate":"renewable","maxLeaseSeconds":"30"}' > "$PARAMS"
    "$DEV" credentials create-issued --workspace "$W" \
      --issuer-plugin fakevault --issuer token --label "fixture token" --parameters-file "$PARAMS"
    # created issued credential issue-HHFG... ... lease: idle
    # nothing is issued yet: the issuer is asked for a lease when a connection that is bound to the credential starts
    "$DEV" credentials list --workspace "$W"   # KIND issued, STATUS ready, LEASE idle, EXPIRES -
    ```

5. **Run.** A connection whose cluster is the endpoint: a kubeconfig with
    `server: https://127.0.0.1:18200` and `certificate-authority: $CA`, set as the
    plugin's `kubeconfigs` setting, and the plugin restarted. The connection's ID is
    read with the runtime call `ListConnections`, and the connection is started with
    `StartConnection` (POSTs to `/wails/runtime` of the browser host, as the plugin's
    `docs/credentials.md` shows):

    ```sh
    "$DEV" settings set --workspace "$W" --scope plugin --plugin kubernetes \
      --id kubeconfigs --value "[\"$KUBECONFIG\"]" --wait
    "$DEV" plugin dev restart kubernetes --workspace "$W" --wait
    ```

6. **Run.** `bind --apply now`. The connection was not running, so the answer was
    `next-start: the binding ... is saved, and the connection takes it when it is next
    started`. `StartConnection` answered `Source unavailable: Kubernetes discovery
    listed no API resources.`, as it must for an endpoint that is not a cluster, and
    the credential was issued at that start. This is the proof of the path: `list`
    showed the recipe `active` with an expiry, and the fixture's endpoint listed the
    ID of the token that the plugin presented, once for each of its two discovery
    requests:

    ```sh
    "$DEV" credentials bind --workspace "$W" --plugin kubernetes --connection "$CONNECTION" \
      --slot access --credential "$CREDENTIAL" --apply now
    "$DEV" credentials list --workspace "$W"   # LEASE active, EXPIRES 2026-12-08T00:23:51Z
    curl -s --cacert "$CA" https://127.0.0.1:18200/fakevault/presented
    # {"presented":[{"path":"/api","id":"tok-00abcfdddc3a5a01",...},{"path":"/apis","id":"tok-00abcfdddc3a5a01",...}]}
    ```

7. **Run.** Watch it renew with `list` every 10 seconds. The recipe stayed `active`
    and its EXPIRES moved forward each time the host renewed it (`00:23:51`,
    `00:24:12`, `00:24:30`, `00:24:53` and `00:25:13`, with a cap of 30 seconds), and a
    second start of the connection, after those renewals, presented the same token ID:
    the host renewed the token in place.

8. **Run.** `reset-recipe`, with a recipe of the candidate `sign-in-once` (parameters
    on standard input) bound to the connection in place of the first. The first start
    was refused (`Authentication required: The provider requires authentication.`) and
    `list` showed `needs-attention` with no expiry. After `reset-recipe` (`reset: the
    host had stopped asking the issuer for credential ... and asks again now`) and
    another start, `list` showed it `active`, and the endpoint listed a second token ID
    (`tok-88c9874d031d0fb2`). A second `reset-recipe` answered `unchanged: the host
    had not stopped asking the issuer ... and it was left as it was`.

9. **Run.** The other candidates, each as a recipe bound to the connection in turn and
    started. `list` showed what the host made of each failure, and what became of a
    token that cannot be renewed:

    | Candidate | What `list` showed (LEASE) |
    | --- | --- |
    | `fail-unavailable` | `issuing (unavailable)` |
    | `fail-access-required` | `issuing (access-required)` |
    | `fail-not-configured` | `issuing (not-configured)` |
    | `fail-sign-in-required` | `needs-attention`, and STATUS `needs-attention` |
    | `fail-refused` | `needs-attention`, and STATUS `needs-attention` |
    | `fixed` | `active`; 40 seconds after the first start, the endpoint was presented another token ID (`tok-1d74b7c697a22da6`, then `tok-ca8a712814fcddc2`) |

    The host says why it parked a recipe since: LEASE reads `needs-attention (sign-in)` for
    `fail-sign-in-required` and `needs-attention (refused)` for `fail-refused`. Not run again.

10. **Run.** Two refusals: a cap of `1` exits 2 with `CREDENTIAL_LEASE_CAP_INVALID`,
    and a candidate that the issuer does not offer exits 2 with
    `CREDENTIAL_CANDIDATE_INVALID`.

11. **Run.** Delete: `credentials delete` of each recipe answered `deleted credential
    ... note: a credential that was entered is not revoked at the service that issued it; a lease of an issuer that revokes is revoked by the host`, and
    `credentials list` then answered `no credentials, stored or issued, for plugin
    kubernetes`. Then `workspace down tryit --root "$COLLECTION"` and
    `workspace remove tryit --root "$COLLECTION" --delete-branches --delete-state`
    left no worktree or branch behind.

12. **Run.** One credential read by two plugins, on the host-wide service, in a workspace of the
    host (this change), the fixture and two throwaway consumer plugins, `readera` and `readerb`:
    copies of one plugin of 170 lines, with the credential capability, a slot `access` that takes
    `core.bearer/v1` and one connection that, when it starts, presents the token that it is leased
    to the fixture's endpoint (they are not kept in the repository). One `create-issued`, which
    names no plugin, one `bind --apply now` for each plugin and a `StartConnection` of each:
    `list --json` showed the recipe `active` with a lease for each reader (`issued.leases`, each
    with an expiry of its own), the endpoint was presented two token IDs, one from the path of
    each reader, and the fixture's log showed two issues 61 ms apart and a renewal of each token
    on its own. `plugin uninstall readera` left the recipe, the binding of `readerb` and its lease,
    and `credentials uses` then listed `readerb` alone. A stored credential entered with
    `credentials create`, which names no plugin, was bound to `readerb` with `--apply now`, which
    restarted the running connection on it, and was replaced, renamed and deleted (`bindings` then
    showed the binding dangling). No file of the profile or of the workspace held the text that
    was entered.

**Not run.** A discovery that fails (`CREDENTIAL_ISSUER_FAILED`,
`CREDENTIAL_ISSUER_ACCESS_REQUIRED`, `CREDENTIAL_ISSUER_ANSWER_INVALID`): the
fixture's discovery always answers. A restart of a running connection by
`bind --apply now`: a connection to the endpoint never runs, because discovery lists
no API resources.

**Not run: a kind cluster that authenticates a fixture token.** A static token
file cannot hold one, because the fixture never shows a token and the API server
reads that file when it starts. It would take the API server asking the fixture, by
webhook token authentication, which the fixture does not implement (it answers
bearer requests, not `TokenReview`), over an address the cluster's node can reach
(the fixture listens on `127.0.0.1` only), with the endpoint's certificate trusted
by the API server, and a role for the identity that it returns. None of that was
built or run.

### Trying typed parameters with the Vault plugin

The Vault plugin's `standard` profile (`OMNIVIEW_VAULT_ISSUER_PROFILE=standard` on the command
that starts the host, as its README says) declares typed parameters and an issuer of AWS
credentials, which only a host that offers both loads. The steps below were run against a host
made of this change, in a workspace of the host, the Kubernetes plugin (`origin/feature/ui-next`),
the Vault plugin (`origin/main` of `omniview-plugin-vault`, `f3adef7`) and the fixture, with the
Vault plugin's `hack/env.sh up` (a Vault development server, a kind cluster that Vault's
Kubernetes engine manages, and LocalStack behind its AWS engine) and the settings of its
`docs/development.md`, with `aws_mounts` set to `["aws"]`. The Kubernetes plugin's UI did not
build against the runtime package of `main` when this was run (its history test helpers lack
`firstObserved` and `unresolved`), so the host was this change on the parent of the change that
added them (`d11f2db8b`); nothing below depends on it.

1. **Run.** `credentials issuers` listed the issuers with their parameters, and `candidates`
    listed one candidate for each of the Vault issuers: the mount (`kubernetes`, with the target
    claim of the kind cluster, and `aws`).

    ```
    PLUGIN  ISSUER      PRODUCES                 SERVED  PARAMETERS
    vault   aws         core.aws-credentials/v1  yes     role (required, format vault-role), role_arn (format aws-arn), role_session_name (format text)
    vault   kubernetes  core.bearer/v1           yes     role (required, format vault-role), namespace (format kubernetes-namespace), cluster_role_binding (format boolean)
    ```

2. **Run.** Four refusals of `create-issued` for `kubernetes`, each exit 2, none of them writing:
    no `role` (`CREDENTIAL_ISSUER_PARAMETER_MISSING: The parameter "role" is required.`), a name
    that the issuer does not take (`_UNKNOWN`), a `role` that holds a line break (`_INVALID: The
    value of "role" must be 1 to 2048 bytes of printable text on one line.`), and a value that is a
    JSON number (`invalid_params: the values of the issuer's parameters must be one JSON object of
    text values`, from the command, before the host is asked). `list` then answered `no
    credentials, stored or issued, for plugin kubernetes`.

3. **Run.** A recipe with `{"candidate":"kubernetes","maxLeaseSeconds":"3600"}` and
    `{"role":"view","namespace":"default","cluster_role_binding":"true"}`, bound to the kind
    connection and started (`StartConnection` and `CheckConnection` answered `CONNECTED`).
    `create-issued` printed the three values, and `list` showed `active`, an expiry an hour away
    and `cluster_role_binding=true, namespace=default, role=view`. Vault held one lease under
    `kubernetes/creds/view/`, and the cluster had the service account that Vault made in `default`
    and a cluster role binding of it to `view`: the values reached the issuer.

4. **Run.** The same with `"maxLeaseSeconds":"600"` and the role `edit`: the start failed
    (`UNAUTHORIZED`) and `list` showed the recipe `needs-attention (refused)`. The plugin asks for a
    little less than the cap, and Kubernetes does not make a token that lives less than 10 minutes,
    so the plugin refuses for good before Vault is asked. With `700` the recipe was `active`.

5. **Run.** That lease lasted about 700 seconds, and a Kubernetes token cannot be renewed, so the
    host asked again for one before it ended. `list` showed a new expiry, Vault held two leases
    under `kubernetes/creds/edit/`, and the cluster had two service accounts of the role `edit` in
    `default`, made 535 seconds apart: a new issue carries the values that the recipe was made
    with. (A renewal does not; see above.)

6. **Run.** The `aws` issuer. For the Kubernetes plugin, `create-issued` answered
    `CREDENTIAL_TYPE_INVALID: This plugin does not accept that kind of credential`, as no slot of
    it takes the type (a recipe has no consumer now: it is refused with the same code, and
    `No running plugin takes that kind of credential`, when no plugin that runs has a slot that
    takes its type). The fixture's `aws` slot takes it: `{"role":"iam-demo","ttl":"900"}` was
    refused (`_UNKNOWN`: the profile has no `ttl` parameter), and `{"role":"iam-demo"}` made a
    recipe of type `core.aws-credentials/v1` that `list` showed `idle`, with `role=iam-demo`.

**Not run.** Nothing was issued for the AWS recipe: the fixture has no connection to bind it to,
so no lease was asked for. `role_arn` and `role_session_name` were not given. The fixture's
`typed` issuer was not run in the host (its tests run through the SDK's harness). A restart of the
host after the recipes were made was not run (a test reads the values back from the record), and
neither was Linux or Windows.

## Operations, output and errors

Mutations return `accepted` plus an operation ID by default. Add `--wait` to wait
for real completion. `--timeout` defaults to 30 seconds and accepts Go duration
syntax such as `500ms` or `2m`; it must be positive. It bounds waiting, not the
accepted backend mutation. Timeout returns partial `accepted`/`running` state and
the same operation ID. Poll `operation get` or `operation wait` against the same
workspace and running host generation. Do not blindly retry the original mutation.

A rejected `settings set-many` reports the number of unknown settings and up to
12 identifier-shaped keys, sorted, without their values. No settings are applied.
Use `settings schema` for the same scope to check missing or omitted names.
For an unselected development plugin, use `workspace edit --add-plugin` before
linking. Replacing a managed source with an installed version breaks source
readiness; use a separate consumer workspace to exercise installed versions.

Build/RPC/Vite/controller failures remain structured operation failures. A failed
build is not reported as ready; repair source and use the canonical retained
watcher/rebuild path. UI-only plugins have backend not-applicable state rather
than a fabricated connected backend.

Stdout contains one JSON response/error (the `credentials` commands print it only
with `--json`). By default `plugin dev logs` writes only
redacted log metadata to stderr; stdout contains the response envelope and
`{nextCursor,truncated,count}` metadata. Arbitrary plugin/build output has no
authoritative sensitivity schema, so messages are not revealed by default.

Output delivery failures return exit 5 in both text and JSON modes, including
failures while writing an error or diagnostics. A completed mutation remains
persisted even when its result cannot be delivered; inspect state before retrying.

For deliberate troubleshooting, `plugin dev logs ID --unsafe-output` requests
real bounded log text in JSON stdout and prints a clear warning to stderr.
**Raw plugin/build messages may contain secrets.** This flag is not a promise that
arbitrary plugin output is sanitized. Do not pipe it to shared logs, telemetry or
public issue reports without reviewing it. It does not reveal settings or tokens
through a separate endpoint and is never enabled automatically.

Resume with `--cursor nextCursor`; cursors are offsets in the current bounded
snapshot, not a lossless stable producer sequence across buffer rotation.
Log retrieval never starts an unbounded follow stream. Ordinary settings commands
write no setting values to stderr.

| Exit | Meaning |
| --- | --- |
| 0 | Success, including an accepted mutation without `--wait` |
| 2 | Usage, malformed JSON, or typed parameter/schema validation failure |
| 3 | Missing/ambiguous target, unavailable instance or missing resource |
| 4 | Target/generation/ownership conflict |
| 5 | Build, runtime, persistence, protocol or output delivery failure |
| 6 | Authentication failure |
| 7 | Wait timeout; accepted mutation may still be running |

## Replacing the standalone runner

The nested `cmd/omniview-plugin-dev` module and its independent builder, process,
handshake scanner, watcher, Vite process and PID-file writer are removed. There is
no alias or shim. Start the workspace host first, then use:

```sh
"$DEV" plugin dev link --workspace /path/to/workspace \
  --path /path/to/workspace/my-plugin --wait
"$DEV" plugin dev status my-plugin --workspace /path/to/workspace
"$DEV" plugin dev logs my-plugin --workspace /path/to/workspace --limit 100
"$DEV" plugin dev stop my-plugin --workspace /path/to/workspace --wait
```

Capabilities determine whether the host starts Go, Vite, or both. Do not replace
managed lifecycle with `air`, an external binary, PID-only attachment, or a second
SDK discovery writer. See the SDK [quickstart](https://github.com/omniviewdev/plugin-sdk/blob/main/docs/quickstart.md) and
[managed lifecycle](development-plugin-lifecycle.md).
