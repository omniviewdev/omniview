# Omniview Kit component reference

This private workspace builds the interactive component reference, Storybook workshop, and static agent documentation for `@omniviewdev/kit`. It does not ship with the desktop app or change the plugin API.

## Run the complete preview

From the repository root, using the Node and pnpm versions in `.tool-versions`:

```sh
pnpm --filter @omniviewdev/kit-docs... install --frozen-lockfile --ignore-scripts
pnpm --filter @omniviewdev/kit-docs build
pnpm --filter @omniviewdev/kit-docs preview --host 127.0.0.1
```

Open the URL printed by Vite. Press `⌘K` (`Ctrl+K`) or `/` to search components, examples, props, exports, tokens, icons, themes and guides; the sidebar, whose categories collapse, has a field that narrows the list of components where it stands. Open Source, Tokens, Props, or Usage directly from the component heading; these views are linkable, for example `./?component=DataTable#props`, and so are an example (`#example-two-lines`), a prop (`#prop-onRowActivate`) and a token (`#token-ov-accent`), which is where search points. The playground opens first when no section is specified.

The header's appearance menu sets the theme, density and text size of the whole page and of every preview. The choice is kept in `localStorage`; `?theme=light` shows one link in one theme without keeping it. Preview token changes are local experiments, not a persisted Kit theme.

For tools that do not render JavaScript, start at `./llms.txt`. Follow its pinned links to find component guidance, API declarations, examples, and token data for the same Kit revision.

For authoring, run `pnpm --filter @omniviewdev/kit-docs dev` for the page or `pnpm --filter @omniviewdev/kit-docs storybook` for the workshop. Use the complete build to check links across both surfaces.

## Maintain the reference

- Document public props where they are declared. The generator follows public component exports and reads their TypeScript signatures and JSDoc. The full API report remains authoritative for relationships between props in discriminated unions.
- Put the caption for a named example in the JSDoc immediately above its export in `*.examples.tsx`. No comment means no caption.
- Change token usage in the component or its styles, not in a second documentation list. Inspector evidence identifies the selector, property, and source file. Static usage describes a possible state, not necessarily the currently active declaration.
- Keep the summary and advice about choosing or composing components in `content/`. These are editorial decisions, not type facts.
- Put a new component in a category with `@category <Name>` in the JSDoc of its main export (`<Part>`, else `<Part>Host`, else `use<Part>`), next to its description. The categories are the ones `content/nav.ts` lists; an unlisted name fails the build.
- Edit `content/nav.ts` only to add or reorder a category, relabel or describe one, move a part against its tag (`components.<Part>.category`), relabel a part, pin its `order` inside the category, or hide it (`hidden: 'nav' | 'all'`). Its `rules` are a fallback for an untagged part: a part placed by a rule or by nothing makes `node scripts/generate.ts --check` fail.
- Run `node scripts/generate.ts --explain-nav` to see each part's category, which layer placed it (override, tag, export shape, rule or none) and why. The sidebar, `llms.txt`, `nav.json` and the Storybook tree (`Kit/<Category>/<Part>`, parity examples under `QA/`) all read that result.

## Search

The generator writes the search index to `search/<revision>/core.json` (components, examples, tokens, icons, themes, guides) and `api.json` (props, exports, usage tips). Both are MiniSearch indexes read by `src/search/engine.ts`, which also decides how a query is read and ranked. `core.json` loads when the browser is idle, `api.json` on the first keystroke.

- Put the words people type for a part, or for a group of tokens, in `content/search.ts` (`synonyms`: `modal` finds `Sheet` and `ConfirmDialog`). Keep them neutral. A word that names a part or a token group that does not exist fails the build.
- Put other names for a glyph in `content/icon-tags.ts`. The part, example, prop, export, token and theme names come from Kit source; nothing else needs listing.
- `node --test "scripts/*.test.ts"` (`pnpm test`, which `pnpm build` runs after it generates) holds the golden queries (`modal`, `dropdown`, `chart`, `useTheme`, `--ov-accent`…) against the shards that were written, and fails when `core.json` is over 60 KB or `api.json` over 90 KB gzipped. A new golden query goes in `scripts/searchIndex.test.ts`.

## Publish

The **Kit documentation** workflow (`.github/workflows/kit-docs.yml`) syncs `packages/kit-docs/dist/` to S3 behind CloudFront:

- `main` publishes to https://kit.omniview.dev/ (Storybook at `/storybook/`).
- Each pull request that touches the kit or this package publishes to `https://kit-preview.omniview.dev/pr-<N>/` and comments the link. The prefix is deleted when the PR closes.

Infrastructure lives in `tf-infra-registry` (`global/storybook_cdn.tf`, module `kit_docs_cdn`). The workflow reads the repository variables `KIT_DOCS_AWS_ROLE_ARN`, `KIT_DOCS_S3_BUCKET`, `KIT_DOCS_PROD_CF_DISTRIBUTION_ID` and `KIT_DOCS_PREVIEW_CF_DISTRIBUTION_ID`. Pull requests from forks do not publish.

To look at a build locally, serve `dist/` over HTTP, not `file://`: `python3 -m http.server 4173 --bind 127.0.0.1`.
