import type { IconName } from '@omniviewdev/kit';
import { slugify } from '../../scripts/nav.ts';
import { anchors, componentPath } from '../links.ts';
import type { SearchKind, Stored } from './engine.ts';

const page = (part: string, anchor?: string) => componentPath(slugify(part), anchor);

/**
 * Where choosing a record goes, under the site root (`components/data-table/#prop-selection`). A part's page takes the anchors of
 * `links.ts`; the pages the reference does not have yet (a guide, an export no part owns) open the pinned Markdown that agents
 * read, which is also what they are generated from.
 */
export function hrefOf(hit: Stored, revision: string): string {
  const part = hit.p ?? '';
  switch (hit.k) {
    case 'component': return page(part);
    case 'example': return page(part, anchors.example(hit.n));
    case 'prop': return page(part, anchors.prop(hit.n));
    case 'usage': return page(part, 'usage');
    // A token no part reads has nothing to inspect: open the part that shows it in a theme.
    case 'token': return page(part, hit.u ? anchors.token(hit.n) : undefined);
    case 'icon': return page('Icon', anchors.example('All Glyphs'));
    // The gallery has an example for some of the themes and not for the rest: a theme opens the gallery, where they all are.
    case 'theme': return page('ThemeGallery');
    case 'export': return part ? page(part) : `revisions/${revision}/api.md`;
    case 'guide': return hit.a ?? '';
  }
}

/** What the "copy" key puts on the clipboard: the thing itself, as it is written in code, or else the link. */
export function payloadOf(hit: Stored, link: string): string {
  switch (hit.k) {
    case 'component': return `import { ${hit.a ?? hit.p} } from '@omniviewdev/kit';`;
    case 'export': return `import ${hit.a === 'type' ? 'type ' : ''}{ ${hit.n} } from '@omniviewdev/kit';`;
    case 'prop': return hit.n;
    case 'token': return `var(${hit.n})`;
    case 'icon': return `<Icon name="${hit.n}" />`;
    case 'theme': return `data-ov-theme="${hit.a}"`;
    default: return link;
  }
}

/** The glyph in front of a row whose kind has none of its own. */
export const KIND_ICON: Readonly<Record<SearchKind, IconName>> = {
  component: 'box', example: 'play', prop: 'braces', export: 'code', token: 'paintbrush', icon: 'star', theme: 'circle-half', guide: 'file-text', usage: 'lightbulb',
};

/** The name of a kind of record, for a screen reader: a row says it before its name. */
export const KIND_LABEL: Readonly<Record<SearchKind, string>> = {
  component: 'Component', example: 'Example', prop: 'Prop', export: 'Export', token: 'Token', icon: 'Icon', theme: 'Theme', guide: 'Guide', usage: 'Usage tip',
};
