import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement, useEffect, useRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Kit from '@omniviewdev/kit';
import { LinkProvider, MenuHost } from '@omniviewdev/kit';
import { createTabsStore, type TabsStore } from '../../shell';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { HostConnections } from '../../shell/connections/contracts';
import { createContributions } from '../../plugins/host/context/contributions';
import { type PluginSource } from '../../plugins/loader/pluginSource';
import { registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPage';
import { createLinkHandler } from '../../plugins/host/pages/links';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { Published } from '../../plugins/host/context/published';
import { createResourceLinks } from '../../plugins/host/pages/resources';
import { acme } from '../../plugins/testing';
import type { DetailPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { GRAPH_PAGE, RECORDED_AUTHORITY, requestOf, subjectKey } from '../route';
import {
  answerRows,
  catalogOf,
  COMPLETE,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  fakeTimers,
  info,
  installDialog,
  joinsAnswer,
  keyOf,
  PLUGIN,
  refusal,
  settle,
  TIP_NAMES,
  wireEdge,
  wireNode,
} from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphDouble } from '../../testing/graphDouble';
import { expectNoProse, watchTips, type TipWatch } from '@omniviewdev/runtime/ui/testing';
// Compile lazy views outside interaction deadlines. React still mounts them through
// the real lazy boundaries when the user selects them.
import './QueryCentre';
import './ResultGraph';
import './Raw';
import './Plan';

// What the page binds is what the double of the host says of it, for the window that is mounted (`mount`).
const graph = vi.hoisted(() => ({ use: undefined as typeof Api.useGraphBinding | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: <B extends Api.GraphBinding>(binding: B | undefined) => graph.use?.(binding),
}));

// The Query view of the page over a host whose every answer the test gives: what each state of a statement draws, what pressing a control does, and what the table makes of each kind of cell. The editor and the table are the kit's parts, tested in the
// kit: here they are stand-ins that show what the page gave them (the text and what it is for, the markers, the key that runs; the columns, the rows and the sort).

/** What the editor stand-in was last given to complete with: the page's completion, which the kit's editor asks at the caret. */
const offered = vi.hoisted(() => ({ completion: undefined as Kit.EditorCompletion | undefined }));

// Every tip the view sets, in whatever state a test takes it through, is a name: at most three words, and a second line only for a shortcut. The editor is the kit's, and its tips are not the page's.
let tips: TipWatch | undefined;
beforeEach(() => {
  tips = watchTips(document.body, {
    within: '[data-panes]',
    names: TIP_NAMES,
    ignore: ['textarea', '[data-ov-part="code-editor"]'],
  });
});
afterEach(() => {
  expect(tips?.stop(), 'every tip on the page is a name').toEqual([]);
});

vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<typeof Kit>();
  return {
    ...kit,
    CodeEditor: (props: Kit.CodeEditorProps) => {
      const element = useRef<HTMLTextAreaElement>(null);
      useEffect(() => {
        offered.completion = props.completion;
      }, [props.completion]);
      // What the page asks the editor to select: a new request selects that range of the text, as the editor does, and the same one is not asked twice.
      useEffect(() => {
        if (props.select !== undefined) {
          element.current?.focus();
          element.current?.setSelectionRange(props.select.start, props.select.end);
        }
      }, [props.select]);
      return (
        <textarea
          ref={element}
          aria-label={props.accessibleLabel}
          value={props.value}
          readOnly={props.readOnly}
          data-language={typeof props.language === 'string' ? props.language : props.language.id}
          data-completing={String(props.completion !== undefined)}
          data-markers={JSON.stringify(props.markers ?? null)}
          data-wrap={String(props.wrap ?? false)}
          onChange={(event) => {
            props.onChange?.(event.target.value, { history: false });
          }}
          onSelect={(event) => {
            props.onSelectionChange?.({
              start: event.currentTarget.selectionStart,
              end: event.currentTarget.selectionEnd,
            });
          }}
          onKeyDown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
              event.preventDefault();
              props.onRun?.();
            }
          }}
        />
      );
    },
    DataTable: <Row,>(props: Kit.DataTableProps<Row>) => {
      const sort = props.sort;
      const column = props.columns.find((one) => one.id === sort?.column);
      const keyOf = (row: Row) => column?.sortKey?.(row);
      const order = (a: Row, b: Row): number => {
        const [x, y] = [keyOf(a), keyOf(b)];
        const sign = sort?.direction === 'descending' ? -1 : 1;
        return x === undefined || y === undefined ? 0 : x < y ? -sign : x > y ? sign : 0;
      };

      // A window of the rows, as the kit's table draws only the rows in view; `data-rows` says how many it was given.
      const rows = (column === undefined ? props.rows : [...props.rows].sort(order)).slice(0, 600);
      return (
        <table aria-label={props.label} data-rows={props.rows.length}>
          <thead>
            <tr>
              {props.columns.map((one) => (
                <th key={one.id}>
                  {one.sortKey === undefined ? (
                    one.header
                  ) : (
                    <button
                      type="button"
                      onClick={() => {
                        props.onSortChange?.({ column: one.id, direction: 'descending' });
                      }}
                    >
                      {one.header}
                    </button>
                  )}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={props.getRowKey(row)}>
                {props.columns.map((one) => (
                  <td key={one.id}>{one.cell(row)}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      );
    },
  };
});

afterEach(() => {
  cleanup();
  graph.use = undefined;
  vi.restoreAllMocks();
});

const NOW_MS = 1_700_000_000_000;
const FORBIDDEN = {
  type: 'omniview:resource/forbidden',
  title: 'Access denied',
  status: 403,
  detail: 'The operation could not be completed.',
};
const INTERNAL = {
  type: 'omniview:internal',
  title: 'Internal error',
  status: 500,
  detail: 'The operation could not be completed.',
  requestId: 'req_41',
};
const NOT_FOUND = {
  type: 'omniview:resource/not-found',
  title: 'Not found',
  status: 404,
  detail: 'No history was found for this request.',
};
const NAMES: ReadonlyMap<string, string> = new Map([
  ['widgets', 'Widget'],
  ['sprockets', 'Sprocket'],
]);

/** The plugin of the connection, with a page that shows a widget: its own mapping of an address to a page gives one for a widget and none for any other kind. It claims gears with a page that its mapping never names. */
const WIDGET_PAGE: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/widgets',
  definition: {
    kind: 'Widget',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({
    scope: [],
    source: {
      state: { kind: 'ready' },
      view: undefined,
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
};
const ENTRIES: readonly PluginEntry[] = [
  {
    id: PLUGIN,
    name: 'Acme',
    phase: 'ready',
    contribution: acme({
      pages: {
        ...acme().pages,
        widget: WIDGET_PAGE,
        gear: { ...WIDGET_PAGE, resourceType: 'type:acme/gears' },
      },
      palette: {
        resourceTarget: ({ type, id }) =>
          type === 'widgets' ? { page: 'widget', params: { name: id } } : undefined,
      },
    }),
  },
];

/** A window with one Graph tab on `params`, over fakes, with the links of the window a page of the host is given. */
function mount(
  params: Record<string, string> = { plugin: PLUGIN, connection: 'north', view: 'query' },
) {
  const history = createGraphDouble();
  const kinds = fakeKinds();
  const connections = fakeConnections();
  const recorded = fakeRecorded();
  const timers = fakeTimers();
  graph.use = history.bindings.use;
  const deps: GraphPageDeps = {
    history: history.reads,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => NOW_MS, tick: () => 0 },
    timers: timers.timers,
  };
  const page: HostPageDefinition = graphPageOf({ Page: createGraphBody(deps) }, () => undefined);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => ENTRIES, subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  tabs.open({ route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params } }, { how: 'new' });
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const handler = createLinkHandler({
    tabs,
    platform: 'other',
    plugin: HOST_PLUGIN,
    connection: undefined,
    resources: createResourceLinks({ tabs, plugins, platform: 'other' }),
  });
  const draw = () =>
    render(
      <MenuHost>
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
        </LinkProvider>
      </MenuHost>,
    );
  let mounted = draw();
  const reload = async () => {
    mounted.unmount();
    expect(history.bindings.held()).toEqual([]);
    tabs.reload(tabId);
    mounted = draw();
    await act(async () => {
      history.calls.info.at(-1)?.resolve(info());
      await settle();
    });
  };

  const route = () => {
    const held = tabs.getSnapshot().tabs[tabId]?.location.route;
    return held === undefined || held.kind === 'extension-view' ? {} : held.params;
  };

  return { history, kinds, timers, tabs, route, reload };
}

type Mounted = ReturnType<typeof mount>;

/** The page is on the Query view, the history is on, the kinds are known, and the list of what is recorded is read. */
async function inQuery(
  params?: Record<string, string>,
  catalog = catalogOf(),
  names: ReadonlyMap<string, string> = NAMES,
): Promise<Mounted> {
  const made = mount(params);
  await act(async () => {
    made.history.calls.info[0]?.resolve(info());
    await settle();
  });
  await act(async () => {
    made.kinds.calls[0]?.resolve(names);
    made.history.calls.catalog[0]?.resolve(catalog);
    await settle();
    // Wait for the lazy Query chunk before starting the editor's DOM deadline.
    await vi.dynamicImportSettled();
  });
  await screen.findByRole('textbox', { name: 'Write a statement' });
  return made;
}

const editor = (): HTMLTextAreaElement =>
  screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Write a statement' });

function write(text: string): void {
  fireEvent.change(editor(), { target: { value: text } });
}

/** The statement is written and run, and the host answers with `answer` (or fails with it). */
async function ran(
  made: Mounted,
  answer:
    | Parameters<Mounted['history']['calls']['statement'][number]['resolve']>[0]
    | { readonly failure: unknown },
  text = 'MATCH (n) RETURN n.name LIMIT 5',
): Promise<void> {
  write(text);
  await act(async () => {
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run' }));
  });
  await act(async () => {
    if ('failure' in answer) {
      made.history.calls.statement.at(-1)?.reject(answer.failure);
    } else {
      made.history.calls.statement.at(-1)?.resolve(answer);
    }

    await settle();
  });
}

const result = () => within(screen.getByRole('region', { name: 'Result of the statement' }));

const NAME_ROWS = answerRows(
  [['n.name', 'string']],
  [[{ string: 'w1' }], [{ string: 'w3' }], [{ string: 'w2' }]],
);

/** No sentence on the surface, and every tip a name: the limit of the rest of the page. The editor holds the person's own text, and is not read. */
const noProse = (): void => {
  // The names of the statement tabs are the first words of the person's own statements: data, as the text of the editor is.
  expectNoProse(document.body, {
    ignore: ['textarea', '[data-graph-part="statement-tabs"]'],
    tips: true,
    names: TIP_NAMES,
  });
};

// The dialog that asks before an example replaces text is a native one, which the test environment has no `showModal` for.
installDialog();

describe('the views of the page', () => {
  it('has Query beside Explore and History, and choosing it writes it into the route and leaves two panes: what is recorded, and the statement', async () => {
    const made = mount({ plugin: PLUGIN, connection: 'north' });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Explore',
      'History',
      'Query',
    ]);
    expect(screen.getByRole('complementary', { name: 'Details' })).toBeDefined();

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('tab', { name: 'Query' }));
    });

    expect(made.route()).toMatchObject({ view: 'query' });
    expect(screen.getByRole('complementary', { name: 'What is recorded' })).toBeDefined();
    expect(screen.getByRole('region', { name: 'Statements over the history' })).toBeDefined();
    expect(screen.queryByRole('complementary', { name: 'Details' })).toBeNull();
  });
});

