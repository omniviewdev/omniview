/**
 * The pages of the site that are not a component's: where each is, what it is called, and what it says of itself in a search
 * result and in a link preview. Pure. `content/nav.ts` says which section lists which page, `generate.ts` hands over the numbers
 * the pages quote, and `nav.json` carries the result, so that the sidebar, the router, the document titles, `scripts/routes.ts`
 * and the sitemap all read one place.
 */

export const SITE_NAME = 'Omniview Kit';

export const PAGE_IDS = [
  'overview',
  'tokens',
  'colors',
  'typography',
  'icons',
  'themes',
  'props',
  'api',
] as const;
export type PageId = (typeof PAGE_IDS)[number];

/** What the generator knows of the reference when it writes `nav.json`: the numbers a page quotes. */
export type PageCounts = {
  components: number;
  categories: number;
  tokens: number;
  tokenGroups: number;
  colorRoles: number;
  themes: number;
  icons: number;
  props: number;
  propNames: number;
  exports: number;
};

type PageDefinition = {
  /** Under the site root, without a slash at either end. The overview is the root: its path is empty. */
  path: string;
  label: string;
  /** The number the sidebar prints beside the label. */
  count?: keyof PageCounts;
  description: (counts: PageCounts) => string;
};

const plural = (count: number, one: string, many = `${one}s`) =>
  `${count.toLocaleString('en-US')} ${count === 1 ? one : many}`;

export const PAGES: Readonly<Record<PageId, PageDefinition>> = {
  overview: {
    path: '',
    label: 'Overview',
    description: (c) =>
      `Components, tokens and live examples for @omniviewdev/kit: ${plural(c.components, 'component')} in ${c.categories} categories, ${plural(c.tokens, 'design token')}, ${plural(c.icons, 'icon')} and ${plural(c.themes, 'theme')}.`,
  },
  tokens: {
    path: 'foundations/tokens',
    label: 'Tokens',
    count: 'tokens',
    description: (c) =>
      `${plural(c.tokens, 'design token')} in ${c.tokenGroups} groups, with their value in each of the ${c.themes} themes, the components that use them and their contrast.`,
  },
  colors: {
    path: 'foundations/colors',
    label: 'Colors',
    count: 'themes',
    description: (c) =>
      `The ${plural(c.colorRoles, 'colour role')} of Kit in each of its ${c.themes} themes, side by side. Copy a value as hex or as var(--ov-…).`,
  },
  typography: {
    path: 'foundations/typography',
    label: 'Typography & spacing',
    description: () =>
      'The closed type scale, the spacing steps, the corner radii, the shadows, the motion and the row heights of Kit, at every text size and density.',
  },
  icons: {
    path: 'foundations/icons',
    label: 'Icons',
    count: 'icons',
    description: (c) =>
      `Every one of the ${plural(c.icons, 'glyph')} Kit can draw: search them by name, see them at each size and copy the Icon element.`,
  },
  themes: {
    path: 'foundations/themes',
    label: 'Themes',
    count: 'themes',
    description: (c) =>
      `The ${c.themes} built-in themes of Kit, each rendered as a workspace, with its contrast checks. Apply one to the site or compare two.`,
  },
  props: {
    path: 'reference/props',
    label: 'Props index',
    count: 'props',
    description: (c) =>
      `${plural(c.props, 'prop')} of ${plural(c.components, 'component')}, ${c.propNames.toLocaleString('en-US')} distinct names. Filter them, or group them by name to see how consistent the API is.`,
  },
  api: {
    path: 'reference/api',
    label: 'API index',
    count: 'exports',
    description: (c) =>
      `The ${plural(c.exports, 'export')} of @omniviewdev/kit: hooks, providers and hosts, functions, constants and types, each with its owner.`,
  },
};

/** The `<title>` of a page, and of a component's page (`DataTable · Omniview Kit`). The overview is the site. */
export const pageTitle = (label: string) => `${label} · ${SITE_NAME}`;

/** A page as `nav.json` carries it. */
export type NavFilePage = {
  id: PageId;
  path: string;
  label: string;
  title: string;
  description: string;
  count?: number;
};

export function navFilePage(id: PageId, counts: PageCounts): NavFilePage {
  const { path, label, count, description } = PAGES[id];
  return {
    id,
    path,
    label,
    title: id === 'overview' ? SITE_NAME : pageTitle(label),
    description: description(counts),
    ...(count ? { count: counts[count] } : {}),
  };
}

export const isPageId = (id: string): id is PageId => PAGE_IDS.some((known) => known === id);
