# Desktop update publishing

The release workflows publish signed feeds and payloads to the self-hosted update service. Nightly and promoted feature releases activate automatically after validation; stable releases require approval in the update portal. Stable and nightly Homebrew casks use GitHub Releases. Feature casks use the signed desktop feed directly and do not require a GitHub Release.
Release builds require `UPDATER_PUBLIC_KEYS` to be a non-empty JSON array of lowercase 64-hex Ed25519 public keys. Invalid trust configuration fails the build.

The signed manifest records the IDE revision, compatibility baseline and dependency inputs. Stable and Nightly record the SDK pin from `go.mod` and, as the UI, the version of `@omniviewdev/kit` in `packages/kit/package.json`. Feature builds can replace the SDK pin with a reviewed branch and commit through the Update Portal. The window comes from the IDE workspace and takes no override. The manifest does not list dynamically installed Marketplace plugins.

The manifest also lists `changes`: the commit SHA and subject line of the first-parent chain from the release revision, newest first, limited to what the newest 100 reachable commits from the public GitHub API cover. The publisher sends `GITHUB_TOKEN` when it is set, which avoids the unauthenticated rate limit on a shared runner address. If the commits cannot be read, the publisher warns and publishes an empty list for a nightly or feature release. A stable release stops there, before anything is created in the update service, which would not activate a release without notes or changes; run the job again.

The feature workflow checks selected branch heads once at the start. If a branch has already moved, review its new commit and dispatch again. Later pushes do not change the running build. All platforms and the signed manifest use the same reviewed commits without changing the repository's dependency files.

The desktop has three update modes in Settings → Updates (`general.update_mode`). Check only, the default, checks at startup and every six hours and reports an available update; nothing is downloaded until the user asks. Automatic checks on the same schedule and downloads the update in the background. A downloaded file waits in `updates/` in the profile folder, which only the updater writes to, and is deleted once the running version has reached it or a check finds another release. Nothing appears beside the app until a restart, when a hidden `wails-update-*` folder holds the unpacked update for a few seconds. Manual checks only when the user asks, also from the native "Check for Updates…" menu item. A change to Automatic or Check only starts a check at once; a change to Manual does not. A downloaded update applies only at an explicit restart; if a newer release appears first, it is offered instead. If terminals, log streams, port forwards, or running tasks exist, the restart asks for confirmation and lists them. Server builds, macOS apps that run translocated or from a disk image, and executables in a folder that the user cannot write to cannot replace themselves. The app still checks for updates there, and the Updates page shows why it cannot install them. `internal/updater.feedBaseURL` sets the feed origin. Override it with `-ldflags -X` only for local lifecycle tests.

Run with Node.js and these environment variables:

- `UPDATER_SIGNING_KEYS`: JSON array of lowercase 64-hex Ed25519 seeds. Every configured key signs the same manifest bytes; the service requires its configured public-key set to match exactly.
- `UPDATE_SERVICE_URL`: update service API base URL, reachable from the runner.
- `UPDATE_SERVICE_PUBLISH_TOKEN`: bearer token for the publishing API.

```sh
node build/updater/publish-to-update-service.mjs \
  --channel stable --version 1.4.0 --dir dist \
  --git-sha "$GITHUB_SHA" \
  --run-url "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID"
```

Use `nightly` and a version of the form `0.0.0-nightly.YYYYMMDD.run_number.run_attempt` for nightly releases. The directory must contain exactly the five expected filenames for the version: `Omniview_<version>_darwin_universal.zip`, `Omniview_<version>_darwin_universal.dmg`, `Omniview_<version>_linux_amd64`, `Omniview_<version>_windows_amd64.exe`, and `Omniview_<version>_windows_amd64_setup.exe`. Other files in the directory are ignored. The three apps of `feature-look` must have the window's new frame (`new-frame.mjs`). The desktop updater installs only the `update` artifacts; the macOS `.dmg` and the Windows setup are there for download.

For a promoted feature branch, use channel `feature-<slug>` and version `X.Y.Z-feature-<slug>.<run>.<attempt>`. The slug has 2–32 lowercase letters, digits, or hyphens. It starts with a letter and ends with a letter or digit. Each channel has its own data directory. A user can copy data from the current channel when the target directory does not exist.

On macOS, install the separate app with `brew install --cask omniviewdev/tap/omniview-feature-<slug>`, replacing `<slug>` with the promoted branch's slug. For example:

```sh
brew install --cask omniviewdev/tap/omniview-feature-ui-next
open -n '/Applications/Omniview (feature-ui-next).app'
```

