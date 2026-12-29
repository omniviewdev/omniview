import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Kit from '@omniviewdev/kit';
import { LinkProvider } from '@omniviewdev/kit';
import { createTabsStore, type TabsStore } from '../../shell';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { HostConnections } from '../../shell/connections/contracts';
import { createContributions } from '../../plugins/host/context/contributions';
import { type PluginSource } from '../../plugins/loader/pluginSource';
import { registerHostPage, type HostPageDefinition } from '../../shell/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPages';
import { createLinkHandler } from '../../plugins/host/pages/links';
import { Published } from '../../plugins/host/context/published';
import { GRAPH_PAGE } from '../route';
import {
  answerRows,
  catalogOf,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  fakeTimers,
  info,
  installDialog,
  PLUGIN,
  settle,
  wireNode,
} from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';
import type * as Api from '@omniviewdev/runtime/api';

// What the page binds is what the double of the host says of it, for the window that is mounted (`mount`).
const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));
import { createGraphDouble } from '../../testing/graphDouble';

// The columns of the answer table: the person sizes, moves and hides them, in memory only. The ids of the columns of an answer are `c0, c1, ...` of each statement, so what was chosen is a choice about that statement's table and goes with it. The table
// here is the kit's own (the editor is the one stand-in), because what is counted is what the table draws: a row that is drawn is a `ResourceRef` made.

/** The resources drawn as references since the test began: one for each row that is rendered, as a cell of the resource column is made only when its row renders. */
const drawn = vi.hoisted(() => ({ links: 0 }));
vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<typeof Kit>();
  return {
    ...kit,
    CodeEditor: (props: Kit.CodeEditorProps) => (
      <textarea
        aria-label={props.accessibleLabel}
        value={props.value}
        onChange={(event) => {
          props.onChange?.(event.target.value, { history: false });
        }}
      />
    ),
    ResourceRef: (props: Parameters<typeof kit.ResourceRef>[0]) => {
      drawn.links += 1;
      return kit.ResourceRef(props);
    },
  };
});

