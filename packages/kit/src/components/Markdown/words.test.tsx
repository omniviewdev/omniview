import { act, cleanup, render } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { LinkProvider, type LinkHandler } from '../Link';
import { MenuHost } from '../Menu';
import { Columns } from './engine/columns';
import { MarkdownDocument } from './engine/document';
import type { DocumentNode, HtmlAttributes } from './engine/html';
import { createAddresses } from './view/addresses';
import { Markdown } from './Markdown';
import './MarkdownContent';
import { useMarkdownOutline, type MarkdownOutline } from './outline';
import type { MarkdownBlocks } from './types';
import { slugOf } from './engine/slug';
import { drawAll } from './view/nodes';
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
type Fields<Type extends DocumentNode['type']> = Exclude<
  keyof Extract<DocumentNode, { type: Type }>,
  'type' | 'children' | 'position' | 'data'
>;
/** Every field of every kind, also one that a node can lack: a new one does not compile until it is here. True: it holds a text without an end. */
const FIELDS: {
  readonly [Type in DocumentNode['type']]: Readonly<Record<Fields<Type>, boolean>>;
} = {
  text: { value: true },
  written: { value: true },
  inlineCode: { value: true },
  html: { value: true },
  yaml: { value: true },
  code: { lang: true, meta: true, value: true },
  break: {},
  thematicBreak: {},
  definition: { identifier: true, label: true, title: true, url: true },
  emphasis: {},
  strong: {},
  delete: {},
  paragraph: {},
  heading: { depth: false },
  blockquote: {},
  link: { title: true, url: true },
  linkReference: { identifier: true, label: true, referenceType: false },
  image: { alt: true, title: true, url: true },
  imageReference: { alt: true, identifier: true, label: true, referenceType: false },
  footnoteReference: { identifier: true, label: true },
  footnoteDefinition: { identifier: true, label: true },
  list: { ordered: false, spread: false, start: false },
  listItem: { checked: false, spread: false },
  table: { align: false },
  tableRow: {},
  tableCell: {},
  element: { attributes: false, tag: false },
  slot: { index: false },
};
/** Every kind of node, with a text that has no end in each field that holds one. */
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
    { type: 'code', lang: 'js', value: `${'א٠'.repeat(500)}\n`.repeat(60) },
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
/** What of a page is longer than it may be. */
function overLimit(container: HTMLElement): readonly string[] {
  const wrong: string[] = [];
  for (const drawnElement of container.querySelectorAll('*')) {
    for (const { name, value } of drawnElement.attributes) {
      // An address is in ASCII, and has a limit of its own.
      const most = /^(?:href|src|data-ov-tip)$/.test(name) ? 8 * 1024 : 300;
      if (value.length > most || (most > 300 && /[^\0-~]/.test(value))) {
        wrong.push(`${name} of ${value.length}`);
      }
    }
  }

  for (const code of container.querySelectorAll('pre > code')) {
    const tree = document.createTreeWalker(code, NodeFilter.SHOW_TEXT);
    while (tree.nextNode()) {
      const { length } = tree.currentNode.nodeValue ?? '';
      // Code in one piece can have as much.
      if (length > 4096) {
        wrong.push(`code of ${length}`);
      }
    }
  }

  return wrong;
}

it('shows the beginning of what a picture says, however long that is', async () => {
  const { container } = render(<Markdown source={`![${'a '.repeat(2000)}](a.png)`} />);
  await act(async () => vi.dynamicImportSettled());
  expect(container.querySelector('p')?.textContent).toHaveLength(300);
});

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
            {drawAll([node], { settings, ids: new Map([[node, slugOf(LONG)]]) })}
          </SettingsContext>
        );
        const { container } = render(
          <MenuHost>
            {handler === undefined ? drawn : <LinkProvider handler={handler}>{drawn}</LinkProvider>}
          </MenuHost>,
        );
        await act(async () => vi.dynamicImportSettled());
        wrong.push(...overLimit(container).map((what) => `${type} ${at}: ${what}`));
        cleanup();
      }
    }

    expect(wrong).toEqual([]);
  },
  60_000,
);

