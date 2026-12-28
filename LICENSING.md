# Licensing

The repository root `LICENSE` is the GNU Affero General Public License, version 3 (AGPL-3.0-only). It covers everything in this repository that a directory's own `LICENSE` does not.

Decision A9 (`docs/ui-next/decisions.md`): everything a plugin links against is Apache-2.0, and the IDE stays AGPL-3.0-only. This table records what each package says.

| Package                                                         | `license` field | Own `LICENSE`                                                       | Matches A9 |
| --------------------------------------------------------------- | --------------- | ------------------------------------------------------------------- | ---------- |
| `@omniviewdev/kit` (`packages/kit`)                             | Apache-2.0      | yes, with a `NOTICE` for the third-party icons and fonts it carries | yes        |
| `@omniviewdev/runtime` (`packages/omniviewdev-runtime`)         | Apache-2.0      | yes                                                                 | yes        |
| `@omniviewdev/vite-plugin` (`packages/omniviewdev-vite-plugin`) | Apache-2.0      | yes                                                                 | yes        |

The runtime and the Vite plugin moved from AGPL-3.0-only to Apache-2.0 on 2026-12-14 (decision of the owner; tracker row N16). Each package's `LICENSE` is in its tarball.

## npm publication

`.github/workflows/npm-publish.yml` publishes `@omniviewdev/kit` beside the runtime, the Vite plugin and the providers package, under the same dist-tag and version, only when the repository variable `NPM_PUBLISH_KIT` is `true`. The table above has no "no" in the A9 column, so the variable may be set. Remove the gate from the workflow in the same change.

Before the first publish, configure the kit's trusted publisher on npmjs.com (package settings, Trusted publishing), once for each calling workflow: `release.yaml`, `nightly.yaml` and `feature-channel.yaml`. Tick **Allowed actions: `npm publish`**. The workflow runs `npm publish "$TARBALL"`, and a configuration created after 2026-09-03 allows only `npm stage publish` by default, which would fail the publish (<https://docs.npmjs.com/trusted-publishers>). The first publish must succeed within 2 days of creating a configuration, or it expires.