// jsdom lays nothing out: the table's region gets the size a browser would give it, so the rows are in view.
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
// jsdom hides a `[popover]` that no rule shows (the setup's Popover API only marks the element), and a hidden element is inaccessible to the queries: this is the rule that shows the chooser's panel.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
beforeAll(() => {
  document.head.append(shown);
});
afterAll(() => {
  shown.remove();
});
beforeEach(() => {
  drawn.links = 0;
  HTMLCanvasElement.prototype.getContext = () => null;
  vi.stubGlobal(
    'ResizeObserver',
    vi.fn(function observer() {
      return { observe: vi.fn(), unobserve: vi.fn(), disconnect: vi.fn() };
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
installDialog();

const NOW_MS = 1_700_000_000_000;
const NAMES: ReadonlyMap<string, string> = new Map([
  ['widgets', 'Widget'],
  ['sprockets', 'Sprocket'],
]);

function mount() {
  const history = createGraphDouble();
  const kinds = fakeKinds();
  const connections = fakeConnections();
  const recorded = fakeRecorded();
  const timers = fakeTimers();
  graph.use = history.bindings.use as (binding: unknown) => unknown;
  const deps: GraphPageDeps = {
    history: history.reads,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => NOW_MS, tick: () => 0 },
    timers: timers.timers,
  };
  const page: HostPageDefinition = graphPageOf({ Page: createGraphBody(deps) }, () => undefined);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  tabs.open(
    {
      route: {
        plugin: HOST_PLUGIN,
        contribution: GRAPH_PAGE,
        params: { plugin: PLUGIN, connection: 'north', view: 'query' },
      },
    },
    { how: 'new' },
  );
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const handler = createLinkHandler({
    tabs,
    platform: 'other',
    plugin: HOST_PLUGIN,
    connection: undefined,
  });
  render(
    <LinkProvider handler={handler}>
      {createElement(page.Page, {
        tabs,
        tabId,
        plugins,
        onRetry: vi.fn(),
        openPlugin: vi.fn(),
        connections: { store: connections.source } as unknown as HostConnections,
        openSettings: vi.fn(),
      })}
    </LinkProvider>,
  );
  return { history, kinds };
}

type Mounted = ReturnType<typeof mount>;

async function inQuery(): Promise<Mounted> {
  const made = mount();
  await act(async () => {
    made.history.calls.info[0]?.resolve(info());
    await settle();
  });
  await act(async () => {
    made.kinds.calls[0]?.resolve(NAMES);
    made.history.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    // Wait for the lazy Query chunk before starting the editor's DOM deadline.
    await vi.dynamicImportSettled();
  });
  await screen.findByRole('textbox', { name: 'Write a statement' });
  return made;
}

const WHOLE = 'MATCH (n) RETURN n.name, n';
const OTHER = 'MATCH (n) RETURN n.name, n LIMIT 9';

/** Three columns: a name, the resource it is of, and a note. `count` rows, `budget` the page that cut them (the answer is whole when `count` is under it). */
const answer = (count: number, cut = false) =>
  answerRows(
    [
      ['n.name', 'string'],
      ['n', 'node'],
      ['n.note', 'string'],
    ],
    Array.from({ length: count }, (_, index) => [
      { string: `w${String(index)}` },
      { node: index },
      { string: `note ${String(index)}` },
    ]),
    {
      graph: {
        nodes: Array.from({ length: count }, (_, index) =>
          wireNode('widgets', `w${String(index)}`),
        ),
        edges: [],
      },
      ...(cut ? { meta: { complete: false, truncated: ['rows'], maxRows: count } } : {}),
    },
  );

const click = async (element: HTMLElement): Promise<void> => {
  await act(async () => {
    await userEvent.setup().click(element);
  });
};

async function ran(made: Mounted, result: ReturnType<typeof answer>, text = WHOLE): Promise<void> {
  fireEvent.change(screen.getByRole('textbox', { name: 'Write a statement' }), {
    target: { value: text },
  });
  await click(screen.getByRole('button', { name: 'Run' }));
  await act(async () => {
    made.history.calls.statement.at(-1)?.resolve(result);
    await settle();
  });
}

const table = () =>
  screen.getByRole('region', { name: 'Rows of the answer' }).querySelector('table')!;
const headers = () =>
  within(table())
    .getAllByRole('columnheader')
    .map((header) => header.textContent);
const handle = (id: string) => table().querySelector<HTMLElement>(`[data-ov-resize="${id}"]`)!;
const widths = () => [...table().querySelectorAll('col')].map((col) => col.getAttribute('style'));
const columnsButton = () => screen.getByRole('button', { name: 'Columns' });

/** The Columns panel is opened and the box of `name` is pressed. */
function toggle(name: string): void {
  fireEvent.click(columnsButton());
  fireEvent.click(
    within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name }),
  );
}

describe('the columns of the answer table', () => {
  it('draws no row when a column is resized: the table commits the new width and every row stays as it was', async () => {
    const made = await inQuery();
    await ran(made, answer(3));
    const rows = drawn.links;
    expect(rows).toBeGreaterThan(0);
    const before = widths();

    act(() => {
      handle('c2').dispatchEvent(
        new KeyboardEvent('keydown', {
          key: 'ArrowRight',
          shiftKey: true,
          bubbles: true,
          cancelable: true,
        }),
      );
    });

    expect(widths()).not.toEqual(before);
    expect(drawn.links).toBe(rows);
  });

  it('hides a column from the Columns command in the toolbar, and makes no cell of it', async () => {
    const made = await inQuery();
    await ran(made, answer(3));
    expect(headers()).toEqual(['Selection', 'n.name', 'n', 'n.note']);
    const rows = drawn.links;

    toggle('n');

    expect(headers()).toEqual(['Selection', 'n.name', 'n.note']);
    expect(within(table()).getByRole('checkbox', { name: 'Select row 1' })).toBeDefined();
    // A column that is not drawn is not made: the resource column's cells were made for no row after it was hidden.
    expect(drawn.links).toBe(rows);
    expect(within(table()).queryAllByRole('link')).toEqual([]);
  });

  it('forgets the choice of columns for another statement, whose columns are its own', async () => {
    const made = await inQuery();
    await ran(made, answer(3));
    toggle('n.note');
    expect(headers()).toEqual(['Selection', 'n.name', 'n']);

    await ran(made, answer(3), OTHER);

    expect(headers()).toEqual(['Selection', 'n.name', 'n', 'n.note']);
  });

  it('keeps the columns of a run and its plan separate when both are changed', async () => {
    const made = await inQuery();
    await ran(made, answer(3));
    toggle('n.note');
    await click(screen.getByRole('radio', { name: 'Plan' }));
    await act(async () => {
      made.history.calls.statement.at(-1)?.resolve(answer(3));
      await settle();
    });
    await screen.findByRole('region', { name: 'Rows of the answer' });
    toggle('n');
    expect(headers()).toEqual(['n.name', 'n.note']);
    await click(screen.getByRole('radio', { name: 'Table' }));
    expect(headers()).toEqual(['Selection', 'n.name', 'n']);
    await click(screen.getByRole('radio', { name: 'Plan' }));
    expect(headers()).toEqual(['n.name', 'n.note']);
    expect(made.history.calls.statement).toHaveLength(2);
  });

  it('keeps the choice of columns across Load more, which reads the same statement', async () => {
    const made = await inQuery();
    await ran(made, answer(3, true));
    toggle('n.note');
    expect(headers()).toEqual(['Selection', 'n.name', 'n']);

    await click(screen.getByRole('button', { name: 'Load more' }));
    await act(async () => {
      made.history.calls.statement.at(-1)?.resolve(answer(5, true));
      await settle();
    });

    expect(table().getAttribute('aria-rowcount')).toBe('6');
    expect(headers()).toEqual(['Selection', 'n.name', 'n']);
  });

  it('offers the Columns command only while there is a table to choose the columns of', async () => {
    const made = await inQuery();
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();

    await ran(made, answer(3));
    expect(columnsButton()).toBeDefined();
  });
});
