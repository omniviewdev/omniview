# Contributing to Omniview

Thank you for your interest in contributing to Omniview! We're thrilled to welcome contributors who are passionate about improving the DevOps experience through this innovative IDE. Our community thrives on the diverse ideas and contributions that help make Omniview not just a tool, but a revolution in DevOps engineering.

To ensure a positive and inclusive experience for everyone, we adhere to a [Code of Conduct](CODE_OF_CONDUCT.md). We encourage all participants to read and follow these guidelines to foster a constructive and respectful community.

## Ways to Contribute

Omniview is more than just software; it's a movement towards a more integrated, efficient, and intuitive way of managing infrastructure. Here's how you can be a part of this journey:

- **Enhance the Plugin System**: Dive into our extensible plugin architecture to add new functionalities or improve existing ones.
- **Boost Performance**: Help us optimize Omniview for speed, efficiency, and scalability.
- **Share Your Expertise**: Write articles, tutorials, or documentation to help others navigate and make the most of Omniview.
- **Spread the Word**: Organize meetups, webinars, or tutorials to introduce more people to Omniview's capabilities.
- **Provide Feedback**: Your experiences and suggestions can help shape the future of Omniview. Let us know how we can improve.

## Reporting Bugs

Found a glitch? Help us smooth out the experience by reporting bugs. Before you do, take a moment to check our [issue tracker](https://github.com/omniviewdev/omniview/issues) to see if the issue has already been reported. If it's new, [create a bug report](https://github.com/omniviewdev/omniview/issues/new?assignees=&labels=bug&template=bug_report.md) providing as much detail as possible to help us replicate and tackle the issue.

## Suggesting Enhancements

We're always looking for ways to make Omniview better. If you have ideas for new features or improvements, we're all ears! [Submit a feature request](https://github.com/omniview/omniview/issues/new?assignees=&labels=enhancement&template=feature_request.md) to share your vision.

## Security Issues

If you discover a security vulnerability within Omniview, please follow our [security policy](https://github.com/omniview/omniview/security/policy) to report it responsibly.

## Your First Contribution

Unsure where to start? Look for issues tagged with `good first issue`—these are great for newcomers. Our [documentation](https://omniview.dev/docs) and the community on [Discord](https://discord.gg/omniview) can also offer guidance and support as you make your first steps.

## Contribution Guidelines

- **Pull Requests**: For any contribution, small or large, submit a pull request with a clear description of the changes. This makes it easier for us to merge your contributions efficiently.
- **Coding Standards**: Follow our coding standards to ensure consistency and maintainability. Details can be found in our [developer's guide](contribute/developer-guide.md).
- **Testing**: Adding tests for new features or fixing bugs increases the stability of Omniview. We love tests!
- **Documentation**: If your changes need documentation, please update it. Good documentation is key to user adoption.

## Formatting

UI code (TypeScript, JavaScript, CSS, JSON, YAML, HTML, Markdown) is formatted by Oxfmt. Run `pnpm format` before you commit; `pnpm lint` checks it. The rules are in `packages/omniviewdev-vite-plugin/oxfmt.json`, and `oxfmt.config.ts` says what is excluded. Go is formatted by `gofmt`, not by this.

Not all of the tree is formatted yet. `oxfmt.pending.json` lists what is left: `pending` only shrinks, and `notOnMain` holds files that so far exist only on open branches. Neither list grows. A new file is formatted even in a pending folder (`pnpm format` does it), and a file of `notOnMain` that arrives is formatted or moved to `pending`.

A pull request that formats code holds only the formatter's output (and regenerated API reports and the shorter pending list), in one commit. What has to be changed by hand for it, such as a disable comment that formatting would take off its line, goes into a normal pull request before it. It is one commit on `main`; before it is merged, `node scripts/ci/format-check.mjs pure <head>` must pass. After it is squash-merged, add the merged commit to `.git-blame-ignore-revs` in a follow-up pull request:

```sh
git fetch origin main
git log -1 --format='# %s%n%H' <merged-sha> >> .git-blame-ignore-revs
git config blame.ignoreRevsFile .git-blame-ignore-revs   # once per clone; GitHub reads the file by itself
```

### A branch that is behind a formatting pull request

This is only for a squash commit `F` that holds the formatter's output alone. With any other commit, `merge -X ours` drops changes of main without a conflict. It is never for the pull request that added Oxfmt (#2560): merge that one as usual.

Format your own branch with the same rules first, then merge. Stop if the check of `F` fails.

```sh
git fetch origin main
git merge F~1                                    # everything before it; resolve real conflicts as usual
pnpm install --frozen-lockfile
```

Then, as one command: a step that fails stops the rest, so that `merge -X ours` never runs after a failed check.

```sh
node scripts/ci/format-check.mjs pure F &&
  git checkout F -- oxfmt.pending.json &&
  pnpm exec oxfmt --disable-nested-config --no-error-on-unmatched-pattern $(git diff --name-only --diff-filter=d F~1 HEAD) &&
  git commit --allow-empty -am "style: format before the merge" &&
  git merge -X ours F &&
  pnpm format && git diff --exit-code && pnpm lint   # nothing is left to format
```

A file that your branch deleted or moved still conflicts in the last merge: keep your side (`git rm <old path>`), then commit. A branch that changes published types also runs `api:update` for `@omniviewdev/runtime` or `@omniviewdev/kit`. If lint reports an unused disable comment, move the comment to the line it is for; do not let `--fix` remove it.

## Change files

A change that people notice is told once, by whoever makes it, in a file of its own: `.changes/next/<name>.md`. The notes of a release are written from these files.

```bash
node scripts/changes.mjs add cancel-connection --kind fixed --area connections --since 0.37.0 \
  --title 'Cancel stops a connection attempt' \
  --body '**Cancel** was ignored if you had tried to connect while Omniview was already connecting by itself.'
```

The text is sentences, with names in `**bold**` and `` `code` ``. Text with an apostrophe goes in on standard input: `--body - <<'EOF'`.

- **One file for one thing people notice**, however many pull requests it takes. A later step edits the file, or names it in its description: `Change: cancel-connection`.
- **Nothing to notice?** Say so in the description with the reason: `Change: none, no release had this fault`. Tests, documentation, build changes and refactorings need no line.
- **A release that is out has told its changes.** Something new goes into `next/` under a name of its own. A correction of what it told raises `revision` in its `release.json`.
- **Leave pictures out.** They are added when the release is prepared.

Repo guard checks the files, and warns when a pull request gives none of these answers. It also refuses large files: for each pull request 100 KB of pictures and other binary files, 512 KB of new text in one file and 2 MB in all. Git keeps a file forever, so screenshots that prove a change to a reviewer go into the description, not into a commit.

## Release notes

The notes of a release are in `.github/release-notes/<tag>.md`, for example `v0.37.0.md`. The release workflow publishes that file as it is. A tag without a file gets GitHub's generated list of commits instead.

From 0.38 on, the file is made from the change files:

1. On the branch of the release, run `node scripts/changes.mjs prepare 0.38.0`. It moves what waits to `.changes/0.38.0/`, counts the maintenance and writes the notes. It names what breaks in a patch, and refuses a release that would tell again what another one told.
2. Write what it asks for: a headline, a summary and the highlights. Edit the change files, not the notes, and run `node scripts/changes.mjs notes 0.38.0` again. If a fix comes after that, run `prepare` again: it adds what waits. The tag goes out once `node scripts/changes.mjs ready 0.38.0` says so.
3. After the release, run `git fetch origin --tags` and `node scripts/changes.mjs settle 0.38.0` on `main`. It brings the folder back from the tag, and takes what the release told out of `.changes/next/`.

A patch is made the same way on the branch of its minor release: cherry-pick each fix from `main` with its change file, then `prepare 0.38.1`. For a pre-release, `prepare 0.38.0-rc.1` writes notes of what waits and moves nothing; its pictures are those of 0.38.0. Commit the notes before you tag: the tag is checked as that of a release is.

The rules for the words are the same in a change file:

- **Write for people who use Omniview.** Describe what they can do now, not how it was built. Leave out commit titles, pull request numbers and internal names.
- **Name the feature in the heading**, such as "Command palette" or "Topology and history". Avoid slogans.
- **Use plain product English:** full sentences, present tense, "you". Avoid marketing words and em dashes.
- **Say "new" or "added" only if the last stable release didn't have it.** List a bug fix only if people on that release could have the bug.
- **List each removed feature with its alternative**, and each breaking change with what to do about it.
- **Spell names of pages, buttons and settings as the app does.**
- **Put pictures in `.github/release-notes/<tag>/`**, with invented data and alt text. Link them by the raw URL of the tag, so that they keep working. The links work once the tag exists. Repo guard counts them as large files: give each a line in `.changes/large-files.json` with the reason.
- **Link the full changelog** at the top: `https://github.com/omniviewdev/omniview/compare/<previous tag>...<tag>`.

Check every sentence against the build that is released.

## Signing the CLA

Before we can accept your contributions, you'll need to sign a Contributor License Agreement (CLA). This helps ensure that the community can always use your contributions.

## Ready to Contribute?

Check out the following resources to get started:

- [Development Environment Setup](contribute/developer-guide.md)
- [Plugin Development Guide](https://omniview.docs.io/plugins)
- [Contributing to Documentation](contribute/documentation.md)

Omniview is a community effort, and your contributions are a significant part of what makes this project special. Together, we're building the future of DevOps.

Thank you for contributing to Omniview!