Use `open -n` with the full path when another channel is running: the signed bundles share a macOS identifier. To upgrade, run `brew update` and `brew upgrade --cask omniviewdev/tap/omniview-feature-ui-next`. The casks deliberately do not declare `auto_updates true`, so `brew upgrade` keeps working for installed builds that show no update prompt, including nightly and feature builds whose versions Homebrew could not compare with the installed app. When both update, the app updates in place, a later `brew upgrade` reinstalls the cask's version, and the app updates again if that version is older. The feature cask never links `omniview-dev` into your PATH. Uninstalling with `--zap` removes only that channel's data directory.

After publishing the desktop update, **Feature Channel Build** starts **Publish feature Homebrew casks** on the default branch and waits for it. Follow the Homebrew link in the build summary. A stale public index fails the handoff after bounded retries rather than treating the previous cask as current. A Homebrew failure does not roll back the desktop feed. To retry without rebuilding, run the cask workflow on the default branch with the channel and version, or leave both blank to reconcile all active channels. Build completion and the hourly schedule also trigger reconciliation.

The publisher requires the same `UPDATER_PUBLIC_KEYS` variable as the host and `HOMEBREW_TAP_TOKEN` with Contents write access to `omniviewdev/homebrew-tap`. It verifies the signed release and the universal DMG before advancing a cask. A changed checksum for an existing version, an older release or manual cask edits require review. Archiving a channel stops updates; it does not uninstall the app or delete the cask.

On a feature host channel, plugins follow the same channel when a compatible release exists. A user's explicit plugin channel selection takes precedence. Stable plugin releases remain available when no matching feature release exists.

The publisher streams each file to compute its SHA-256, signs a manifest binding the filenames, sizes, digests, and public URLs, and creates the release. It uploads each artifact as presigned 16 MiB parts, asks the service to assemble the object, uploads the envelope, finalizes the release, and polls validation for up to 30 minutes, asking again where a status request fails. Desktop clients download payloads using bounded 16 MiB HTTP ranges; the CDN must support byte ranges. Create and finalize requests time out after 30 seconds; assembly and each upload attempt time out after 15 minutes. Uploads retry network and server errors three times, with 5, 15, and 45 second delays. A rejected release, create conflict, failed upload, or validation timeout fails the command. A successful `ready` stable release still needs portal approval.

The immutable envelope is stored at `releases/<channel>/<version>/manifest.json`, and activation copies its exact bytes to `channels/<channel>.json`. Payload URLs use `https://updates.omniview.dev/releases/<channel>/<version>/<filename>`. Keep signing seeds and the publish token secret. Rotate keys in the service and desktop trust configuration together with CI signing keys.

The feature, nightly and stable workflows also tell the update service where a build stands: `node build/updater/report-build.mjs <state> [failedJob]`, with the state `building`, `failed`, `cancelled` or `finished`. The service marks the upload itself when the publisher creates the release. The script reads `UPDATE_SERVICE_URL`, `CHANNEL` and `VERSION`, and the run from GitHub's own variables. A report never fails a build: the script always exits 0, and prints a notice or a warning when the report was not taken. It ends after about 90 seconds at the latest.

A report proves which run sends it. Its job has the permission `id-token: write`, and the script trades GitHub's identity token for a run token of the update service. That works once an administrator trusts each of the three workflows on the **Trust** page of the update portal, with **Build reports only** and self-hosted runners allowed: `feature-channel.yaml` with ref `refs/heads/feature/*` and channel feature, `nightly.yaml` with `refs/heads/main` and nightly, `release.yaml` with `refs/tags/v*` and stable. While the service refuses the run, the script uses `UPDATE_SERVICE_PUBLISH_TOKEN` if it is set, and says so in a notice.

## Release notes

`node build/updater/publish-notes.mjs` sends the notes of the newest twelve stable releases, compiled from `.changes/`, as one document in an envelope signed with the same keys, and the pictures that it names. The app reads `notes/stable.json` when it opens Software update, and `media/<sha256>.webp` when a picture is first shown; it takes a picture only if its bytes have that hash, and keeps at most 20 MB of them. Without notes the app lists the commits of the manifest. The release workflow runs the command after the update is published and does not fail with it. `--replace` reads nothing: it is for the day when all signing keys were changed at once, and is run on `main` or on the tag of the newest release. It reads what is published first and keeps the releases that this tree does not have, such as a newer minor when a patch goes out; of a release that both have, the higher `revision` counts. To correct a note, edit its change file, raise `revision` in the `release.json` beside it, and run the workflow "Release notes" on that branch: no new release is needed. `--check` says what would be sent and needs no keys.

Run focused tests with `node --test build/updater/*.test.mjs`.
