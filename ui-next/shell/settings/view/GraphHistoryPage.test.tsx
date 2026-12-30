import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type {
  GraphHistoryConnectionClear,
  GraphHistoryConnectionOlderDetails,
  GraphHistoryOlderDetails,
} from '@omniviewdev/runtime/models';
import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { category, hostSnapshot, setting } from '../model/testing';
import type { HostSnapshot } from '../model/types';
import { mount, settle, teardown } from '../testing';

// The whole Resource history page, in the Settings window as the product draws it: the settings rows, the connection list, the older details and the compaction together. A person who looked at it found a page full of text: this is the
// page, and not one of its parts, held to the rule that a main surface carries names, numbers, times and labels of a few words, whatever it holds. Invented names (Acme, North, Widget).

const MARCH = '1772366400000000';
const type = (
  name: string,
  state: GraphHistoryOlderDetails['state'],
  rest: Partial<GraphHistoryOlderDetails> = {},
): GraphHistoryOlderDetails => ({
  type: `acme::${name}`,
  name,
  state,
  recorded: 'recorded',
  stopped: MARCH,
  decided: '',
  before: '',
  removed: 0,
  finished: '',
  compacted: false,
  also: [],
  previous: false,
  ...rest,
});
const entry = (
  connectionId: string,
  types: readonly GraphHistoryOlderDetails[],
): GraphHistoryConnectionOlderDetails => ({
  pluginID: 'acme',
  connection: connectionId,
  types: [...types],
});
const clearing = (
  connection: string,
  rest: Partial<GraphHistoryConnectionClear> = {},
): GraphHistoryConnectionClear => ({
  pluginID: 'acme',
  connection,
  state: 'idle',
  clearable: true,
  histories: 1,
  also: [],
  removed: 0,
  begun: false,
  finished: '',
  stoppable: false,
  stopping: false,
  compacted: false,
  gone: false,
  name: '',
  ...rest,
});

const history = category('graphHistory', 'Resource history', '', 'LuHistory', [
  setting(
    'enabled',
    'toggle',
    'Enabled',
    'Turns resource history on or off as a whole. Off, nothing is recorded or read and the history files are left as they are. On, connections are recorded as Record says, and Omniview keeps the watched kinds of each in memory for as long as the connection is open.',
    true,
  ),
  setting(
    'record',
    'text',
    'Record',
    'Which connections are recorded while they are connected: all of them, or only the ones chosen in the list. Managed with the control on this page.',
    'all',
    {
      editor: 'host:recorded-connections',
      options: [
        {
          value: 'all',
          label: 'All',
          description: 'Records every connection while it is connected, except the ones left out.',
        },
        {
          value: 'chosen',
          label: 'Chosen',
          description: 'Records only the connections turned on in the list.',
        },
      ],
    },
  ),
  setting(
    'excluded',
    'text',
    'Left-out connections',
    'The connections that are not recorded while Record is All. Managed with the list on this page.',
    '[]',
    { editor: 'host:recorded-connections' },
  ),
  setting(
    'connections',
    'text',
    'Recorded connections',
    'The connections that are recorded while Record is Chosen, none until turned on. Managed with the list on this page.',
    '[]',
    { editor: 'host:recorded-connections' },
  ),
  setting(
    'noticed',
    'toggle',
    'Recording notice',
    'Whether the notice that recording began was shown. Kept by the window, and not drawn on this page.',
    false,
    { editor: 'host:recorded-connections' },
  ),
  setting(
    'neighbourhoodDepth',
    'integer',
    'Graph depth',
    'Steps around a resource shown when a graph opens, from 1 to 5. A view can go further or stay closer.',
    2,
  ),
  setting(
    'retentionDays',
    'integer',
    'Retention (days)',
    'Days of history kept, from 1 to 3650. Older history is deleted a little at a time.',
    365,
  ),
  setting(
    'maxSizeMiB',
    'integer',
    'Limit per connection (MiB)',
    'The most disk the history of one connection may use, from 64 to 1048576. Over it, the oldest history of that connection is deleted first, even if it is newer than the days it is kept for. Connections that read the same cluster or account share one history and one limit.',
    2048,
  ),
  setting(
    'promptness',
    'text',
    'Updates',
    'How a change is recorded, and so how soon a graph can show it. Live records each change as it happens. Economy records the latest state at intervals: the history is smaller, and updates arrive later.',
    'live',
    {
      display: 'segmented',
      options: [
        { value: 'live', label: 'Live', description: 'Records each change as it happens.' },
        {
          value: 'economy',
          label: 'Economy',
          description:
            'Records the latest state at intervals. Smaller history; updates arrive later.',
        },
      ],
    },
  ),
]);

