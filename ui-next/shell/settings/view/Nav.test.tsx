import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { FieldState, FormStore } from '../../core/fields';
import { Nav } from './Nav';
import type { PageView } from './Page';

type Spec = {
  readonly id: string;
  readonly label: string;
  readonly keywords?: readonly string[];
  readonly help?: string;
  readonly modified?: boolean;
  readonly group?: string;
  readonly hidden?: boolean;
};

const formLike = (parts: Record<string, unknown>) => parts as FormStore;

/** The part of a form the navigation reads: the fields of a page, their sections, and a change signal. */
function formOf(fields: readonly Spec[]): FormStore {
  const state = (
    spec: Spec,
  ): Pick<FieldState, 'id' | 'label' | 'help' | 'visible' | 'modified' | 'dirty'> & {
    readonly spec: { readonly keywords: readonly string[] | undefined };
  } => ({
    id: spec.id,
    label: spec.label,
    visible: spec.hidden !== true,
    modified: spec.modified === true,
    dirty: false,
    help: spec.help ?? '',
    spec: { keywords: spec.keywords },
  });
  const sections = [
    ...new Set(fields.flatMap((spec) => (spec.group === undefined ? [] : [spec.group]))),
  ].map((group) => ({
    id: `s/${group}`,
    label: group,
    fields: fields.filter((spec) => spec.group === group).map((spec) => spec.id),
  }));
  return formLike({
    field: (id: string) => {
      const spec = fields.find((candidate) => candidate.id === id);
      return spec === undefined ? undefined : state(spec);
    },
    getSnapshot: () => ({ sections }),
    subscribeTo: () => () => undefined,
  });
}

const nothing: unknown = {};
const noSession = nothing as PageView['session'];

function page(
  id: string,
  title: string,
  branch: 'core' | 'plugins',
  extra: Partial<PageView> & { readonly specs?: readonly Spec[] } = {},
): PageView {
  const { specs = [], ...rest } = extra;
  return {
    id,
    title,
    branch,
    order: 0,
    description: '',
    keywords: [],
    pageOnly: false,
    icon: '',
    fields: specs.map((spec) => spec.id),
    form: formOf(specs),
    session: noSession,
    ...rest,
  };
}

const pages: readonly PageView[] = [
  page('appearance', 'Appearance', 'core', {
    specs: [
      {
        id: 'a.theme',
        label: 'Theme',
        group: 'Colors',
        keywords: ['dark mode'],
        help: 'Self-hosted palettes too, veiled ones included.',
        modified: true,
      },
      { id: 'a.veiled', label: 'Veiled palette', group: 'Colors', hidden: true },
    ],
  }),
  page('editor', 'Editor', 'core', { keywords: ['code'] }),
  page('editor.minimap', 'Minimap', 'core', {
    parent: 'editor',
    specs: [{ id: 'm.scale', label: 'Minimap scale' }],
  }),
  page('plugin/zeta', 'Zeta', 'plugins'),
  page('plugin/alpha', 'Alpha', 'plugins'),
  page('plugin/alpha/extra', 'Extra', 'plugins', { parent: 'plugin/alpha' }),
];

function mount(own: readonly PageView[] = pages, selected = 'appearance') {
  const onSelect = vi.fn();
  const onResult = vi.fn();
  render(
    <Nav pages={own} selected={selected} notices={[]} onSelect={onSelect} onResult={onResult} />,
  );
  return { onSelect, onResult, user: userEvent.setup() };
}

const rows = (tree: string) =>
  within(screen.getByRole('tree', { name: tree })).getAllByRole('treeitem');

