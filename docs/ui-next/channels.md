# Release channels

How the `feature-ui-next` channel is built from `main`, how it is installed, how plugins follow it, and what is guaranteed. Written 2026-11-16 against `origin/main` 4006e74b. Read it before you touch a channel build, the update index, the mirror workflow or a plugin's `ui-next` stream.

**Evidence key.** `[path:line]` = verified by reading that code. `[ran: …]` = verified by running it. **UNVERIFIED** = not verified; treat it as a hypothesis. Paths are in this repo unless prefixed: `PPA` = `omniviewdev/publish-plugin-action` (`resolve-channel`: `feature-channel.yaml` uses the tag v1.2.0 = `fd62609c`; the Kubernetes, Proxmox and Flux repos pin v1.3.0 = `46937e6b`; `resolve.sh` is identical in the two tags [ran: diff]); `US` = private `omniviewdev/update-service` `462155ea`; `MKT` = private `omniviewdev/marketplace` `4a8c0367`; `K8S` = `omniviewdev/omniview-plugin-kubernetes` `524d1232`; `REG` = Go module `github.com/omniviewdev/registry@v0.3.1`; `WAILS` = `github.com/wailsapp/wails/v3@v3.1.0`. The other repos were read with `gh api`, read-only.

## 1. What a channel is

- **Name.** `stable`, `nightly` or `feature-<slug>`; the slug is `[a-z][a-z0-9-]{0,30}[a-z0-9]`, so `feature-ui-next` is valid [internal/releasechannel/channel.go:16,21–22]. A development workspace requires the channel `local` [internal/instance/profile.go:102–105], and `local` never updates [internal/updater/provider.go:94].
- **Identity is stamped at link time** with `-X …/internal/instance.buildChannel=<channel>` [.github/workflows/desktop-build.yml:122; internal/instance/profile.go:19–21]. An unstamped binary can be told with `OMNIVIEW_CHANNEL`; a value that disagrees with a stamped channel is fatal [internal/instance/profile.go:53–58]. [ran: an unstamped `task build:server` binary with `OMNIVIEW_CHANNEL=feature-ui-next` reported instance `feature-ui-next`, display name `Omniview (feature-ui-next)`.]
- **State root.** `~/.omniview` for stable, `~/.omniview-<channel>` otherwise: `~/.omniview-feature-ui-next` [internal/releasechannel/channel.go:43–48]. A feature root may not overlap the stable, nightly or `.omniview-dev/profiles` roots [internal/instance/profile.go:137–171,206–231].
- **Two channels can run at once**: the single-instance id is `com.omniview.<channel>` [main.go:319–322]. **UNVERIFIED** natively: no channel app has been launched beside stable.
- **Version.** `X.Y.Z-feature-<slug>.<N>.<M>` [internal/releasechannel/channel.go:34–39; US api/internal/channels.go:16–18]. The update client treats a higher semver as newer [internal/updater/provider.go:243].
- **Feature builds** pass `development: 'true'` and inject the registry key [.github/workflows/feature-channel.yaml:46–47]. `development: true` makes `CompatibilityVersion()` the source baseline `0.37.0`, not the build's version [internal/version/version.go:10,31–40]; this matters for plugins (§4).
- **Frontend.** Every channel builds the UI in `ui-next/`. A feature build takes no Base UI override [.github/workflows/feature-channel.yaml; .github/workflows/desktop-build.yml].

## 2. From a branch to a channel build

```
push to main ─► mirror-ui-next.yaml ─► feature/ui-next == main ─► dispatch feature-channel.yaml on feature/ui-next
   resolve-channel ─► desktop-build (macOS, Linux, Windows) ─► publish-updates (signed, update service)
                                                            └► publish-npm   (dist-tag feature-ui-next)
```

