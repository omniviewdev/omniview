import { PAGES, type PageId } from '../scripts/pages.ts';
import { exampleSlug } from './exampleName.ts';

/** The page of a part by its slug, under the site root, at an anchor of it when given: `components/data-table/#props`. */
export const componentPath = (slug: string, anchor?: string) =>
  `components/${slug}/${anchor ? `#${anchor}` : ''}`;

/** A page that is not a component's, under the site root, at an anchor of it when given: `foundations/tokens/#token-ov-accent`. The overview is the root. */
export const pagePath = (id: PageId, anchor?: string) =>
  `${PAGES[id].path ? `${PAGES[id].path}/` : ''}${anchor ? `#${anchor}` : ''}`;

/**
 * The anchors of the pages. Search links to them and the pages read them, so a record points at the same place whatever address the
 * page has. On a component's page an example is `#example-two-lines`, a prop `#prop-onRowActivate` and a token `#token-ov-accent`; the
 * token also has its row on the Tokens page under the same anchor, an icon is `#icon-arrow-down`, a theme `#theme-solarized-light`,
 * an export `#api-useTheme` and a category of the overview `#category-tables-and-lists`.
 */
export const anchors = {
  example: (name: string) => `example-${exampleSlug(name)}`,
  prop: (name: string) => `prop-${name}`,
  token: (name: string) => `token-${name.replace(/^--/, '')}`,
  icon: (name: string) => `icon-${name}`,
  theme: (id: string) => `theme-${id}`,
  api: (name: string) => `api-${name}`,
  category: (id: string) => `category-${id}`,
} as const;

/** What follows `prefix` in the hash of an address (`#icon-arrow-down` for `icon-`), when the hash starts with it. */
export function anchorName(hash: string, prefix: string): string | undefined {
  const id = decodeURIComponent(hash.replace(/^#/, ''));
  return id.startsWith(prefix) ? id.slice(prefix.length) : undefined;
}

export type Target =
  | { kind: 'example'; name: string }
  | { kind: 'prop'; name: string }
  | { kind: 'token'; name: string };

/** What a component page's address points at, from the part of it after `#`. */
export function readAnchor(hash: string): Target | undefined {
  const id = decodeURIComponent(hash.replace(/^#/, ''));
  if (id.startsWith('example-')) return { kind: 'example', name: id.slice('example-'.length) };
  if (id.startsWith('prop-')) return { kind: 'prop', name: id.slice('prop-'.length) };
  if (id.startsWith('token-')) return { kind: 'token', name: `--${id.slice('token-'.length)}` };
}