describe('the statement and its toolbar', () => {
  it('is an editor of the statement language, named for what it takes, read-only is said, and nothing can be run or cancelled before something is written and run', async () => {
    await inQuery();

    expect(editor().dataset.language).toBe('graph-statement');
    expect(editor().dataset.completing).toBe('true');
    expect(screen.getByText('Read-only')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Run' }).getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByRole('button', { name: 'Run' })).toHaveAccessibleDescription(
      'Empty statement',
    );
    expect(screen.getByRole('button', { name: 'Run' }).getAttribute('data-ov-tip')).toMatch(
      /^Run\n(⌘↵|Ctrl\+Enter)$/u,
    );
    expect(
      screen.getByRole('button', { name: 'Run' }).getAttribute('data-ov-tip-shortcut'),
    ).toMatch(/^(⌘↵|Ctrl\+Enter)$/u);
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(result().getByText('Run a statement')).toBeDefined();
  });

  it('wraps long lines to the width of the editor, so that a long statement is read whole and does not scroll sideways', async () => {
    await inQuery();

    expect(editor().dataset.wrap).toBe('true');
  });

  it('runs what is written for the connection of the page, as of now, when the button is pressed or Command or Control and Enter is', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN n.name LIMIT 5');
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Run' }));
    });
    expect(made.history.calls.statement.map((call) => call.request)).toEqual([
      {
        target: { pluginID: PLUGIN, route: { connection: 'north' } },
        text: 'MATCH (n) RETURN n.name LIMIT 5',
        at: '',
        explain: false,
        maxRows: 500,
      },
    ]);

    fireEvent.keyDown(editor(), { key: 'Enter', ctrlKey: true });
    fireEvent.keyDown(editor(), { key: 'Enter', metaKey: true });
    expect(made.history.calls.statement).toHaveLength(3);
  });

  it('says it is running, and cancelling says it was cancelled, with the way to run it again', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN n LIMIT 1');
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Run' }));
    });
    expect(result().getByText('Running…')).toBeDefined();

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel' }));
    });
    expect(made.history.calls.statement[0]?.cancelled()).toBe(true);
    expect(result().getByText('Cancelled')).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(result().getByRole('button', { name: 'Run again' }));
    });
    expect(made.history.calls.statement).toHaveLength(2);
  });

  it('reads as of now when the page shows now, and offers the time shown or now when it shows a past time, and the choice is what is sent', async () => {
    const made = await inQuery({
      plugin: PLUGIN,
      connection: 'north',
      view: 'query',
      at: '1500000',
    });
    const select = screen.getByRole('combobox', { name: 'Time to read' });
    expect(
      within(select)
        .getAllByRole('option')
        .map((option) => option.textContent),
    ).toEqual([expect.stringMatching(/^As of /u), 'Now']);

    write('MATCH (n) RETURN n LIMIT 1');
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Run' }));
    });
    expect(made.history.calls.statement[0]?.request.at).toBe('1500000');

    await act(async () => {
      await userEvent.setup().selectOptions(select, 'Now');
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Run' }));
    });
    expect(made.history.calls.statement[1]?.request.at).toBe('');
  });

  it('says it reads as of now, without a choice, when the page shows now', async () => {
    await inQuery();

    expect(screen.getByText('Now')).toBeDefined();
    expect(screen.queryByRole('combobox', { name: 'Time to read' })).toBeNull();
  });
});

describe('the editor of the statement', () => {
  /** What the page's completion offers at the caret of `marked` (`§` stands for it), as the labels of the items in the order the editor lists them. */
  async function offers(marked: string): Promise<string[]> {
    const offset = marked.indexOf('§');
    const items = await offered.completion?.({
      text: marked.slice(0, offset) + marked.slice(offset + 1),
      offset,
    });
    return (items ?? []).map((item) => item.label);
  }

  it('offers the kinds the history recorded by the names the plugin gives them, the relationships and the label keys, made of what the page has read, with nothing asked of the host and no timer', async () => {
    const made = await inQuery();
    const reads = () => [
      ...Object.values(made.history.calls).map((calls) => calls.length),
      made.kinds.calls.length,
    ];
    const before = reads();
    const timers = vi.spyOn(globalThis, 'setTimeout');

    expect(await offers('MATCH (n:§')).toEqual(['Sprocket', 'Widget']);
    expect(await offers('MATCH (n)-[r:§')).toEqual(['owns', 'runs_on']);
    expect(await offers('MATCH (n) RETURN n.labels.§')).toEqual(['app']);
    expect(await offers('CALL graph.§')).toContain('find');
    expect(reads()).toEqual(before);
    expect(timers).not.toHaveBeenCalled();
  });

  it('puts a kind in the statement as the token the history stores it by, in backticks, beside the name, and says how many there are', async () => {
    await inQuery();
    const items = await offered.completion?.({ text: 'MATCH (n:', offset: 9 });

    expect(items?.map((item) => [item.label, item.detail, item.description, item.insert])).toEqual([
      ['Sprocket', 'sprockets', '3', '`sprockets`'],
      ['Widget', 'widgets', '12', '`widgets`'],
    ]);
  });

  it('lists first, after the colon of a relationship, the types that join the kind of its node, once the history has said how kinds are joined, and by count before', async () => {
    const made = await inQuery();
    expect(await offers('MATCH (n:`sprockets`)-[r:§')).toEqual(['owns', 'runs_on']);

    await act(async () => {
      made.history.calls.joins[0]?.resolve(
        joinsAnswer([['runs_on', 'sprockets', 'widgets', false, 2]]),
      );
      await settle();
    });
    expect(await offers('MATCH (n:`sprockets`)-[r:§')).toEqual(['runs_on', 'owns']);
  });

  it('offers after `labels.` the keys the kind of the variable carries once the history has said which kinds carry which, and every key of the catalog before', async () => {
    const made = await inQuery(
      undefined,
      catalogOf({
        labelKeys: [
          { name: 'app', count: 10 },
          { name: 'tier', count: 4 },
        ],
      }),
    );
    expect(await offers('MATCH (n:`sprockets`) RETURN n.labels.§')).toEqual(['app', 'tier']);

    await act(async () => {
      made.history.calls.carriers[0]?.resolve(
        answerRows(
          [
            ['kind', 'string'],
            ['label', 'string'],
            ['count', 'integer'],
          ],
          [[{ string: 'sprockets' }, { string: 'tier' }, { int: 3 }]],
        ),
      );
      await settle();
    });
    expect(await offers('MATCH (n:`sprockets`) RETURN n.labels.§')).toEqual(['tier']);
  });

  it('offers after `AS OF` now, the time the page shows when it shows a past one, and where the history starts', async () => {
    await inQuery();
    expect(await offers('AS OF §')).toEqual(['now()', "'1970-01-01T00:00:01Z'"]);

    cleanup();
    await inQuery({ plugin: PLUGIN, connection: 'north', view: 'query', at: '1500000' });
    expect(await offers('AS OF §')).toEqual([
      'now()',
      "'1970-01-01T00:00:01.500Z'",
      "'1970-01-01T00:00:01Z'",
    ]);
  });

  it('says no sentence on the view while the list of a kind is open to be asked for', async () => {
    await inQuery();
    await offers('MATCH (n:§');

    noProse();
  });
});

describe('what is recorded, beside the statement', () => {
  it('lists the kinds, the relationships and the label keys with how many of each, and draws no sentence about the counts', async () => {
    await inQuery();
    const pane = within(screen.getByRole('complementary', { name: 'What is recorded' }));

    expect(pane.queryByText('Counts are for now.')).toBeNull();
    expect(
      within(pane.getByRole('list', { name: 'Kinds' }))
        .getAllByRole('listitem')
        .map((row) => row.textContent),
    ).toEqual([expect.stringContaining('Sprocket'), expect.stringContaining('Widget')]);
    expect(
      within(pane.getByRole('list', { name: 'Kinds' })).getAllByRole('listitem')[1]?.textContent,
    ).toContain('12');
    expect(
      within(pane.getByRole('list', { name: 'Kinds' }))
        .getAllByRole('listitem')[1]
        ?.querySelector('[data-ov-part="count-box"]'),
    ).toHaveTextContent('12');
    expect(
      pane.getByRole('button', { name: /^Kinds/u }).querySelector('[data-ov-part="count-box"]'),
    ).toHaveTextContent('2');
  });

  it('puts an example in the editor in place of what is there, and the statement can then be run', async () => {
    await inQuery();
    const pane = within(screen.getByRole('complementary', { name: 'What is recorded' }));
    await act(async () => {
      await userEvent.setup().click(pane.getByRole('button', { name: /List Widget/u }));
    });

    expect(editor().value).toBe('MATCH (n:`widgets`) RETURN n.name AS name, n.scope AS scope');
    expect(screen.getByRole('button', { name: 'Run' }).getAttribute('aria-disabled')).toBeNull();
  });

  it('offers what follows a relationship once the history has said how the kinds are joined, and not before: an example that may read nothing is not offered', async () => {
    const made = await inQuery();
    const pane = () => within(screen.getByRole('complementary', { name: 'What is recorded' }));
    expect(pane().queryByRole('button', { name: /^Joins of|Resources joined by/u })).toBeNull();

    await act(async () => {
      made.history.calls.joins[0]?.resolve(
        joinsAnswer([['owns', 'sprockets', 'widgets', false, 7]]),
      );
      await settle();
    });
    expect(pane().getByRole('button', { name: /Joins of Sprocket/u })).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(pane().getByRole('button', { name: /Resources joined by/u }));
    });

    expect(editor().value).toBe('MATCH (a:`sprockets`)-[r:`owns`]-(b:`widgets`) RETURN r');
  });

  it('offers the example of a label once the history has said which kinds carry the key, starts it from one of them, and does not offer it before: a label that is read from no kind may be read from none', async () => {
    const made = await inQuery();
    const pane = () => within(screen.getByRole('complementary', { name: 'What is recorded' }));
    expect(pane().queryByRole('button', { name: /label “/u })).toBeNull();

    await act(async () => {
      made.history.calls.carriers[0]?.resolve(
        answerRows(
          [
            ['kind', 'string'],
            ['label', 'string'],
            ['count', 'integer'],
          ],
          [
            [{ string: 'widgets' }, { string: 'app' }, { int: 6 }],
            [{ string: 'sprockets' }, { string: 'app' }, { int: 3 }],
          ],
        ),
      );
      await settle();
    });
    expect(pane().getByRole('button', { name: /Sprocket label “app”/u })).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(pane().getByRole('button', { name: /label “/u }));
    });

    expect(editor().value).toBe(
      'MATCH (n:`sprockets`) WHERE n.labels.`app` IS NOT NULL RETURN n.name AS name, n.scope AS scope, n.labels.`app` AS value',
    );
  });

  it('says it is reading, and says it failed with a way to read again', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    expect(screen.getByText('Reading…')).toBeDefined();

    await act(async () => {
      made.history.calls.catalog[0]?.reject(INTERNAL);
      await settle();
    });
    expect(screen.getByText('Not read')).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    });
    expect(made.history.calls.catalog).toHaveLength(2);
  });

  it('keeps the last list and says the read after it failed, when the person comes back to the view and the list is read again', async () => {
    // A resource is centred, so that Explore is not the first open, which reads what is recorded for its own map.
    const made = await inQuery({
      plugin: PLUGIN,
      connection: 'north',
      view: 'query',
      resource: keyOf({ provider: PLUGIN, authority: 'a', type: 'widgets', scope: [], id: 'w1' }),
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('tab', { name: 'Explore' }));
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('tab', { name: 'Query' }));
    });
    await act(async () => {
      made.history.calls.catalog[1]?.reject(INTERNAL);
      await settle();
    });
    const pane = within(screen.getByRole('complementary', { name: 'What is recorded' }));

    expect(pane.getByRole('img', { name: /^Out of date/u })).toHaveAccessibleDescription(
      expect.stringContaining('couldn’t be read again'),
    );
    expect(pane.getByRole('list', { name: 'Kinds' })).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(pane.getByRole('button', { name: 'Try again' }));
    });
    expect(made.history.calls.catalog).toHaveLength(3);
  });

  it('marks a list that was cut, a kind that was not observed, and what is not recorded, and says none of it in a sentence', async () => {
    await inQuery(
      undefined,
      catalogOf({
        truncation: { truncated: true, causes: ['rows'] },
        coverage: { ...COMPLETE, partial: true },
      }),
    );
    const pane = within(screen.getByRole('complementary', { name: 'What is recorded' }));

    expect(pane.getByRole('img', { name: /^Cut/u })).toHaveAccessibleDescription(
      expect.stringContaining('The list holds the first 2: more are recorded.'),
    );
    expect(pane.getByRole('img', { name: /^Partly observed/u })).toHaveAccessibleDescription(
      expect.stringContaining('Part of what is recorded was not observed'),
    );
    expect(pane.getByRole('img', { name: /^Not recorded/u })).toHaveAccessibleDescription(
      expect.stringContaining('Not recorded yet: selects.'),
    );
  });
});

