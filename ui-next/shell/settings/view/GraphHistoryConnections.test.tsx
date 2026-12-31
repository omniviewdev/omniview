import type {
  GraphHistoryConnectionClear,
  GraphHistoryInfo,
  GraphHistoryRecordedType,
} from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ACCESS } from '../../../graph/words';
import { NOT_LIVE } from '../../core/history/NotLive';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphDouble } from '../../../testing/graphDouble';

// What the view binds is what the double of the host says of it: one that is current, unless a test makes its own (`hub.use`).
const hub = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => hub.use?.(binding),
}));
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import type { ConnectionsClient, ListedPlugin } from '../connectionsService';
import { RECORDED_SETTING, type RecordedClient } from '../model/recordedConnections';
import { category, setting } from '../model/testing';
import type { HostCommit, HostSnapshot } from '../model/types';
import type { GraphHistoryClearClient } from './clearClient';
import { GraphHistoryConnections } from './GraphHistoryConnections';
import type { ResourcesSource } from './connectionReadings';
import type { AccessSource } from './recordedAccess';

// One switch for each connection of each plugin, drawn from what the host lists and from the stored list: pressing one writes the whole list, and a recorded connection that no plugin lists is still there to turn off. The list says no
// sentence: a state of it is a mark or a state of a few words. A recorded connection whose access reaches no kind of its resources is marked, since its switch would say the opposite of what the host does. Invented names (Acme, east, west).

const PLUGINS: readonly ListedPlugin[] = [
  {
    plugin: 'acme',
    connections: [
      { id: 'east', name: 'East cluster' },
      { id: 'west', name: 'West cluster' },
    ],
  },
];