const snapshot = (pace = 'live', mode = 'all'): HostSnapshot => {
  const base = hostSnapshot();
  const { record, promptness } = history.settings;
  return {
    ...base,
    categories: {
      ...base.categories,
      graphHistory: {
        ...history,
        settings: {
          ...history.settings,
          ...(record === undefined ? {} : { record: { ...record, value: mode } }),
          ...(promptness === undefined ? {} : { promptness: { ...promptness, value: pace } }),
        },
      },
    },
  };
};

// What the host's services answer: every state of the older details at once, which is the page a person found full of alerts, every state of the clearing of a history (one to clear, one that failed and may be stopped, one cleared and not
// compacted, one cleared and compacted, one that was stopped), a record the host lost, and a connection (c3) whose access reaches no kind of its resources.
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => {
  // A mock factory is hoisted above the imports of the file, so a binding it uses cannot be a static import.
  const { createGraphDouble } = await import('../../../testing/graphDouble');
  const { bindings } = createGraphDouble();
  return {
    ...(await importOriginal<typeof RuntimeApi>()),
    useGraphBinding: (binding: unknown) => bindings.use(binding as never),
    GraphHistoryAdminClient: {
      ListOlderDetails: async () => [
        entry('c1', [
          type('Widget', 'awaiting', { also: [{ pluginID: 'acme', connection: 'c2' }] }),
          type('Sprocket', 'awaiting'),
        ]),
        entry('c2', [
          type('Widget', 'removing', { removed: 4200, before: MARCH, failure: 'limit' }),
        ]),
        entry('c3', [type('Widget', 'kept', { decided: MARCH, removed: 800 })]),
        entry('c4', [type('Widget', 'removed', { removed: 12, finished: MARCH })]),
      ],
      RemoveOlderDetails: async () => entry('c1', []),
      KeepOlderDetails: async () => entry('c1', []),
      ListClearable: async () => [
        clearing('c1', { also: [{ pluginID: 'acme', connection: 'c4' }] }),
        clearing('c2', { state: 'clearing', removed: 3000, failure: 'timedOut', stoppable: true }),
        clearing('c3', { state: 'cleared', removed: 12, finished: MARCH, clearable: false }),
        clearing('c4', {
          state: 'cleared',
          removed: 40,
          finished: MARCH,
          compacted: true,
          also: [{ pluginID: 'acme', connection: 'c1' }],
        }),
        clearing('c5', { state: 'stopped', removed: 40, finished: MARCH }),
        clearing('c6', { gone: true, name: 'Old cluster' }),
      ],
      ClearHistory: async () => clearing('c1', { state: 'clearing' }),
      RecordLoss: async () => ({ unreadable: MARCH }),
      Compact: async () => undefined,
      CompactionCost: async () => ({
        fileBytes: 14_000_000_000,
        neededBytes: 28_000_000_000,
        freeBytes: 21_000_000_000,
        freeKnown: true,
      }),
    },
    GraphQueryClient: {
      // The history of each connection holds 1.9 GiB of the 2 GiB it may, since March, so it is near its limit; c5 is not connected.
      Info: async (request: { readonly route: { readonly connection: string } }) => {
        const usage = {
          fileBytes: 0,
          logBytes: 0,
          usedBytes: 1900 * 1_048_576,
          freeBytes: 0,
          historyStart: MARCH,
        };
        const { connection } = request.route;
        return {
          available: true,
          usage,
          size:
            connection === 'c5'
              ? { usedBytes: 0, capBytes: 0, overCap: false }
              : { usedBytes: 1900 * 1_048_576, capBytes: 2048 * 1_048_576, overCap: false },
          historyStart: connection === 'c5' ? '' : MARCH,
          settings: [],
          neighbourhoodDepth: 2,
          recording: {
            connected: connection !== 'c5',
            environment: connection !== 'c5',
            unrecordedRelationships: [],
            types: [
              {
                type: 'acme::Widget',
                state:
                  connection === 'c3'
                    ? 'stopped'
                    : connection === 'c2'
                      ? 'noEnvironment'
                      : 'recording',
                partial: false,
              },
            ],
          },
        };
      },
      // c1 holds most of the resources that are counted.
      Catalog: async (request: {
        readonly target: { readonly route: { readonly connection: string } };
      }) => ({
        types: [
          { name: 'acme::Widget', count: request.target.route.connection === 'c1' ? 9_000 : 250 },
        ],
        relationships: [],
        labelKeys: [],
        coverage: {
          partial: false,
          unobserved: [],
          unobservedTotal: 0,
          historyStart: '',
          beforeHistoryStart: false,
        },
        truncation: { truncated: false, causes: [] },
        settled: '',
      }),
    },
    ResourceClient: {
      GetAllConnectionStates: async () => ({
        acme: ['c1', 'c2', 'c3', 'c4', 'c5'].map((id) => ({
          connection: { id, name: `Connection ${id}` },
        })),
      }),
    },
    SettingsService: {
      GetSnapshot: async () => snapshot(),
      Validate: async () => ({ valid: true }),
      Commit: async () => ({ snapshot: snapshot(), applied: true, uncertain: false, message: '' }),
    },
  };
});