it('has a sample with a long text in every field that can hold one', () => {
  const missing = Object.entries(FIELDS).flatMap(([type, fields]) =>
    Object.entries(fields)
      .filter(
        ([field, isLong]) =>
          isLong &&
          !NODES[type as DocumentNode['type']].some((node) =>
            String(Reflect.get(node, field)).includes(LONG),
          ),
      )
      .map(([field]) => `${type}.${field}`),
  );
  expect(missing).toEqual([]);
});

it('keeps the limits in names, notes, regions, the outline and the parts of a plugin', async () => {
  const name = 'שלום'.repeat(400);
  let outline: MarkdownOutline | undefined;
  const heading = vi.fn(
    ({ elementId, standard }: MarkdownBlocks['heading'] & { readonly standard: ReactNode }) => (
      <div data-element={elementId}>{standard}</div>
    ),
  );
  const renderers = { heading };
  function Page({ text: words }: { readonly text: string }) {
    outline = useMarkdownOutline();
    return <Markdown source={words} outline={outline} renderers={renderers} />;
  }

  const source = [
    `# ${name}`,
    `# ${name}`,
    `<a name="${name}">here</a>`,
    `[to the heading](#${name}) [to the second](#${name}-1) [to nothing](#${name}x)`,
    `A note[^${name}] and [a name][${name}]`,
    `<details name="${name}"><summary>${name}</summary>\n\n## ${name}\n\n![${name}](a.png)\n\n</details>`,
    `| ${name} |\n|-|\n| ${name} |`,
    `\`\`\`${name}\n${name}\n\`\`\``,
    `[^${name}]: ${name}`,
    `[${name}]: https://a.test/${name.slice(0, 100)}`,
  ].join('\n\n');
  const { container } = render(<Page text={source} />);
  await vi.waitFor(async () => {
    await act(async () => vi.dynamicImportSettled());
    expect(container.querySelector('[data-ov-part=spacer]')).toBeNull();
  });
  expect(heading).toHaveBeenCalled();
  expect(overLimit(container)).toEqual([]);
  const headings = outline?.headings() ?? [];
  expect(headings).toHaveLength(3);
  expect(headings.every(({ id, text: words }) => id.length <= 300 && words.length <= 300)).toBe(
    true,
  );
  // Every heading is found by the name that it was given.
  for (const { id } of headings) {
    expect(container.querySelector(`[id$="h-${id}"]`)).not.toBeNull();
  }
});

it('breaks a word in a cell only when it is longer than a key, first where it divides, and never one outside of a table', async () => {
  const key = 'server.certificate.privateKey.rotation'; // 38
  const long = 'configs.params.applicationSetController.allowed.scm.providers';
  const { container } = render(
    <Markdown
      source={`${long}\n\n| Key | \`${long}\` |\n|--|--|\n| ${key} | ${long} |\n| ${'a'.repeat(5000)} | |`}
    />,
  );
  await vi.waitFor(() => {
    expect(container.querySelector('td')).not.toBeNull();
  });
  const [inKey, inLong, inEndless] = [...container.querySelectorAll('td')];
  expect(inKey?.innerHTML).toBe(key);
  expect(inLong?.textContent).toBe(long);
  expect(inLong?.innerHTML).toContain('configs.<wbr>params.application<wbr>SetController.<wbr>');
  expect(inEndless?.querySelectorAll('*')).toHaveLength(1);
  expect(container.querySelector('th code wbr')).not.toBeNull();
  expect(container.querySelector('p wbr')).toBeNull();
});