function hostWith(initial: string, refuse?: string, enabled?: boolean) {
  let stored = initial;
  const commits: string[] = [];
  const switches: unknown[] = [];
  const snapshot = (): HostSnapshot => ({
    categories: {
      graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
        ...(enabled === undefined ? [] : [setting('enabled', 'toggle', 'Enabled', '', enabled)]),
        setting('connections', 'text', 'Recorded connections', '', stored),
      ]),
    },
  });
  const client: RecordedClient = {
    snapshot: async () => snapshot(),
    commit: async (_scope, values): Promise<HostCommit> => {
      if (refuse !== undefined) {
        throw new Error(refuse);
      }

      const text = values[RECORDED_SETTING];
      if (typeof text === 'string') {
        commits.push(text);
        stored = text;
      }

      if ('graphHistory.enabled' in values) {
        switches.push(values['graphHistory.enabled']);
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: () => () => undefined,
  };
  return { client, commits, switches };
}

const listing = (plugins: readonly ListedPlugin[]): ConnectionsClient => ({
  list: async () => plugins,
  onChanged: () => () => undefined,
});

/** What the host says of one connection's recording: whether it is connected and the state of each kind it plans. */
const info = (
  connected: boolean,
  ...states: ReadonlyArray<GraphHistoryRecordedType['state']>
): GraphHistoryInfo => ({
  available: true,
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
  size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '1700000000000000',
  settings: [],
  neighbourhoodDepth: 2,
  skipped: [],
  recording: {
    connected,
    environment: true,
    unrecordedRelationships: [],
    types: states.map((state, index) => ({
      type: `acme::Kind${String(index)}`,
      state,
      partial: false,
    })),
  },
});

/** A host that follows the kinds of every connection: nothing is marked. */
const following: AccessSource = async () => info(true, 'recording');

/** A host that counts a few resources for any connection it is asked about. */
const counting = (): ResourcesSource => async () => ({
  types: [{ name: 'acme::Widget', count: 3 }],
  relationships: [],
  labelKeys: [],
  coverage: {
    partial: false,
    unobserved: [],
    unobservedTotal: 0,
    historyStart: '',
    beforeHistoryStart: false,
    skipped: [],
  },
  truncation: { truncated: false, causes: [] },
  settled: '',
});

hub.use = createGraphDouble().bindings.use as (binding: unknown) => unknown;
afterEach(cleanup);

describe('GraphHistoryConnections', () => {
  it('draws a switch for each connection, on only for the ones in the list, and no sentence', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={following}
      />,
    );

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    const west = await screen.findByRole('switch', { name: 'Record history of West cluster' });

    await waitFor(() => {
      expect(west).toHaveAttribute('aria-checked', 'true');
    });
    expect(east).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByText('Recorded connections')).toBeInTheDocument();
    expectNoProse(container);
  });

  it('writes the connection in when its switch is pressed on, and out when it is pressed off', async () => {
    const host = hostWith('[]');
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={following}
      />,
    );

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    await waitFor(() => {
      expect(east).not.toHaveAttribute('aria-disabled');
    });
    fireEvent.click(east);
    await waitFor(() => {
      expect(host.commits).toEqual(['[{"plugin":"acme","connection":"east"}]']);
    });
    await waitFor(() => {
      expect(
        screen.getByRole('switch', { name: 'Record history of East cluster' }),
      ).toHaveAttribute('aria-checked', 'true');
    });

    fireEvent.click(screen.getByRole('switch', { name: 'Record history of East cluster' }));
    await waitFor(() => {
      expect(host.commits).toEqual(['[{"plugin":"acme","connection":"east"}]', '[]']);
    });
  });

  it('keeps a recorded connection that no plugin lists, marked as not listed, so that it can be turned off', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"gone"}]');
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={following}
      />,
    );

    const gone = await screen.findByRole('switch', { name: 'Record history of gone of acme' });
    await waitFor(() => {
      expect(gone).not.toHaveAttribute('aria-disabled');
    });
    expect(gone).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('img', { name: 'Not listed' }).getAttribute('data-ov-tip')).toContain(
      'No plugin lists this connection now.',
    );
    expectNoProse(container);
    fireEvent.click(gone);

    await waitFor(() => {
      expect(host.commits).toEqual(['[]']);
    });
  });

  it('keeps the switch of a removed connection that is still among the recorded ones, so that it can be turned off before it comes back, and draws none for one that is not', async () => {
    const removed = (connection: string, name: string): GraphHistoryConnectionClear => ({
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
      gone: true,
      name,
    });
    const clear: GraphHistoryClearClient = {
      list: async () => [removed('gone', 'Old cluster'), removed('elsewhere', 'Other cluster')],
      clear: vi.fn<GraphHistoryClearClient['clear']>(),
      retry: vi.fn<GraphHistoryClearClient['retry']>(),
      stop: vi.fn<GraphHistoryClearClient['stop']>(),
      lost: async () => ({ unreadable: '' }),
    };
    const host = hostWith('[{"plugin":"acme","connection":"gone"}]');
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={following}
        clear={clear}
      />,
    );

    const gone = await screen.findByRole('switch', { name: 'Record history of Old cluster' });
    await waitFor(() => {
      expect(gone).not.toHaveAttribute('aria-disabled');
    });
    expect(gone).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getAllByRole('img', { name: 'Removed' }),
      'both are drawn as removed',
    ).toHaveLength(2);
    expect(
      screen.queryByRole('switch', { name: 'Record history of Other cluster' }),
      'nothing records for a removed connection that is not among the recorded ones',
    ).toBeNull();
    expect(
      screen.queryByRole('img', { name: 'Not listed' }),
      'and the one that is recorded is drawn once, as removed, and not as one that no plugin lists',
    ).toBeNull();
    expectNoProse(container);
    fireEvent.click(gone);

    await waitFor(() => {
      expect(host.commits).toEqual(['[]']);
    });
    await waitFor(() => {
      expect(
        screen.queryByRole('switch', { name: 'Record history of Old cluster' }),
        'it records no more, and the row stays for its history',
      ).toBeNull();
    });
    expect(screen.getByText('Old cluster')).toBeInTheDocument();
  });

  it('marks the connection whose change the host did not save, with the host’s words in its tip, and leaves the switch where it was', async () => {
    const host = hostWith('[]', 'The host refused.');
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={following}
      />,
    );

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    await waitFor(() => {
      expect(east).not.toHaveAttribute('aria-disabled');
    });
    fireEvent.click(east);

    const mark = await screen.findByRole('img', { name: 'Not saved' });
    expect(mark.getAttribute('data-ov-tip')).toContain('The host refused.');
    expect(screen.getByRole('switch', { name: 'Record history of East cluster' })).toHaveAttribute(
      'aria-checked',
      'false',
    );
  });

  it('says in a state of its own, with a retry, that the list of connections cannot be read, and draws no switch that is off', async () => {
    const host = hostWith('[]');
    const failing: ConnectionsClient = {
      list: async () => Promise.reject(new Error('down')),
      onChanged: () => () => undefined,
    };
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={failing}
        access={following}
      />,
    );

    expect(await screen.findByText('Can’t list connections')).toBeInTheDocument();
    expect(
      container.querySelector('[data-ov-part="empty-state"]')?.getAttribute('data-ov-tip'),
    ).toBe('The list of connections is unavailable.');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(screen.queryByRole('switch')).toBeNull();
    expectNoProse(container);
  });

  it('says in a state of its own that the recorded connections cannot be read, and retries the read', async () => {
    let reads = 0;
    const down: RecordedClient = {
      ...hostWith('[]').client,
      snapshot: async () =>
        ++reads < 2
          ? Promise.reject(new Error('down'))
          : hostWith('[]').client.snapshot({ kind: 'host' }),
    };
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={down}
        connections={listing(PLUGINS)}
        access={following}
      />,
    );

    expect(await screen.findByText('Can’t read the list')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(
      await screen.findByRole('switch', { name: 'Record history of East cluster' }),
    ).toBeInTheDocument();
  });

  it('has a state of its own, with no sentence, when no plugin lists a connection and none is recorded', async () => {
    const host = hostWith('[]');
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing([])}
        access={following}
      />,
    );

    expect(await screen.findByText('Nothing to record')).toBeInTheDocument();
    expectNoProse(container);
  });
});