1. **Branch rule.** `resolve-channel` enables only a branch named `feature/<slug>`; any other branch resolves `enabled=false` and exits 0 [PPA resolve.sh:3–11]. A channel cannot be built from `main` itself; hence the mirror branch (§6).
2. **Registration.** `feature-<slug>` must be in `https://updates.omniview.dev/channels/index.json` with the same branch and `status: active` [.github/workflows/feature-channel.yaml:35; PPA resolve.sh:17–26]. If not: a notice, `enabled=false`, and `build`, `publish-updates` and `publish-npm` are skipped [.github/workflows/feature-channel.yaml:39,53,92]. [ran: run 43509362410, an unregistered branch: `resolve` succeeded, the rest skipped.]
3. **Version.** Latest `vX.Y.Z` tag reachable from HEAD, patch plus one: `X.Y.(Z+1)-feature-<slug>.<run>.<attempt>` [PPA resolve.sh:28–36; .github/workflows/feature-channel.yaml:27–30 fetches tags]. `<run>` counts runs of the workflow, not of the branch [ran: `gh run list --workflow feature-channel.yaml`: runs #4–#6 were on another branch, the smoke build is #7]. The latest tag reachable from `main` is `v0.36.0` [ran: `git tag --merged origin/main`], so the first build is `0.36.1-feature-ui-next.<run>.<attempt>`.
4. **Build.** `desktop-build.yml`: signed and notarized macOS universal `.dmg` and update `.zip`, Linux amd64, Windows amd64 [.github/workflows/desktop-build.yml:46–243,244,344]. [ran: the smoke channel's run 43534268778 took 25 min end to end; the macOS job alone 13 min 39 s.]
5. **Publish the update.** `publish-update.yml` starts the private repository `omniviewdev/release-publisher` with the number of the run and waits for it. The publisher checks the run, then signs and publishes; its code, the signing keys and the self-hosted runner are there. For `feature/ui-next` it takes only commits, and SDK overrides, that are on `main`. The service requires a registered, active channel, the version pattern, the four update and macOS artifacts and accepts the Windows setup as a fifth [US api/internal/service.go:41–78], activates a feature release automatically after validation [US api/internal/service.go:171], and refuses one that is not strictly greater than the active version [US api/internal/service.go:203]. Do not re-run an old workflow run after a newer build is active.
6. **Publish npm.** `npm-publish.yml` publishes `@omniviewdev/{providers,runtime,vite-plugin}` with `--tag feature-ui-next`, and `@omniviewdev/kit` too once the repository variable `NPM_PUBLISH_KIT` is `true` (`LICENSING.md`). A plugin then depends on the kit by version or by `@omniviewdev/kit@feature-ui-next` instead of a vendored tarball (`packages/kit/README.md`). It refuses unless the ref is `refs/heads/feature/<slug>` and the version contains `-<dist-tag>.` [.github/workflows/npm-publish.yml:59–66,141–165]. [ran: `npm view @omniviewdev/runtime dist-tags` lists `feature-channel-smoke: 0.36.1-feature-channel-smoke.7.1`.] npm trusted publishing must name the calling workflow, `feature-channel.yaml` [CLAUDE.md, "Releases"]; **UNVERIFIED** whether npm accepts a trusted-publisher setting for `@omniviewdev/kit` before its first version exists. The first channel run failed here with `E404` (run 43514046651) and a later one passed (run 43534268778): **UNVERIFIED** what was changed on npm.
7. **Concurrency.** `feature-${{ github.ref }}` with `cancel-in-progress: true` [.github/workflows/feature-channel.yaml:15–17]: a new run on the branch cancels the one in flight. With a 25-minute build, pushes to `main` more often than that keep cancelling builds before they publish. **Inference, not observed**; the channel has never been built at this rate. Dials, neither applied: `cancel-in-progress: false` in `feature-channel.yaml` (one running, one pending, the pending one replaced by the newest), or a scheduled mirror.
8. **What the world sees.** The index lists `{channel, branch, status, desktopVersion}` [US api/internal/channels.go:22–57; internal/updater/provider.go:27–32]; the signed feed is `/channels/<channel>.json`, payloads are `/releases/<channel>/<version>/<file>` [internal/updater/provider.go:190,280; build/updater/README.md]. [ran: HTTP 200 for the smoke channel's feed, `manifest.json`, `.dmg` and `.zip`; 404 for `/channels/feature-ui-next.json`.]

## 3. State and data

- **Profile copy.** Switching with "copy my data" writes `switch-seed.json` into a root that does not exist yet [update_service.go:274–326,347]. The new host applies it at start [main.go:280], only while the source app is closed [internal/instance/switchseed.go:119–125], and copies an allow-list of what a profile needs, not the whole root (SEC3, `status/SEC3.md`; `seedFiles`, `seedNestedFiles` and `seedPluginEntries` in `internal/instance/switchallow.go`): `settings.db`, rebuilt by the settings store so the pages of an erased credential do not travel; `plugin_state.json` and `plugin_origins.json`; `activity-history.json`, `activity-runs.json` and `activities.json`; `metrics/configuration.json`; `builtin/grafana/datasources.json`; and, for each plugin, `plugin.yaml`, `bin`, `assets`, `data` and `store`. It leaves behind the corrupt copies and scrub leftovers of the settings database, the `settings.gob.bak*` backups, logs, diagnostics, the window session (`windows.json`), process records, recovery journals, half-finished installs and any name it does not list. Two exceptions to read with that list. A `settings.db` that cannot be opened as a bbolt database is not carried (its staged copy is overwritten and removed and the manifest omits it), so the switch completes and the new profile starts with default settings, without the copied settings or credentials [internal/instance/switchallow.go:278–280,334–351]. A plugin directory that is itself a link (a plugin installed by link) is copied as a link, so what it points at is not filtered by the list [internal/instance/switchallow.go:253–255]. Credentials still cross: every plugin's credential-class settings, the MCP token, connection-credential files travel with the copy, and whether they should is an owner decision (B-76, `status/SEC3.md` section 4).
- **No rollback.** A host refuses a feed older than the last one it saw on that channel [internal/updater/checkpoint.go:45].
- **Retention.** The service prunes non-stable payloads after 30 days and keeps the latest superseded release [US docs/DEPLOY.md, "Operations"; US .ci/chart/values.yaml, `NIGHTLY_RETENTION_DAYS`]. The owner's rule: the state root lives as long as needed (`decisions.md`).
- **Deleting a channel's data:** the window has no control for it. Remove the channel's state root (`~/.omniview-<channel>`) by hand, with its app closed.
- **WebKit storage isolation** per channel: the owner says it is not a concern now. Not examined here.

## 4. How plugins follow the host channel

### First install

A feature host does **not** install missing plugins. Open **Plugins** from the command palette, select **Registry**, then choose the plugin. Review the version, channel, publisher and capabilities before confirming **Install**. The host's channel is already selected; you do not need to enable other feature channels in Developer settings.

A promoted stream can be empty. For the new interface, look for a version containing `-feature-ui-next.`. Stable releases are not evidence that the stream has published. If the build arrives while the app is open, use **Refresh the registry**. Check **Versions** if the recommendation does not show a matching build. A recommended stable fallback follows the host; choosing a different channel explicitly pins it instead.

### Installed plugins

- After plugin initialization, feature hosts with update mode Automatic (`general.update_mode`) check and update installed, enabled, unpinned plugins in the background on each launch. In the other modes nothing is downloaded, and newer releases are only listed as available. They skip built-ins, development links and local archives. Stable, nightly and local hosts do not run this check. A legacy `plugin-channel-sync.json` does not prevent a check; leave it alone.
- The check uses the plugin's own registry. An active channel and a newer, compatible release on that exact channel are required. A stable fallback, equal or older version, or an unrecognized installed version leaves the plugin alone. The host keeps the user's channel choice and verifies the signed archive and the selected package checksum before replacement.
- Discovery runs once per launch, sequentially, with a shared 30-second budget. A download already started uses the normal installation limits. An offline registry, a busy installation or a release published after the check can be picked up at the next launch. There is no background polling. Use **Plugins** to check manually without restarting.
- A feature host currently checks compatibility against `0.37.0`, not the version in its title [internal/version/version.go]. Publish with compatible IDE bounds.

### What a plugin repo must publish for the host channel `feature-ui-next`

1. A branch `feature/ui-next` (the host channel's slug) in the plugin's GitHub repository. The marketplace checks it with an unauthenticated GitHub call, so by the code the repository must be public [MKT api/internal/services/plugin_channel.go:55–68,95–110]. The Kubernetes, Flux and Proxmox repositories are public; the AWS and Containers repositories are private [gh api]: **UNVERIFIED** that promotion fails for them.
2. A channel promoted for that plugin on the marketplace by a publisher owner or admin: `POST /v1/publishers/:slug/plugins/:pluginId/channels` with the branch [MKT api/internal/routes/plugin_channel.go:28–32].
3. A workflow that on `feature/**` or dispatch resolves the channel (`resolve-channel`, `kind: plugin`, `channels-url: <api>/v1/plugins/<id>/channels`) and publishes with `channel` and `version` set to `X.Y.(Z+1)-feature-ui-next.<run>.<attempt>` [K8S .github/workflows/feature-channel.yaml:28–32,128–139]. The action rejects a channel and version that do not match [PPA@v1.3.0 src/index.ts:14–17]; the marketplace checks again and needs an active channel [MKT api/internal/services/submission.go:187–199]. Channel submissions are approved automatically once validation passes [MKT api/internal/services/submission.go:683].
4. `min-ide-version` at or below the baseline (above).
5. `archive-smoke` must pass: `publish` needs it [K8S .github/workflows/feature-channel.yaml:83–91]. The reusable workflow checks out the host at `host-ref: main`. The harness reads which UI the package was built for from its `contract.json` and tries it in that shell; from `feature/ui-next` an old-UI package fails. See [Production plugin archive acceptance](../../bench/app/README.md#production-plugin-archive-acceptance) to reproduce it locally.

For Kubernetes, check both [active streams](https://mkt.omniview.dev/v1/plugins/kubernetes/channels) and the [compatible release](https://mkt.omniview.dev/v1/plugins/kubernetes/latest-version?channel=feature-ui-next&ide_version=0.37.0). A response with an empty `channel` is a stable fallback, not a `feature-ui-next` release.

## 5. Install and switch

**Homebrew on macOS.** Run `brew install --cask omniviewdev/tap/omniview-feature-ui-next` and open `/Applications/Omniview (feature-ui-next).app` by path. The cask renames the app during installation, leaves `Omniview.app` and the global `omniview-dev` command alone, and limits `--zap` to `~/.omniview-feature-ui-next`. See [desktop update publishing](../../build/updater/README.md) for upgrades and retries.

- **Switching from a running app:** the window has no control for it. Install the channel by one of the two ways above and start that app.
- **A second copy beside stable.** Download the `.dmg` from `https://updates.omniview.dev/releases/<channel>/<version>/Omniview_<version>_darwin_universal.dmg`; `<version>` is `desktopVersion` in the index [build/updater/README.md; ran: the URL pattern returned 200 for the smoke channel]. Every channel's bundle is `Omniview.app` with the bundle id `dev.omniview.app` [build/darwin/Info.plist:26–29; .github/workflows/desktop-build.yml:191–213], so do not drag it over stable in `/Applications`: keep it in another folder and start it by its path. **UNVERIFIED**: two copies with one bundle id under LaunchServices (`open -n` or `…/Contents/MacOS/Omniview`).
- **Developer loop, no channel needed:** `task build:server` and `OMNIVIEW_CHANNEL=feature-ui-next` (commands in `AGENTS.md`) [ran].
- **Going back.** The `ui-next` build updates itself within its channel but has no control to change channel. Start the other install, or reinstall stable.
- **Updates.** A host with the updater configured checks `/channels/<channel>.json` at start and every 6 hours, and offers a strictly newer version. It downloads when the person asks, or by itself in the Automatic mode, keeps the download in the state root, and applies it on restart [update_service.go; internal/updater/provider.go]. The new UI says so with a notice and a status bar item, and shows what is new, the restart and plugin updates in the Software update dialog. "Check for Updates…" in the app menu, "Check for updates" in the palette and Settings → General → Updates open it. An app that cannot replace itself still checks, and says how to update.

## 6. The mirror, and what the owner does

`.github/workflows/mirror-ui-next.yaml` keeps `feature/ui-next` equal to `main`. On every push to `main` it reads the current tip of `main`, creates the branch if it is missing, or fast-forwards it, and then dispatches `feature-channel.yaml` on it. It uses the REST API with the workflow token (`contents: write`, `actions: write`, nothing else) and no third-party action.

- **Why dispatch.** A ref moved with the workflow token does not trigger other workflows, except `workflow_dispatch`, so `feature-channel.yaml`'s `push: feature/**` never fires for it. Dispatching on the branch gives the run the ref both `resolve-channel` and `npm-publish.yml` require [PPA resolve.sh:3; .github/workflows/npm-publish.yml:59–66]. `workflow_call` would keep the caller's ref (`main`) and fail both. The update service already starts channel builds the same way: `POST …/actions/workflows/<file>/dispatches` with `{"ref": branch}` [US api/internal/github.go:124–131].
- **Fails loudly.** If the branch is not an ancestor of `main` (someone committed to it), GitHub refuses the update, nothing changes, the job fails with an error annotation, and the build is not started. Reset by hand with the command in the annotation: `git push --force-with-lease=feature/ui-next:<old sha> origin origin/main:refs/heads/feature/ui-next`. Nobody commits to `feature/ui-next`.
- **Runs.** A manual run, or a re-run, always dispatches the build (to repair a failed dispatch); a push dispatches only if the branch moved.
- **Tested** on a throwaway private scratch repository, with this workflow file and a stub `feature-channel.yaml` [ran]: create when missing; fast-forward across a commit that changed `.github/workflows/`; the dispatched run had `event=workflow_dispatch`, `ref=refs/heads/feature/ui-next`, and no `push` run was triggered; a commit on the mirror made the next run fail with `Update is not a fast forward (HTTP 422)`; the printed reset command worked; a manual run dispatched. The shell logic was also run against a stub `gh` for each branch. **Not proven** on omniview: the organization's token policy (the repository default is `write` [ran: `gh api repos/omniviewdev/omniview/actions/permissions/workflow`]) and the first real dispatch. `main`'s ruleset covers only the default branch, so `feature/ui-next` has no rules [ran: `gh api repos/omniviewdev/omniview/rules/branches/feature%2Fui-next` gave `[]`].
- **First run.** The merge of the PR that adds the workflow is a push to `main`, so the mirror runs then, creates the branch and dispatches a build that resolves "not a promoted release channel" and builds nothing.

### What the owner does (the agent does not register the channel)

1. After the merge, check `gh api repos/omniviewdev/omniview/branches/feature/ui-next --jq .commit.sha` equals the tip of `main`.
2. Sign in to the update portal as an organization admin (`https://update-portal.adoah.dev`, through the Tailscale bastion or the internal ingress) [US docs/DEPLOY.md; US api/internal/auth.go:89]. On the Channels page promote `feature/ui-next`. This creates `feature-ui-next` as `active`, republishes the index and dispatches the configured workflow in each configured repository that has the branch [US api/internal/server_channels.go:58–77,111–129]. Configured by default: `omniviewdev/omniview:feature-channel.yaml`, `omniviewdev/ui:release.yml`, `omniviewdev/plugin-sdk` (no workflow) [US api/internal/config/config.go:44]; the deployed value is **UNVERIFIED**. The portal needs the `read:org` and `repo` scopes, and the organization may need to grant its OAuth app access [US docs/DEPLOY.md, "Feature channels"].
3. That dispatch starts the first build (about 25 min). When it publishes, the index entry gets a `desktopVersion`, which names the download.
4. From then on every push to `main` builds a new channel version. To build on demand use the portal's build action [US api/internal/server_channels.go:137–141] or `gh workflow run feature-channel.yaml --ref feature/ui-next`.
5. To stop: archive the channel in the portal. Builds stop (`resolve-channel` needs `active`) [US api/internal/server_channels.go:142–151]. An archived channel's feed and payloads kept answering 200 [ran: the smoke channel]. To abandon, also delete the mirror workflow and the branch.
6. For each plugin that should have a stream: promote its branch on the marketplace (§4).

## 7. Checklist: to ship something on the channel

Host build:

- [ ] Before promotion, allow the exact trusted feature branch in the deployment policies of `desktop-history` and `telemetry-build-credential`. Remove its access when archiving it. Use the current shared desktop workflow on that branch; older branches do not inherit workflow changes from `main`. See [official desktop releases](../development-native-toolchain.md#official-desktop-releases).

- [ ] The mirror run is green and `feature/ui-next` equals `main`: `gh run list --workflow mirror-ui-next.yaml --limit 3`.
- [ ] The channel is `active` in the index: `curl -s https://updates.omniview.dev/channels/index.json | jq '.channels[] | select(.channel=="feature-ui-next")'`.
- [ ] A `feature-channel.yaml` run on `feature/ui-next` ran `build` and both publish jobs (not skipped) and is green.
- [ ] The index shows `desktopVersion` `X.Y.(Z+1)-feature-ui-next.N.M`, `/channels/feature-ui-next.json` answers 200, and `npm view @omniviewdev/runtime dist-tags` lists `feature-ui-next`.
- [ ] Install it (§5) and check the identity: window title `Omniview (feature-ui-next)`, data in `~/.omniview-feature-ui-next`.

Plugin stream (per plugin):

- [ ] `feature/ui-next` exists in the plugin repository, and the repository is public.
- [ ] The marketplace lists it as active: `curl -s https://mkt.omniview.dev/v1/plugins/<id>/channels`.
- [ ] The plugin's channel workflow published `X.Y.(Z+1)-feature-ui-next.N.M` with `min-ide-version` at or below `0.37.0`, and `archive-smoke` passed.
- [ ] The version is `compatible` for a feature host: `curl -s 'https://mkt.omniview.dev/v1/plugins/<id>/versions?channel=feature-ui-next&ide_version=0.37.0&include_incompatible=true'`.
- [ ] Confirm a matching release in **Plugins → Registry** on a fresh feature host. On a profile with an older, enabled, unpinned registry installation, restart and check **Installed** for the newer build. If it does not arrive, check `<state root>/logs/omniview.log` for `failed to sync plugin release channel`.

## 8. Not verified

- The mirror workflow on omniview itself (§6).
- Any native launch of a channel build, side by side with stable; a Windows or Linux channel build; a `ui-next` channel build of any kind (the registered channel does not exist yet; the only build ever published is the archived `feature-channel-smoke`).
- Automatic installation of a published Kubernetes `feature-ui-next` update from the public registry.
- The update service's deployed configuration, the npm trusted-publisher setting, the cancellation behaviour of the sync context, per-channel WebKit storage, and the line numbers here after `origin/main` moves.