describe('what came of a statement', () => {
  it('is a table of the answer: its columns, its rows in the order the statement gave them, and a sort the person chooses, which is of that answer only', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    const rows = () =>
      within(result().getByRole('table', { name: 'Rows of the answer' }))
        .getAllByRole('row')
        .slice(1)
        .map((row) => row.textContent);

    expect(rows()).toEqual(['w1', 'w3', 'w2']);
    await act(async () => {
      await userEvent.setup().click(result().getByRole('button', { name: 'n.name' }));
    });
    expect(rows()).toEqual(['w3', 'w2', 'w1']);

    await ran(made, NAME_ROWS);
    expect(rows()).toEqual(['w1', 'w3', 'w2']);
  });

  it('is a line under it: how many rows, when it was read and how long it took, and no mark when nothing is left out', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    const line = within(screen.getByRole('group', { name: 'Statement result' }));

    expect(line.getByText('3')).toBeDefined();
    expect(line.getByText('rows')).toBeDefined();
    expect(line.queryByRole('img')).toBeNull();
    expect(
      within(screen.getByRole('group', { name: 'Statement read' })).getByText('0 ms'),
    ).toBeDefined();
  });

  it('says a statement that matched nothing ran and matched nothing, and says so differently when the answer is not complete', async () => {
    const made = await inQuery();
    await ran(made, answerRows([['n.name', 'string']], []));
    expect(result().getByText('No match')).toBeDefined();
    expect(
      result().getByText('The statement ran, and nothing matched.').closest('[hidden]'),
    ).not.toBeNull();

    await ran(
      made,
      answerRows([['n.name', 'string']], [], { meta: { complete: false, truncated: ['scan'] } }),
    );
    expect(
      result()
        .getByText(
          'Nothing was found in what could be read. The answer is not complete, so something may match.',
        )
        .closest('[hidden]'),
    ).not.toBeNull();
  });

  it('says what an answer leaves out, under the table: the count says it was cut (`1+`, with what cut it for a tip, and no glyph beside it), what was not observed, and the statement’s own LIMIT as a token beside the count', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n.name', 'string']], [[{ string: 'w1' }]], {
        meta: {
          complete: false,
          truncated: ['rows'],
          partial: true,
          unobserved: [{ connection: 'e1', type: 'widgets', scope: '' }],
          unobservedTotal: 1,
          limitReached: true,
        },
      }),
    );

    const line = within(screen.getByRole('group', { name: 'Statement result' }));
    const count = line.getByText('1+').closest('[data-ov-part="item"]');
    expect(count?.getAttribute('data-ov-tone')).toBe('warning');
    expect(count?.getAttribute('data-ov-tip')).toBe('Row limit');
    expect(line.queryByRole('img', { name: /^Cut/u })).toBeNull();
    expect(line.getByRole('img', { name: /^Not observed/u })).toHaveAccessibleDescription(
      expect.stringContaining('Widget was not observed for part of the time'),
    );
    expect(line.queryByRole('img', { name: /^Limit/u })).toBeNull();
    expect(screen.getByRole('button', { name: 'LIMIT 5' }).getAttribute('data-ov-tip')).toBe(
      'Select clause',
    );
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('says no mark of the time shown not being applied: the statement’s own time is in the toolbar, and the line under the result says the time the answer read', async () => {
    const made = await inQuery({
      plugin: PLUGIN,
      connection: 'north',
      view: 'query',
      at: '1500000',
    });
    await ran(
      made,
      answerRows([['n.name', 'string']], [[{ string: 'w1' }]], { meta: { live: true } }),
    );

    expect(screen.queryByRole('img', { name: /^Time not applied/u })).toBeNull();
    expect(
      within(screen.getByRole('group', { name: 'Statement read' })).getByText(/^Now, /u),
    ).toBeDefined();
  });

  it('is a refusal with where the statement is wrong: the place in words, the host’s message, and a marker in the editor that goes at the first edit', async () => {
    const made = await inQuery();
    await ran(made, refusal('Expected RETURN.', 2, 1), 'MATCH (n)\nRETRUN n');

    expect(result().getByText('Refused')).toBeDefined();
    expect(result().getByText('Line 2:1. Expected RETURN.')).toBeDefined();
    expect(JSON.parse(editor().dataset.markers ?? 'null')).toEqual([
      {
        startLineNumber: 2,
        startColumn: 1,
        endColumn: 2,
        severity: 'error',
        message: 'Expected RETURN.',
      },
    ]);

    write('MATCH (n)\nRETURN n');
    expect(JSON.parse(editor().dataset.markers ?? 'null')).toEqual([]);
    expect(screen.getByRole('img', { name: /^Edited/u })).toHaveAccessibleDescription(
      expect.stringContaining('The statement was edited after it ran.'),
    );
    expect(result().getByText('Line 2:1. Expected RETURN.')).toBeDefined();
  });

  it('is a refusal that names no place, in the host’s words alone', async () => {
    const made = await inQuery();
    await ran(made, refusal('The statement is not valid.', 0, 0));

    expect(result().getByText('The statement is not valid.')).toBeDefined();
    expect(JSON.parse(editor().dataset.markers ?? 'null')).toEqual([]);
  });

  it('is a denial for a refusal of the class FORBIDDEN, said as that and not as a failure', async () => {
    const made = await inQuery();
    await ran(made, { failure: FORBIDDEN });

    expect(result().getByText('Not allowed')).toBeDefined();
    expect(result().queryByText('Run failed')).toBeNull();
  });

  it('is a failure in the host’s words with the details a person reports, and a way to run it again: also what the host says of an answer that breaks what its seam says, which it says as it says every internal fault', async () => {
    const made = await inQuery();
    await ran(made, { failure: INTERNAL });

    expect(result().getByText('Run failed')).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(result().getByRole('button', { name: 'Details' }));
    });
    expect(result().getByText('The operation could not be completed.')).toBeDefined();
    expect(result().getByText('req_41')).toBeDefined();
    expect(result().queryByRole('table')).toBeNull();
    await act(async () => {
      await userEvent.setup().click(result().getByRole('button', { name: 'Run again' }));
    });
    expect(made.history.calls.statement).toHaveLength(2);
  });

  it('is a failure, not a denial, for an error that is of no class of the host', async () => {
    const made = await inQuery();
    await ran(made, { failure: new Error('Forbidden by the audit policy') });

    expect(result().getByText('Run failed')).toBeDefined();
    expect(result().queryByText('Not allowed')).toBeNull();
  });

  it('says the answer cannot be shown, and draws none of it, when it is not what the history says an answer is', async () => {
    const made = await inQuery();
    await ran(made, {
      envelopeVersion: 3,
      envelope: {
        version: 3,
        columns: [],
        rows: [[{ node: 9 }]],
        graph: { nodes: [], edges: [] },
        meta: {},
      },
      diagnostic: null,
      skipped: [],
    });

    expect(result().getByText('Answer unreadable')).toBeDefined();
    expect(result().queryByRole('table')).toBeNull();
  });

  it('refuses an unknown version without repeating it', async () => {
    const made = await inQuery();
    await ran(made, {
      envelopeVersion: 7,
      envelope: { version: 7 },
      diagnostic: null,
      skipped: [],
    });

    expect(result().getByText('Unknown answer form')).toBeDefined();
    expect(
      result().getByText('This version of Omniview can’t read the statement answer.'),
    ).toBeDefined();
    expect(result().queryByText(/form 7/u)).toBeNull();
  });

  it('says there is no history for a time before it starts, and offers to read now, which runs the statement as of now', async () => {
    const made = await inQuery({
      plugin: PLUGIN,
      connection: 'north',
      view: 'query',
      at: '500000',
    });
    await ran(made, { failure: NOT_FOUND });

    expect(result().getByText(/^History starts /u)).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(result().getByRole('button', { name: 'Read now' }));
    });
    expect(made.history.calls.statement).toHaveLength(2);
    expect(made.history.calls.statement[1]?.request.at).toBe('');
  });
});

