import { act, cleanup, render } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { LinkProvider, type LinkHandler } from '../Link';
import { MenuHost } from '../Menu';
import { MarkdownDocument } from './engine/document';
import type { DocumentNode, HtmlAttributes } from './engine/html';
import { createAddresses } from './view/addresses';
import { drawAll, NO_IDS } from './view/nodes';
import { SettingsContext, type Settings } from './view/settings';
import './highlight/scan';

afterEach(cleanup);

const LONG = 'א٠'.repeat(100_000);
const text: DocumentNode = { type: 'text', value: LONG };
const words = [{ type: 'text' as const, value: 'a' }];
const attributes: Required<{ [Key in keyof HtmlAttributes]: HtmlAttributes[Key] }> = {
  align: 'left',
  alt: LONG,
  colSpan: 2,
  height: 2,
  href: `https://a.test/${LONG}`,
  name: LONG,
  open: true,
  rowSpan: 2,
  src: `https://a.test/${LONG}`,
  start: 2,
  width: 2,
};
const element = (tag: Extract<DocumentNode, { type: 'element' }>['tag']): DocumentNode => ({
  type: 'element',
  tag,
  attributes,
  children: [text],
});
/** Every kind of node, with a text that has no end in each field that holds one. A new kind or field does not compile until it is here. */
const NODES: Readonly<Record<DocumentNode['type'], readonly DocumentNode[]>> = {
  text: [text],
  written: [{ type: 'written', value: LONG }],
  inlineCode: [{ type: 'inlineCode', value: LONG }],
  html: [{ type: 'html', value: LONG }],
  yaml: [{ type: 'yaml', value: LONG }],
  code: [
    { type: 'code', lang: LONG, meta: LONG, value: LONG },
    { type: 'code', lang: 'js', meta: LONG, value: LONG },
    { type: 'code', lang: 'js', value: `${'א٠'.repeat(1000)}\n`.repeat(15) },
  ],
  break: [{ type: 'break' }],
  thematicBreak: [{ type: 'thematicBreak' }],
  definition: [{ type: 'definition', identifier: LONG, label: LONG, title: LONG, url: LONG }],
  emphasis: [{ type: 'emphasis', children: [{ type: 'text', value: LONG }] }],
  strong: [{ type: 'strong', children: [{ type: 'text', value: LONG }] }],
  delete: [{ type: 'delete', children: [{ type: 'text', value: LONG }] }],
  paragraph: [{ type: 'paragraph', children: [{ type: 'text', value: LONG }] }],
  heading: [{ type: 'heading', depth: 1, children: [{ type: 'text', value: LONG }] }],
  blockquote: [
    {
      type: 'blockquote',
      children: [{ type: 'paragraph', children: [{ type: 'text', value: LONG }] }],
    },
    {
      type: 'blockquote',
      children: [{ type: 'paragraph', children: [{ type: 'text', value: `[!TIP]\n${LONG}` }] }],
    },
  ],
  link: [
    { type: 'link', url: 'https://a.test', title: LONG, children: [{ type: 'text', value: LONG }] },
    { type: 'link', url: `https://a.test/${LONG}`, children: words },
    { type: 'link', url: `https://a.test/${'א'.repeat(1000)}`, children: [] },
  ],
  linkReference: [
    {
      type: 'linkReference',
      referenceType: 'full',
      identifier: LONG,
      label: LONG,
      children: [{ type: 'text', value: LONG }],
    },
  ],
  image: [{ type: 'image', url: `https://a.test/${LONG}`, alt: LONG, title: LONG }],
  imageReference: [
    { type: 'imageReference', referenceType: 'full', identifier: LONG, label: LONG, alt: LONG },
  ],
  footnoteReference: [{ type: 'footnoteReference', identifier: LONG, label: LONG }],
  footnoteDefinition: [
    {
      type: 'footnoteDefinition',
      identifier: LONG,
      label: LONG,
      children: [{ type: 'paragraph', children: [{ type: 'text', value: LONG }] }],
    },
  ],
  list: [
    {
      type: 'list',
      ordered: true,
      start: 3,
      children: [
        {
          type: 'listItem',
          checked: true,
          children: [{ type: 'paragraph', children: [{ type: 'text', value: LONG }] }],
        },
        {
          type: 'listItem',
          checked: true,
          children: [{ type: 'paragraph', children: [{ type: 'image', url: '', alt: LONG }] }],
        },
      ],
    },
  ],
  listItem: [],
  table: [
    {
      type: 'table',
      children: [
        {
          type: 'tableRow',
          children: [{ type: 'tableCell', children: [{ type: 'text', value: LONG }] }],
        },
        {
          type: 'tableRow',
          children: [{ type: 'tableCell', children: [{ type: 'text', value: LONG }] }],
        },
      ],
    },
  ],
  tableRow: [],
  tableCell: [],
  element: (['a', 'img', 'h2', 'p', 'details', 'table', 'pre', 'ol', 'div', 'kbd'] as const).map(
    element,
  ),
  slot: [],
};
const leaving: LinkHandler = {
  hrefOf: () => '#',
  onOpen: () => undefined,
  external: async () => Promise.resolve({ ok: true }),
};

it.each([
  ['in the browser', undefined, undefined],
  ['with an opener and pictures', () => undefined, () => 'https://a.test/a.png'],
  ['with a host', undefined, undefined, leaving],
] as ReadonlyArray<
  [string, Settings['openLink'], (() => string) | undefined, (LinkHandler | undefined)?]
>)(
  'draws no string of the document without its limit, %s',
  async (_, openLink, resolveImage, handler) => {
    const settings: Settings = {
      document: new MarkdownDocument(),
      prefix: 'x-',
      openLink,
      addresses: createAddresses({
        baseUrl: 'https://a.test/',
        resolveLink: undefined,
        resolveImage,
      }),
      renderers: undefined,
      fences: undefined,
      follow: () => undefined,
      opened: new Map(),
    };
    const wrong: string[] = [];
    for (const [type, nodes] of Object.entries(NODES)) {
      for (const [at, node] of nodes.entries()) {
        const drawn = (
          <SettingsContext value={settings}>
            {drawAll([node], { settings, ids: NO_IDS })}
          </SettingsContext>
        );
        const { container } = render(
          <MenuHost>
            {handler === undefined ? drawn : <LinkProvider handler={handler}>{drawn}</LinkProvider>}
          </MenuHost>,
        );
        await act(async () => vi.dynamicImportSettled());
        for (const drawnElement of container.querySelectorAll('*')) {
          for (const { name, value } of drawnElement.attributes) {
            // An address is in ASCII, and has a limit of its own.
            const most = /^(?:href|src|data-ov-tip)$/.test(name) ? 8 * 1024 : 300;
            if (value.length > most || (most > 300 && /[^\0-~]/.test(value))) {
              wrong.push(`${type} ${at}: ${name} of ${value.length}`);
            }
          }
        }

        const tree = document.createTreeWalker(container, NodeFilter.SHOW_TEXT);
        while (tree.nextNode()) {
          const { nodeValue: value } = tree.currentNode;
          const { length } = value ?? '';
          if (length > (/[^\0-~]/.test(value ?? '') ? 1025 : 8 * 1024)) {
            wrong.push(`${type} ${at}: text of ${length}`);
          }
        }

        cleanup();
      }
    }

    expect(wrong).toEqual([]);
  },
  60_000,
);