it('gives the parts of a long table the same widths, by the words of all of them', async () => {
  const row = (at: number) => `| key.${at} | int | ${'word '.repeat(30)} |`;
  const rows = Array.from({ length: 400 }, (_, at) => row(at));
  const source = `| Key | Type | Description |\n|--|--|--|\n${rows.join('\n')}\n| ${'k'.repeat(30)} | boolean | b |`;
  const { container } = render(<Markdown source={source} />);
  const widthsOf = (table: Element) =>
    [...table.querySelectorAll('col')].map((col) => col.style.getPropertyValue('--_characters'));
  await vi.waitFor(() => {
    expect(container.querySelectorAll('table').length).toBeGreaterThan(1);
  });
  for (const table of container.querySelectorAll('table')) {
    expect(widthsOf(table)).toEqual(['37', '9', '']);
  }
});

it('gives a part of a table the columns of its heading, however long a row is, and one without words its place', async () => {
  const rows = Array.from({ length: 400 }, (_, at) => `| ${at} | | ${'word '.repeat(30)} |`);
  const source = `| Key | | Text |\n|--|--|--|\n${rows.join('\n')}\n${'|a'.repeat(50_000)}\n${rows.join('\n')}`;
  const { container } = render(<Markdown source={source} />);
  await vi.waitFor(() => {
    expect(container.querySelectorAll('table').length).toBeGreaterThan(1);
  });
  for (const table of container.querySelectorAll('table')) {
    expect(
      [...table.querySelectorAll('col')].map((col) => col.style.getPropertyValue('--_characters')),
    ).toEqual(['5', '0', '']);
  }
});

it('counts each kind of character as wide as it is', () => {
  const widthOf = (cell: string) => {
    const columns = new Columns(1);
    columns.add('| a |\n|--|');
    columns.add(`| ${cell} |`);
    return columns.widths()[0]!;
  };
  const plain = widthOf('server.worker.replicas');
  for (const wider of [
    '`server.worker.replicas`',
    '**server.worker.replicas**',
    'SERVER_WORKER_REPLICAS',
  ]) {
    expect(widthOf(wider), wider).toBeGreaterThan(plain);
  }

  // A digit is 1 / 0.8.
  expect(widthOf('1234567890123456789012345678')).toBeGreaterThanOrEqual(35);
  expect(widthOf('fill.list.trill')).toBeLessThan(plain);
  expect(widthOf('<code>server.replicas</code>')).toBe(widthOf('`server.replicas`'));
  expect(widthOf('<kbd>Ctrl</kbd>+<kbd>C</kbd>')).toBeGreaterThan(widthOf('<kbd>Ctrl+C</kbd>'));
  // Ten of 1.98 to 2.04, and of 2.92.
  expect(widthOf('漢字漢字漢字漢字漢字')).toBeGreaterThanOrEqual(21);
  expect(widthOf('🚀'.repeat(10))).toBeGreaterThanOrEqual(30);
});

it('gives no column more than ordinary cells need, whatever marks stand in one', () => {
  const columns = new Columns(1);
  columns.add(`| a |\n|--|\n| ${'`'.repeat(990)}a |`);
  expect(columns.widths()).toEqual([120]);
});

it('asks for no more than a line of text where a line can end between the characters', () => {
  const columns = new Columns(1);
  columns.add(`| a |\n|--|\n| ${'漢字'.repeat(15)} |`);
  expect(columns.widths()).toEqual([24]);
});

it('says of a cell whether its long word stands in one piece', async () => {
  const half = 'a'.repeat(30);
  const { container } = render(
    <Markdown
      source={`| A | B | C |\n|--|--|--|\n| ${half} | \`${half}${half}\` | **${half}**.${half} |`}
    />,
  );
  await vi.waitFor(() => {
    expect(container.querySelector('td')).not.toBeNull();
  });
  expect(
    [...container.querySelectorAll('td')].map((cell) => cell.getAttribute('data-ov-long')),
  ).toEqual([null, 'whole', 'pieces']);
});
