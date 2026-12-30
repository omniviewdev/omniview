import type * as Kit from '@omniviewdev/kit';
import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import { FIRST_READ_MS, SAVE_DELAY_MS } from '../../../page/columnLayout';
import { hostWindow } from '../../../page/columnLayout/testing';
import { ColumnLayoutsContext } from '../../../page/columnLayout/useColumnLayout';
import type { PluginSource } from '../../loader/pluginSource';
import {
  ExtensionAuthority,
  type ExtensionSource,
  type ExtensionSwitches,
} from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import { ExtensionSettingsContext } from '../extensions/extensionSettingsContext';
import type { ExtensionSettings } from '../extensions/extensionSettings';
import type { HostPageProps } from '../../../shell/hostPages';
import { extensionsPage } from './ExtensionsPage';

// The columns a person chose for the Extensions page, which no plugin owns: the host keeps them under `host:extensions`. The Columns command is at the end of the page's toolbar lane, beside the search; the table draws the layout the host
// holds from its first frame, and a choice costs what the kit's table says it costs. The page's own behaviour is `ExtensionsPage.test.tsx`'s.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});
HTMLCanvasElement.prototype.getContext = () => null;

type Table = Parameters<typeof Kit.DataView<never>>[0]['table'];
const held = vi.hoisted(() => ({ tables: [] as unknown[], cells: new Map<string, number>() }));
vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<typeof Kit>();
  return {
    ...kit,
    DataView: (props: Parameters<typeof kit.DataView>[0]) => {
      if (props.table !== undefined) {
        held.tables.push(props.table);
        for (const column of props.table.columns as ReadonlyArray<Kit.DataTableColumn<never>>) {
          if (!vi.isMockFunction(column.cell)) {
            const cell = column.cell;
            vi.spyOn(column, 'cell').mockImplementation((row): ReactNode => {
              held.cells.set(column.id, (held.cells.get(column.id) ?? 0) + 1);
              return cell(row);
            });
          }
        }
      }

      return kit.DataView(props);
    },
  };
});
const lastTable = () => held.tables.at(-1) as NonNullable<Table>;
const firstTable = () => held.tables[0] as NonNullable<Table> | undefined;

// The names the document files the host's tables under: the owner of the host's own tables, a slash and the table's scope.
const SCOPE = 'host:tables/host:extensions';
const OTHER = 'host:tables/host:problems';

const point = 'owner/tabs';
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: { package: '@unit/points', version: '1.2.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const detail = {
  ...definition,
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const quiet = {
  ...definition,
  id: 'quiet',
  label: 'Quiet',
  requests: ['kind'],
} as const satisfies ExtensionOffer;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  name: string,
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: `generation-${id}`,
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    name,
  };
}

const owner = source('owner', [tabs], [], [], 'Owner');
const peer = source(
  'peer',
  [],
  [detail, quiet],
  [
    { offer: 'detail', target: point },
    { offer: 'quiet', target: point },
  ],
  'Peer',
);

const live: ExtensionSwitches = { enabled: true, disabled: new Set() };
const settings: ExtensionSettings = {
  getSnapshot: () => live,
  subscribe: () => () => undefined,
  settled: async () => undefined,
  setOfferOff: vi.fn(async () => ({ applied: true, message: '' })),
  setEnabled: vi.fn(async () => ({ applied: true, message: '' })),
};
const tabsStore = {
  getSnapshot: () => ({}),
  selectors: { tab: () => undefined },
  setPageState: vi.fn(),
} as unknown as TabsStore;
const plugins = {
  getSnapshot: () => [],
  subscribe: () => () => undefined,
} as unknown as PluginSource;

