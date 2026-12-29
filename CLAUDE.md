# Claude Code Guidelines

New UI work (`ui-next/`, `packages/kit`): read `docs/ui-next/AGENTS.md` first.
For UI component development or performance work, use `.agents/skills/omniview-webkit/SKILL.md` for WebKit checks and deterministic scroll replay.

## Wails Bindings

**Always use the Taskfile task to generate bindings.** Never run `wails3 generate bindings` manually.

```bash
task bindings
```

This ensures bindings are generated with the correct flags, output directory (`packages/omniviewdev-runtime/src/bindings`), and cleanup. The raw `wails3` command generates to the wrong location.

## Build & Test

```bash
GOWORK=off go build .           # Build the Go backend
GOWORK=off go test ./... -count=1  # Run all Go tests
GOWORK=off go test -short ./...    # What a pull request runs: the slow tests skip themselves (docs/ui-next/AGENTS.md, rule 40)
task dev                        # Run the full app in dev mode
```

Use `GOWORK=off` for all Go commands — the module is not in the parent `go.work` file.

## UI

The window is `ui-next/`, built on `@omniviewdev/kit` (`packages/kit`). `@omniviewdev/base-ui`, `ai-ui`, `editors`, MUI, Emotion and the legacy `@omniviewdev/ui` package are not imported by it (lint refuses). What a plugin's bundle may import from the host is listed in `ui-next/plugins/loader/specifiers.ts`; `ui-next/plugins/loader/shared.test.ts` keeps host-only calls off it. The MCP relay binding is host-only: never export it from `packages/omniviewdev-runtime/src/api.ts` or any other shared module.

## Component composition

Prefer composition over resource-specific branches in shared components. Supply
specialized UI through typed component slots, props, or children from the owning
view. Never select behavior by resource key, kind, plugin ID, or name inside a
generic component; keep those decisions in the view that owns them.

## Releases

Pushing a `vX.Y.Z` tag triggers `.github/workflows/release.yaml`. The release publishes the desktop artifacts and stamps `@omniviewdev/vite-plugin` and `@omniviewdev/runtime` with the tag version before publishing them to npm. `@omniviewdev/kit` is stamped and published with them only when the repository variable `NPM_PUBLISH_KIT` is `true` (`LICENSING.md`); it lives at `packages/kit`, not `packages/omniviewdev-*`.

Before a release that changes `@omniviewdev/runtime`, `@omniviewdev/kit` or `@omniviewdev/vite-plugin`, `pnpm pack` the three and run `node fixtures/ui-contributor/check.mjs --packs <directory>` (in a `--cpus 2` container): it builds a contributor that has only those npm packages, and `--version <semver>` does the same from the registry once they are published. It is a hand-run script, not a CI job.

Build `@omniviewdev/kit` before `@omniviewdev/runtime`: the runtime's declarations and checks import the kit, so its build reads the kit's built types. Build `@omniviewdev/runtime` before `@omniviewdev/vite-plugin`. The Vite plugin compiles the runtime's extension contract in, so the reverse order publishes an older one.

npm trusted publishers must target the calling workflow filename: `release.yaml` for stable releases and `nightly.yaml` for nightlies. Both call `.github/workflows/npm-publish.yml`, but npm validates the caller for reusable workflows. Merge publishing-workflow changes to `main` before pushing the release tag so the tagged commit contains the OIDC configuration.

## Commits

- Submitting: commit on a branch, then run `node scripts/submit.mjs`. It formats, checks and says what is left, up to the command that opens the pull request.
- Do not add `Co-Authored-By` or any Claude attribution to commits or PRs.
