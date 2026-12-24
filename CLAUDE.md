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

The frontend is built on `@omniviewdev/base-ui` (with `ai-ui` and `editors`), published from the `omniviewdev/ui` repo. MUI, Emotion and the legacy `@omniviewdev/ui` package are gone, and the host no longer shares them with plugins: a plugin built against them (for example older marketplace releases of upstream plugins such as `omniview-plugin-aws`) fails to load. The plugin shared-deps list lives in `ui/features/plugins/api/shared_dependencies.ts` and `packages/omniviewdev-vite-plugin/src/sharedPackages.ts`; keep them in sync. The MCP relay binding (`McpRelayClient`) is host-only: import it from `ui/hooks/mcp/hostRelayClient.ts` and never export it from `packages/omniviewdev-runtime/src/api.ts` or any other shared module (`ui/features/plugins/api/sharedSurface.test.ts` fails if you do).

## Component composition

Prefer composition over resource-specific branches in shared components. Supply
specialized UI through typed component slots, props, or children from the owning
view. Never select behavior by resource key, kind, plugin ID, or name inside a
generic component; keep those decisions in the view that owns them.

## Releases

Pushing a `vX.Y.Z` tag triggers `.github/workflows/release.yaml`. The release publishes the desktop artifacts and stamps `@omniviewdev/providers`, `@omniviewdev/vite-plugin`, and `@omniviewdev/runtime` with the tag version before publishing them to npm. `@omniviewdev/kit` is stamped and published with them only when the repository variable `NPM_PUBLISH_KIT` is `true` (`LICENSING.md`); it lives at `packages/kit`, not `packages/omniviewdev-*`.

Before a release that changes `@omniviewdev/runtime`, `@omniviewdev/kit` or `@omniviewdev/vite-plugin`, `pnpm pack` the three and run `node fixtures/ui-contributor/check.mjs --packs <directory>` (in a `--cpus 2` container): it builds a contributor that has only those npm packages, and `--version <semver>` does the same from the registry once they are published. It is a hand-run script, not a CI job.

Build `@omniviewdev/kit` before `@omniviewdev/runtime`: the runtime's declarations and checks import the kit, so its build reads the kit's built types. Build `@omniviewdev/runtime` before `@omniviewdev/vite-plugin`. The Vite plugin build regenerates and verifies its dev-mode shims against the runtime bundle; reversing that order can publish shims without newly added runtime exports.

npm trusted publishers must target the calling workflow filename: `release.yaml` for stable releases and `nightly.yaml` for nightlies. Both call `.github/workflows/npm-publish.yml`, but npm validates the caller for reusable workflows. Merge publishing-workflow changes to `main` before pushing the release tag so the tagged commit contains the OIDC configuration.

## Commits

- Do not add `Co-Authored-By` or any Claude attribution to commits or PRs.