afterEach(teardown);

describe('the Resource history page', () => {
  it('carries no sentence on its main surface with every state of the older details at once, and keeps its words in marks, tips and one guide', async () => {
    await mount({ page: 'graphHistory', first: async () => snapshot() });

    expect(await screen.findByText('Older details')).toBeInTheDocument();
    expect(await screen.findAllByRole('button', { name: 'Compact' })).not.toHaveLength(0);
    const page = document.querySelector<HTMLElement>('[data-settings-page-id="graphHistory"]');
    if (page === null) {
      throw new Error('the page is not drawn');
    }

    // Every state is drawn as a row of its own: a choice to make, a removal that paused, one that was kept and one that was done.
    expect(
      [...page.querySelectorAll('[data-ov-part="older-row"]')]
        .map((row) => row.getAttribute('data-ov-state'))
        .sort(),
    ).toEqual(['awaiting', 'kept', 'removed', 'removing']);
    // The page says nothing in sentences, and has no line of help for any setting and no line under its title.
    expectNoProse(page);
    expect(page.querySelector('[data-ov-part="help"]')).toBeNull();
    expect(page.querySelectorAll('header > p')).toHaveLength(0);
    // At most one banner at a time, and here none: a state is a mark.
    expect(page.querySelectorAll('[data-ov-part="notice"]').length).toBeLessThanOrEqual(1);
    // What each setting is, is a tip behind its info mark; what the page is, is its one guide.
    expect(
      screen
        .getByRole('img', { name: 'About Limit per connection (MiB)' })
        .getAttribute('data-ov-tip'),
    ).toContain('Over it, the oldest history of that connection is deleted first');
    expect(screen.getByRole('img', { name: 'About Graph depth' })).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'About resource history' })).toHaveLength(1);
    // The disk has less free than compacting may need: red, with its mark.
    expect(
      (await screen.findAllByRole('img', { name: 'Not enough room' })).length,
    ).toBeGreaterThanOrEqual(1);
    // The one connection whose access reaches nothing is marked, in two words, on its own row.
    const marks = await screen.findAllByRole('img', { name: 'No access' });
    expect(marks).toHaveLength(1);
    expect(marks[0]?.closest('li')).toHaveTextContent('Connection c3');
    // The host will not record the kinds of another, which is not the same as not reading them: it says so in its own words.
    const cannot = await screen.findAllByRole('img', { name: 'Can’t record' });
    expect(cannot).toHaveLength(1);
    expect(cannot[0]?.closest('li')).toHaveTextContent('Connection c2');
    // The paused removal (c2) is not the row that waits for a choice (c1): the choice is tinted, the removal that stopped is not.
    const tinted = [
      ...page.querySelectorAll('[data-ov-part="older-row"][data-ov-tone="warning"]'),
    ].map((row) => row.getAttribute('data-ov-state'));
    expect(tinted).toEqual(['awaiting']);
    expect(
      page.querySelector(
        '[data-ov-part="older-row"][data-ov-state="removing"] [data-ov-glyph="pause"]',
      ),
    ).not.toBeNull();
    // Every state of the clearing is a line under its connection's row, and the rows that can be cleared have the small control that opens their menu: a mark for each state and no sentence (`expectNoProse(page)` above holds them all).
    expect(
      await screen.findAllByRole('button', { name: /^More about / }),
      'the history that was cleared and records again can be cleared, as the one nothing was chosen for, the one that was stopped, and the one of a connection that was removed',
    ).toHaveLength(4);
    expect(
      screen.queryByRole('button', { name: 'Clear' }),
      'no row has a button of its own for it',
    ).toBeNull();
    expect(
      [...page.querySelectorAll('[data-ov-part="clear-line"]')].map((line) =>
        line.getAttribute('data-ov-state'),
      ),
    ).toEqual(['clearing', 'cleared', 'cleared', 'stopped']);
    expect(
      page.querySelector(
        '[data-ov-part="clear-line"][data-ov-state="clearing"] [data-ov-glyph="pause"]',
      ),
    ).not.toBeNull();
    expect(screen.getByRole('img', { name: 'Cleared, not compacted' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Partly cleared' })).toBeInTheDocument();
    // The record the host lost is one mark on the section.
    expect(await screen.findAllByRole('img', { name: 'Record lost' })).toHaveLength(1);
    // A connection that was removed keeps its history, and is listed as removed, by the name it had, with the menu that clears it.
    expect(
      within(screen.getByRole('list', { name: 'Removed connections' })).getByText('Old cluster'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'More about Old cluster' })).toBeInTheDocument();
    const connections = screen.getByRole('list', { name: 'Connections of acme' });
    const rowOf = (name: string): HTMLElement =>
      within(connections).getByText(name).closest('li') ?? connections;
    expect(
      within(rowOf('Connection c1')).getByRole('button', { name: 'More about Connection c1' }),
    ).toBeInTheDocument();
    // The clearing that failed so many times that it may be stopped offers Stop beside Retry, in the row of its connection.
    expect(
      within(rowOf('Connection c2')).getByRole('button', { name: 'Stop' }),
    ).toHaveAccessibleDescription('Stop clearing the recorded history of Connection c2');
    expect(
      within(rowOf('Connection c2')).getByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument();
    expectNoProse(page);
  });
  it('draws how it records and how much it holds as one control, a bar and marks of a few words, and carries no row of its own for the mode or the lists', async () => {
    await mount({ page: 'graphHistory', first: async () => snapshot() });

    const page = document.querySelector<HTMLElement>('[data-settings-page-id="graphHistory"]');
    if (page === null) {
      throw new Error('the page is not drawn');
    }

    // The mode is the control of the connections section, and the lists and the memory of the notice are managed there too: none is a row of the generic form (a row's label is a text of its own; the help of another row may name the mode).
    const rows = page.querySelector<HTMLElement>('[data-settings-part="rows"]');
    if (rows === null) {
      throw new Error('the rows are not drawn');
    }

    expect(await screen.findByRole('radiogroup', { name: 'Record' })).toBeInTheDocument();
    expect(screen.getAllByRole('radiogroup')).toHaveLength(2);
    for (const label of [
      'Record',
      'Left-out connections',
      'Recorded connections',
      'Recording notice',
    ]) {
      expect(within(rows).queryByText(label), label).toBeNull();
    }

    // The history of a connection that is connected is near its limit (1.9 of 2 GiB, since March), and says so in its row.
    const sizes = await waitFor(() => {
      const found = page.querySelectorAll<HTMLElement>('[data-ov-part="size"]');
      expect(found.length).toBeGreaterThan(0);
      return found;
    });
    expect(sizes[0]).toHaveAttribute('data-ov-level', 'near');
    expect(
      within(sizes[0]).getByRole('img', { name: /^Size, 1.9 GiB \/ 2.0 GiB/ }),
    ).toBeInTheDocument();
    const marks = await waitFor(() => {
      const found = page.querySelectorAll('[data-settings-part="usage-mark"]');
      expect(found.length).toBeGreaterThan(0);
      return found;
    });
    expect(marks[0]).toHaveAccessibleName('Near limit');
    // The connection that is not connected has dashes in place of its figures.
    const c5 = within(screen.getByRole('list', { name: 'Connections of acme' }))
      .getByText('Connection c5')
      .closest('li');
    expect(c5?.querySelector('[data-ov-part="figures"]')).toHaveTextContent('—');
    expectNoProse(page);
  });
  it('draws how promptly the history is written as one segmented control of two glyphs and two words, whose sentences are tips, in each state, and saves the choice', async () => {
    for (const pace of ['live', 'economy']) {
      const m = await mount({ page: 'graphHistory', first: async () => snapshot(pace) });
      const group = await screen.findByRole('radiogroup', { name: 'Updates' });
      const [live, economy] = [
        within(group).getByRole('radio', { name: 'Live' }),
        within(group).getByRole('radio', { name: 'Economy' }),
      ];
      expect(live).toHaveAttribute('aria-checked', String(pace === 'live'));
      expect(economy).toHaveAttribute('aria-checked', String(pace === 'economy'));
      expect(live.querySelector('svg'), 'each choice has its glyph').not.toBeNull();
      expect(economy.querySelector('svg')).not.toBeNull();
      expect(live.getAttribute('data-ov-tip')).toBe('Records each change as it happens.');
      expect(economy.getAttribute('data-ov-tip')).toBe(
        'Records the latest state at intervals. Smaller history; updates arrive later.',
      );
      expect(
        screen.getByRole('img', { name: 'About Updates' }).getAttribute('data-ov-tip'),
      ).toContain('How a change is recorded');
      const page = document.querySelector<HTMLElement>('[data-settings-page-id="graphHistory"]');
      if (page === null) {
        throw new Error('the page is not drawn');
      }

      expectNoProse(page);
      expect(page.querySelector('[data-ov-part="help"]')).toBeNull();
      if (pace === 'live') {
        await m.user.click(economy);
        await settle(m.clock);
        expect(m.host.calls.commit).toEqual([{ 'graphHistory.promptness': 'economy' }]);
      }

      m.unmount();
      teardown();
    }
  });
  it('draws the switch of the whole history as the first row, a switch and its label with the sentence in a tip, and saves the choice', async () => {
    const m = await mount({ page: 'graphHistory', first: async () => snapshot() });
    const toggle = await screen.findByRole('switch', { name: 'Enabled' });
    const page = document.querySelector<HTMLElement>('[data-settings-page-id="graphHistory"]');
    const rows = page?.querySelector('[data-settings-part="rows"]');
    if (page === null || rows === null || rows === undefined) {
      throw new Error('the page is not drawn');
    }

    expect(rows.firstElementChild, 'before every other row').toContainElement(toggle);
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getByRole('img', { name: 'About Enabled' }).getAttribute('data-ov-tip'),
    ).toContain('Off, nothing is recorded or read');
    expectNoProse(page);
    expect(page.querySelector('[data-ov-part="help"]')).toBeNull();

    await m.user.click(toggle);
    await settle(m.clock);

    expect(m.host.calls.commit).toEqual([{ 'graphHistory.enabled': false }]);
    m.unmount();
    teardown();
  });
});
