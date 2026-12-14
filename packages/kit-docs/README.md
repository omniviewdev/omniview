# Omniview Kit component reference

This private workspace builds the interactive component reference, Storybook workshop, and static agent documentation for `@omniviewdev/kit`. It does not ship with the desktop app or change the plugin API.

## Run the complete preview

From the repository root, using the Node and pnpm versions in `.tool-versions`:

```sh
pnpm --filter @omniviewdev/kit-docs... install --frozen-lockfile --ignore-scripts
pnpm --filter @omniviewdev/kit-docs build
pnpm --filter @omniviewdev/kit-docs preview --host 127.0.0.1
```

Open the URL printed by Vite. Use the component finder (`⌘K` or `Ctrl+K`) to switch components. Open Source, Tokens, Props, or Usage directly from the component heading; these views are linkable, for example `./?component=DataTable#props`. The playground opens first when no section is specified. Preview token changes are local experiments, not a persisted Kit theme.

For tools that do not render JavaScript, start at `./llms.txt`. Follow its pinned links to find component guidance, API declarations, examples, and token data for the same Kit revision.

For authoring, run `pnpm --filter @omniviewdev/kit-docs dev` for the page or `pnpm --filter @omniviewdev/kit-docs storybook` for the workshop. Use the complete build to check links across both surfaces.

## Maintain the reference

- Document public props where they are declared. The generator follows public component exports and reads their TypeScript signatures and JSDoc. The full API report remains authoritative for relationships between props in discriminated unions.
- Put the caption for a named example in the JSDoc immediately above its export in `*.examples.tsx`. No comment means no caption.
- Change token usage in the component or its styles, not in a second documentation list. Inspector evidence identifies the selector, property, and source file. Static usage describes a possible state, not necessarily the currently active declaration.
- Keep category, summary, and advice about choosing or composing components in `content/`. These are editorial decisions, not type facts.

## Publish

The **Kit documentation** workflow (`.github/workflows/kit-docs.yml`) syncs `packages/kit-docs/dist/` to S3 behind CloudFront:

- `main` publishes to https://kit.omniview.dev/ (Storybook at `/storybook/`).
- Each pull request that touches the kit or this package publishes to `https://kit-preview.omniview.dev/pr-<N>/` and comments the link. The prefix is deleted when the PR closes.

Infrastructure lives in `tf-infra-registry` (`global/storybook_cdn.tf`, module `kit_docs_cdn`). The workflow reads the repository variables `KIT_DOCS_AWS_ROLE_ARN`, `KIT_DOCS_S3_BUCKET`, `KIT_DOCS_PROD_CF_DISTRIBUTION_ID` and `KIT_DOCS_PREVIEW_CF_DISTRIBUTION_ID`. Pull requests from forks do not publish.

To look at a build locally, serve `dist/` over HTTP, not `file://`: `python3 -m http.server 4173 --bind 127.0.0.1`.