const stored = (columns: unknown) => ({
  version: 1,
  lists: {
    [SCOPE]: { columns },
    [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
  },
});
/** The person's choice: Why is off. */
const HIDING = [{ id: 'name' }, { id: 'state' }, { id: 'why', hidden: true }, { id: 'switch' }];

type Options = {
  readonly document?: unknown;
  readonly answered?: boolean;
  readonly provided?: boolean;
};

/** The window as the screen builds it: the host's store over a stand-in for the host's saved state, started with the window, and the page in a Profiler. */
async function mount({ document, answered = true, provided = true }: Options = {}) {
  const { backend, layouts } = hostWindow(document, { answered });
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, peer]);
  const commits: string[] = [];
  const props: HostPageProps = {
    tabs: tabsStore,
    tabId: 't1',
    plugins,
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
  };
  const page = (
    <ExtensionAuthorityContext.Provider value={authority}>
      <ExtensionSettingsContext.Provider value={settings}>
        <Profiler
          id="extensions"
          onRender={(_id, phase) => {
            commits.push(phase);
          }}
        >
          <extensionsPage.Page {...props} />
        </Profiler>
      </ExtensionSettingsContext.Provider>
    </ExtensionAuthorityContext.Provider>
  );
  const view = render(
    provided ? (
      <ColumnLayoutsContext.Provider value={layouts}>{page}</ColumnLayoutsContext.Provider>
    ) : (
      page
    ),
  );
  return { view, backend, layouts, authority, commits };
}

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const lane = () => screen.getByRole('group', { name: 'Search and filter Extensions' });
const trigger = () => within(lane()).getByRole('button', { name: 'Columns' });
const dialog = () => screen.getByRole('dialog', { name: 'Columns' });
const box = (name: string) => within(dialog()).getByRole<HTMLInputElement>('checkbox', { name });
const handleOf = (id: string) => {
  const handle = document.querySelector<HTMLElement>(`[data-ov-resize="${id}"]`);
  if (handle === null) {
    throw new Error(`no handle for ${id}`);
  }

  return handle;
};

// jsdom hides a `[popover]` that no rule shows (the setup's Popover API only marks the element): the rule that shows the chooser's panel.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
beforeAll(() => {
  document.head.append(shown);
});

afterAll(() => {
  shown.remove();
});

beforeEach(() => {
  held.tables.length = 0;
  held.cells.clear();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the Columns command of the Extensions page', () => {
  it('is at the end of the toolbar lane, beside the search: the labelled button, a Tab stop, closed', async () => {
    const { authority } = await mount({ document: stored(HIDING) });

    expect(
      within(lane()).getByRole('searchbox', { name: 'Search Extensions' }),
    ).toBeInTheDocument();
    expect(trigger().textContent).toBe('Columns');
    expect(trigger().closest('[data-ov-end]')).not.toBeNull();
    expect(trigger().tabIndex).toBe(0);
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    authority.dispose();
  });

  it('is not drawn in a window that keeps no choices of columns, and the page is as it was: the declared columns, no handle', async () => {
    const { authority } = await mount({ provided: false });
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
    expect(headers()).toEqual(['Extension', 'State', 'Why', 'On']);
    expect(document.querySelector('[data-ov-resize]')).toBeNull();
    authority.dispose();
  });

  it('lists the columns the table declares: the Extension and the switch of a row say they are required, and what the host holds as hidden is unchecked', async () => {
    const { authority } = await mount({ document: stored(HIDING) });
    fireEvent.click(trigger());

    expect(
      within(dialog())
        .getAllByRole('checkbox')
        .map((one) => [one.closest('label')?.textContent, (one as HTMLInputElement).checked]),
    ).toEqual([
      ['State', true],
      ['Why', false],
    ]);
    expect(within(dialog()).getAllByText('Required')).toHaveLength(2);
    authority.dispose();
  });
});

