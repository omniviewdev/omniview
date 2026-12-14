import type { IconName } from '@omniviewdev/kit';
import { anchors, componentHref } from '../links.ts';
import type { SearchKind, Stored } from './engine.ts';

/**
 * Where choosing a record goes. A part's page takes the anchors of `links.ts`; the pages the reference does not have yet (a
 * guide, an export no part owns) open the pinned Markdown that agents read, which is also what they are generated from.
 */
export function hrefOf(hit: Stored, revision: string): string {
  const part = hit.p ?? '';
  switch (hit.k) {
    case 'component': return componentHref(part);
    case 'example': return componentHref(part, anchors.example(hit.n));
    case 'prop': return componentHref(part, anchors.prop(hit.n));
    case 'usage': return componentHref(part, 'usage');
    // A token no part reads has nothing to inspect: open the part that shows it in a theme.
    case 'token': return componentHref(part, hit.u ? anchors.token(hit.n) : undefined);
    case 'icon': return componentHref('Icon', anchors.example('All Glyphs'));
    case 'theme': return componentHref('ThemeGallery', anchors.example(hit.n));
    case 'export': return part ? componentHref(part) : `revisions/${revision}/api.md`;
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
