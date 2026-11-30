# Licensing

The repository root `LICENSE` is the GNU Affero General Public License, version 3 (AGPL-3.0-only). It covers everything in this repository that a directory's own `LICENSE` does not.

Decision A9 (`docs/ui-next/decisions.md`): everything a plugin links against is Apache-2.0, and the IDE stays AGPL-3.0-only. This table records what each package says today.

| Package | `license` field | Own `LICENSE` | Matches A9 |
|---|---|---|---|
| `@omniviewdev/kit` (`packages/kit`) | Apache-2.0 | yes, with a `NOTICE` for the third-party icons and fonts it carries | yes |
| `@omniviewdev/runtime` (`packages/omniviewdev-runtime`) | AGPL-3.0-only | no | **no**: A9 says Apache-2.0 |
| `@omniviewdev/vite-plugin` (`packages/omniviewdev-vite-plugin`) | AGPL-3.0-only | no | **no**: A9 says Apache-2.0 |
| `@omniviewdev/providers` (`packages/omniviewdev-providers`) | AGPL-3.0-only | no | not named by A9 |

Relicensing the runtime and the Vite plugin needs the owner and the other contributors, so it is not done here (tracker row N16).

## npm publication of the kit

`.github/workflows/npm-publish.yml` publishes `@omniviewdev/kit` beside the runtime and the Vite plugin, under the same dist-tag and version, only when the repository variable `NPM_PUBLISH_KIT` is `true`. Set it once the table above has no "no" in the A9 column. Remove the gate from the workflow in the same change.

Before the first publish, configure the kit's trusted publisher on npmjs.com (package settings, Trusted publishing), once for each calling workflow: `release.yaml`, `nightly.yaml` and `feature-channel.yaml`. Tick **Allowed actions: `npm publish`**. The workflow runs `npm publish "$TARBALL"`, and a configuration created after 2026-09-03 allows only `npm stage publish` by default, which would fail the publish (<https://docs.npmjs.com/trusted-publishers>). The first publish must succeed within 2 days of creating a configuration, or it expires.