describe('a recorded connection that records nothing', () => {
  it('is marked as the Graph page marks it, the stopped glyph and two words, with the sentence in its tip and its description and not on the page, and its switch still says what is chosen', async () => {
    const host = hostWith(
      '[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"west"}]',
    );
    const refused: AccessSource = async (_plugin, connection) =>
      connection === 'west'
        ? info(true, 'stopped', 'incomplete')
        : info(true, 'recording', 'stopped');
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={refused}
      />,
    );

    const mark = await screen.findByRole('img', { name: 'No access' });
    const row = mark.closest('li');
    if (row === null) {
      throw new Error('the mark is not in a row');
    }

    expect(row).toHaveTextContent('West cluster');
    expect(row).toHaveTextContent('No access');
    expect(mark.querySelector('[data-ov-glyph="circle-minus"]')).not.toBeNull();
    expect(mark.getAttribute('data-ov-tip')).toContain(
      'Recording is on, but this connection can’t read any kind of its resources',
    );
    expect(mark).toHaveAccessibleDescription(
      'Recording is on, but this connection can’t read any kind of its resources, so the host records nothing with it.',
    );
    expect(mark).toHaveAttribute('tabindex', '0');
    expect(row.querySelector('[role="switch"]')).toHaveAttribute('aria-checked', 'true');
    // East follows a kind, so it has no mark.
    expect(screen.getAllByRole('img', { name: 'No access' })).toHaveLength(1);
    expectNoProse(container);
  });

  it('says "Can’t record" when the host will not record the kinds the connection reads, as the Graph page does, and "No access" only when no kind can be read', async () => {
    const host = hostWith(
      '[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"west"}]',
    );
    const answers = new Map([
      ['east', info(true, 'noEnvironment', 'overLimit')],
      ['west', info(true, 'stopped', 'noEnvironment')],
    ]);
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={async (_plugin, connection) => answers.get(connection) ?? info(true, 'recording')}
      />,
    );

    // West has a kind that is stopped and another that the host will not record: not every kind is unreadable, so it is not "no access".
    const marks = await screen.findAllByRole('img', { name: 'Can’t record' });
    expect(marks).toHaveLength(2);
    expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();
    expect(marks[0]).toHaveAccessibleDescription(
      'Recording is on, but the host can’t record any kind of this connection, so history can’t start.',
    );
    expect(marks[0]?.querySelector('[data-ov-glyph="circle-minus"]')).not.toBeNull();
    expectNoProse(container);
  });

  it.each([
    ['one the host follows', async () => info(true, 'recording', 'stopped')],
    ['one that has only begun', async () => info(true, 'starting')],
    ['one that is listed again after a wait', async () => info(true, 'interrupted', 'stopped')],
    ['one that is not connected', async () => info(false, 'stopped')],
    ['one whose kinds the host has not planned yet', async () => info(true)],
    ['one the host could not be asked about', async () => Promise.reject(new Error('UNAVAILABLE'))],
  ])(
    'is not marked for %s, and only the recorded connection is asked about',
    async (_name, answer) => {
      const host = hostWith('[{"plugin":"acme","connection":"west"}]');
      const asked = vi.fn<AccessSource>(async () => answer());
      render(
        <GraphHistoryConnections
          level="h3"
          settings={host.client}
          connections={listing(PLUGINS)}
          access={asked}
          resources={counting()}
        />,
      );

      await waitFor(() => {
        expect(asked).toHaveBeenCalledTimes(1);
      });
      await act(async () => undefined);

      expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();
      expect(screen.queryByRole('img', { name: 'Can’t record' })).toBeNull();
      expect(
        asked.mock.calls.map(([plugin, connection]) => [plugin, connection]),
        'the one that is recorded',
      ).toEqual([['acme', 'west']]);
      expect(asked).toHaveBeenCalledWith('acme', 'west', expect.any(AbortSignal));
    },
  );

  it('follows the host: the mark comes when no kind is followed and goes when one is, as the status of the connection changes', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    let answer = info(true, 'starting');
    const asked: AccessSource = async () => answer;
    let changed: () => void = () => undefined;
    const statuses: ConnectionsClient = {
      list: async () => PLUGINS,
      onChanged: (listener) => {
        changed = listener;
        return () => undefined;
      },
    };
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={statuses}
        access={asked}
      />,
    );

    await screen.findByRole('switch', { name: 'Record history of West cluster' });
    expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();

    answer = info(true, 'stopped');
    act(() => {
      changed();
    });
    expect(await screen.findByRole('img', { name: 'No access' })).toBeInTheDocument();

    answer = info(true, 'recording');
    act(() => {
      changed();
    });
    await waitFor(() => {
      expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();
    });
  });

  it('reads what the host says of each recorded connection again when the host says that what a connection records changed, with nobody pressing anything', async () => {
    const double = createGraphDouble();
    hub.use = double.bindings.use as (binding: unknown) => unknown;
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    let answer = info(true, 'starting');
    const asked: AccessSource = async () => answer;
    const statuses: ConnectionsClient = {
      list: async () => PLUGINS,
      onChanged: () => () => undefined,
    };
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={statuses}
        access={asked}
      />,
    );

    await screen.findByRole('switch', { name: 'Record history of West cluster' });
    expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();

    answer = info(true, 'stopped');
    await act(async () => {
      double.bindings.signal({ recording: true });
    });
    expect(await screen.findByRole('img', { name: 'No access' })).toBeInTheDocument();
  });

  it('never holds the list: the rows and their switches are there while the host has not answered, and a switch still writes', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    const silent: AccessSource = async () => new Promise<never>(() => undefined);
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={silent}
      />,
    );

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    expect(screen.getByRole('switch', { name: 'Record history of West cluster' })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    await waitFor(() => {
      expect(east).not.toHaveAttribute('aria-disabled');
    });
    fireEvent.click(east);

    await waitFor(() => {
      expect(host.commits).toEqual([
        '[{"plugin":"acme","connection":"west"},{"plugin":"acme","connection":"east"}]',
      ]);
    });
    expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();
  });

  it('cancels what it asked the host when the page goes', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    const signals: AbortSignal[] = [];
    const silent: AccessSource = async (_plugin, _connection, signal) => {
      signals.push(signal);
      return new Promise<never>(() => undefined);
    };

    const { unmount } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={silent}
      />,
    );

    await waitFor(() => {
      expect(signals).toHaveLength(1);
    });
    expect(signals.map((signal) => signal.aborted)).toEqual([false]);
    unmount();

    expect(
      signals.map((signal) => signal.aborted),
      'the call about the connection',
    ).toEqual([true]);
  });

  it('cancels the batch that is waiting when the recorded set changes, and asks again for the new set', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    const signals: AbortSignal[] = [];
    const silent: AccessSource = async (_plugin, _connection, signal) => {
      signals.push(signal);
      return new Promise<never>(() => undefined);
    };

    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={silent}
      />,
    );
    await waitFor(() => {
      expect(signals).toHaveLength(1);
    });

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    await waitFor(() => {
      expect(east).not.toHaveAttribute('aria-disabled');
    });
    fireEvent.click(east);

    // West, then West and East: the first batch was cancelled and the second is waiting.
    await waitFor(() => {
      expect(signals).toHaveLength(3);
    });
    expect(signals.map((signal) => signal.aborted)).toEqual([true, false, false]);
  });

  it('drops the mark of a connection at once when it is switched off, with no new answer from the host', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    const refused: AccessSource = async () => info(true, 'stopped');
    render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={refused}
      />,
    );

    await screen.findByRole('img', { name: 'No access' });
    const west = screen.getByRole('switch', { name: 'Record history of West cluster' });
    await waitFor(() => {
      expect(west).not.toHaveAttribute('aria-disabled');
    });
    fireEvent.click(west);

    await waitFor(() => {
      expect(screen.queryByRole('img', { name: 'No access' })).toBeNull();
    });
  });
});

