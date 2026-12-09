import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphHistoryConnectionClear, GraphHistoryConnectionOlderDetails, GraphHistoryOlderDetails } from '@omniviewdev/runtime/models';
import { screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { expectNoProse } from '../../../testing/prose';
import { category, hostSnapshot, setting } from '../model/testing';
import type { HostSnapshot } from '../model/types';
import { mount, settle, teardown } from '../testing';

// The whole Resource history page, in the Settings window as the product draws it: the settings rows, the connection list, the older details and the compaction together. A person who looked at it found a page full of text: this is the
// page, and not one of its parts, held to the rule that a main surface carries names, numbers, times and labels of a few words, whatever it holds. Invented names (Acme, North, Widget).

const MARCH = '1772366400000000';
const type = (name: string, state: GraphHistoryOlderDetails['state'], rest: Partial<GraphHistoryOlderDetails> = {}): GraphHistoryOlderDetails => ({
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
const entry = (connectionId: string, types: readonly GraphHistoryOlderDetails[]): GraphHistoryConnectionOlderDetails => ({ pluginID: 'acme', connection: connectionId, types: [...types] });
const clearing = (connection: string, rest: Partial<GraphHistoryConnectionClear> = {}): GraphHistoryConnectionClear => ({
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
  setting('enabled', 'toggle', 'Enabled', 'Turns resource history on or off as a whole. Off, nothing is recorded or read and the history files are left as they are. On, the connections chosen below are recorded, and Omniview keeps the watched kinds of each in memory for as long as the connection is open.', true),
  setting('connections', 'text', 'Recorded connections', 'The connections whose history is recorded, none until turned on. Managed with the list on this page.', '[]'),
  setting('neighbourhoodDepth', 'integer', 'Graph depth', 'Steps around a resource shown when a graph opens, from 1 to 5. A view can go further or stay closer.', 2),
  setting('retentionDays', 'integer', 'Retention (days)', 'Days of history kept, from 1 to 3650. Older history is deleted a little at a time.', 365),
  setting('maxSizeMiB', 'integer', 'Size limit (MiB)', 'The most disk the history may use, from 64 to 1048576. Over it, the oldest history is deleted first, even if it is newer than the days it is kept for.', 2048),
  setting('promptness', 'text', 'Updates', 'How a change is recorded, and so how soon a graph can show it. Live records each change as it happens. Economy records the latest state at intervals: the history is smaller, and updates arrive later.', 'live', {
    options: [
      { value: 'live', label: 'Live', description: 'Records each change as it happens.' },
      { value: 'economy', label: 'Economy', description: 'Records the latest state at intervals. Smaller history; updates arrive later.' },
    ],
  }),
]);

const snapshot = (pace = 'live'): HostSnapshot => {
  const base = hostSnapshot();
  const { connections, promptness } = history.settings;
  const recorded = JSON.stringify(['c1', 'c2', 'c3', 'c4', 'c5'].map((connection) => ({ plugin: 'acme', connection })));
  return {
    ...base,
    categories: {
      ...base.categories,
      graphHistory: {
        ...history,
        settings: { ...history.settings, ...(connections === undefined ? {} : { connections: { ...connections, value: recorded } }), ...(promptness === undefined ? {} : { promptness: { ...promptness, value: pace } }) },
      },
    },
  };
};

// What the host's services answer: every state of the older details at once, which is the page a person found full of alerts, every state of the clearing of a history (one to clear, one that failed and may be stopped, one cleared and not
// compacted, one cleared and compacted, one that was stopped), a record the host lost, and a connection (c3) whose access reaches no kind of its resources.
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => {
  // A mock factory is hoisted above the imports of the file, so a binding it uses cannot be a static import.
  const { createFollowerDouble } = await import('../../../testing/followerDouble');
  const follower = createFollowerDouble();
  return {
    ...(await importOriginal<typeof RuntimeApi>()),
    graphHistoryFollower: () => follower.follower,
    GraphHistoryClient: {
      ListOlderDetails: async () => [
        entry('c1', [type('Widget', 'awaiting', { also: [{ pluginID: 'acme', connection: 'c2' }] }), type('Sprocket', 'awaiting')]),
        entry('c2', [type('Widget', 'removing', { removed: 4200, before: MARCH, failure: 'limit' })]),
        entry('c3', [type('Widget', 'kept', { decided: MARCH, removed: 800 })]),
        entry('c4', [type('Widget', 'removed', { removed: 12, finished: MARCH })]),
      ],
      RemoveOlderDetails: async () => entry('c1', []),
      KeepOlderDetails: async () => entry('c1', []),
      ListClearable: async () => [
        clearing('c1', { also: [{ pluginID: 'acme', connection: 'c4' }] }),
        clearing('c2', { state: 'clearing', removed: 3000, failure: 'timedOut', stoppable: true }),
        clearing('c3', { state: 'cleared', removed: 12, finished: MARCH, clearable: false }),
        clearing('c4', { state: 'cleared', removed: 40, finished: MARCH, compacted: true, also: [{ pluginID: 'acme', connection: 'c1' }] }),
        clearing('c5', { state: 'stopped', removed: 40, finished: MARCH }),
        clearing('c6', { gone: true, name: 'Old cluster' }),
      ],
      ClearHistory: async () => clearing('c1', { state: 'clearing' }),
      RecordLoss: async () => ({ unreadable: MARCH }),
      Compact: async () => undefined,
      CompactionCost: async () => ({ fileBytes: 14_000_000_000, neededBytes: 28_000_000_000, freeBytes: 21_000_000_000, freeKnown: true }),
      Info: async (request: { readonly route: { readonly connection: string } }) => ({
        available: true,
        usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
        historyStart: MARCH,
        settings: [],
        neighbourhoodDepth: 2,
        recording: { connected: true, environment: true, unrecordedRelationships: [], types: [{ type: 'acme::Widget', state: request.route.connection === 'c3' ? 'stopped' : request.route.connection === 'c2' ? 'noEnvironment' : 'recording', partial: false }] },
      }),
    },
    ResourceClient: {
      GetAllConnectionStates: async () => ({ acme: ['c1', 'c2', 'c3', 'c4', 'c5'].map((id) => ({ connection: { id, name: `Connection ${id}` } })) }),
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
    expect([...page.querySelectorAll('[data-ov-part="older-row"]')].map((row) => row.getAttribute('data-ov-state')).sort()).toEqual(['awaiting', 'kept', 'removed', 'removing']);
    // The page says nothing in sentences, and has no line of help for any setting and no line under its title.
    expectNoProse(page);
    expect(page.querySelector('[data-ov-part="help"]')).toBeNull();
    expect(page.querySelectorAll('header > p')).toHaveLength(0);
    // At most one banner at a time, and here none: a state is a mark.
    expect(page.querySelectorAll('[data-ov-part="notice"]').length).toBeLessThanOrEqual(1);
    // What each setting is, is a tip behind its info mark; what the page is, is its one guide.
    expect(screen.getByRole('img', { name: 'About Size limit (MiB)' }).getAttribute('data-ov-tip')).toContain('Over it, the oldest history is deleted first');
    expect(screen.getByRole('img', { name: 'About Graph depth' })).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'About resource history' })).toHaveLength(1);
    // The disk has less free than compacting may need: red, with its mark.
    expect((await screen.findAllByRole('img', { name: 'Not enough room' })).length).toBeGreaterThanOrEqual(1);
    // The one connection whose access reaches nothing is marked, in two words, on its own row.
    const marks = await screen.findAllByRole('img', { name: 'No access' });
    expect(marks).toHaveLength(1);
    expect(marks[0]?.closest('li')).toHaveTextContent('Connection c3');
    // The host will not record the kinds of another, which is not the same as not reading them: it says so in its own words.
    const cannot = await screen.findAllByRole('img', { name: 'Can’t record' });
    expect(cannot).toHaveLength(1);
    expect(cannot[0]?.closest('li')).toHaveTextContent('Connection c2');
    // The paused removal (c2) is not the row that waits for a choice (c1): the choice is tinted, the removal that stopped is not.
    const tinted = [...page.querySelectorAll('[data-ov-part="older-row"][data-ov-tone="warning"]')].map((row) => row.getAttribute('data-ov-state'));
    expect(tinted).toEqual(['awaiting']);
    expect(page.querySelector('[data-ov-part="older-row"][data-ov-state="removing"] [data-ov-glyph="pause"]')).not.toBeNull();
    // Every state of the clearing is a line under its connection's row, and the rows that can be cleared have the small control that opens their menu: a mark for each state and no sentence (`expectNoProse(page)` above holds them all).
    expect(await screen.findAllByRole('button', { name: /^More about / }), 'the history that was cleared and records again can be cleared, as the one nothing was chosen for, the one that was stopped, and the one of a connection that was removed').toHaveLength(4);
    expect(screen.queryByRole('button', { name: 'Clear' }), 'no row has a button of its own for it').toBeNull();
    expect([...page.querySelectorAll('[data-ov-part="clear-line"]')].map((line) => line.getAttribute('data-ov-state'))).toEqual(['clearing', 'cleared', 'cleared', 'stopped']);
    expect(page.querySelector('[data-ov-part="clear-line"][data-ov-state="clearing"] [data-ov-glyph="pause"]')).not.toBeNull();
    expect(screen.getByRole('img', { name: 'Cleared, not compacted' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Partly cleared' })).toBeInTheDocument();
    // The record the host lost is one mark on the section.
    expect(await screen.findAllByRole('img', { name: 'Record lost' })).toHaveLength(1);
    // A connection that was removed keeps its history, and is listed as removed, by the name it had, with the menu that clears it.
    expect(within(screen.getByRole('list', { name: 'Removed connections' })).getByText('Old cluster')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'More about Old cluster' })).toBeInTheDocument();
    const connections = screen.getByRole('list', { name: 'Connections of acme' });
    const rowOf = (name: string): HTMLElement => within(connections).getByText(name).closest('li') ?? connections;
    expect(within(rowOf('Connection c1')).getByRole('button', { name: 'More about Connection c1' })).toBeInTheDocument();
    // The clearing that failed so many times that it may be stopped offers Stop beside Retry, in the row of its connection.
    expect(within(rowOf('Connection c2')).getByRole('button', { name: 'Stop' })).toHaveAccessibleDescription('Stop clearing the recorded history of Connection c2');
    expect(within(rowOf('Connection c2')).getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expectNoProse(page);
  });
  it('draws how promptly the history is written as one segmented control of two glyphs and two words, whose sentences are tips, in each state, and saves the choice', async () => {
    for (const pace of ['live', 'economy']) {
      const m = await mount({ page: 'graphHistory', first: async () => snapshot(pace) });
      const group = await screen.findByRole('radiogroup', { name: 'Updates' });
      const [live, economy] = [within(group).getByRole('radio', { name: 'Live' }), within(group).getByRole('radio', { name: 'Economy' })];
      expect(live).toHaveAttribute('aria-checked', String(pace === 'live'));
      expect(economy).toHaveAttribute('aria-checked', String(pace === 'economy'));
      expect(live.querySelector('svg'), 'each choice has its glyph').not.toBeNull();
      expect(economy.querySelector('svg')).not.toBeNull();
      expect(live.getAttribute('data-ov-tip')).toBe('Records each change as it happens.');
      expect(economy.getAttribute('data-ov-tip')).toBe('Records the latest state at intervals. Smaller history; updates arrive later.');
      expect(screen.getByRole('img', { name: 'About Updates' }).getAttribute('data-ov-tip')).toContain('How a change is recorded');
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
    expect(screen.getByRole('img', { name: 'About Enabled' }).getAttribute('data-ov-tip')).toContain('Off, nothing is recorded or read');
    expectNoProse(page);
    expect(page.querySelector('[data-ov-part="help"]')).toBeNull();

    await m.user.click(toggle);
    await settle(m.clock);

    expect(m.host.calls.commit).toEqual([{ 'graphHistory.enabled': false }]);
    m.unmount();
    teardown();
  });
});
