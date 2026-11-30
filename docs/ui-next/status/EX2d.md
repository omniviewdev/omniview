# EX2d · The development workspace composes a plugin that vendors its packages as tarballs (rule 36)

- Goal: the real Kubernetes plugin, which vendors the kit, the runtime, the Vite plugin and its own contract package as `ui/vendor/*.tgz`, runs in the documented one-command flow (`OMNIVIEW_UI=next task dev SERVER=true`), and an edit of the host's source reaches it (decision A28: no friction in dev mode).
- Worktree: `~/Repos/omniviewdev/worktrees/ex2d-vendored-tarballs`. Branch: `ext/ex2d-vendored-tarballs`, one commit on `origin/main` (EX2c merged as #864, `c5a465f90`; the rebase had no conflict).
- Repos: host only (`internal/devcompose`, `internal/devworkspace/links.go`, docs). No change to the plugin, no SDK tag, no TypeScript.
- Brief: EX2c's "Not built" section (the diagnosis and the design), the lead's decision (a) to (d): a host package's tarball is replaced by the workspace's own package, any other is installed as it is, the settings the layout needs are merged per root, everything else stays refused with a sentence; then the independent reviews (rule 36), whose findings are below.

## Log

- 2026-11-29 Go: `internal/devcompose/vendored.go` (new): the pass that finds, checks and records the vendored tarballs (`Plan.Vendored`), the archive reader, the override and settings rules, `CheckInstalled`. Hooks: `plan.go` (`discover`, `CheckInputs`, `sourceSet`, `repository`), `lockfile.go` (importers, `validateLocalDependency`, `validateBareSpecifier`, one line in `seedLock` that takes the source lock through `seedDocument`), `policy.go` (two lines). `links.go`: the kit is a host target under `OMNIVIEW_UI=next`, and the aggregate lock is checked after the install before it is adopted.
- 2026-11-29 First real run over a scratch clone of the Kubernetes plugin (below), then the first review: two high findings (a tarball's own manifest was not vetted: its `link:` and `file:` dependencies linked and copied a directory outside the tree; pnpm keeps the last of two `package.json` entries and the scan the first), two medium (an override is the whole feature's; a path written without a protocol skipped every rule), lows and mutants that survived. Fixed with the real pnpm 12.14.0 in the loop (experiments below), which found three more differences in the same class.
- 2026-11-29 Second review ("fix first"): the seven fixes held under the real pnpm and the spec whitelist refused nothing legitimate (5,542 specs), but the scan still **emulated pnpm's tar reader**, and that was bypassable: five archives that the scan accepted made pnpm read another manifest with a `link:` to an outside directory (two PAX `path` records, two PAX `size` records, a ustar prefix with a version other than `00`, a GNU header with a prefix, a PAX sparse name: the Go reader takes the last record or the name a version-agnostic header gives, pnpm the first or the bare name), and `CheckInstalled` compared only the file's integrity, so it said nothing. The lead's decision: stop emulating pnpm's reader.
- 2026-11-29 Third round: rebased onto `origin/main`. The emulation (about 130 lines and its tests) is **replaced by a strict reader** that accepts the plain ustar archive that `npm pack` and `pnpm pack` write and nothing else, so that there is nothing left for two readers to take differently; behind it, an **oracle after the install** reads what pnpm itself resolved for each tarball it installed as it is (`CheckInstalled`). Both layers are tested alone: each of the five archives is refused before the install, and, with the first layer out of the way (the `sourceSet.scan` seam), the lock that the real pnpm writes for it is refused after. The tests are trimmed (the 96-case matrix is 48, the emulation tests are gone) and the docs state the accepted subset and the oracle.
- 2026-11-30 Fourth round (the third review: merge, no leak in 3,132 accepted header mutants under the real pnpm, and the oracle refuses the real locks of all 25 leaking archives; four small items): (1) the oracle no longer fails open: a tarball that pnpm installed has a snapshot in the lock, so a lock with none for it is refused, not passed; (2) `kitLinked` looks for `packages/kit/package.json`, so a directory that a branch switch left behind (ignored build output stays) is no kit and the plan no longer fails on it with a raw `ENOENT`; (3) the `ok` of the checksum field's number is honoured again (a signed field was accepted if its value was right); (4) a header with bytes after the NUL of its name or prefix has its own sentence, and the extended-header and GNU refusals say in plain words what they mean and what to do. Tests for each; the whole set of mutants ran again.

## What is accepted, and what is done with it

A dependency of a selected importer whose own lock pins a `file:` version is a vendored tarball. It is accepted only when all of these hold; each refusal is one sentence that names the tarball, the dependency and the importer's `package.json`, and everything the plugin wrote is quoted in it (`%q`: no control character of the plugin's reaches a terminal).

