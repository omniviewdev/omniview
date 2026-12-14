import { exampleSlug } from './exampleName.ts';

/** The page of a part by its slug, under the site root, at an anchor of it when given: `components/data-table/#props`. */
export const componentPath = (slug: string, anchor?: string) => `components/${slug}/${anchor ? `#${anchor}` : ''}`;

/**
 * The anchors of a component page. Search links to them and the page reads them, so a record points at the same place whatever
 * address the page has: an example is `#example-two-lines`, a prop `#prop-onRowActivate`, a token `#token-ov-accent`.
 */
export const anchors = {
  example: (name: string) => `example-${exampleSlug(name)}`,
  prop: (name: string) => `prop-${name}`,
  token: (name: string) => `token-${name.replace(/^--/, '')}`,
} as const;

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