describe('a name of a kind that the page says and the history does not', () => {
  const EMPTY = answerRows([['n.name', 'string']], []);
  const press = async (name: string) => {
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name }));
    });
  };

  it('is said when nothing matched, with the token as a statement writes it; the text is left as it is until the person asks, and then it is the statement with the token, run by no one', async () => {
    const made = await inQuery();
    await ran(made, EMPTY, 'MATCH (n:Widget) RETURN n.name LIMIT 5');

    expect(
      screen
        .getByText(
          /The statement says “Widget”, which is how this page names a kind\. A statement names it by its token, `widgets`\./u,
        )
        .closest('[hidden]'),
    ).not.toBeNull();
    expect(editor().value).toBe('MATCH (n:Widget) RETURN n.name LIMIT 5');

    await press('Use `widgets`');

    expect(editor().value).toBe('MATCH (n:`widgets`) RETURN n.name LIMIT 5');
    expect(made.history.calls.statement).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Use `widgets`' })).toBeNull();
    expect(screen.getByRole('img', { name: /^Edited/u })).toBeDefined();
  });

  it('runs with the token the history knows, and the note is gone when it answers with rows', async () => {
    const made = await inQuery();
    await ran(made, EMPTY, 'MATCH (n:Widget) RETURN n.name LIMIT 5');
    await press('Use `widgets`');
    await ran(made, NAME_ROWS, editor().value);

    expect(made.history.calls.statement.at(-1)?.request.text).toBe(
      'MATCH (n:`widgets`) RETURN n.name LIMIT 5',
    );
    expect(screen.queryByRole('button', { name: /^Use / })).toBeNull();
    expect(result().getByRole('table')).toBeDefined();
  });

  it('offers each of the kinds that share the name as a button of its own, and puts in the one that is chosen', async () => {
    const names = new Map([
      ['acme.example/reports', 'Report'],
      ['beta.example/reports', 'Report'],
    ]);
    const made = await inQuery(
      undefined,
      catalogOf({
        types: [
          { name: 'acme.example/reports', count: 4 },
          { name: 'beta.example/reports', count: 2 },
        ],
      }),
      names,
    );
    await ran(made, EMPTY, 'MATCH (n:Report) RETURN n.name');

    expect(
      screen
        .getByText(
          /The statement says “Report”, which is how this page names more than one kind\./u,
        )
        .closest('[hidden]'),
    ).not.toBeNull();
    expect(
      screen.getAllByRole('button', { name: /^Use / }).map((button) => button.textContent),
    ).toEqual(['Use `acme.example/reports`', 'Use `beta.example/reports`']);

    await press('Use `beta.example/reports`');
    expect(editor().value).toBe('MATCH (n:`beta.example/reports`) RETURN n.name');
  });

  it('is not said for a name the history knows, or for an answer that holds rows', async () => {
    const made = await inQuery();
    await ran(made, EMPTY, 'MATCH (n:widgets) RETURN n.name');
    expect(screen.queryByRole('button', { name: /^Use / })).toBeNull();

    await ran(made, NAME_ROWS, 'MATCH (n:Widget) RETURN n.name');
    expect(screen.queryByRole('button', { name: /^Use / })).toBeNull();
  });
});

describe('the cells of an answer', () => {
  const cells = (
    columns: ReadonlyArray<readonly [string, string]>,
    row: readonly unknown[],
    graph?: Parameters<typeof answerRows>[2],
  ) => answerRows(columns, [row], graph);

  it('make a resource a reference to it, its kind and its name, and a link to the page that shows it when the answer was read now, and opening it opens that page', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('widgets', 'w1')], edges: [] },
      }),
    );
    const link = result().getByRole('link', { name: 'Widget w1' });

    expect(link.getAttribute('href')).toBe(`#/${PLUGIN}/widget?name=w1&connection=north`);
    expect(within(link.closest('td') ?? document.body).getByText('(checkout)')).toBeDefined();

    await act(async () => {
      await userEvent.setup().click(link);
    });
    const now = made.tabs.getSnapshot();
    expect(now.active === null ? undefined : now.tabs[now.active]?.location.route).toMatchObject({
      plugin: PLUGIN,
      contribution: 'widget',
      params: { name: 'w1', connection: 'north' },
    });
  });

  it('link a resource of a kind the plugin maps to none and claims no page for to the page of the host', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('sprockets', 's1')], edges: [] },
      }),
    );

    expect(result().getByRole('link', { name: 'Sprocket s1' }).getAttribute('href')).toBe(
      `#/${PLUGIN}/omniview.schema-object?type=sprockets&id=s1&scope.region=%3Dcheckout&connection=north`,
    );
  });

  it('say that no page shows a resource of a kind the plugin claims and maps to none, and make it no link', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('gears', 's1')], edges: [] },
      }),
    );
    const cell = result().getByText('s1').closest('td');

    expect(cell?.querySelector('a')).toBeNull();
    expect(within(cell ?? document.body).getByRole('img', { name: 'No page' })).toBeDefined();
  });

  it('open a closed version where it began, even when the history statement ran at Now', async () => {
    const made = await inQuery();
    const version = { ...wireNode('widgets', 'w1'), to: '1794883200000000' };
    await ran(
      made,
      cells([['version', 'node']], [{ node: 0 }], { graph: { nodes: [version], edges: [] } }),
    );
    await click(result().getByRole('link', { name: 'Widget w1' }));
    expect(made.route()).toMatchObject({ plugin: PLUGIN, connection: 'north', at: version.from });
    expect(made.history.calls.neighbourhood[0]?.request).toMatchObject({
      at: version.from,
      target: { reference: { address: { type: 'widgets', id: 'w1' } } },
    });
  });

  it('open the Explore view of the Graph page on a resource, at the instant of an answer that was read as of one', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('widgets', 'w1')], edges: [] },
        meta: { live: false, asOf: '1794787200000000' },
      }),
    );
    const link = result().getByRole('link', { name: 'Widget w1' });
    const { request, ignored } = requestOf(
      Object.fromEntries(new URLSearchParams(link.getAttribute('href')?.split('?')[1] ?? '')),
    );

    expect(ignored).toEqual([]);
    expect(request).toMatchObject({
      plugin: PLUGIN,
      connection: 'north',
      at: '1794787200000000',
      view: 'explore',
    });
    expect(subjectKey(request)).toBe(
      keyOf({
        provider: PLUGIN,
        authority: RECORDED_AUTHORITY,
        type: 'widgets',
        scope: [{ dimension: 'region', value: 'checkout' }],
        id: 'w1',
      }),
    );

    await act(async () => {
      await userEvent.setup().click(link);
    });
    expect(made.route()).toMatchObject({
      plugin: PLUGIN,
      connection: 'north',
      at: '1794787200000000',
    });
    expect(made.route()).not.toHaveProperty('view');
    expect(made.history.calls.neighbourhood[0]?.request.target.reference?.address).toMatchObject({
      provider: PLUGIN,
      type: 'widgets',
      id: 'w1',
    });
  });

  it('say a label recorded by name only in its own words, whether it stands alone or is in a list, and a missing value by what is missing', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells(
        [
          ['token', 'label'],
          ['missing', 'label'],
          ['plain', 'string'],
          ['list', 'list'],
        ],
        [{ withheld: true }, null, null, { list: [{ string: 'a' }, { withheld: true }] }],
      ),
    );
    const table = within(result().getByRole('table'));

    expect(table.getByRole('img', { name: 'Value not kept' })).toBeDefined();
    expect(table.getByRole('img', { name: 'No label' })).toBeDefined();
    expect(table.getByRole('img', { name: 'No value' })).toBeDefined();
    expect(table.getByText('[a, Recorded by name only]')).toBeDefined();
  });

  it('say a relationship as a sentence in the sense it reads, and a value this version cannot show as that', async () => {
    const made = await inQuery();
    const owns = wireEdge(1, 0, { type: 'runs_on', sense: 'inverse' });
    await ran(
      made,
      cells(
        [
          ['r', 'edge'],
          ['x', 'any'],
        ],
        [{ edge: 0 }, { interval: 'P1D' }],
        {
          graph: { nodes: [wireNode('widgets', 'w1'), wireNode('sprockets', 's1')], edges: [owns] },
        },
      ),
    );
    await click(screen.getByRole('radio', { name: 'Table' }));
    const table = within(result().getByRole('table'));

    expect(table.getByText('Sprocket s1 runs on Widget w1', { exact: false })).toBeDefined();
    expect(table.getAllByRole('cell')[0]?.textContent).toBe(
      'Sprocket s1 (checkout) runs on Widget w1 (checkout)',
    );
    expect(table.getByRole('img', { name: 'Can’t show' })).toBeDefined();
  });

  it('say a relationship that has words in those words, once, from the resource that holds it, and one that has none by the word of its type', async () => {
    const made = await inQuery();
    const declared = wireEdge(1, 0, { type: 'owns', label: 'owned by', sense: 'inverse' });
    const plain = { ...declared, label: '' };
    await ran(
      made,
      cells(
        [
          ['declared', 'edge'],
          ['plain', 'edge'],
        ],
        [{ edge: 0 }, { edge: 1 }],
        {
          graph: {
            nodes: [wireNode('sprockets', 's1'), wireNode('widgets', 'w1')],
            edges: [declared, plain],
          },
        },
      ),
    );
    await click(screen.getByRole('radio', { name: 'Table' }));
    const table = within(result().getByRole('table'));

    expect(table.getAllByRole('cell').map((cell) => cell.textContent)).toEqual([
      'Sprocket s1 (checkout) owned by Widget w1 (checkout)',
      'Widget w1 (checkout) owns Sprocket s1 (checkout)',
    ]);
  });

  it('say where a resource is after its name, muted, so that two resources of one kind and one name are told apart, and say its kind by its token in the tip of its cell', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('widgets', 'w1', 'region=north')], edges: [] },
      }),
    );
    const north = result().getByRole('link', { name: 'Widget w1' }).closest('td')?.textContent;

    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('widgets', 'w1', 'region=south')], edges: [] },
      }),
    );
    const south = result().getByRole('link', { name: 'Widget w1' }).closest('td');

    expect(north).toBe('Widgetw1 (north)');
    expect(south?.textContent).toBe('Widgetw1 (south)');
    expect(south?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      'Kind: widgets',
    );
  });

  it('say a resource that is in no scope by its kind alone, and still say its kind token in the tip', async () => {
    const made = await inQuery();
    await ran(
      made,
      cells([['n', 'node']], [{ node: 0 }], {
        graph: { nodes: [wireNode('widgets', 'w1', '')], edges: [] },
      }),
    );
    const cell = result().getByRole('link', { name: 'Widget w1' }).closest('td');

    expect(cell?.textContent).toBe('Widgetw1');
    expect(cell?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe('Kind: widgets');
  });

  it('say where each end of a relationship is, and draw no tip on its cell', async () => {
    const made = await inQuery();
    const declared = wireEdge(1, 0, { type: 'owns', label: 'owned by', sense: 'inverse' });
    await ran(
      made,
      cells([['r', 'edge']], [{ edge: 0 }], {
        graph: {
          nodes: [
            wireNode('sprockets', 's1', 'region=north'),
            wireNode('widgets', 'w1', 'region=south'),
          ],
          edges: [declared],
        },
      }),
    );
    await click(screen.getByRole('radio', { name: 'Table' }));
    const cell = within(result().getByRole('table')).getAllByRole('cell')[0];

    expect(cell?.textContent).toBe('Sprocket s1 (north) owned by Widget w1 (south)');
    expect(cell?.querySelector('[data-ov-tip]')).toBeNull();
  });
});