describe('GraphHistoryConnections, when the window is not told of changes', () => {
  it('draws the mark of a page that is not live beside the title, once the window has not been told for a while, and no sentence', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const double = createGraphDouble();
      hub.use = double.bindings.use as (binding: unknown) => unknown;
      double.bindings.live(false);
      const host = hostWith('[{"plugin":"acme","connection":"west"}]');
      const { container } = render(
        <GraphHistoryConnections
          level="h3"
          resources={counting()}
          settings={host.client}
          connections={listing(PLUGINS)}
          access={following}
        />,
      );
      await screen.findByRole('switch', { name: 'Record history of East cluster' });
      expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();

      await act(async () => {
        vi.advanceTimersByTime(10_000);
      });
      expect(screen.getByRole('img', { name: NOT_LIVE })).toBeInTheDocument();
      expectNoProse(container);

      await act(async () => {
        double.bindings.live(true);
      });
      expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('GraphHistoryConnections, while the whole history is off', () => {
  it('draws every switch off and unavailable, marks nothing, asks the host nothing, and turns nothing on when one is pressed', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]', undefined, false);
    const asked = vi.fn(following);
    const { container } = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={asked}
      />,
    );

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    const west = await screen.findByRole('switch', { name: 'Record history of West cluster' });

    await waitFor(() => {
      expect(east).toHaveAttribute('aria-disabled', 'true');
    });
    expect(west).toHaveAttribute('aria-disabled', 'true');
    expect(west, 'in the list, and not recording').toHaveAttribute('aria-checked', 'false');
    expect(east).toHaveAttribute('aria-checked', 'false');
    expect(container.querySelector('[data-ov-part="records-nothing"]')).toBeNull();
    expectNoProse(container);

    fireEvent.click(east);
    await act(async () => {
      await Promise.resolve();
    });
    expect(host.commits).toEqual([]);
    expect(host.switches).toEqual([]);
    expect(asked).not.toHaveBeenCalled();
  });
});