1. **The path** is a plain relative `.tgz` path (segments of letters, digits and `._@+-`; no `..`, no `~`, no absolute path).
2. **The file** is a regular file (`Lstat`), with no symlink in it or above it (`exactPath`), not under `.git`, `.local` or `node_modules` in any case (`repository`, `EqualFold`), at most 64 MiB, inside the importer's own directory (by 1: nothing else can leave it). The freshness gate reads it again with the same function.
3. **The archive** (`scanTarball`) is the plain form that `npm pack` and `pnpm pack` write, and nothing else:
   - One gzip member, with no byte after it, that expands to at most 64 MiB (the limit is one byte over, so a stream that only seems to end at the limit is not taken for a complete archive).
   - A ustar archive, read block by block by `scanTarball` itself, not by `archive/tar`. Each header has the magic and version `ustar\0` `00`, a correct checksum, the type `0` (regular file) or `5` (directory), a size in octal digits (a directory's is 0), and a name and a prefix that hold their text and then NULs only. The path is the prefix, a slash and the name.
   - Refused, however it is written: a PAX header (`x`, `g`), a GNU long name or link (`L`, `K`), a sparse file, a hard or symbolic link, a device or FIFO, a header of another format (GNU magic, a ustar version other than `00`, no magic), a header with a wrong or unreadable checksum, an archive that ends without its end-of-archive block, and anything but zeros after it. The refusal says what was found and what to do: for an extended header, or GNU's format (which `pnpm pack` writes its long-name header in), that the archive has a file name over 100 characters or a path over 255 and the way out is "shorten the name and pack the archive again"; for another format or type, "pack the archive again with npm pack or pnpm pack"; for bytes after the NUL of a name or prefix, a sentence of their own (two readers take the text differently).
   - Every path is plain: no `.`, `..`, empty or backslash segment, not absolute; only a directory entry ends in a slash.
   - Exactly one `package.json` entry (in any spelling of its case, at the root of the archive or one directory down): a regular file at `<dir>/package.json` of at most 1 MiB. Its fields are read as pnpm reads them (exact keys; the last of two equal keys wins; trailing data is refused; a field spelled in another case is refused), and its name is the dependency's. Its `dependencies`, `optionalDependencies` and `peerDependencies` are registry versions, ranges or tags, or `npm:` aliases of one: no `:`, `/`, `\` or leading `.` but the alias's own.
4. **The lock** records, for `name@file:path`, the sha512 of the file and the same tarball path, and the importer's specifier is that path.
5. **The importer's `package.json`**, or an override of its own `pnpm-workspace.yaml` (selector `name` or `name@<the declared version>`), is what names the tarball.
6. **An override of a package that is not built from source** (the contract package) is the whole feature's, so it is refused when another workspace of the feature depends on that package: a manifest (dependencies, dev, optional, peer) of the host or of another plugin, or a package its lock records. The sentence names the way out: the tarball in the importer's own `package.json`, which only that importer sees. A member of the importer's own workspace shares the override, as it does standalone.
7. **After the install**, `CheckInstalled` reads the lock that pnpm wrote, in two ways. (a) For each tarball installed as it is it records the integrity that was checked; a record with another integrity, or none, means that the file changed in between or that the package came from somewhere else. A host package's tarball has no record at all. (b) **The oracle**: every dependency (and optional dependency) in a snapshot of such a tarball is a registry resolution, a `link:` to exactly the directory the plan builds under that name, or another vendored tarball of the plan; a `file:` or `link:` path, a URL or a git address, or a `directory` resolution anywhere in the lock, is refused. The oracle has something to read: a package that pnpm installed has a snapshot (its own key, or the form with peers), so a lock with none for a tarball is refused rather than passed. Either way the lock is not adopted (the journal stays `applying`).

Then, by name:

| Name | What the feature gets |
|---|---|
| A target (a package the workspace builds from selected source: runtime, Vite plugin, providers, UI libraries, the kit under `OMNIVIEW_UI=next`) | The importer links the workspace's package (`version: link:...`, `specifier: workspace:*`), as for a registry specifier. The tarball's lock records are not taken over; an override that names it is dropped, whatever else depends on the package (6 does not apply: nothing is left of the override). |
| Any other (the plugin's `@omniviewdev/kubernetes-extension-points`) | Installed from the tarball as it is. The importer's lock entry and the tarball's records are not taken over (paths relative to the importer mean nothing at the feature root); the override is re-written to its path from the feature root (`file:kubernetes/ui/vendor/...`), because that is where pnpm reads a `file:` override from. pnpm resolves it again and records the integrity of the file that was checked, which 7 compares. |

Every accepted tarball is an input: its sha256 is in `Plan.SourceHashes`, so `CheckInputs`, `BeginCompositionInstall` and the writer's `Finish` see an edit of it. `Plan.Vendored` records what was accepted, with the sha512 that was checked (journal field `integrity`, `omitempty` as the list is). A host-name tarball with no lock evidence was accepted before (the managed-name shortcut) and is refused like any other.

Also accepted: an override `A>B: $B` where `A` and `B` are targets (the plugin's `'@omniviewdev/vite-plugin>@omniviewdev/runtime': '$@omniviewdev/runtime'`): dropped, because every target is mapped to `workspace:*` for the whole feature. Any other `>` override of a target is refused as before (`managedOverride`).

Settings (decision (c)): for a root that vendors a target, `autoInstallPeers: false` and `peerDependencyRules: {ignoreMissing: [exact names]}` are accepted and **not carried** into the feature (below). A source lock whose `settings.autoInstallPeers` is `false` for such a root is read as the default. `allowAny`, `allowedVersions`, a pattern, another shape, a root that vendors no target (or only packages that are not targets), and a conflict between locks are refused or merged exactly as before.

## What is refused

Each with a sentence, as before or new:
- A `file:` dependency that is not such a tarball (a directory, another archive, a tarball outside the importer, an absolute path, behind a symlink, of another name or integrity, with no lock to vouch for it), and a `file:` override that no accepted tarball explains.
- A tarball whose archive breaks 3: **every form that is not plain ustar** (see the list there), a second or misplaced manifest, a path that is not plain, more than 64 MiB, a dependency that is not a registry one, a key in another case. A file name of more than 100 characters or a path of more than 255 does not fit a ustar header, and both packers write a PAX header (`npm pack` 11.20.0) or a GNU long name (`pnpm pack` 12.14.0) for it: such a tarball is refused with the way out in the sentence, a shorter name.
- An override that breaks 6; a lock whose installed result breaks 7.
- **A path written without a protocol in a selected manifest** (`./x`, `../x`, `/x`, `~/x`, `\x`, `C:\x`, and `vendor/../x`, `sub/../x`, `a/b/c`: a specifier without a protocol must be a registry version, range or tag, or `user/repo`; a package that an override maps to the workspace's own is exempt), and a lock that records a path as a version; `link:` and `workspace:` to a place outside the selected packages. Git and http specifiers are handled as before.

## What running pnpm 12.14.0 showed (the facts the rules stand on; `/tmp/ex2d/exp2/run.py` and the scratch end-to-end test, offline or with the registry, a project that depends on a vendored tarball whose manifest asks for `leak: link:<secret dir>`)

| Variant | pnpm |
|---|---|
| Manifest with a `link:` in `dependencies`, `optionalDependencies` or `peerDependencies` | **Followed**: a symlink to the outside directory (peers because `autoInstallPeers` is on). `bundleDependencies`: not resolved. |
| `package/package.json` then `evil/package.json`; the reverse | The **last** wins (any first segment). |
| `package.json` at the root of the archive, `./package.json`, `package//package.json`, `package/./package.json` after the right one | Read as the manifest (the last wins). `./package/package.json` and `package/Package.json`: not read. |
| A symlink entry; a PAX `path` that moves an entry | Ignored; the PAX path is honoured. |
| **The five archives of the second review**: two PAX `path` records; two PAX `size` records; a ustar prefix of version `01`; a GNU header with a prefix; a PAX sparse name (`GNU.sparse.name`) | Each is installed and each **leaks**: a `leak` symlink to the outside directory, and the lock records `leak: link:../../…/secret` in the snapshot of the tarball. The first record wins where Go takes the last; the bare name is the path where Go takes the prefix too. The benign archive installs with no leak. This is the lock that the oracle reads; it refuses each of the five. |
| A header with empty mode, user, group, time or device fields | pnpm refuses the archive (`ERR_PNPM_TARBALL_IO_ERROR: numeric field was not a number ... when getting mode`), and retries for a minute: the fixtures write these fields as numbers. |
| A package with a path segment of 120 bytes, packed by `npm pack` 11.20.0 and by `pnpm pack` 12.14.0 | A PAX `x` header (npm), a GNU `L` header with the GNU magic (pnpm). |
| The plain archives on this machine | 214 of 216 vendored tarballs of the worktrees are plain ustar (the kit, the runtime, the Vite plugin and the contract package of every Kubernetes checkout, and the host's published 0.36.0 packages), with sizes spelled in two ways (digits and a NUL, digits and a space and a NUL) and prefixes in the runtime. The two refused are the 120-byte packs above. |
| A dependency named `../escape` | Refused by pnpm (`ERR_PNPM_INVALID_DEPENDENCY_NAME`). |
| `dependencies` beside `Dependencies`; `DEPENDENCIES` alone | The exact key is read; the other case is not. |
| Two equal keys; two `dependencies` keys; an escaped key; trailing data | The last wins; the escape is decoded; trailing data fails the install. |
| Specifiers without a protocol: `./x`, `../d`, `/abs`, `vendor/../x`, `sub/../x`, `a/b/c` | Installed from that path (a directory is copied). |
| `vendor/vend.tgz`, `a/b`, `~/x` | A git (GitHub shorthand) address: it fails offline. |
| `vend.tgz`, `.foo`, `.` | A registry tag. |
| A package.json-named tarball in a workspace | The lock records `name@file:<path from the root>` with the file's integrity and `tarball: file:<path from the root>`, for the override form as for this one; the importer's specifier stays `file:vendor/x.tgz`; only that importer sees it. |
| A `file:` override | Read from the **feature root**, not the importer (`file:vendor/x.tgz` fails; `file:pa/ui/vendor/x.tgz` works). |
| `autoInstallPeers` false and true over the same composition | They differ in one package of 812 (`monaco-editor-nginx` loses its peers): pnpm has no per-importer form. |
| The composed Kubernetes plus host layout | `pnpm install --strict-peer-dependencies` and `pnpm -r peers check` exit 0 with the settings carried, dropped, or from a fresh resolution with no seed lock. A peer of the contract tarball resolved to the workspace's runtime is `'@omniviewdev/runtime': link:omniview/packages/omniviewdev-runtime` in its snapshot: the form the oracle allows. |

## The findings of the reviews, and what was done

First review:

| # | Finding | Fix |
|---|---|---|
| 1 high | A vendored tarball's own manifest was not vetted | 3: its three dependency maps are registry specifiers only (`link:` and `file:` there were followed by pnpm). Sentence names tarball, dependency, spec (`%q`). The four real tarballs pass. |
| 2 high | The scan took the first of two manifests, `path.Clean` accepted what pnpm does not read | Every entry is scanned: plain paths only, one manifest, exact fields, the stream read to its end within the limit. |
| 3 medium | An override is the whole feature's | 6, with a test of two importers, the lock of another workspace, peers, a member of the importer's own workspace and the package.json form. |
| 4 medium | A path without a protocol skipped every rule | Denylist in `validateLocalDependency` (manifest and lock) and a whitelist for manifest specifiers (found: `vendor/../x`, `a/b/c`). |
| 5 low | `CheckInputs` read with no guard; `.GIT`, `Node_Modules`; raw specifiers in sentences; a swap during the read | The same `readTarball` for both reads (FIFO test); `EqualFold`; `%q`; `CheckInstalled` after the install. |
| 6 | Mutants that survived | Tests for the decompression limit, the 1 MiB cap, `vendorsHost`'s host condition, `>` against `>=` on the size cap, a root that vendors only other packages; the redundant `sameTarball` clause is deleted. |

Second review:

| # | Finding | Fix |
|---|---|---|
| 1 high | The scan's emulation of pnpm's tar reader is bypassable: five archives (above) | The emulation is deleted. `scanTarball` accepts only plain ustar (3) and refuses every other form with a sentence that names what was found. Each of the five is a test row. |
| 2 high | `CheckInstalled` stays silent about what pnpm resolved | The oracle (7b), tested alone: with the reader out of the way for the crafted archive (`sourceSet.scan`, which `discover` sets to `scanTarball`, is the one seam), the plan it would give and the lock that pnpm writes for each of the five are refused after the install. Checked against the real pnpm (above). |
| 3 | Tests larger than the product | The 96-case dependency matrix is 48 (one section loop, no second target); the emulation tests are replaced by the tests of the reader; many rows merged. See the numbers below. |
| 4 | Docs | The accepted subset, the oracle and the residual risks are in `development-workspaces.md` and here. The earlier claim that the two tar readers agreed on every case tried is removed: the five archives refuted it. |

## Differences from the brief, and why

1. **(c) accepts the two settings but does not carry them** (the brief says merge). Carrying `autoInstallPeers: false` changes the host's tree and nothing needs either setting (facts above). The rule is tied to "a root that vendors a target". If the lead wants them carried, it is one `continue` in `policy.go` (`settledByVendoring`) and the `settled` argument of `seedDocument`.
2. **Lock records are dropped, not re-keyed** (a `file:` override is read from the feature root). The integrity is checked by the composition, kept by the input fingerprint and compared with what pnpm records after the install (7).
3. **The kit is a target only under `OMNIVIEW_UI=next`** (the build graph builds it only there). A workspace linked under one flavour and started under the other keeps the plan it was linked with: `workspace unlink` and link again. Not exercised.
4. **A host-name tarball with no lock evidence is refused** (it was accepted by the managed-name shortcut).
5. **A tarball override for a target is dropped, not refused**: the brief's (a) says the target is rewritten "like a registry specifier".
6. `lockDocuments` (one decode of each source lock, shared by the new pass and the seed), `nearestLocks` and `ownerOf` (the owner of a package, shared by the seed and the scope check) are the only refactors; the seed behaves as before. `sourceSet.scan` (set by `discover` to `scanTarball`) is the one seam, for the test of the second layer; `New` is unchanged.
7. **The strict archive reader and the oracle go beyond the brief**, on the lead's decision after the second review.
8. **The oracle accepts one `file:` dependency**: a tarball's dependency on another vendored tarball of the same plan, at exactly the path that was checked (two contract packages chain through the feature's override of the second). Any other `file:` path, a URL, a git address or a `directory` resolution is refused, as the lead's decision says.

## Rule 36: file operations, locks and handles added

No lock, no goroutine, no write, no handle that outlives its call.

- `readTarball`, once per vendored tarball in `New` and once per tarball in each `CheckInputs`: `os.Lstat`, `exactPath` (`CanonicalPath`: `EvalSymlinks`), `repository` (path arithmetic and `exactPath`), then `readInput`: `exactPath`, `os.ReadFile(tarball)` (at most 64 MiB: checked by the `Lstat` size before; a FIFO, a socket, a symlink or a directory is refused before it is opened) and the sha256 in `sources.hashes`.
- `scanTarball`: `gzip` over the bytes already read and the hand-written ustar reader over its stream; no file, no `archive/tar`. It reads at most 64 MiB + 1 byte of the expanded stream; the manifest is read through its header's size (at most 1 MiB, checked first), and the rest of the stream after the end-of-archive block is read to check that it is zeros and to reach the gzip checksum. `gzip.Reader.Close` is deferred.
- `CheckInstalled`: no file operation. `installComposition` already reads the aggregate lock (`snapshotLinkFile`); the check decodes those bytes once, for the integrity and for the oracle.
- `usedElsewhere`, `ownerOf`: no file operation (cached lock documents, the manifests already read).
- `internal/devoutputs`: unchanged code. `BeginCompositionInstall` and the writer's `Finish` hash the tarballs, because every key of `SourceHashes` is an input (`sourceHash`: `Lstat`, `ReadFile`); `BeginCompositionInstall` calls `CheckInputs` first, which refuses a FIFO before `sourceHash` could open it.
- `internal/devworkspace/links.go`: `kitLinked` (one `os.Lstat` of `<host>/packages/kit/package.json` per `makeLinkPlan`, under `OMNIVIEW_UI=next` only; no handle kept) decides that `packages/kit` joins the list that is read (`readLinkPackage`) and checked (`ownedLinkDirectory`) like the other three host packages; one call of `CheckInstalled` after the existing lock snapshot.
- Time of check to time of use: `Lstat` and `readInput` are two calls on one path, and pnpm reads the file a third time. A swap between them reads other bytes, which must still have the lock's sha512 (the first read), and a swap before pnpm's read shows as another integrity in the lock (7a).

## Residual risks

- **The first layer accepts a small subset, and for it nothing was found that two readers take differently; that is not a proof.** The reader looks at the name, the prefix, the size, the type, the checksum and the magic and version; a header has other fields (mode, user and group, time, link name, user and group names, device numbers) that it does not read. pnpm reads some of them as numbers (an empty mode refuses the archive), which is stricter, not different; but a difference on a field that decides where an entry's bytes end or which path it has would be a way past the first layer. That is what the second layer is for.
- **The second layer is after the fact.** pnpm has already installed when `CheckInstalled` refuses: a `link:` is a symlink in `node_modules/.pnpm/...` to a directory outside the tree (nothing is read through it by the composition), a `file:` directory was copied into pnpm's content-addressable store (shared, outside the workspace) and into the tree. The lock is not adopted and the journal stays `applying`; `workspace reset-modules` removes the trees, not the store's copy. Nothing runs from them (`--ignore-scripts`).
- **The oracle reads what the lock shows.** The dependencies and optional dependencies of the snapshots of the vendored tarballs, and `directory` resolutions anywhere. A registry package's own dependencies are the registry's; a pnpm behaviour that does not show in the lock is not seen.
- **The manifest's JSON is read by Go**: exact keys, the last of two equal keys, trailing data refused, a key in another case refused (verified against pnpm 12.14.0 and refused where pnpm is lenient); a parser difference outside those (a byte order mark, an invalid byte) is covered by the oracle only.
- **The swap between the composition and pnpm's read** is detected after the install (7a), not prevented.
- **Registry packages that a vendored package asks for** are resolved by pnpm at install time (`--no-frozen-lockfile`; release-age protection applies); the plugin's own lock vouches for the ones it already locked.
- **File names of more than 100 characters, or paths of more than 255,** make the real packers write a form that is refused here (above), with the way out in the sentence: a plugin that vendors such a package has to rename the file.
- **The scope of an override** is judged from the manifests and the locks that the composition reads: a workspace with neither (nothing declared, nothing locked) cannot be seen.
- **`user/repo` shorthand** (a git clone over the network) is accepted as before. **Windows** is not exercised; the path rules refuse backslashes and drive letters everywhere.

## Mutation table (rule 28; `/tmp/ex2d/mutate3.py` changes one string, runs the package's tests, restores the file and checks its hash; nothing of it is committed): 150 mutants, 150 killed (the whole set ran on the final code of the fourth round: the new ones are the checksum's number, the extended types, GNU's format, the snapshot that is required, the host skip of the oracle's loop and the kit's `package.json`)

| Guard | Killed by |
|---|---|
| Path: `..`, any segment, `.tgz` only | `TestVendoredTarballFileRefusals` |
| File: symlink, regular file, size cap (off, and `>` against `>=`), metadata directories in any case, tarball is an input | `TestVendoredTarballFileRefusals`, `TestVendoredTarballIsAnInputOfTheComposition` |
| `CheckInputs` reads with the guards of the first read | `TestCheckInputsReadsATarballWithTheGuardsOfTheFirstRead`, `TestCheckInputsDoesNotReadAFIFOInPlaceOfATarball` |
| Name, integrity, the record's tarball, the lock's specifier, declared by package.json or an override, undeclared lock entry, nested workspace's own lock | `TestVendoredTarballContentRefusals`, `...DeclarationRefusals`, `...IsCheckedAgainstTheLockOfTheWorkspaceThatOwnsTheImporter` |
| The gzip stream: one member, bytes after it, the limit (one byte over, reached, a second manifest behind it) | `TestArchiveRefusals`, `TestExpandedSizeIsBounded` |
| The reader: the end of the archive, short reads, the checksum, the magic and version, the type (files and directories), the size field (digits, spaces, signs, the cap, a directory's), the path (prefix, NULs, each segment rule), padding, the manifest (depth, case, directory, second, size cap), data after the end | `TestArchiveRefusals` (each row), `TestPlainArchivesOfTheShapesPackersWriteAreAccepted` (the shapes of the four real archives, a prefix, record padding, directories, deeper manifests, a manifest of exactly 1 MiB) |
| Manifest fields: exact keys, other case refused, name decoded, groups decoded, each of the three groups, the spec check, the registry pattern (leading dot, slash, colon), trailing data | `TestArchiveRefusals`, `TestVendoredTarballManifestDependenciesMustComeFromARegistry` (48 cases), `...MayBeRegistrySpecs` |
| The five archives, before and after the install | `TestArchivesThatPnpmReadsDifferentlyAreRefusedBeforeAndAfterTheInstall` (the reader's refusal; the seam; the oracle on the lock) |
| The oracle: each dependency group, the text of a value, a peer suffix, a link to the plan's directory (and no other), another vendored tarball (not the host's, of that name, at that path), registry values, URLs, directory resolutions, snapshots of other packages left alone, the form with peers | `TestCheckInstalledReadsWhatPnpmResolvedForATarball` |
| Override scope: override or host, host tarball, own workspace, peers, own lock, lock names, lock name parse | `TestOverrideOfAPackageThatAnotherWorkspaceUsesIsRefused`, `TestOverrideNamingAHostPackageTarballIsDroppedForTheWorkspacePackage` |
| After the install: host record, record exists, integrity, unreadable lock, the calls in `installComposition` | `TestCheckInstalledComparesTheLockWithWhatWasChecked`, `TestCompositionInstallChecksWhatPnpmRecordedForAVendoredTarball` |
| Specifiers: path denylist, managed exemption, protocols, registry, git shorthand, tarball vouched | `TestPathSpecifiersAreRefused` (manifest and lock), `TestFileDependenciesThatAreNotVendoredTarballsStayRefused` |
| Records dropped, non-host entry, host entry linked, override re-based, host override dropped, host pairs (three), `Host`, the plan keeps what was accepted, the reader is a seam | `TestVendoredTarballOfAHostPackageIsReplacedByTheWorkspacePackage`, `...OfAnotherPackageIsInstalledAsItIs`, `TestOverridesBetweenHostPackagesAreDroppedAndNoOthers` |
| Settings: only a root that vendors a target (the host condition), only `false`, `ignoreMissing` alone, exact names, the lock's `settings`, overrides only from `pnpm-workspace.yaml` | `TestPeerSettingsOfARootThatVendorsAHostPackage`, `TestPeerRulesOtherThanTheRootsOwnStayRefused`, `TestAutoInstallPeersOfARootThatVendorsNothingIsAppliedAsBefore` |
| The kit is a target under `OMNIVIEW_UI=next` only | `TestLinkPlanTargetsTheKitOnlyForTheNewUI` |
| Refusals are quoted | `refusesAll` (every refusal of the fixture is checked for control characters), `TestRefusalsQuoteWhatThePluginWrote`, `TestPathSpecifiersAreRefused` |

Mutants that were equivalent and were removed from the code instead: the absolute-path test of an entry (an absolute path has an empty first segment), a depth count of the manifest entry (`manifestEntry` bounds it), a second containment check of the tarball path, and a length test on the archive entry's path. (Two that were taken for equivalent in the third round are back, and tested: the `ok` of the checksum field, whose sign-carrying value would otherwise pass, and the host test of the oracle's snapshot loop, which a lock with a missing snapshot now needs.)

Size of the tests, from `git diff --numstat origin/main HEAD`: Go product +1007 −28 (`vendored.go` 882, `lockfile.go` 48, `plan.go` 44, `policy.go` 11, `links.go` 22) against tests +1330 −1 (`vendored_test.go` 1179, `vendored_unix_test.go` 37, `links_test.go` 113, `buildgraph_test.go` 1): 1.32 times the product, where the first review's round had 1.56 (821 and 1278). **The target (tests no longer than the product) is not met.** The emulation tests (about 250 lines) and the second target of the matrix are gone; what replaced them is the table of the reader (about 45 refusals, one line each), the shapes of the four real archives, the five archives before and after the install, and the oracle's table (20 rows). In the first full matrix of the third round, 23 of the 29 tests of this stage were the only killer of at least one mutant (`TestArchiveRefusals` of 22, the oracle's table of 9, `TestVendoredTarballFileRefusals` of 7); the six that were not (`CheckInputs`' guards, the FIFO, the quoting, the "installed as it is" assertions, the accepted registry specs, the `file:` directories) pin properties that no mutant of the set isolates (a `file:` directory copied into the tree, a refusal that carries a control character, a spec that a real package uses), so they stayed.

## The real run (2026-11-29, macOS arm64; load average 13 to 24: other agents share the machine, rule 27)

Run on: this branch's supervisor, built by `task dev` from the workspace's own host checkout (38ad6d8ad: the final code but for one `//nolint` comment; private HOME, `OMNIVIEW_UI=next`, browser mode, Chromium of Playwright as the window), over **a fresh scratch clone of the Kubernetes plugin with no change** (`/tmp/ex2d/k8s4` from the read-only worktree, 3fd1b89; its `ui/vendor` holds the tarballs of host commit 80190051d, all four read by the strict reader): a workspace made by `workspace init` and `workspace create` and nothing else, no `node_modules`, no builds, the Go backend built against the published SDK, **no `--link-evidence`** (EX2c is in the base: the first `up` runs the protocol probe itself, 7.4 s, and stores its report).

| Step | Result |
|---|---|
| `OMNIVIEW_UI=next task dev SERVER=true` (cold) | The probe, the composition with the new rules, the install, `CheckInstalled` (both checks), providers, runtime, Vite plugin, kit, the plugin UI (`pnpm run build`: typecheck, `vite build`, `check-bundle`), the plugin's Go backend, the host, the plugin's Vite dev server: **ready in 1 min 36 s**, exit 0. The plugin is `Running`, `hasPage`, dev server `ready`, `goStatus` ready. |
| The install | `kubernetes/ui/node_modules/@omniviewdev/{kit,runtime,vite-plugin}` are links to `omniview/packages/*`; `kubernetes-extension-points` is the tarball's install; `CheckInstalled` passed on the real lock (the peer of the contract tarball is `link:omniview/packages/omniviewdev-runtime`, the form the oracle allows). |
| The window | The landing (`Kubernetes`, `0 connections`, `No connections found`: the private HOME has no kubeconfig) loaded from the plugin's dev server (`/__omniview/page/v1/assets/entry.js` on its Vite port), no page error. No kind cluster. |
| `task workspace:down`; the one command again | Down 2.1 s; up **16.2 s** (the builds were reused); the landing again, the same text. |

Screenshots: `/tmp/ex2d/screens4/landing.png`, `landing-after-restart.png`.

**What the real run found.** The first attempt on the rebased tree failed in 3.5 s: `link_protocol_probe_failed: ... plan the probe links: open .../protocol-fixture/omniview/packages/kit/package.json: no such file or directory`. EX2c's automatic probe plans the links of its own synthetic host, which has no kit, and `makeLinkPlan` linked the kit whenever `OMNIVIEW_UI=next`: the two changes met for the first time on the rebased tree (the flag the probe replaced was passed in every earlier run). Fixed in `kitLinked`: the kit is a target under `OMNIVIEW_UI=next` for a host that has `packages/kit/package.json` (a kit that is a symlink counts as present, so a redirected kit directory is still refused before discovery; the third review found that a directory left behind by a branch switch, with no manifest, made the plan fail with a raw `ENOENT`, which the manifest test also fixes); tests remove the kit, and leave its directory without a manifest, and plan under both flavours, and the mutants of the check are killed.

Evidence of the second layer against the real pnpm (a scratch test, deleted): the five archives were composed with the first layer out of the way for the crafted archive and installed by pnpm 12.14.0 in the fixture's layout; each linked `leak` to the outside directory, each lock recorded `leak: link:../../…/secret`, and `CheckInstalled` refused each with `pnpm resolved the dependency "leak" of the vendored tarball ... the install is not adopted`; the benign archive installed with no leak and passed.

Earlier runs (the first review's round, the same flow with `--link-evidence`; the first commit's code, clone at 92c62e1): cold 1 min 48 s; a UI file edit visible after 732 ms with no reload; a kit source edit visible after 69.7 s (one reload by the supervisor) with the supervisor's `"kit"` rule applied in the scratch checkout, which EX2c now has; down 3.3 s; up 27.2 s. The review round's run (22ea03c2f, with the flag): cold 1 min 34 s, down 3.0 s, up 17.2 s.

Fourth round (the code that is pushed: run at `58a71798d`, which differs from the pushed commit by this file only, on `origin/main` `01c4922d6`; the same flow, no flag, a fresh scratch clone of the plugin at 3fd1b89): the probe 7.0 s, the cold `OMNIVIEW_UI=next task dev SERVER=true` **ready in 1 min 36 s**, the landing loaded (`No connections found`, no page error), `CheckInstalled` passed on the real lock with the snapshot required (the contract tarball's snapshot is the form with peers), then `workspace down` and the workspace removed. Screenshot: `/tmp/ex2d/screens5/landing.png`.

## What the plugin needs

Nothing: the plugin was not changed. Its `pluginId === 'kubernetes'` gate held, `omniviewExtensionsV1()` and `cacheDir: process.env.OMNIVIEW_VITE_CACHE_DIRECTORY` worked as they are.

## Open items

- A workspace linked under one `OMNIVIEW_UI` flavour and started under the other keeps its plan: link again.
- Two plugins that vendor the same contract package under the same override selector: refused (6, and the merge of `overrides`); the way out is the package.json form for each.
- A nested workspace member that vendors through an override of an enclosing root's `pnpm-workspace.yaml` is refused (an override is read only from the importer's own directory).
- The tarballs of the plugin come from a host commit; the substitution uses the workspace's host, so a host that moved on is what the plugin builds against (that is the point), and its `src/contract` types are the plugin's own.

## Not verified

- The native window, WKWebView, Windows, Linux; Chromium in browser mode only.
- A kind cluster behind the landing; the plugin's own `vitest`, `eslint` and `check-bundle` tests run by the workspace (its UI build, which includes `check-bundle`, passed).
- `--plugin-runtime archive`, `reset-modules` over a tarball install, a selected UI repository, `workspace refresh` with an edited tarball, the kit edit after this round (the supervisor's `"kit"` rule is EX2c's, in the base now).
- The seam and the probes: no file of `ui-next/` or `packages/kit` changed. Root `pnpm lint`, the two tsc projects and the kit's checks: no TypeScript changed.

## Dev tools

`/tmp/ex2d/` (not in the repo): `real2/` (`env.sh`, `setup.sh`: the scratch clone, the collection, the workspace), `probe-landing.mjs` and `lib2.mjs` (the window), `exp2/run.py` (the real-pnpm experiments), `exp1/` (the override experiment), `compose/assemble.sh` (the harness workspace for `devcompose.New` over the real host and plugin files), `mutate3.py` (the mutants), `gates2.sh`. The five archives through the real pnpm were a scratch test (`TestScratchE2E`: the fixture composed with the reader stubbed for the crafted archive, `pnpm install`, then `CheckInstalled` on the lock), deleted after it ran.

## Verification (the committed tree)

- Go (`GOWORK=off GOTOOLCHAIN=local`, one run on the final tree, rebased onto `origin/main` `01c4922d6`): `gofmt -l` empty; `go build .`; `go vet` and `GOOS=windows go vet` of `internal/devcompose`, `internal/devworkspace`, `internal/devoutputs` and `cmd/omniview-dev`; `go test -race` without `-short` (rule 40) on the four: devcompose 6.8 s, devworkspace 191.3 s, devoutputs 32.4 s, cmd/omniview-dev 76.8 s, ok; `golangci-lint` v2.15.0 on the changed lines (`git diff origin/main...HEAD`, the recipe of `status/N24-L2.md`): 0 issues (the third round's run had found `exhaustruct` on empty literals of `member` (the readers return a pointer now), `makezero` in a test and `gocognit` on the function that the first seam had renamed (the seam is a field of `sourceSet` now and `New` is untouched), and `gosec` on the kit's `Lstat`, a false positive that is documented where the repository documents them; nothing else is suppressed).
- The strict reader accepts 214 of the 216 vendored npm tarballs found under the worktrees of this machine and refuses the two that were packed here with a 120-byte name; it refuses all five archives of the second review, and each of those leaks under the real pnpm if the first layer is out of the way (above).
- The composition of the real host and the real plugin is installed by the real run above; the oracle passed on the real lock.
- Not run: root `pnpm lint`, the two tsc projects and the kit's checks (no TypeScript), the seam.
