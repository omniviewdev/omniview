# CRR1 · A refused connection says why, and the rail tells a backend from a failure

Worktree `~/Repos/omniviewdev/worktrees/cred-shell-v2`, branch `fix/connection-refusal-and-rail-icons`, from `origin/main` `5b120ea9c`. Two companion PRs: the Kubernetes plugin (`feature/ui-next`, worktree `worktrees/k8s-refusal-words`) draws the new members, and the AWS plugin (`worktrees/aws-icon-transparent`) ships a mark that survives the rail's selected state.

## What the owner saw (native demo, defects 3 and 6)

- A connection the host refused for a server mismatch said "The connection did not start." (the host's sentences for a credential refusal are longer than the 200 characters a line may have, and the connection store fell back to the class's sentence; #1000 kept the code and only the Credentials page worded it).
- The Kubernetes landing and Home drew the connection's `reason` and `word`, which the host makes; the landing's primary button is chosen from `state`, so a refusal that the host classed as `unauthorized` got "Needs sign-in" and a **Sign in** button.
- The Vault plugin (backend only: `capabilities: [credential]`, no bundle) was read as a load that failed: the rail drew its yellow mark with the red badge and the tip "did not load".
- The AWS mark is a white wordmark on an opaque dark tile. The rail draws the open entry's image as a white silhouette of its opaque pixels on the accent fill (`RailItem.module.css`, `.root[aria-current='true'] img`), so the tile became a white square.

## Root causes

1. `ui-next/plugins/host/connections/words.ts` (`describe`): a credential refusal fell into the class its envelope names (`failed` with the fallback line, or `unreachable` for a missing issuer, which carries `recovery: reconnect`). It is the one place the window turns an envelope into a state and a line, so Home, the picker, Problems, the notice of a failed open and the landing's `reason` all say what it says.
2. `ui-next/plugins/host/inventory.ts` (`describePlugins`): every enabled plugin without `hasPage: false` was handed to the loader, which imports its bundle; a backend with no `ui` capability has none.
3. The silhouette is the host's design (WS2) and works for every transparent mark; the defect is the AWS asset (`assets/icon.svg` of the AWS repo), which sits on an opaque tile. Fixed there; the host documents the rule (`docs/plugin-development.md`, "Plugin icon").

## What changes

- **Words** (`connections/words.ts`): the six codes the host spells for a start it refused on a credential (`CREDENTIAL_TARGET_MISMATCH`, `CREDENTIAL_AUDIENCE_MISMATCH`, `CREDENTIAL_ISSUER_UNAVAILABLE`, `CREDENTIAL_RECORD_DAMAGED`, `CREDENTIAL_STORE_UNREADABLE`, `CREDENTIAL_REMOVAL_LIST_UNUSABLE`) are `failed` ("Connection failed") with one short line of the cause each, whatever else the envelope says; `isCredentialRefusal(code)` is exported. A test holds the codes to `backend/pkg/apperror/resource.go`.
- **Contract, additive** (`contract/v1.ts`, `connectionsHost.ts`, `PluginHost.tsx`, shared files; defaults unchanged): `ConnectionV1.credentialRefused?: true` and `ConnectionsHostV1.openCredentials?: () => void` (opens the Credentials page: a tab, the one that shows it is shown). A page offers the Credentials page instead of Sign in for such a connection.
- **Rail** (`inventory.ts`): a plugin whose manifest lists capabilities without `ui` has no entry (a list that is empty or absent loads as before). The Plugins page reads the host's own phase for it, so it says how it runs.
- **Docs**: `ui-next/plugins/README.md` item 24, `docs/plugin-development.md` ("Plugin icon": transparent background; `capabilities`: no `ui`, no rail entry).

## Shared files

`ui-next/plugins/contract/v1.ts`, `ui-next/plugins/host/connectionsHost.ts`, `ui-next/plugins/host/PluginHost.tsx` (additive, one call), `ui-next/plugins/host/connections/index.ts` (one export), `ui-next/plugins/host/homeTesting.ts` (test helper: `code` in the connection's overrides).

## What ran

- `vitest run ui-next/plugins ui-next/shell/credentials-page ui-next/shell/plugins-page` (VM pool): 180 files, 4,665 tests pass.
- Both `tsc` projects, `eslint` on every touched file, `pnpm lint:ui-policy`, the kit's `verify`: exit 0.
- Negative control: with `describe` ignoring the code and `describePlugins` as on `main`, 11 tests fail (the six codes, the order of classes, the store's list, the plugin without `ui`); restored, they pass.
- WebKit 1440x900, scratch fixtures (not committed; see Dev tools): Home over the production connection store with the host's envelopes, and the real shell's rail over the mock registration with the AWS mark before and after.

## Screenshots (`CRR1-assets/`, WebKit 1440x900)

- `home-refusals-webkit-1440x900.png`: Home rows of the production store for target mismatch, audience mismatch, issuer not running (each "Connection failed" with its cause), a connected one, and a real 401 (still "Needs sign-in").
- `rail-aws-old-selected-webkit-1440x900.png`: the AWS mark of `main`, selected: the blank white square.
- `rail-aws-new-selected-webkit-1440x900.png`, `rail-aws-new-unselected-webkit-1440x900.png`: the transparent mark, selected (white wordmark on the accent) and not (orange).

## Not verified

- Not run against the live demo or a real host: the connection words are shown through the production store over a fake API that answers with the host's envelopes; the rail shots use stand-in marks for the other two plugins. The Vault entry's absence is held by a unit test, not a screenshot.
- Home has no action that opens the Credentials page: its rows are one button each and its menu is made in `homePage.tsx`, which the empty window (`NoTabs.tsx`) also draws without a tab store. The row says the cause; the action is on the landing of the plugin and the rail's key.

## Backend catalog

Was BLOCKER, fixed in the next PR of the stack (`CREDENTIAL_UNUSABLE`): a start that fails because a credential cannot be served (a recipe the issuer refused for good, an input gone or rejected, an issuer that needs a sign-in or access of its own, a locked keychain at use) reached the window as `UNAUTHORIZED` with the class's sentence, which it cannot tell from a real 401. The host now notes the failed use of the lease (`backend/pkg/plugin/credential_unusable.go`) and the controller tells the start the plugin failed as `UNAUTHORIZED` or `FORBIDDEN` as `CREDENTIAL_UNUSABLE` (`resource/controller.go`, `refusedUnusable`), mirrored in the runtime's `parseAppError` and the C02 corpus. A bound connection whose credential is gone, is of a type its slot no longer takes, or is a recipe its issuer no longer declares is refused before the plugin runs: that is `CREDENTIAL_UNUSABLE` too (`ErrCredentialUnusable`, `LoadCredentialBindings`); only a plugin that lost its bind or a connection bound to nothing stays `UNAUTHORIZED`.

## Dev tools

Scratch, deleted: `scratch-refusal.html/.tsx` (Home over the production store), `/tmp/crr-build-scratch.mjs`, `/tmp/crr-home-shot.mjs`, `/tmp/crr-rail-shot.mjs` (the real shell's rail with images served from the fixture's build).
