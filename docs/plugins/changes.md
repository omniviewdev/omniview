# Telling what a release of a plugin brings

A plugin writes its release notes from the same change files as Omniview: one small file per change in `.changes/next/`, by whoever makes the change. The commands come with `@omniviewdev/vite-plugin`. They need Node and Git, and a repository on GitHub whose releases are tagged `v1.2.3`. One repository is one plugin, with `.changes` in its root.

## Start

Install the interface's packages, then run this in the root of the repository:

```sh
node ui/node_modules/@omniviewdev/vite-plugin/changes/cli.mjs init
```

It writes three things:

- `.changes/config.json`: write the plugin's name. The rest is filled in: its repository, how the commands are run, and where its notes are.
- `.changes/areas.json`: the parts of the plugin that people know, each with a label, an icon of the kit and the paths it is made from. The one with the longest path that fits is suggested.
- `.changes/<version>/`: the newest release you have a tag for, whose notes were written by hand. The next release begins after it.

Run the commands by that path and not with `npx omniview-changes`: where a package manager does not find a command, it can fetch a stranger's package of that name.

## Commands

They stand for `node ui/node_modules/@omniviewdev/vite-plugin/changes/cli.mjs`, which is `command` in `config.json`.

| When | Command |
| --- | --- |
| A change that people notice | `add <name> --kind new --area <area> --title '<words>' --body '<text>'` |
| A repair | the same with `--kind fixed --since <the first release that had the fault>` |
| In the checks of a pull request | `check --base HEAD^1`, in a checkout with `fetch-depth: 2` and the packages installed |
| On the branch of a release | `prepare <version>`, write the headline and the summary it asks for, `notes <version>`, commit, and `ready <version>` before the tag |
| After the release, on `main` | `settle <version>` |
| When the version is published | `document <version> > release.json` |

`add --help` lists every field.

`prepare` writes the notes in Markdown to `docs/releases/<version>.md`, for GitHub and for `changelog-file` of the publish action. `document` prints the same release as data, for its `release-file`. A release whose notes were written by hand has no data: `document` prints nothing then. For a candidate such as `1.2.0-rc.1` both tell what waits.

A change can have a picture in the Markdown: put a WebP file into `docs/releases/<version>/` and name it in the change file as `media: <file> <width>x<height> <bytes> sha256:<hash>`, with `alt:`. The document leaves pictures out, because the marketplace has no place for them yet.