describe('the times of an answer that are only bounds', () => {
  const GAP = '1794880800000000';
  const gapped = (name: string, over: Record<string, unknown> = {}) => ({
    ...wireNode('widgets', name),
    fromGap: GAP,
    ...over,
  });
  /** The sentence the history used to add to the notices of an answer, and the page never drew. */
  const GENERAL =
    'valid_from or valid_to of some versions in this answer is the time of the first complete listing after a period in which the history did not observe their type.';

  it('draw the tilde of a range after a resource found after a gap, with the range as its name and its tip, and nothing after one seen as it happened', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n', 'node']], [[{ node: 0 }], [{ node: 1 }]], {
        graph: { nodes: [gapped('w1'), wireNode('widgets', 'w2')], edges: [] },
      }),
    );
    const cells = within(result().getByRole('table')).getAllByRole('cell');

    const mark = within(cells[0] ?? document.body).getByRole('img', { name: /^Began ~ .+ – .+$/u });
    expect(mark.textContent).toBe('~');
    expect(mark.getAttribute('data-ov-tip')).toMatch(/^Began ~ .+ – .+$/u);
    expect(mark).toHaveAccessibleDescription(
      expect.stringContaining('Found after a gap in what was observed'),
    );
    expect(mark.hasAttribute('tabindex')).toBe(false);
    expect(within(cells[1] ?? document.body).queryByRole('img')).toBeNull();
  });

  it('say both ends of a relationship whose beginning and end were both found after a gap', async () => {
    const made = await inQuery();
    const owns = wireEdge(0, 1, {
      type: 'owns',
      from: '1794881640000000',
      fromGap: GAP,
      to: '1794883200000000',
      toGap: '1794882600000000',
    });
    await ran(
      made,
      answerRows([['r', 'edge']], [[{ edge: 0 }]], {
        graph: { nodes: [wireNode('widgets', 'w1'), wireNode('widgets', 'w2')], edges: [owns] },
      }),
    );
    await click(screen.getByRole('radio', { name: 'Table' }));

    const mark = within(
      within(result().getByRole('table')).getAllByRole('cell')[0] ?? document.body,
    ).getByRole('img');
    expect(mark.getAttribute('aria-label')).toMatch(/^Began ~ .+ – .+, Ended ~ .+ – .+$/u);
  });

  it('mark both the path and its row when only the relationship has a gap', async () => {
    const made = await inQuery();
    const owns = wireEdge(0, 1, {
      from: '1794881700000000',
      fromGap: GAP,
      to: '1794883200000000',
      toGap: '1794882600000000',
    });
    await ran(
      made,
      answerRows([['p', 'path']], [[{ path: { nodes: [1, 0], edges: [0] } }]], {
        graph: { nodes: [wireNode('widgets', 'w1'), wireNode('widgets', 'w2')], edges: [owns] },
      }),
    );
    await click(screen.getByRole('radio', { name: 'Table' }));
    expect(
      within(result().getByRole('table')).getByRole('img', { name: 'Times are ranges: 1' }),
    ).toBeDefined();
    expect(
      within(screen.getByRole('group', { name: 'Statement result' })).getByRole('img', {
        name: 'Times are ranges: 1',
      }),
    ).toBeDefined();
  });

  it('count how many of the resources of a list, a map or a path were found after a gap, in one mark', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['c', 'any']], [[{ list: [{ node: 0 }, { node: 1 }, { node: 2 }] }]], {
        graph: { nodes: [gapped('w1'), gapped('w2'), wireNode('widgets', 'w3')], edges: [] },
      }),
    );

    const mark = within(
      within(result().getByRole('table')).getAllByRole('cell')[0] ?? document.body,
    ).getByRole('img', { name: 'Times are ranges: 2' });
    expect(mark.textContent).toBe('~2');
  });

  it('say under the result one mark with the number of rows that hold one, and no sentence of the answer’s own', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n', 'node']], [[{ node: 0 }], [{ node: 1 }], [{ node: 2 }]], {
        graph: { nodes: [gapped('w1'), wireNode('widgets', 'w2'), gapped('w3')], edges: [] },
        meta: { notices: [GENERAL] },
      }),
    );
    const line = within(screen.getByRole('group', { name: 'Statement result' }));

    const mark = line.getByRole('img', { name: 'Times are ranges: 2' });
    expect(mark.textContent).toBe('~2');
    expect(mark).toHaveAccessibleDescription(
      expect.stringContaining('so its time is known only to lie between two moments'),
    );
    expect(line.getAllByRole('img')).toHaveLength(1);
    expect(screen.queryByText(GENERAL)).toBeNull();
    expect(document.body.textContent).not.toContain('first complete listing');
    noProse();
  });

  it('say under the result, with no number, that a time of a cell that is a bare instant is a bound when the answer says so, and nothing when it does not', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n.valid_from', 'timestamp']], [[{ time: '2026-11-17T02:14:00.000000Z' }]], {
        meta: { boundedInstants: true },
      }),
    );
    const line = within(screen.getByRole('group', { name: 'Statement result' }));

    const mark = line.getByRole('img', { name: 'Times are ranges' });
    expect(mark.textContent).toBe('~');
    expect(mark).toHaveAccessibleDescription(
      expect.stringContaining('A cell of a time can’t say which'),
    );
    noProse();

    await ran(
      made,
      answerRows([['n.valid_from', 'timestamp']], [[{ time: '2026-11-17T02:14:00.000000Z' }]]),
    );
    expect(
      within(screen.getByRole('group', { name: 'Statement result' })).queryByRole('img', {
        name: /^Times are ranges/u,
      }),
    ).toBeNull();
  });

  it('say both sentences in the description of the one mark when rows are counted and a bare instant is a bound too', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows(
        [
          ['n', 'node'],
          ['n.valid_from', 'timestamp'],
        ],
        [[{ node: 0 }, { time: '2026-11-17T02:14:00.000000Z' }]],
        { graph: { nodes: [gapped('w1')], edges: [] }, meta: { boundedInstants: true } },
      ),
    );

    const mark = within(screen.getByRole('group', { name: 'Statement result' })).getByRole('img', {
      name: 'Times are ranges: 1',
    });
    expect(mark).toHaveAccessibleDescription(
      expect.stringContaining('so its time is known only to lie between two moments'),
    );
    expect(mark).toHaveAccessibleDescription(
      expect.stringContaining('A cell of a time can’t say which'),
    );
  });

  it('are not read from an answer whose mark is not what the seam says: the whole answer is unreadable, and none of it is drawn', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n', 'node']], [[{ node: 0 }]], {
        graph: { nodes: [gapped('w1', { fromGap: '1794886200000000' })], edges: [] },
      }),
    );

    expect(result().getByText('Answer unreadable')).toBeDefined();
    expect(result().queryByRole('table')).toBeNull();
  });
});

/** `count` rows of one column, named. */
const named = (count: number) =>
  Array.from({ length: count }, (_, index) => [{ string: `w${String(index)}` }]);

/** An answer of `count` rows that the page size cut: the history says the rows are what cut it, at `budget`. */
const cutBy = (budget: number, count = budget) =>
  answerRows([['n.name', 'string']], named(count), {
    meta: { complete: false, truncated: ['rows'], maxRows: budget },
  });

const click = async (element: HTMLElement): Promise<void> => {
  await act(async () => {
    await userEvent.setup().click(element);
  });
};

describe('checking and editing a statement without running it', () => {
  it('takes the caret to the diagnostic, marks its Unicode span and drops both on an edit without replacing the answer', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    const text = 'MATCH (n)\nRETURN "𐐀", n.nme';
    write(text);
    await act(async () => {
      made.timers.advance(500);
      made.history.calls.statement[1]?.resolve({
        envelopeVersion: 0,
        envelope: null,
        skipped: [],
        diagnostic: {
          code: 'UNKNOWN_PROPERTY',
          message: 'nme',
          line: 2,
          column: 15,
          endLine: 2,
          endColumn: 18,
        },
      });
      await settle();
    });
    expect(made.history.calls.statement[1]?.request).toMatchObject({ text, explain: true });
    expect(result().getByRole('cell', { name: 'w1' })).toBeDefined();
    expect(JSON.parse(editor().dataset.markers ?? 'null')).toEqual([
      {
        startLineNumber: 2,
        startColumn: 16,
        endLineNumber: 2,
        endColumn: 19,
        severity: 'error',
        message: 'UNKNOWN_PROPERTY: nme',
      },
    ]);
    const problems = within(screen.getByRole('group', { name: 'Problems' }));
    await click(problems.getByRole('button', { name: '2:15 UNKNOWN_PROPERTY' }));
    expect(editor()).toHaveFocus();
    expect(editor().selectionStart).toBe(text.indexOf('nme'));
    expect(editor().selectionEnd).toBe(editor().selectionStart);
    noProse();
    write(text.replace('nme', 'name'));
    expect(screen.queryByRole('group', { name: 'Problems' })).toBeNull();
    expect(JSON.parse(editor().dataset.markers ?? 'null')).toEqual([]);
  });

  it('formats through More, leaves names alone and offers the recorded token after a clean check', async () => {
    const made = await inQuery();
    write('match (where:Widget) return where.name');
    await click(screen.getByRole('button', { name: 'More' }));
    await click(screen.getByRole('menuitem', { name: 'Format', hidden: true }));
    expect(editor().value).toBe('MATCH (where:Widget)\nRETURN where.name');
    await act(async () => {
      made.timers.advance(500);
      made.history.calls.statement[0]?.resolve(NAME_ROWS);
      await settle();
    });
    await click(screen.getByRole('button', { name: 'Use `widgets`' }));
    expect(editor().value).toBe('MATCH (where:`widgets`)\nRETURN where.name');
    expect(made.history.calls.statement.map(({ request }) => request.explain)).toEqual([true]);
  });

  it('applies Add LIMIT without running the replacement, including after a manual Explain', async () => {
    const made = await inQuery();
    const text = 'MATCH (w) RETURN w';
    write(text);
    fireEvent.keyDown(editor(), { key: 'Enter', shiftKey: true, ctrlKey: true });
    await act(async () => {
      made.history.calls.statement[0]?.resolve({
        envelopeVersion: 0,
        envelope: null,
        skipped: [],
        diagnostic: { message: 'Anchor', code: 'NO_ANCHOR', line: 1, column: 1 },
      });
      await settle();
    });
    await click(screen.getByRole('button', { name: 'Add LIMIT' }));
    expect(editor().value).toMatch(/MATCH \(w\) RETURN w\s+LIMIT 25$/u);
    expect(made.history.calls.statement).toHaveLength(1);
    expect(screen.queryByRole('group', { name: 'Problems' })).toBeNull();
  });
});

