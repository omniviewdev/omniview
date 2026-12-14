# Omniview Kit component reference

This private workspace builds the interactive component reference, Storybook workshop, and static agent documentation for `@omniviewdev/kit`. It does not ship with the desktop app or change the plugin API.

## Run the complete preview

From the repository root, using the Node and pnpm versions in `.tool-versions`:

```sh
pnpm --filter @omniviewdev/kit-docs... install --frozen-lockfile --ignore-scripts
pnpm --filter @omniviewdev/kit-docs build
pnpm --filter @omniviewdev/kit-docs preview --host 127.0.0.1
```

Open the URL printed by Vite. Press `⌘K` (`Ctrl+K`) or `/` to search components, examples, props, exports, tokens, icons, themes and guides; the sidebar, whose categories collapse, has a field that narrows the pages and components where it stands.

The site has these pages (`scripts/pages.ts` defines them; `content/nav.ts` says which section lists which):

- **Overview** (`/`): how to install and mount the provider, the pages below, and every component by category (`/#category-tables-and-lists`). A component's breadcrumb points at its category here.
- **Tokens** (`/foundations/tokens/`): the 182 tokens in their groups, each with its value in the theme on screen and in all nine, the components that read it, and (for text roles) its contrast. A click on a name copies `var(--ov-…)`. A token's row is `#token-ov-accent`.
- **Colors** (`/foundations/colors/`): every colour role in every theme side by side; a click copies the hex or `var(--ov-…)`.
- **Typography & spacing** (`/foundations/typography/`): the type ramp at each text size, the spacing steps, radii, shadows, motion and the row heights of each density.
- **Icons** (`/foundations/icons/`): every glyph, searchable by name and tag, at each size, with its provenance and the `<Icon>` element to copy (`#icon-arrow-down`).
- **Themes** (`/foundations/themes/`): the nine themes with their contrast checks, a `ThemeGallery` of one or two of them side by side, and "Apply to site" (`#theme-solarized-light`).
- **Props index** and **API index** (`/reference/props/`, `/reference/api/`): every prop of every component, and every export of the package, in a `DataTable` (`#api-useTheme` filters to the export).

A component is one page that scrolls, at `/components/<slug>/` (`/components/data-table/`): its first example and the import, then Examples, Props, Tokens, Usage and Related parts, with a table of contents beside it (from 1280 px). An example runs in a frame that is built when it comes near the viewport and dropped when it is far from it, and its code is folded to a few lines until it is expanded. Each section and each example has an anchor, and so does a prop (`#prop-onRowActivate`) and a token (`#token-ov-accent`), which is where search points: `/components/data-table/#prop-onRowActivate`. A link of the older form, `./?component=DataTable#props`, in any case, goes to the page's own address and keeps its hash. The Tokens table sets a token for every preview on the page (✎), and gives the CSS of what was set (Copy CSS). Parity examples (`DataTableParity`, `LogViewParity`) are Storybook's, under `QA/`; the page does not show them.

The header's appearance menu sets the theme, density and text size of the whole page and of every preview; each preview also has its own theme, density and width. The choice is kept in `localStorage`; `?theme=light` shows one link in one theme without keeping it. Preview token changes are local experiments, not a persisted Kit theme.

For tools that do not render JavaScript, start at `./llms.txt`. Follow its pinned links to find component guidance, API declarations, examples, and token data for the same Kit revision.

For authoring, run `pnpm --filter @omniviewdev/kit-docs dev` for the page or `pnpm --filter @omniviewdev/kit-docs storybook` for the workshop. Use the complete build to check links across both surfaces.

## Maintain the reference