describe('GraphHistoryConnections, while the history can’t record', () => {
  /** What the hub says of every history when it can't be used, and why. */
  const unavailable = (reason: GraphHistoryInfo['reason']): GraphHistoryInfo => ({
    ...info(false),
    available: false,
    ...(reason === undefined ? {} : { reason }),
    historyStart: '',
    recording: undefined,
  });

  const draw = async (stored: string, said?: GraphHistoryInfo, enabled?: boolean) => {
    const double = createGraphDouble();
    hub.use = double.bindings.use as (binding: unknown) => unknown;
    if (said !== undefined) {
      double.bindings.say('info', said);
    }

    const host = hostWith(stored, undefined, enabled);
    const view = render(
      <GraphHistoryConnections
        level="h3"
        resources={counting()}
        settings={host.client}
        connections={listing(PLUGINS)}
        access={following}
      />,
    );
    await screen.findByRole('switch', { name: 'Record history of West cluster' });
    return { double, view };
  };

  const WEST = '[{"plugin":"acme","connection":"west"}]';
  const rowOf = (name: string): HTMLElement => {
    const row = screen.getByRole('switch', { name: `Record history of ${name}` }).closest('li');
    if (row === null) {
      throw new Error('the switch is in no row');
    }

    return row;
  };

  it.each([
    [
      'file',
      'History unavailable',
      // True for a file that could not be opened and for one found damaged while it was in use.
      'Nothing is recorded now. The history file can’t be used. A damaged file is set aside when Omniview quits or starts, and a new history begins. The old one is kept for up to 30 days.',
    ],
    [
      'notInBuild',
      'Not in this build',
      `Nothing is recorded now. ${ACCESS.notInBuild.description}`,
    ],
  ] as const)(
    'says, at the switch that is on, that nothing is recorded and why when the reason is %s, and leaves the switch as the person chose',
    async (reason, word, detail) => {
      const { view } = await draw(WEST, unavailable(reason));

      const mark = await screen.findByRole('img', { name: word });
      expect(mark).toHaveAccessibleDescription(detail);
      expect(rowOf('West cluster')).toContainElement(mark);
      expect(screen.getByRole('switch', { name: 'Record history of West cluster' })).toBeChecked();
      // The switch that is off records nothing by the person's choice.
      expect(screen.getAllByRole('img', { name: word })).toHaveLength(1);
      expectNoProse(view.container);
    },
  );

  it('says it once, beside the title, when no switch of a connection is on', async () => {
    await draw('[]', unavailable('file'));

    const mark = await screen.findByRole('img', { name: 'History unavailable' });
    expect(mark.closest('li')).toBeNull();
    expect(screen.getAllByRole('img', { name: 'History unavailable' })).toHaveLength(1);
  });

  it('says nothing of a reason of off, which is what the switches already say', async () => {
    await draw(WEST, unavailable('off'));

    expect(screen.queryByRole('img', { name: 'History unavailable' })).toBeNull();
  });

  it('says nothing while the person has the whole history off', async () => {
    await draw(WEST, unavailable('file'), false);

    expect(screen.queryByRole('img', { name: 'History unavailable' })).toBeNull();
  });

  it('takes it away, and puts it back, as the host says, without the page being opened again', async () => {
    const figuresOfWest = () => rowOf('West cluster').querySelector('[data-ov-part="figures"]');
    const { double } = await draw(WEST);
    expect(screen.queryByRole('img', { name: 'History unavailable' })).toBeNull();
    await waitFor(() => {
      expect(figuresOfWest()).not.toBeNull();
    });

    await act(async () => {
      double.bindings.say('info', unavailable('file'));
    });
    expect(screen.getByRole('img', { name: 'History unavailable' })).toBeInTheDocument();
    // A row that records nothing has no figures to show, and so stays one line.
    expect(figuresOfWest()).toBeNull();

    await act(async () => {
      double.bindings.say('info', info(false));
    });
    expect(screen.queryByRole('img', { name: 'History unavailable' })).toBeNull();
    expect(screen.getByRole('switch', { name: 'Record history of West cluster' })).toBeChecked();
  });
});