describe('explaining a statement and taking its result out', () => {
  const plan = {
    ...answerRows([['operation', 'string']], [[{ string: 'Scan' }]]),
    cost: { rounds: 1, operations: 7, anchors: 10, rows: 500 },
    budget: { unbounded: false, rounds: 2, operations: 6, anchors: 50, rows: 500 },
  };
  const resolvePlan = async (made: Mounted) => {
    await act(async () => {
      made.history.calls.statement.at(-1)?.resolve(plan);
      await settle();
    });
    return screen.findByRole('group', { name: 'Plan cost' });
  };

  it('keeps a long, valid draft across reload even when a sibling value is missing', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN $x, $y');
    const list = `[${'1, '.repeat(5500)}1]`;
    fireEvent.change(screen.getByRole('textbox', { name: '$x' }), { target: { value: list } });
    await click(screen.getByRole('button', { name: 'Run' }));
    expect(screen.getByRole('textbox', { name: '$y' })).toHaveAttribute('aria-invalid', 'true');
    await made.reload();
    fireEvent.change(screen.getByRole('textbox', { name: '$y' }), { target: { value: 'null' } });
    await click(screen.getByRole('button', { name: 'Run' }));
    expect(made.history.calls.statement[0]?.request.params).toEqual({
      x: Array.from({ length: 5501 }, () => 1),
      y: null,
    });
  });

  it('restores a full 16 KiB object through the tab’s real page-state limit and keeps saving after the parameter goes away', async () => {
    const made = await inQuery();
    const text = 'MATCH (n) RETURN $p';
    const json = JSON.stringify('a'.repeat(16_376));
    write(text);
    fireEvent.change(screen.getByRole('textbox', { name: '$p' }), { target: { value: json } });
    await click(screen.getByRole('button', { name: 'Run' }));
    expect(JSON.stringify(made.history.calls.statement[0]?.request.params)).toHaveLength(16 * 1024);
    await made.reload();
    expect(editor().value).toBe(text);
    expect(screen.getByRole('textbox', { name: '$p' })).toHaveValue(json);
    write('MATCH (n) RETURN n.name');
    await click(screen.getByRole('button', { name: 'Run' }));
    await made.reload();
    expect(editor().value).toBe('MATCH (n) RETURN n.name');
    write(text);
    expect(screen.getByRole('textbox', { name: '$p' })).toHaveValue('');
  });

  it('opens Plan for a leading EXPLAIN after viewing Raw and does not apply the statement LIMIT to the plan', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    await click(result().getByRole('radio', { name: 'Raw' }));
    await screen.findByRole('textbox', { name: 'Raw JSON' });
    write('EXPLAIN MATCH (n) RETURN n LIMIT 1');
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Run' }));
      made.history.calls.statement.at(-1)?.resolve(plan);
      await settle();
    });
    await screen.findByRole('group', { name: 'Plan cost' });
    expect(result().getByRole('radio', { name: 'Plan' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.queryByRole('button', { name: 'LIMIT 1' })).toBeNull();
  });

  it('keeps a sort through switching to Raw and through a failed Plan, with a way back to the original table', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    const rows = () =>
      result()
        .getAllByRole('row')
        .slice(1)
        .map((row) => row.textContent);
    await click(result().getByRole('button', { name: 'n.name' }));
    await click(result().getByRole('radio', { name: 'Raw' }));
    await screen.findByRole('textbox', { name: 'Raw JSON' });
    await click(result().getByRole('radio', { name: 'Table' }));
    expect(rows()).toEqual(['w3', 'w2', 'w1']);

    await click(result().getByRole('radio', { name: 'Plan' }));
    await act(async () => {
      made.history.calls.statement.at(-1)?.reject(INTERNAL);
      await settle();
    });
    await click(result().getByRole('button', { name: 'Table' }));
    expect(rows()).toEqual(['w3', 'w2', 'w1']);
    expect(made.history.calls.statement).toHaveLength(2);
  });

  it('does not cancel and restart the plan while the person holds down the chord', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN n');
    const chord = { key: 'Enter', ctrlKey: true, shiftKey: true };
    fireEvent.keyDown(editor(), chord);
    fireEvent.keyDown(editor(), { ...chord, repeat: true });
    expect(made.history.calls.statement.map(({ request }) => request.explain)).toEqual([true]);
    expect(made.history.calls.statement[0]?.cancelled()).toBe(false);
  });

  it('marks the missing parameter both at its first use and beside its value, and explains on retry, never runs', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN $name, $name');
    const input = screen.getByRole('textbox', { name: '$name' });
    fireEvent.keyDown(editor(), { key: 'Enter', shiftKey: true, ctrlKey: true });
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(JSON.parse(editor().getAttribute('data-markers') ?? 'null')).toMatchObject([
      { startLineNumber: 1, startColumn: 18, endColumn: 23, message: 'Missing $name' },
    ]);
    expect(made.history.calls.statement).toEqual([]);

    fireEvent.change(input, { target: { value: '"web"' } });
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    fireEvent.keyDown(editor(), { key: 'Enter', shiftKey: true, ctrlKey: true });
    expect(result().getByText('Explaining…')).toBeDefined();
    await click(screen.getByRole('button', { name: 'Cancel' }));
    await click(screen.getByRole('button', { name: 'Explain again' }));
    expect(made.history.calls.statement.map(({ request }) => request.explain)).toEqual([
      true,
      true,
    ]);

    await act(async () => {
      made.history.calls.statement[1]?.resolve({
        ...plan,
        budget: { unbounded: true, rounds: 0, operations: 0, anchors: 0, rows: 0 },
      });
      await settle();
    });
    const cost = await screen.findByRole('group', { name: 'Plan cost' });
    expect(cost.textContent).toContain('7 operations');
    expect(cost.textContent).not.toContain('/0');
    expect(cost.querySelector('[data-ov-tone="warning"]')).toBeNull();
  });

  it('explains with the chord instead of running, displays the plan rows and marks the dimension over budget', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN $name, $name, "$other"');
    expect(screen.getAllByRole('textbox').map((box) => box.getAttribute('aria-label'))).toEqual([
      'Write a statement',
      '$name',
    ]);
    fireEvent.change(screen.getByRole('textbox', { name: '$name' }), {
      target: { value: '"west"' },
    });
    fireEvent.keyDown(editor(), { key: 'Enter', metaKey: true, shiftKey: true });
    expect(made.history.calls.statement).toHaveLength(1);
    expect(made.history.calls.statement[0]?.request).toMatchObject({
      explain: true,
      params: { name: 'west' },
    });

    const cost = await resolvePlan(made);
    expect(screen.getByRole('radio', { name: 'Plan' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Table' })).toHaveAttribute('aria-disabled', 'true');
    expect(result().getByRole('cell', { name: 'Scan' })).toBeDefined();
    expect(cost).toHaveTextContent('1/2 rounds');
    expect(cost).toHaveTextContent('7/6 operations');
    expect(cost).toHaveTextContent('10/50 anchors');
    expect(cost).toHaveTextContent('500/500 rows');
    expect(within(cost).getByText('7/6').closest('[data-ov-part="item"]')).toHaveAttribute(
      'data-ov-tone',
      'warning',
    );
    noProse();
  });

  it('offers Explain beside Legend, and switching between a run and its plan never runs the statement again', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    await click(screen.getByRole('button', { name: 'More' }));
    expect(screen.getByRole('menuitem', { name: 'Legend', hidden: true })).toBeDefined();
    await click(screen.getByRole('menuitem', { name: /Explain/u, hidden: true }));
    expect(made.history.calls.statement[1]?.request.explain).toBe(true);
    await resolvePlan(made);
    await click(screen.getByRole('radio', { name: 'Table' }));
    expect(result().getByRole('cell', { name: 'w1' })).toBeDefined();
    await click(screen.getByRole('radio', { name: 'Plan' }));
    expect(result().getByRole('cell', { name: 'Scan' })).toBeDefined();
    expect(made.history.calls.statement).toHaveLength(2);
  });

  it('copies a TSV with quoted columns and embedded delimiters, and the full JSON even when the read-only preview is cut', async () => {
    const made = await inQuery();
    const text = 'w\t"1"\nnext';
    const rows = answerRows(
      [
        ['n.name', 'string'],
        ['tier', 'string'],
      ],
      [[{ string: text }, { string: 'west' }]],
    );
    await ran(made, rows);
    await click(screen.getByRole('button', { name: 'Copy' }));
    await click(screen.getByRole('menuitem', { name: 'Copy TSV', hidden: true }));
    expect(await navigator.clipboard.readText()).toBe('n.name\ttier\n"w\t""1""\nnext"\twest');

    const big = answerRows([['n.name', 'string']], [[{ string: 'a'.repeat(400_001) }]]);
    await ran(made, big);
    await click(screen.getByRole('radio', { name: 'Raw' }));
    const raw = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Raw JSON' });
    expect(raw.readOnly).toBe(true);
    expect(raw.dataset.language).toBe('json');
    expect(raw.value).toBe(JSON.stringify(big.envelope, null, 2).slice(0, 400_000));
    expect(screen.getByRole('img', { name: 'Preview cut' })).toBeDefined();
    await click(screen.getByRole('button', { name: 'Copy' }));
    await click(screen.getByRole('menuitem', { name: 'Copy JSON', hidden: true }));
    expect(JSON.parse(await navigator.clipboard.readText())).toEqual(big.envelope);
    expect(made.history.calls.statement).toHaveLength(2);
  });
});

