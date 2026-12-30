import type { IconName } from '@omniviewdev/kit';
import { slugify } from '../../scripts/nav.ts';
import { anchors, componentPath, pagePath } from '../links.ts';
import type { SearchKind, Stored } from './engine.ts';

const page = (part: string, anchor?: string) => componentPath(slugify(part), anchor);

/**
 * Where choosing a record goes, under the site root (`components/data-table/#prop-selection`). A part's page takes the anchors of
 * `links.ts`, and a token, an icon, a theme and an export have their own row on a page of the foundations or the reference. The one
 * thing without a page is a guide, which opens the pinned Markdown that agents read and the page is generated from.
 */
export function hrefOf(hit: Stored): string {
  const part = hit.p ?? '';
  switch (hit.k) {
    case 'component':
      return page(part);
    case 'example':
      return page(part, anchors.example(hit.n));
    case 'prop':
      return page(part, anchors.prop(hit.n));
    case 'usage':
      return page(part, 'usage');
    case 'token':
      return pagePath('tokens', anchors.token(hit.n));
    case 'icon':
      return pagePath('icons', anchors.icon(hit.n));
    case 'theme':
      return pagePath('themes', anchors.theme(hit.a ?? ''));
    case 'export':
      return pagePath('api', anchors.api(hit.n));
    case 'guide':
      return hit.a ?? '';
  }
}

/** What the "copy" key puts on the clipboard: the thing itself, as it is written in code, or else the link. */
export function payloadOf(hit: Stored, link: string): string {
  switch (hit.k) {
    case 'component':
      return `import { ${hit.a ?? hit.p} } from '${hit.f ?? '@omniviewdev/kit'}';`;
    case 'export':
      return `import ${hit.a === 'type' ? 'type ' : ''}{ ${hit.n} } from '${hit.f ?? '@omniviewdev/kit'}';`;
    case 'prop':
      return hit.n;
    case 'token':
      return `var(${hit.n})`;
    case 'icon':
      return `<Icon name="${hit.n}" />`;
    case 'theme':
      return `data-ov-theme="${hit.a}"`;
    default:
      return link;
  }
}

/** The glyph in front of a row whose kind has none of its own. */
export const KIND_ICON: Readonly<Record<SearchKind, IconName>> = {
  component: 'box',
  example: 'play',
  prop: 'braces',
  export: 'code',
  token: 'paintbrush',
  icon: 'star',
  theme: 'circle-half',
  guide: 'file-text',
  usage: 'lightbulb',
};

/** The name of a kind of record, for a screen reader: a row says it before its name. */
export const KIND_LABEL: Readonly<Record<SearchKind, string>> = {
  component: 'Component',
  example: 'Example',
  prop: 'Prop',
  export: 'Export',
  token: 'Token',
  icon: 'Icon',
  theme: 'Theme',
  guide: 'Guide',
  usage: 'Usage tip',
};