describe('the settings navigation', () => {
  it('lists core pages at the top level, nests a child page under its declared parent, and has no Core node', () => {
    mount();
    expect(screen.queryByRole('treeitem', { name: 'Core' })).toBeNull();
    expect(
      rows('Settings pages').map((row) => [
        row.getAttribute('data-ov-id'),
        row.getAttribute('aria-level'),
      ]),
    ).toEqual([
      ['appearance', '1'],
      ['editor', '1'],
      ['editor.minimap', '2'],
    ]);
  });

  it('puts the plugins under a flat Plugins caption, sorted by name, with their child pages nested', () => {
    mount();
    expect(screen.getByRole('heading', { name: 'Plugins' })).toBeInTheDocument();
    expect(screen.queryByRole('treeitem', { name: 'Plugins' })).toBeNull();
    expect(
      rows('Plugin settings').map((row) => [
        row.getAttribute('data-ov-id'),
        row.getAttribute('aria-level'),
      ]),
    ).toEqual([
      ['plugin/alpha', '1'],
      ['plugin/alpha/extra', '2'],
      ['plugin/zeta', '1'],
    ]);
  });

  it('marks a page that holds a changed value, and no other', () => {
    mount();
    expect(
      rows('Settings pages')
        .filter((row) => row.querySelector('[data-ov-part="modified"]') !== null)
        .map((row) => row.getAttribute('data-ov-id')),
    ).toEqual(['appearance']);
  });

  it('follows the arrows through a tree: the page of the row that they reach is shown', async () => {
    const m = mount();
    rows('Settings pages')[0].focus();
    await m.user.keyboard('{ArrowDown}');
    expect(m.onSelect).toHaveBeenLastCalledWith('editor');
  });

  it('keeps the page on screen while Tab goes past the plugins on its way to it, and shows a plugin on Enter', async () => {
    const m = mount();
    await m.user.click(screen.getByRole('searchbox'));
    await m.user.tab();
    expect(rows('Settings pages')[0]).toHaveFocus();
    await m.user.tab();
    expect(rows('Plugin settings')[0]).toHaveFocus();
    expect(m.onSelect).not.toHaveBeenCalled();
    await m.user.keyboard('{Enter}');
    expect(m.onSelect.mock.calls.map(([id]) => id as unknown)).toEqual(['plugin/alpha']);
  });

  it('finds pages by keyword, groups, and settings by label or keyword, marks the match, and says where each is', async () => {
    const m = mount();
    const search = screen.getByRole('searchbox', { name: 'Search settings' });
    await m.user.type(search, 'code');
    expect(screen.getAllByRole('button', { name: /Editor/ })).toHaveLength(1);
    await m.user.clear(search);
    await m.user.type(search, 'dark mode');
    expect(screen.getByRole('button', { name: /Theme.*Appearance › Colors/ })).toBeInTheDocument();
    await m.user.clear(search);
    await m.user.type(search, 'colo');
    const group = screen.getByRole('button', { name: /Colors.*Appearance/ });
    expect(group.querySelector('mark')?.textContent).toBe('Colo');
    await m.user.clear(search);
    await m.user.type(search, 'scale');
    await m.user.click(screen.getByRole('button', { name: /Minimap scale.*Editor › Minimap/ }));
    expect(m.onResult).toHaveBeenCalledWith('editor.minimap', 'm.scale', expect.anything());
  });

  it('finds a setting by a word of the description it keeps', async () => {
    const m = mount();
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'self-hosted');
    expect(screen.getByRole('button', { name: /Theme.*Appearance/ })).toBeInTheDocument();
  });

  it('finds by description where the setting of that name is hidden', async () => {
    const m = mount();
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'veiled');
    expect(screen.getByRole('button', { name: /Theme.*Appearance/ })).toBeInTheDocument();
  });

  it('finds a group by its name only while one of its settings is visible', async () => {
    const m = mount(
      [
        page('network', 'Network', 'core', {
          specs: [
            { id: 'n.a', label: 'Alpha', group: 'Proxies', hidden: true },
            { id: 'n.b', label: 'Beta', group: 'Proxies', hidden: true },
            { id: 'n.c', label: 'Gamma', group: 'Timeouts' },
            { id: 'n.d', label: 'Delta', group: 'Timeouts', hidden: true },
          ],
        }),
      ],
      'network',
    );
    const search = screen.getByRole('searchbox', { name: 'Search settings' });
    await m.user.type(search, 'prox');
    expect(screen.queryByRole('button', { name: /Proxies/ })).not.toBeInTheDocument();
    await m.user.clear(search);
    await m.user.type(search, 'timeo');
    expect(screen.getByRole('button', { name: /Timeouts.*Network/ })).toBeInTheDocument();
  });

  it('opens a group result on its first visible setting, and tells a page and a group of one name apart', async () => {
    const m = mount(
      [
        page('network', 'Network', 'core', {
          specs: [
            { id: 'n.a', label: 'Alpha', group: 'Network', hidden: true },
            { id: 'n.b', label: 'Beta', group: 'Network' },
          ],
        }),
      ],
      'network',
    );
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'netw');
    const results = screen
      .getAllByRole('button')
      .filter((button) => button.hasAttribute('data-settings-result-page'));
    expect(results).toHaveLength(2);
    for (const group of results.slice(1)) {
      await m.user.click(group);
    }

    expect(m.onResult).toHaveBeenCalledWith('network', 'n.b', expect.anything());
  });

  it('marks the result Enter would choose as the selected row, and moves the mark with the focus', async () => {
    const m = mount();
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'e');
    const results = screen
      .getAllByRole('button')
      .filter((button) => button.hasAttribute('data-settings-result-page'));
    expect(results[0]).toHaveAttribute('data-ov-chosen');
    act(() => {
      results[1]?.focus();
    });
    expect(results[0]).not.toHaveAttribute('data-ov-chosen');
    expect(results[1]).toHaveAttribute('data-ov-chosen');
  });
});