describe('the footer of the result', () => {
  const WHOLE = 'MATCH (n) RETURN n.name';
  const footer = () => within(screen.getByRole('group', { name: 'Statement result' }));
  const count = (text: string) => footer().getByText(text).closest('[data-ov-part="item"]');
  const pageSize = () => screen.getByRole<HTMLSelectElement>('combobox', { name: 'Page size' });
  const loadMore = () => screen.getByRole('button', { name: 'Load more' });
  const table = () => screen.getByRole('table', { name: 'Rows of the answer' });

  it('says N rows when the answer is whole, beside the page size, with nothing to load and no clause', async () => {
    const made = await inQuery();
    await ran(made, answerRows([['n.name', 'string']], named(3)), WHOLE);

    expect(footer().getByText('3')).toBeDefined();
    expect(footer().getByText('rows')).toBeDefined();
    expect(footer().queryByRole('img')).toBeNull();
    expect(pageSize().value).toBe('500');
    expect(
      within(pageSize())
        .getAllByRole('option')
        .map((option) => option.textContent),
    ).toEqual([
      '100 per page',
      '500 per page',
      '1,000 per page',
      '5,000 per page',
      '10,000 per page',
    ]);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^LIMIT/u })).toBeNull();
    noProse();
  });

  it('says 500+ rows in the warning tone when the page cut the answer, with the bound for a tip, and offers Load more', async () => {
    const made = await inQuery();
    await ran(made, cutBy(500), WHOLE);

    expect(count('500+')?.getAttribute('data-ov-tone')).toBe('warning');
    expect(count('500+')?.getAttribute('data-ov-tip')).toBe('Row limit');
    expect(loadMore().getAttribute('aria-disabled')).toBeNull();
    expect(screen.queryByRole('button', { name: /^LIMIT/u })).toBeNull();
    noProse();
  });

  it('says 50+ rows with no tone and no tip when the statement’s own LIMIT held the answer, shows the clause as a token that selects it in the editor each time it is pressed, and offers no Load more', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n.name', 'string']], named(50), {
        meta: { complete: false, limitReached: true },
      }),
      'MATCH (n) RETURN n.name\nLIMIT 50',
    );

    expect(count('50+')?.getAttribute('data-ov-tone')).toBeNull();
    expect(count('50+')?.getAttribute('data-ov-tip')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    noProse();

    const chip = screen.getByRole('button', { name: 'LIMIT 50' });
    expect(chip.getAttribute('data-ov-tip')).toBe('Select clause');
    const selected = () => editor().value.slice(editor().selectionStart, editor().selectionEnd);
    await click(chip);
    expect(selected()).toBe('LIMIT 50');

    editor().setSelectionRange(0, 0);
    expect(selected()).toBe('');
    await click(screen.getByRole('button', { name: 'LIMIT 50' }));
    expect(selected()).toBe('LIMIT 50');
  });

  it('says both when a bound cut the rows short of the statement’s own LIMIT: 500+ in the warning tone, the clause beside it, and Load more', async () => {
    const made = await inQuery();
    await ran(made, cutBy(500), 'MATCH (n) RETURN n.name LIMIT 2000');

    expect(count('500+')?.getAttribute('data-ov-tone')).toBe('warning');
    expect(screen.getByRole('button', { name: 'LIMIT 2000' })).toBeDefined();
    expect(loadMore()).toBeDefined();
    noProse();
  });

  it('keeps the clause of the statement that ran as a token that does nothing once the text in the editor has none', async () => {
    const made = await inQuery();
    await ran(
      made,
      answerRows([['n.name', 'string']], named(3)),
      'MATCH (n) RETURN n.name LIMIT 5',
    );
    expect(screen.getByRole('button', { name: 'LIMIT 5' })).toBeDefined();

    write(WHOLE);
    expect(screen.queryByRole('button', { name: 'LIMIT 5' })).toBeNull();
    expect(screen.getByText('LIMIT 5')).toBeDefined();
  });

  it('asks for the next step of rows with Load more, over the same statement and time, one read at a time, and keeps the table (and so its scroll) while it is read', async () => {
    const made = await inQuery({
      plugin: PLUGIN,
      connection: 'north',
      view: 'query',
      at: '1500000',
    });
    await ran(made, cutBy(500), WHOLE);
    const before = table();
    expect(before.getAttribute('data-rows')).toBe('500');

    await click(loadMore());
    await click(loadMore());
    expect(made.history.calls.statement.map((call) => call.request)).toMatchObject([
      { maxRows: 500 },
      { text: WHOLE, at: '1500000', maxRows: 1_000 },
    ]);
    expect(table()).toBe(before);
    expect(before.getAttribute('data-rows')).toBe('500');
    expect(
      screen.getByRole('region', { name: 'Result of the statement' }).getAttribute('aria-busy'),
    ).toBe('true');

    await act(async () => {
      made.history.calls.statement[1]?.resolve(cutBy(1_000));
      await settle();
    });
    expect(table()).toBe(before);
    expect(before.getAttribute('data-rows')).toBe('1000');
    expect(count('1,000+')).not.toBeNull();
    expect(pageSize().value).toBe('1000');
    expect(
      screen.getByRole('region', { name: 'Result of the statement' }).getAttribute('aria-busy'),
    ).toBeNull();
  });

  it('reads the answer again for the page size that is chosen, keeps the table, and asks for that size in the runs that follow', async () => {
    const made = await inQuery();
    await ran(made, cutBy(500), WHOLE);
    const before = table();

    await act(async () => {
      await userEvent.setup().selectOptions(pageSize(), '100 per page');
    });
    expect(made.history.calls.statement.map((call) => call.request.maxRows)).toEqual([500, 100]);
    await act(async () => {
      made.history.calls.statement[1]?.resolve(cutBy(100));
      await settle();
    });
    expect(table()).toBe(before);
    expect(before.getAttribute('data-rows')).toBe('100');
    expect(count('100+')).not.toBeNull();

    await click(screen.getByRole('button', { name: 'Run' }));
    expect(made.history.calls.statement.map((call) => call.request.maxRows)).toEqual([
      500, 100, 100,
    ]);
  });

  it('keeps the order the person chose across Load more, which reads the same statement, and drops it for another statement', async () => {
    const made = await inQuery();
    const cut = (names: readonly string[]) =>
      answerRows(
        [['n.name', 'string']],
        names.map((name) => [{ string: name }]),
        { meta: { complete: false, truncated: ['rows'], maxRows: names.length } },
      );
    await ran(made, cut(['w1', 'w3', 'w2']), WHOLE);
    const rows = () =>
      within(table())
        .getAllByRole('row')
        .slice(1)
        .map((row) => row.textContent);
    await click(within(table()).getByRole('button', { name: 'n.name' }));
    expect(rows()).toEqual(['w3', 'w2', 'w1']);

    await click(loadMore());
    await act(async () => {
      made.history.calls.statement[1]?.resolve(cut(['w1', 'w3', 'w2', 'w4']));
      await settle();
    });
    expect(rows()).toEqual(['w4', 'w3', 'w2', 'w1']);

    await ran(made, cut(['w1', 'w3', 'w2']), 'MATCH (n) RETURN n.name LIMIT 9');
    expect(rows()).toEqual(['w1', 'w3', 'w2']);
  });

  it('says the steps are used up at the most the host returns: Load more stays, does nothing, and says why', async () => {
    const made = await inQuery();
    await ran(made, cutBy(500), WHOLE);
    await act(async () => {
      await userEvent.setup().selectOptions(pageSize(), '10,000 per page');
    });
    await act(async () => {
      made.history.calls.statement[1]?.resolve(cutBy(10_000));
      await settle();
    });

    expect(count('10,000+')).not.toBeNull();
    expect(loadMore().getAttribute('aria-disabled')).toBe('true');
    expect(loadMore()).toHaveAccessibleDescription('Maximum reached');
    await click(loadMore());
    expect(made.history.calls.statement).toHaveLength(2);
    noProse();
  });

  it('says a read that failed as the failure it is, in place of the answer that was shown', async () => {
    const made = await inQuery();
    await ran(made, cutBy(500), WHOLE);
    await click(loadMore());
    await act(async () => {
      made.history.calls.statement[1]?.reject(INTERNAL);
      await settle();
    });

    expect(result().getByText('Run failed')).toBeDefined();
    expect(screen.queryByRole('group', { name: 'Statement result' })).toBeNull();
    noProse();
  });
});

describe('a statement edited since it ran', () => {
  const run = () => screen.getByRole('button', { name: 'Run' });
  const region = () => screen.getByRole('region', { name: 'Result of the statement' });

  it('dims the answer, shows a pencil and makes Run the main command, which running clears; and shows none of the old marks', async () => {
    const made = await inQuery();
    expect(run().getAttribute('data-ov-variant')).toBe('secondary');
    write('MATCH (n) RETURN n.name');
    expect(run().getAttribute('data-ov-variant')).toBe('primary');

    await ran(made, NAME_ROWS, 'MATCH (n) RETURN n.name');
    expect(run().getAttribute('data-ov-variant')).toBe('secondary');
    expect(region().getAttribute('data-graph-stale')).toBeNull();
    expect(screen.queryByRole('img', { name: 'Edited' })).toBeNull();

    write('MATCH (n) RETURN n.name LIMIT 2');
    expect(region().getAttribute('data-graph-stale')).toBe('true');
    expect(screen.getByRole('img', { name: 'Edited' }).getAttribute('data-ov-tip')).toBe('Edited');
    expect(run().getAttribute('data-ov-variant')).toBe('primary');
    expect(
      within(screen.getByRole('group', { name: 'Statement result' })).getByText('3'),
    ).toBeDefined();
    expect(screen.queryByRole('img', { name: /^Out of date/u })).toBeNull();
    expect(screen.queryByRole('img', { name: /^Time not applied/u })).toBeNull();
    noProse();

    await click(run());
    await act(async () => {
      made.history.calls.statement[1]?.resolve(NAME_ROWS);
      await settle();
    });
    expect(region().getAttribute('data-graph-stale')).toBeNull();
    expect(screen.queryByRole('img', { name: 'Edited' })).toBeNull();
    expect(run().getAttribute('data-ov-variant')).toBe('secondary');
  });

  it('is not shown for text that never ran, while it runs, or when the edit is undone', async () => {
    const made = await inQuery();
    write('MATCH (n) RETURN n.name');
    expect(screen.queryByRole('img', { name: 'Edited' })).toBeNull();

    await ran(made, NAME_ROWS, 'MATCH (n) RETURN n.name');
    write('MATCH (n) RETURN n.name LIMIT 2');
    expect(screen.getByRole('img', { name: 'Edited' })).toBeDefined();
    write('MATCH (n) RETURN n.name');
    expect(screen.queryByRole('img', { name: 'Edited' })).toBeNull();

    write('MATCH (n) RETURN n.name LIMIT 2');
    await click(run());
    expect(screen.queryByRole('img', { name: 'Edited' })).toBeNull();
    expect(region().getAttribute('data-graph-stale')).toBeNull();
  });
});

describe('the time a statement names itself', () => {
  it('is shown as a chip that is no choice, in place of the time to choose, read from the text as it is written, and the choice is back when the text names none', async () => {
    await inQuery({ plugin: PLUGIN, connection: 'north', view: 'query', at: '1500000' });
    expect(screen.getByRole('combobox', { name: 'Time to read' })).toBeDefined();

    write("AS OF '2026-11-16T00:00:00Z' MATCH (n) RETURN n");
    expect(screen.queryByRole('combobox', { name: 'Time to read' })).toBeNull();
    const chip = screen.getByText(/^As of .*2026/u);
    expect(chip.getAttribute('data-ov-tip')).toBe('Set by statement');
    expect(chip.closest('button')).toBeNull();
    expect(chip.closest('[data-ov-mono]')).toBeNull();
    noProse();

    write('AS OF now() MATCH (n) RETURN n');
    expect(screen.getByText('Now').getAttribute('data-ov-tip')).toBe('Set by statement');

    write('AS OF $at MATCH (n) RETURN n');
    expect(screen.getByText('AS OF $at').closest('[data-ov-mono]')).not.toBeNull();

    write('MATCH (n) RETURN n');
    expect(screen.getByRole('combobox', { name: 'Time to read' })).toBeDefined();
  });
});

