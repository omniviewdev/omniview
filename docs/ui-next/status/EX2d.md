# EX2d · The development workspace composes a plugin that vendors its packages as tarballs

PR #867, merge `41e4e2424`. The rules that a tarball must meet, what is done with an accepted one and the refusals: [`development-workspaces.md`](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext), "A plugin that vendors its packages as tarballs". Rule 36 stage (file reads and the install's trust boundary).

Worktree `~/Repos/omniviewdev/worktrees/ex2d-vendored-tarballs`, branch `ext/ex2d-vendored-tarballs`, on `origin/main` `01c4922d6` (EX5b; EX2c is `c5a465f90`). PR: <https://github.com/omniviewdev/omniview/pull/867>.

The Kubernetes plugin vendors the kit, the runtime, the Vite plugin and its own contract package as `ui/vendor/*.tgz`; the composition refused such a lock, so the real plugin could not run in the one-command flow. It runs now, and an edit of the host's source reaches it. The plugin was not changed (its `pluginId === 'kubernetes'` gate, `omniviewExtensionsV1()` and `cacheDir: process.env.OMNIVIEW_VITE_CACHE_DIRECTORY` worked as they are).

## Why two layers

pnpm and Go read the same tarball differently, and a difference is a way to show the composition one manifest and pnpm another. Found with the real pnpm 12.14.0: a manifest with a `link:` dependency is **followed** (a symlink to the outside directory); the last of two `package.json` entries wins; two PAX `path` records, two PAX `size` records, a ustar prefix of version `01`, a GNU header with a prefix and a PAX sparse name each made pnpm read a manifest other than the one that was checked, and each installed and leaked. So:

1. **The first layer** (`scanTarball`) accepts only the plain ustar form that `npm pack` and `pnpm pack` write, read block by block by the composition itself, not by `archive/tar`; everything else is refused with what was found and what to do.
2. **The second layer** (`CheckInstalled`, the oracle) reads the lock pnpm wrote after the install: the recorded integrity must be the one checked, and every dependency of a vendored tarball's snapshot must be a registry resolution, a `link:` to exactly the directory the plan builds under that name, or another vendored tarball of the plan; any other `file:` or `link:` path, a URL, a git address or a `directory` resolution is refused, and so is a lock with no snapshot for a tarball. It reads what pnpm itself did, so it does not depend on how the archive was read.

## Decisions

- **The two settings of a root that vendors a host package** (`autoInstallPeers: false`, `peerDependencyRules.ignoreMissing`) are accepted and **not carried** into the feature: carrying `autoInstallPeers: false` changes the host's tree (one package of 812 loses its peers) and nothing needs either. Tied to "a root that vendors a target"; carrying them is one `continue` in `policy.go` (`settledByVendoring`).
- **Lock records are dropped, not re-keyed**: a `file:` override is read from the feature root, so the composition re-writes it by its path from there and compares the integrity pnpm records with the one it checked.
- **The kit is a target only under `OMNIVIEW_UI=next`.** A host-name tarball with no lock evidence is refused (it was accepted by a managed-name shortcut). A tarball override for a target is dropped, not refused.
- **The oracle accepts one `file:` dependency:** a tarball's dependency on another vendored tarball of the same plan, at exactly the path that was checked (two contract packages chain through the feature's override of the second).
- **Also found with the real pnpm 12.14.0** (and so written into the rules in `development-workspaces.md`): a specifier without a protocol (`./x`, `../d`, `/abs`, `vendor/../x`, `a/b/c`) is installed from that path, so the composition requires a registry version, range or tag; a `file:` override is read from the **feature root**, not the importer; the lock spells a vendored path twice (the importer's `specifier` from the importer's directory and the record's `version` from the lock's directory), and for a member of the importer's own workspace the two differ.

## Residual risks

- The first layer accepts a small subset and nothing was found that two readers take differently for it; that is not a proof. Header fields it does not read (mode, owner, time, link name, device numbers) could in principle decide where an entry's bytes end; the second layer is for that.
- The second layer is after the fact: pnpm has already installed when `CheckInstalled` refuses. A `link:` is a symlink in `node_modules/.pnpm/…` to a directory outside the tree (nothing is read through it), a `file:` directory was copied into pnpm's shared store; the lock is not adopted, the journal stays `applying`, and `workspace reset-modules` removes the trees, not the store's copy. Nothing runs from them (`--ignore-scripts`).
- The oracle reads what the lock shows: a pnpm behaviour that does not show in the lock is not seen. The manifest's JSON is read by Go (exact keys, the last of two equal keys, trailing data refused, another case refused); a parser difference outside those (a byte order mark, an invalid byte) is covered by the oracle only. A swap between the composition's read and pnpm's is detected after the install, not prevented.
- Registry packages that a vendored package asks for are resolved by pnpm at install time (`--no-frozen-lockfile`; release-age protection applies). File names over 100 characters or paths over 255 make the real packers write a form that is refused (the sentence says to rename the file). The scope of an override is judged from the manifests and locks the composition reads; a workspace with neither cannot be seen. `user/repo` shorthand (a git clone) is accepted as before.

## Limits

- A workspace linked under one `OMNIVIEW_UI` flavour and started under the other keeps its plan: link again.
- Two plugins that vendor the same contract package under the same override selector are refused; the way out is the `package.json` form for each. A nested workspace member that vendors through an enclosing root's override is refused (an override is read only from the importer's own directory).
- The plugin's tarballs come from a host commit; the substitution uses the workspace's host, so a host that moved on is what the plugin builds against, and its `src/contract` types are the plugin's own.

## Not verified

The native window, WKWebView, Windows and Linux (Chromium in browser mode only); a kind cluster behind the landing; the plugin's own `vitest`, `eslint` and `check-bundle` run by the workspace (its UI build, which includes `check-bundle`, passed); `--plugin-runtime archive`, `reset-modules` over a tarball install, a selected UI repository, `workspace refresh` with an edited tarball; the recovery of a lock refused after a real install (the chain `recover`, `unlink` is run by a test on a real journal with a fake pnpm that rewrites the lock); the seam and the probes (no file of `ui-next/` or `packages/kit` changed).

## Log

- 2026-11-29 done (Go): `internal/devcompose/vendored.go`, the pass that finds, checks and records vendored tarballs, with an archive reader and the override and settings rules; first real run over a scratch clone of the Kubernetes plugin.
- 2026-11-29 reviews: the first found two high findings (a tarball's own manifest was not vetted); the second ("fix first") showed the scan still emulated pnpm's tar reading, which the third round replaced with a strict reader plus a post-install lock oracle.
- 2026-11-30 fourth round (third review: merge; no leak in 3,132 accepted header mutants under the real pnpm; the oracle refuses the real locks of all 25 leaking archives) and fifth round (PR #867: eight CodeRabbit comments, each checked against the code and the real pnpm 12.14.0).
- 2026-11-30 finished: PR #867 merged `41e4e2424`. Exit test: real cold run with the Kubernetes plugin ready and `CheckInstalled` passed on the real lock; the reader accepts 214 of 216 local tarballs and refuses the two 120-byte-name packs and all five leaking archives; Go gates ok. Next: the plugin adopts the points (K1).