- Document public props where they are declared. The generator follows public component exports and reads their TypeScript signatures and JSDoc. The full API report remains authoritative for relationships between props in discriminated unions.
- Put the caption for a named example in the JSDoc immediately above its export in `*.examples.tsx`. No comment means no caption. The same JSDoc says how the page shows the example: `@layout centered|padded|fill` (where it sits in its frame: `fill` is the whole frame, which is 480 px tall and which the reader may drag), `@height 480` (a frame of that many pixels, from 120 to 1200), and `@hidden` (Storybook only: the page and the search leave it out). A tag that does not parse fails the build. An example with no `@layout` takes the layout of its part, else of its category: `layout` in `content/nav.ts` (`fill` for Page structure, Tables & lists, Logs & history and Editors; the parts that are a line or two tall are `padded`).
- Change token usage in the component or its styles, not in a second documentation list. The Tokens table identifies the selector, property, and source file of every use. Static usage describes a possible state, not necessarily the currently active declaration.
- Keep the summary and advice about choosing or composing components in `content/`. These are editorial decisions, not type facts. The page shows five bullets of the advice and folds the rest, makes the names of parts links and the names of props code, and turns a sentence of the form "Use X when…" into a related part with its reason, so write that sentence when one part is the answer to another's limit.
- Put a new component in a category with `@category <Name>` in the JSDoc of its main export (`<Part>`, else `<Part>Host`, else `use<Part>`), next to its description. The categories are the ones `content/nav.ts` lists; an unlisted name fails the build.
- Edit `content/nav.ts` only to add or reorder a category, relabel or describe one, move a part against its tag (`components.<Part>.category`), relabel a part, pin its `order` inside the category, or hide it (`hidden: 'nav' | 'all'`). Its `rules` are a fallback for an untagged part: a part placed by a rule or by nothing makes `node scripts/generate.ts --check` fail.
- The Tokens page prints the comment above each group of colour roles in `tokens/manifest.ts` as its description; a group with none takes its line from `content/tokens.ts` (`tokenGroupNotes`), and the build fails for one that has neither. `spacingNotes` there says what each spacing step is for, and the build fails for a step with no note. Token values, glyphs (and where each comes from: the comment above its entry in `glyphs.ts`), themes and their contrast checks are read from Kit's source, so there is nothing else to list.
- To add a page that is not a component's: add it to `PAGES` in `scripts/pages.ts` (a path, a label, a description), list it in a section of `content/nav.ts` (the build fails for a page that no section lists), add its view to `src/pages/SitePageView.tsx`, and write its data in `scripts/generate.ts` if it has any. Its route, its `<title>` and description, its sitemap entry and its place in the sidebar follow.
- Run `node scripts/generate.ts --explain-nav` to see each part's category, which layer placed it (override, tag, export shape, rule or none) and why. The sidebar, `llms.txt`, `nav.json` and the Storybook tree (`Kit/<Category>/<Part>`, parity examples under `QA/`) all read that result.
- Storybook is written from the same data (`scripts/stories.ts`): `Kit/<Category>/<Part>` in the order of `content/nav.ts` (a category must also be listed in `storySort` in `.storybook/preview.tsx`; the build fails for one that is not), and `QA/<Part> parity` for the parity cases that the pages leave out. Each story sits on the stage of the example's layout (`src/Stage.tsx`, the same as the page's frames), the brand and the toolbar's "Docs ↗" link (`.storybook/manager.ts`) go back to the docs, and the bottom panels, which have no content here, start closed.

## What the page loads

`nav.json` (the sidebar, the header, titles, summaries and the pages with their counts) loads first. A page of the foundations or the reference loads its own file: `foundations/tokens.json` (the Tokens and Colors pages), `foundations/scales.json`, `foundations/icons.json`, `foundations/themes.json`, `reference/props.json` and `reference/api.json`; the revision is in their address, as in `parts/`. The same token values are in `revisions/<revision>/tokens.json` for agents (`values`: a colour role by theme, a row token by density, the rest one value). The page of a part loads `parts/<Part>.json` (its examples, props, token uses and advice, without whitespace) and, for each example that comes near the viewport, the example's own files from `revisions/<revision>/examples/`. A catalog that holds every part in one file is no longer written for the page; the one pinned to the revision, which agents read, still is, and Storybook reads it for its stories.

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

### Routes and where the site is served from

The host has no fallback to the root page: it answers `/components/data-table` and `/components/data-table/` with `components/data-table/index.html`, and a path with no file is a 403. So the build writes a page for every route (`scripts/routes.ts`, which `pnpm build` runs after `vite build`), from the page Vite built, with a `<title>`, a description and the `og:` tags that a link preview reads, each of its own; the pages of `nav.json` and a component's page for every part are the routes, so a route is added with its page. It also writes `sitemap.xml`. Where the site is served from is not known to the build (see below), so the sitemap and the `og:url` and canonical link of each page use `SITE_URL` (which the workflow sets for `main` and for each preview) and, where it is not set, the sitemap says `https://kit.omniview.dev/` and a page names no address.

One build is served from the root of `kit.omniview.dev` and from `kit-preview.omniview.dev/pr-<N>/`, so it knows no prefix:

- A route page reaches `assets/` by climbing out of its own directory (`../../assets/…`). The inline script at the top of `index.html` settles the trailing slash first (`/x` becomes `/x/`), because the same relative URL means a different directory under each. Without the slash, the browser asks for the assets of a page below a prefix at the wrong place before the script has run; those requests are aborted and the page is unaffected.
- The app finds the site root from where its own chunks are (`src/site.ts`: the directory above `assets/`, or above `src/` under the dev server), and every address it reads or writes goes through `siteURL` and `siteHref`. Never write a URL that is relative to the page.
- `scripts/routes.ts` fails the build if the entry is not directly in `assets/`.