describe('choosing an example', () => {
  const pane = () => within(screen.getByRole('complementary', { name: 'What is recorded' }));
  const LIST = 'MATCH (n:`widgets`) RETURN n.name AS name, n.scope AS scope';

  it('replaces the text at once when there is none, and when the text ran and was not edited', async () => {
    const made = await inQuery();
    await click(pane().getByRole('button', { name: /List Widget/u }));
    expect(editor().value).toBe(LIST);
    expect(screen.queryByRole('dialog')).toBeNull();

    await ran(made, NAME_ROWS, 'MATCH (n) RETURN n.name');
    await click(pane().getByRole('button', { name: /List Widget/u }));
    expect(editor().value).toBe(LIST);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('asks first when the text was edited and has not run, and replaces it only when the person says so', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS, 'MATCH (n) RETURN n.name');
    write('MATCH (n) RETURN n.name LIMIT 2');

    await click(pane().getByRole('button', { name: /List Widget/u }));
    const dialog = within(screen.getByRole('dialog', { name: 'Replace statement' }));
    expect(editor().value).toBe('MATCH (n) RETURN n.name LIMIT 2');
    noProse();

    await click(dialog.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(editor().value).toBe('MATCH (n) RETURN n.name LIMIT 2');

    await click(pane().getByRole('button', { name: /List Widget/u }));
    await click(
      within(screen.getByRole('dialog', { name: 'Replace statement' })).getByRole('button', {
        name: 'Replace',
      }),
    );
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(editor().value).toBe(LIST);
  });

  it('asks before replacing a draft refused locally or only explained, but not a plan paired with a run', async () => {
    const made = await inQuery();
    const text = 'MATCH (n) RETURN $name';
    write(text);
    await click(screen.getByRole('button', { name: 'Run' }));
    await click(pane().getByRole('button', { name: /List Widget/u }));
    await click(
      within(screen.getByRole('dialog', { name: 'Replace statement' })).getByRole('button', {
        name: 'Cancel',
      }),
    );
    expect(editor().value).toBe(text);

    fireEvent.change(screen.getByRole('textbox', { name: '$name' }), {
      target: { value: '"web"' },
    });
    fireEvent.keyDown(editor(), { key: 'Enter', shiftKey: true, metaKey: true });
    await act(async () => {
      made.history.calls.statement[0]?.resolve(NAME_ROWS);
      await settle();
    });
    await click(pane().getByRole('button', { name: /List Widget/u }));
    await click(
      within(screen.getByRole('dialog', { name: 'Replace statement' })).getByRole('button', {
        name: 'Cancel',
      }),
    );
    expect(editor().value).toBe(text);

    await ran(made, NAME_ROWS, text);
    await click(result().getByRole('radio', { name: 'Plan' }));
    await click(pane().getByRole('button', { name: /List Widget/u }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(editor().value).toBe(LIST);
  });

  it('asks first for text that never ran, too', async () => {
    await inQuery();
    write('MATCH (n) RETURN n');
    await click(pane().getByRole('button', { name: /List Widget/u }));

    expect(screen.getByRole('dialog', { name: 'Replace statement' })).toBeDefined();
    expect(editor().value).toBe('MATCH (n) RETURN n');
  });
});

describe('the statement tabs', () => {
  const faces = () =>
    within(screen.getByRole('tablist', { name: 'Statements' })).getAllByRole('tab');
  const plus = () => screen.getByRole('button', { name: 'New statement' });
  /** Puts the selection of the editor at `start` to `end` of its text, as the person does with the caret or the mouse. */
  const select = (start: number, end = start): void => {
    editor().setSelectionRange(start, end);
    fireEvent.select(editor());
  };

  it('opens as one tab, takes its name from the first words of what is written, and opens another with a plus, each with its own text', async () => {
    await inQuery();
    expect(faces().map((face) => face.textContent)).toEqual(['New statement']);

    write('MATCH (n) RETURN n.name');
    expect(faces().map((face) => face.textContent)).toEqual(['MATCH (n) RETURN n.name']);
    await click(plus());
    expect(faces().map((face) => face.textContent)).toEqual([
      'MATCH (n) RETURN n.name',
      'New statement',
    ]);
    expect(editor().value).toBe('');

    write('MATCH (m) RETURN m.name');
    await click(faces()[0] ?? plus());
    expect(editor().value).toBe('MATCH (n) RETURN n.name');
    expect(faces()[0]?.getAttribute('aria-selected')).toBe('true');
  });

  it('keeps the answer of each tab: another tab says nothing was run, and coming back shows the answer again without asking the host', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS);
    expect(result().getByText('w1')).toBeDefined();
    await click(plus());
    expect(result().getByText('Run a statement')).toBeDefined();
    expect(result().queryByText('w1')).toBeNull();

    await click(faces()[0] ?? plus());
    expect(result().getByText('w1')).toBeDefined();
    expect(made.history.calls.statement).toHaveLength(1);
  });

  it('refuses a thirteenth tab with the plus said unavailable, and closes the open one with its answer', async () => {
    await inQuery();
    for (let tab = 1; tab < 12; tab += 1) {
      await click(plus());
    }

    expect(faces()).toHaveLength(12);
    expect(plus().getAttribute('aria-disabled')).toBe('true');
    expect(plus()).toHaveAccessibleDescription('Twelve statements are open');
    await click(plus());
    expect(faces()).toHaveLength(12);

    await click(screen.getByRole('button', { name: 'Close New statement' }));
    expect(faces()).toHaveLength(11);
    expect(plus().getAttribute('aria-disabled')).toBeNull();
  });

  it('runs the statement at the caret when the text holds more than one, and the selection when there is one', async () => {
    const made = await inQuery();
    const text = 'MATCH (a) RETURN a.name;\nMATCH (b) RETURN b.name;';
    write(text);
    select(text.indexOf('(b)') + 1);
    await click(screen.getByRole('button', { name: 'Run' }));
    select(3);
    await click(screen.getByRole('button', { name: 'Run' }));
    select(text.indexOf('b.name'), text.indexOf('b.name') + 6);
    await click(screen.getByRole('button', { name: 'Run' }));

    expect(made.history.calls.statement.map((call) => call.request.text)).toEqual([
      '\nMATCH (b) RETURN b.name',
      'MATCH (a) RETURN a.name',
      'b.name',
    ]);
  });

  it('reads the time to choose and the LIMIT of the footer from the statement that would run, and finds them in the text where they stand', async () => {
    const made = await inQuery({
      plugin: PLUGIN,
      connection: 'north',
      view: 'query',
      at: '1500000',
    });
    const text = 'AS OF now() MATCH (a) RETURN a.name LIMIT 1;\nMATCH (b) RETURN b.name LIMIT 7;';
    write(text);
    select(text.indexOf('(b)') + 1);
    // The second statement names no time of its own: the choice is there, though the first names one.
    expect(screen.getByRole('combobox', { name: 'Time to read' })).toBeDefined();
    select(3);
    expect(screen.queryByRole('combobox', { name: 'Time to read' })).toBeNull();
    expect(screen.getByText('Now').getAttribute('data-ov-tip')).toBe('Set by statement');

    select(text.indexOf('(b)') + 1);
    await click(screen.getByRole('button', { name: 'Run' }));
    await act(async () => {
      made.history.calls.statement
        .at(-1)
        ?.resolve(
          answerRows([['b.name', 'string']], [[{ string: 'w1' }]], {
            meta: { truncated: ['rows'], limitReached: true },
          }),
        );
      await settle();
    });
    await click(screen.getByText('LIMIT 7'));

    expect(editor().selectionStart).toBe(text.indexOf('LIMIT 7'));
    expect(editor().selectionEnd).toBe(text.indexOf('LIMIT 7') + 'LIMIT 7'.length);
  });

  it('lists what was run in a menu, newest first, and opens one in a new tab with nothing run', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS, 'MATCH (n) RETURN n.name LIMIT 5');
    await ran(made, NAME_ROWS, 'MATCH (m) RETURN m.name LIMIT 6');
    await click(screen.getByRole('button', { name: 'Recent statements' }));
    const entries = screen
      .getAllByRole('menuitem', { hidden: true })
      .map((item) => item.textContent);
    expect(entries.slice(0, 2)).toEqual([
      expect.stringContaining('MATCH (m) RETURN m.name'),
      expect.stringContaining('MATCH (n) RETURN n.name'),
    ]);

    await click(screen.getAllByRole('menuitem', { hidden: true })[1] ?? plus());
    await click(screen.getByRole('menuitem', { name: 'Open in a new tab', hidden: true }));
    expect(faces()).toHaveLength(2);
    expect(editor().value).toBe('MATCH (n) RETURN n.name LIMIT 5');
    expect(made.history.calls.statement).toHaveLength(2);
  });

  it('forgets what was run when the person clears the list', async () => {
    const made = await inQuery();
    await ran(made, NAME_ROWS, 'MATCH (n) RETURN n.name LIMIT 5');
    await click(screen.getByRole('button', { name: 'Recent statements' }));
    await click(screen.getByRole('menuitem', { name: 'Clear recent statements', hidden: true }));
    await click(screen.getByRole('button', { name: 'Recent statements' }));

    expect(
      screen.getByRole('menuitem', { name: 'No statements run yet', hidden: true }),
    ).toBeDefined();
  });
});

describe('the Query view: no sentence on a main surface', () => {
  // The same limit as the rest of the page: at most four words in a text node and eight in a banner, and every tip a name (the shared `noProse`).

  it('says no sentence in any state of the result: nothing run, failed, denied, refused, an answer it cannot show, and no rows with the offer of a token', async () => {
    const made = await inQuery();
    noProse();
    await ran(made, { failure: INTERNAL });
    noProse();
    await ran(made, { failure: FORBIDDEN });
    noProse();
    await ran(made, refusal('Expected RETURN.', 2, 1), 'MATCH (n)\nRETRUN n');
    noProse();
    await ran(made, {
      envelopeVersion: 7,
      envelope: { version: 7 },
      diagnostic: null,
      skipped: [],
    });
    noProse();
    await ran(
      made,
      answerRows([['n.name', 'string']], []),
      'MATCH (n:Widget) RETURN n.name LIMIT 5',
    );
    noProse();
  });

  it('says no sentence under an answer that leaves things out, or in the pane that lists what is recorded and was cut', async () => {
    const made = await inQuery(
      undefined,
      catalogOf({
        truncation: { truncated: true, causes: ['rows'] },
        coverage: { ...COMPLETE, partial: true },
      }),
    );
    noProse();
    await ran(
      made,
      answerRows([['n.name', 'string']], [[{ string: 'w1' }]], {
        meta: {
          complete: false,
          truncated: ['rows'],
          partial: true,
          unobserved: [{ connection: 'e1', type: 'widgets', scope: '' }],
          unobservedTotal: 1,
          limitReached: true,
        },
      }),
    );
    noProse();
  });
});