describe('the columns the host holds for the Extensions page', () => {
  it('draws them from the first frame, and calls the cell of a column that is hidden for no row', async () => {
    const { authority } = await mount({ document: stored(HIDING) });

    expect(headers()).toEqual(['Extension', 'State', 'On']);
    // The first table the page drew already held the person's choice: it was never drawn with the declared columns and then moved.
    expect(firstTable()?.layout).toEqual({
      order: ['name', 'state', 'why', 'switch'],
      hidden: ['why'],
    });
    expect(lastTable()?.layout).toEqual({
      order: ['name', 'state', 'why', 'switch'],
      hidden: ['why'],
    });
    expect(held.cells.get('name')).toBeGreaterThan(0);
    expect(held.cells.get('why')).toBeUndefined();
    authority.dispose();
  });

  it('holds the page while the first read of the host is out, and draws the declared columns, with no way to change them, when it does not answer in FIRST_READ_MS: the answer, when it comes, is applied once', async () => {
    vi.useFakeTimers();
    const { backend, authority } = await mount({ document: stored(HIDING), answered: false });
    expect(screen.queryByRole('region', { name: 'Extensions' })).toBeNull();
    expect(held.tables).toHaveLength(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(headers()).toEqual(['Extension', 'State', 'Why', 'On']);
    expect(lastTable()?.onLayoutChange).toBeUndefined();
    expect(document.querySelector('[data-ov-resize]')).toBeNull();

    act(() => {
      backend.answer();
    });
    expect(headers()).toEqual(['Extension', 'State', 'On']);
    authority.dispose();
  });
});

describe('what a choice costs the Extensions page', () => {
  it('is one commit to show or hide a column, and each row in view is drawn once, with the column that is drawn', async () => {
    const { commits, authority } = await mount({ document: stored(HIDING) });
    fireEvent.click(trigger());
    held.cells.clear();
    commits.length = 0;

    fireEvent.click(box('Why'));

    expect(commits).toEqual(['update']);
    expect(headers()).toEqual(['Extension', 'State', 'Why', 'On']);
    const rows = held.cells.get('name');
    expect(rows).toBeGreaterThan(0);
    expect(held.cells.get('why')).toBe(rows);
    authority.dispose();
  });

  it('is no row at all to give a column a width by the keys of its handle: the table commits, the rows are not drawn', async () => {
    const { commits, authority } = await mount({ document: stored(HIDING) });
    expect(lastTable()?.layout?.widths).toBeUndefined();
    held.cells.clear();
    commits.length = 0;

    const handle = handleOf('state');
    handle.focus();
    act(() => {
      handle.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }),
      );
    });

    expect(lastTable()?.layout?.widths?.state).toBeGreaterThan(196);
    expect(commits).toEqual(['update']);
    expect([...held.cells.keys()]).toEqual([]);
    authority.dispose();
  });

  it('draws no handle on the switch column: it is a control of 64 px, and the person sizes the others', async () => {
    const { authority } = await mount({ document: stored(HIDING) });
    expect(document.querySelector('[data-ov-resize="switch"]')).toBeNull();
    expect(document.querySelector('[data-ov-resize="name"]')).not.toBeNull();
    authority.dispose();
  });

  it("writes the choice once, for the scope of the page, 300 ms after the last of a burst, and leaves the other tables' lists as they were read", async () => {
    vi.useFakeTimers();
    const { backend, authority } = await mount({ document: stored(HIDING) });
    fireEvent.click(trigger());
    fireEvent.click(box('Why'));
    fireEvent.click(box('State'));
    expect(backend.swaps).toHaveLength(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });

    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [SCOPE]: {
          columns: [{ id: 'name' }, { id: 'state', hidden: true }, { id: 'why' }, { id: 'switch' }],
        },
        [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
      },
    });
    authority.dispose();
  });
});

describe('the choices persist', () => {
  it("for the page's scope, across a start of the window, and a change of another table's choices commits nothing here", async () => {
    vi.useFakeTimers();
    const first = await mount({ document: stored(HIDING) });
    fireEvent.click(trigger());
    fireEvent.click(box('Why'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    const kept = first.backend.host().value as {
      readonly lists: Readonly<Record<string, unknown>>;
    };
    first.authority.dispose();
    first.view.unmount();
    held.tables.length = 0;

    // The next start: a new window, a new store, over what the host holds.
    const next = await mount({ document: kept });
    expect(headers()).toEqual(['Extension', 'State', 'Why', 'On']);
    expect(firstTable()?.layout).toEqual({ order: ['name', 'state', 'why', 'switch'] });

    next.commits.length = 0;
    held.cells.clear();
    act(() => {
      next.backend.remote({
        version: 1,
        lists: {
          ...kept.lists,
          [OTHER]: { columns: [{ id: 'condition' }, { id: 'source', hidden: true }] },
        },
      });
    });
    expect(next.commits).toEqual([]);
    expect([...held.cells.keys()]).toEqual([]);
    next.authority.dispose();
  });
});
