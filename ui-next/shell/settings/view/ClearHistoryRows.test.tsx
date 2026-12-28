import { MenuHost } from '@omniviewdev/kit';
import type { GraphHistoryConnectionClear } from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../palette/testing';
import { installPopover, teardown } from '../../notices/testing';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphDouble, type GraphDouble } from '../../../testing/graphDouble';
import type { ConnectionsClient } from '../connectionsService';
import type { RecordedClient } from '../model/recordedConnections';
import { category, setting } from '../model/testing';
import type { HostSnapshot } from '../model/types';
import type { GraphHistoryClearClient } from './clearClient';
import { GraphHistoryConnections } from './GraphHistoryConnections';
import type { AccessSource } from './recordedAccess';

// A person clears the recorded history of a connection from the small control of its row in Recorded connections, whether recording is on or off: the control opens the row's menu, where Clear history is. What is deleted and that it cannot
// be undone are said in a confirm dialog when the person makes the choice, with every other connection that has the same history named, and nothing is sent before it is confirmed. What the host does is a line under the row: a mark, a
// count and a bar while it clears, a pause with a retry, and a stop once it has failed several times, and a mark with the compaction beside it when the files may still hold what was deleted. The rows say no sentence. Invented names
// (Acme, East, West, North).

// What the view binds is what the double of the host says of it (`graph`, made for each test).
const hub = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => hub.use?.(binding),
}));

let graph: GraphDouble;
beforeAll(() => {
  installDialog();
  installPopover();
});
beforeEach(() => {
  graph = createGraphDouble();
  hub.use = graph.bindings.use as (binding: unknown) => unknown;
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});
afterAll(teardown);

const MARCH = '1772366400000000'; // 2026-03-01 12:00 UTC.

const names: ConnectionsClient = {
  list: async () => [
    {
      plugin: 'acme',
      connections: [
        { id: 'east', name: 'East cluster' },
        { id: 'west', name: 'West cluster' },
        { id: 'north', name: 'North cluster' },
      ],
    },
  ],
  onChanged: () => () => undefined,
};

/** Two connections that a plugin gave the same name: only their ids tell them apart. */
const twins: ConnectionsClient = {
  list: async () => [
    {
      plugin: 'acme',
      connections: [
        { id: 'east', name: 'Cluster' },
        { id: 'west', name: 'Cluster' },
        { id: 'north', name: 'North cluster' },
      ],
    },
  ],
  onChanged: () => () => undefined,
};

/** The host records West and not East: the switches say so, and the rows offer to clear either. */
const recorded: RecordedClient = {
  snapshot: async (): Promise<HostSnapshot> => ({
    categories: {
      graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
        setting(
          'connections',
          'text',
          'Recorded connections',
          '',
          '[{"plugin":"acme","connection":"west"}]',
        ),
      ]),
    },
  }),
  commit: async () => {
    throw new Error('not used');
  },
  onChanged: () => () => undefined,
};

/** A host whose access reads are not answered: no row is marked. */
const unread: AccessSource = async () => Promise.reject(new Error('UNAVAILABLE'));

const entry = (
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
const shares = (...connections: string[]) =>
  connections.map((connection) => ({ pluginID: 'acme', connection }));
const targetOf = (connection: string) => ({ pluginID: 'acme', route: { connection } });

/** A host that remembers: what it lists is what it last said, and a choice answers with the connection as it stands after it. */
const clientOf = (
  entries: readonly GraphHistoryConnectionClear[],
  answer?: (
    request: Parameters<GraphHistoryClearClient['clear']>[0],
  ) => GraphHistoryConnectionClear,
) => {
  let standing = entries;
  const stands = (connection: string): GraphHistoryConnectionClear =>
    standing.find((held) => held.connection === connection) ?? entry(connection);
  const settle = (after: GraphHistoryConnectionClear): GraphHistoryConnectionClear => {
    standing = standing.map((held) => (held.connection === after.connection ? after : held));
    return after;
  };

  return {
    list: vi.fn<GraphHistoryClearClient['list']>(async () => standing),
    clear: vi.fn<GraphHistoryClearClient['clear']>(async (request) =>
      settle(
        answer?.(request) ??
          entry(request.target.route.connection, {
            state: 'clearing',
            also: request.also.map(({ pluginID, connection }) => ({ pluginID, connection })),
          }),
      ),
    ),
    retry: vi.fn<GraphHistoryClearClient['retry']>(async (target) =>
      stands(target.route.connection ?? ''),
    ),
    stop: vi.fn<GraphHistoryClearClient['stop']>(async (target) =>
      settle({ ...stands(target.route.connection ?? ''), stoppable: false, stopping: true }),
    ),
    lost: vi.fn<GraphHistoryClearClient['lost']>(async () => ({ unreadable: '' })),
  };
};

const roomy = async () => ({
  fileBytes: 1_000_000_000,
  neededBytes: 2_000_000_000,
  freeBytes: 50_000_000_000,
  freeKnown: true,
});
const shown = (
  client: GraphHistoryClearClient,
  compact: () => Promise<void> = async () => undefined,
  cost = roomy,
  list: ConnectionsClient = names,
) =>
  render(
    <MenuHost>
      <GraphHistoryConnections
        level="h3"
        settings={recorded}
        connections={list}
        access={unread}
        clear={client}
        compact={compact}
        cost={cost}
      />
    </MenuHost>,
  );
const rowOf = (name: string): HTMLElement => {
  const row = screen.getByText(name).closest('li');
  if (row === null) {
    throw new Error(`no row of ${name}`);
  }

  return row;
};

const tipOf = (name: string) => screen.getByRole('img', { name }).getAttribute('data-ov-tip') ?? '';

/** The small controls of the rows, once the rows and what the host says of their histories are drawn. */
const controls = async () => screen.findAllByRole('button', { name: /^More about / });
/** Opens the menu of the row's control: the `index`th of them when rows share a name. */
const openMenu = (name: string, index = 0): HTMLElement => {
  fireEvent.click(screen.getAllByRole('button', { name: `More about ${name}` })[index], {
    detail: 1,
  });
  return screen.getByRole('menu');
};

const itemsOf = (menu: HTMLElement) =>
  within(menu)
    .getAllByRole('menuitem')
    .map((item) => item.getAttribute('aria-label'));
/** Opens the row's menu, chooses Clear history and waits for the dialog. */
const chooseClear = async (name: string): Promise<HTMLElement> => {
  fireEvent.click(within(openMenu(name)).getByRole('menuitem', { name: 'Clear history' }));
  return screen.findByRole('dialog', { name: 'Clear history' });
};

describe('clearing the history of a connection from its row', () => {
  it('offers one small control on every row whose history the host knows, recording on or off, and on no other, with Clear history in its menu, and sends nothing before a choice', async () => {
    const client = clientOf([
      entry('east', { also: shares('west') }),
      entry('west', { also: shares('east') }),
    ]);
    const { container } = shown(client);

    expect(await controls()).toHaveLength(2);
    expect(
      screen.queryByRole('button', { name: 'Clear' }),
      'no row carries a button for it: it is in the menu',
    ).toBeNull();
    expect(
      within(rowOf('North cluster')).queryByRole('button', { name: /^More about / }),
    ).toBeNull();
    // The switch of East is off and its row offers all the same: what was recorded is there to delete.
    expect(within(rowOf('East cluster')).getByRole('switch')).toHaveAttribute(
      'aria-checked',
      'false',
    );
    expectNoProse(container);

    const menu = openMenu('East cluster');
    expect(itemsOf(menu)).toEqual(['Clear history']);
    expect(client.clear).not.toHaveBeenCalled();
  });

  it('asks before it clears: the dialog says what is deleted and that it cannot be undone, names the connection and every other that has the history, and sends nothing until it is confirmed', async () => {
    const client = clientOf([
      entry('east', { also: shares('west', 'gone') }),
      entry('west', { also: shares('east', 'gone') }),
    ]);
    shown(client);
    await controls();

    const dialog = await chooseClear('East cluster');
    expect(
      within(dialog).getByText(
        'Deletes everything recorded in this history: resources, relationships and coverage.',
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('This cannot be undone.')).toBeInTheDocument();
    expect(within(dialog).getByText('East cluster')).toBeInTheDocument();
    // The connections that have the history too, a connection that no plugin lists by its id, and none that does not have it.
    expect(within(dialog).getByRole('group', { name: 'Also clears for' })).toHaveTextContent(
      'West clustergone',
    );
    expect(within(dialog).queryByText('North cluster')).toBeNull();
    expect(client.clear).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(client.clear).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();

    fireEvent.click(
      within(await chooseClear('East cluster')).getByRole('button', { name: 'Clear' }),
    );

    expect(await screen.findAllByRole('img', { name: 'Clearing' })).not.toHaveLength(0);
    expect(client.clear).toHaveBeenCalledExactlyOnceWith({
      target: targetOf('east'),
      also: shares('west', 'gone'),
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('says how many histories the choice clears when the connection has more than one, and says "this history" when it has one', async () => {
    shown(clientOf([entry('east', { histories: 3 }), entry('west')]));
    await controls();

    const many = await chooseClear('East cluster');
    expect(
      within(many).getByText(
        'Deletes everything recorded in these 3 histories: resources, relationships and coverage.',
      ),
    ).toBeInTheDocument();
    expect(
      within(many).queryByText(
        'Deletes everything recorded in this history: resources, relationships and coverage.',
      ),
    ).toBeNull();
    fireEvent.click(within(many).getByRole('button', { name: 'Cancel' }));

    const one = await chooseClear('West cluster');
    expect(
      within(one).getByText(
        'Deletes everything recorded in this history: resources, relationships and coverage.',
      ),
    ).toBeInTheDocument();
  });

  it('tells connections that have the same name apart by their ids, and draws one chip for each connection that shares the history', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    shown(
      clientOf([entry('east', { also: shares('west') }), entry('west', { also: shares('east') })]),
      undefined,
      undefined,
      twins,
    );
    await controls();

    fireEvent.click(
      within(openMenu('Cluster', 0)).getByRole('menuitem', { name: 'Clear history' }),
    );
    const dialog = await screen.findByRole('dialog', { name: 'Clear history' });

    // The subject is the row that was pressed, and the chip is the other: by the name alone they would be one.
    expect(within(dialog).getByText('Cluster (east)')).toBeInTheDocument();
    expect(within(dialog).getByRole('group', { name: 'Also clears for' })).toHaveTextContent(
      'Cluster (west)',
    );
    expect(error, 'every chip has a key of its own').not.toHaveBeenCalled();
  });

  it('sends exactly the connections the dialog showed, whatever the host says by the time it is confirmed', async () => {
    const client = clientOf([
      entry('east', { also: shares('west') }),
      entry('west', { also: shares('east') }),
    ]);
    shown(client);
    await controls();
    await chooseClear('East cluster');

    // Another connection comes to the history while the dialog is open, and the next listing says so.
    client.list.mockResolvedValue([
      entry('east', { also: shares('west', 'north') }),
      entry('west', { also: shares('east', 'north') }),
    ]);
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Clear' }));

    await waitFor(() => {
      expect(client.clear).toHaveBeenCalledTimes(1);
    });
    expect(client.clear.mock.calls[0]?.[0].also).toEqual(shares('west'));
  });

  it('keeps the dialog open with the reason when a choice could not be saved, and asks the host again what it holds', async () => {
    const client = clientOf([entry('east')]);
    client.clear.mockRejectedValue(new Error('UNAVAILABLE'));
    shown(client);
    await controls();

    fireEvent.click(
      within(await chooseClear('East cluster')).getByRole('button', { name: 'Clear' }),
    );

    expect(await screen.findByText('The choice could not be saved.')).toBeInTheDocument();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    await waitFor(() => {
      expect(client.list.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
  });

  it('closes the dialog and says, in one line, that the history changed when the host refuses the choice for that', async () => {
    const client = clientOf([entry('east', { also: shares('west') })]);
    client.clear.mockRejectedValue({
      code: 'RESET_REQUIRED',
      title: 'Reset required',
      message: 'The connections that share this history changed since you looked.',
    });
    const { container } = shown(client);
    await controls();

    fireEvent.click(
      within(await chooseClear('East cluster')).getByRole('button', { name: 'Clear' }),
    );

    expect(await screen.findByText('History changed')).toBeInTheDocument();
    expect(screen.getByText('Nothing was cleared.')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(container.querySelectorAll('[data-ov-part="notice"]')).toHaveLength(1);
    expectNoProse(container);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(container.querySelector('[data-ov-part="notice"]')).toBeNull();
  });

  it('draws a clearing as a mark, a count and a bar, with no control to clear it again, and no sentence', async () => {
    const { container } = shown(clientOf([entry('east', { state: 'clearing', removed: 1000 })]));

    expect(await screen.findByRole('img', { name: 'Clearing' })).toBeInTheDocument();
    const line = container.querySelector('[data-ov-part="clear-line"]');
    expect(line?.getAttribute('data-ov-state')).toBe('clearing');
    expect(line?.querySelector('[data-ov-glyph="loader-circle"]')).not.toBeNull();
    expect(line?.querySelector('[data-ov-part="state-word"]')).toHaveTextContent('Clearing');
    expect(line?.querySelector('[data-ov-part="deleted"]')).toHaveTextContent('1,000 deleted');
    expect(screen.getByRole('progressbar', { name: 'Clearing history' })).toBeInTheDocument();
    expect(tipOf('Clearing')).toContain(
      'Everything recorded of this history is being deleted, a little at a time',
    );
    expect(
      within(rowOf('East cluster')).queryByRole('button', { name: /^More about / }),
    ).toBeNull();
    expect(within(rowOf('East cluster')).queryByRole('button', { name: /Stop|Retry/ })).toBeNull();
    expectNoProse(container);
  });

  it('draws a clearing that stopped with the pause and a retry that asks the host to go on at once, and claims nothing and chooses nothing again', async () => {
    const client = clientOf([
      entry('east', { state: 'clearing', removed: 40, failure: 'limit', also: shares('west') }),
    ]);
    const { container } = shown(client);

    expect(await screen.findByRole('img', { name: 'Paused' })).toBeInTheDocument();
    expect(
      container.querySelector('[data-ov-part="clear-line"] [data-ov-glyph="pause"]'),
    ).not.toBeNull();
    expect(tipOf('Paused')).toContain('The history has no room to go on, so the clearing paused.');
    expect(
      container.querySelector('[data-ov-part="clear-line"] [data-ov-part="state-word"]'),
    ).toHaveTextContent('Paused');
    const retry = screen.getByRole('button', { name: 'Retry' });
    expect(retry).toHaveAccessibleDescription('Retry the recorded history of East cluster');
    expect(
      screen.queryByRole('button', { name: 'Stop' }),
      'it has not failed enough looks: there is nothing to stop yet',
    ).toBeNull();
    expectNoProse(container);

    fireEvent.click(retry);

    await waitFor(() => {
      expect(client.retry).toHaveBeenCalledExactlyOnceWith(targetOf('east'));
    });
    expect(
      client.clear,
      'a retry is not a choice to clear: it is not checked against what the row showed, and claims nothing',
    ).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('offers Stop beside Retry once the host says the clearing may be stopped, asks in a dialog that says the history is left partly deleted, and sends the stop only when it is confirmed', async () => {
    const client = clientOf([
      entry('east', {
        state: 'clearing',
        removed: 40,
        begun: true,
        failure: 'unavailable',
        stoppable: true,
        also: shares('west'),
      }),
    ]);
    const { container } = shown(client);

    const stop = await screen.findByRole('button', { name: 'Stop' });
    expect(stop).toHaveAccessibleDescription('Stop clearing the recorded history of East cluster');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expectNoProse(container);

    fireEvent.click(stop);

    const dialog = await screen.findByRole('dialog', { name: 'Stop clearing' });
    expect(within(dialog).getByText('The history is left partly deleted.')).toBeInTheDocument();
    expect(
      within(dialog).getByText('What was deleted stays deleted, and what is left is read again.'),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('East cluster')).toBeInTheDocument();
    expect(within(dialog).getByRole('group', { name: 'Also stops for' })).toHaveTextContent(
      'West cluster',
    );
    expect(client.stop).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(client.stop).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Stop clearing' })).getByRole('button', {
        name: 'Stop',
      }),
    );

    await waitFor(() => {
      expect(client.stop).toHaveBeenCalledExactlyOnceWith(targetOf('east'));
    });
    expect(client.clear, 'stopping is not a choice to clear').not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The host has the choice and has not told the history yet: the row says so, and offers no second stop.
    expect(await screen.findByRole('img', { name: 'Stopping' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    expect(
      container.querySelector('[data-ov-part="clear-line"] [data-ov-part="state-word"]'),
    ).toHaveTextContent('Stopping');
    expect(
      container.querySelector('[data-ov-part="clear-line"] [data-ov-glyph="loader-circle"]'),
    ).not.toBeNull();
    expectNoProse(container);
  });

  it('says that nothing was deleted yet when the person stops a clearing whose history has answered no step, and keeps the dialog open with the reason when the stop could not be saved', async () => {
    const client = clientOf([
      entry('east', { state: 'clearing', removed: 0, failure: 'unavailable', stoppable: true }),
    ]);
    client.stop.mockRejectedValue(new Error('UNAVAILABLE'));
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Stop' }));
    const dialog = await screen.findByRole('dialog', { name: 'Stop clearing' });
    expect(
      within(dialog).getByText('Nothing was deleted yet, so the history is left as it was.'),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText('The history is left partly deleted.')).toBeNull();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Stop' }));

    expect(await screen.findByText('The choice could not be saved.')).toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: 'Stop clearing' })).toBeInTheDocument();
  });

  it('does not say that nothing was deleted once the history answered a step, though the count is zero: it may have deleted rows, and the stop leaves it partly deleted', async () => {
    shown(
      clientOf([
        entry('east', {
          state: 'clearing',
          removed: 0,
          begun: true,
          failure: 'unavailable',
          stoppable: true,
        }),
      ]),
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Stop' }));
    const dialog = await screen.findByRole('dialog', { name: 'Stop clearing' });

    expect(within(dialog).getByText('The history is left partly deleted.')).toBeInTheDocument();
    expect(
      within(dialog).queryByText('Nothing was deleted yet, so the history is left as it was.'),
    ).toBeNull();
    expect(
      within(dialog).getByText('What was deleted stays deleted, and what is left is read again.'),
    ).toBeInTheDocument();
  });

  it('closes the dialog of a stop without a word when the host says the clearing went on since the person looked, and the row shows it going on, since nothing changed in what the connections share', async () => {
    const client = clientOf([
      entry('east', { state: 'clearing', removed: 40, failure: 'unavailable', stoppable: true }),
    ]);
    client.stop.mockRejectedValue({
      code: 'CONFLICT',
      title: 'Conflict',
      message: 'The clearing is going on: it may be stopped when it cannot go on.',
    });
    const { container } = shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Stop' }));
    const dialog = await screen.findByRole('dialog', { name: 'Stop clearing' });
    // The loop tried the clearing again meanwhile, and a step succeeded: the host says what it holds to the next look.
    client.list.mockResolvedValue([entry('east', { state: 'clearing', removed: 90 })]);
    fireEvent.click(within(dialog).getByRole('button', { name: 'Stop' }));

    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(
      screen.queryByText('History changed'),
      'the connections that share the history did not change, and nothing says so',
    ).toBeNull();
    expect(container.querySelector('[data-ov-part="notice"]')).toBeNull();
    await waitFor(() => {
      expect(rowOf('East cluster').querySelector('[data-ov-part="deleted"]')).toHaveTextContent(
        '90 deleted',
      );
    });
    expect(
      screen.queryByRole('button', { name: 'Stop' }),
      'it is going on, and is not one to stop',
    ).toBeNull();
    expect(screen.getByRole('img', { name: 'Clearing' })).toBeInTheDocument();
    expectNoProse(container);
  });

  it('draws a clearing that was stopped as partly cleared, with what it deleted and when, the compaction beside it while the files may hold it, and a Clear in its menu', async () => {
    const compact = vi.fn(async () => undefined);
    const { container } = shown(
      clientOf([entry('east', { state: 'stopped', removed: 40, finished: MARCH })]),
      compact,
    );

    expect(await screen.findByRole('img', { name: 'Partly cleared' })).toBeInTheDocument();
    const line = container.querySelector('[data-ov-part="clear-line"]');
    expect(line?.getAttribute('data-ov-state')).toBe('stopped');
    expect(line?.querySelector('[data-ov-glyph="circle-half"]')).not.toBeNull();
    expect(line?.querySelector('[data-ov-part="state-word"]')).toHaveTextContent('Partly cleared');
    expect(line?.querySelector('[data-ov-part="deleted"]')).toHaveTextContent('40 deleted');
    expect(line?.querySelector('[data-ov-part="time"]')?.getAttribute('data-ov-tip')).toBe(
      'When the clearing was stopped.',
    );
    expect(tipOf('Partly cleared')).toContain(
      'the clearing was stopped with 40 records deleted from the history. What was left stays in the history.',
    );
    expect(screen.queryByRole('button', { name: /Stop|Retry/ })).toBeNull();
    expect(await screen.findByText('2.0 GB')).toBeInTheDocument();
    // What was recorded is there, so the person may choose to clear it all.
    expect(itemsOf(openMenu('East cluster'))).toEqual(['Clear history']);
    expectNoProse(container);
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    await waitFor(() => {
      expect(compact).toHaveBeenCalledTimes(1);
    });
    cleanup();

    shown(
      clientOf([
        entry('east', { state: 'stopped', removed: 40, finished: MARCH, compacted: true }),
      ]),
    );
    expect(await screen.findByRole('img', { name: 'Partly cleared' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Compact' })).toBeNull();
  });

  it('draws a history that was cleared but may still be in the files with the compaction beside it, and offers nothing once it was compacted', async () => {
    const compact = vi.fn(async () => undefined);
    const { container } = shown(
      clientOf([
        entry('east', { state: 'cleared', removed: 1040, finished: MARCH, clearable: false }),
      ]),
      compact,
    );

    expect(await screen.findByRole('img', { name: 'Cleared, not compacted' })).toBeInTheDocument();
    expect(
      container.querySelector('[data-ov-part="clear-line"] [data-ov-glyph="circle-half"]'),
    ).not.toBeNull();
    expect(container.querySelector('[data-ov-part="deleted"]')).toHaveTextContent('1,040 deleted');
    expect(container.querySelector('[data-ov-part="time"]')?.getAttribute('data-ov-tip')).toBe(
      'When the clearing ended.',
    );
    expect(tipOf('Cleared, not compacted')).toContain(
      'They may stay in the history’s files until it is compacted.',
    );
    // What compacting needs and what the disk has free, beside the button; the history has none recorded now, so no menu to clear it.
    expect(await screen.findByText('2.0 GB')).toBeInTheDocument();
    expect(
      within(rowOf('East cluster')).queryByRole('button', { name: /^More about / }),
    ).toBeNull();
    expectNoProse(container);
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    await waitFor(() => {
      expect(compact).toHaveBeenCalledTimes(1);
    });
    cleanup();

    const done = shown(
      clientOf([
        entry('east', { state: 'cleared', removed: 1040, finished: MARCH, compacted: true }),
      ]),
    );
    expect(await screen.findByRole('img', { name: 'Cleared' })).toBeInTheDocument();
    expect(
      done.container.querySelector('[data-ov-part="clear-line"] [data-ov-glyph="status-success"]'),
    ).not.toBeNull();
    expect(tipOf('Cleared')).toContain('They are gone from the history’s files too.');
    expect(screen.queryByRole('button', { name: 'Compact' })).toBeNull();
    // A history that records again can be cleared again, and the row still says what became of the last clearing.
    expect(
      within(rowOf('East cluster')).getByRole('button', { name: 'More about East cluster' }),
    ).toBeInTheDocument();
  });

  it('marks the section once, with a tip that says when and what may be gone, when the host lost its record, and draws no mark when it did not', async () => {
    const lost = clientOf([entry('east')]);
    lost.lost.mockResolvedValue({ unreadable: MARCH });
    const { container } = shown(lost);

    const mark = await screen.findByRole('img', { name: 'Record lost' });
    expect(screen.getAllByRole('img', { name: 'Record lost' })).toHaveLength(1);
    expect(mark.getAttribute('data-ov-tip')).toMatch(
      /^Record lost\nOn Mar 1, 2026.*, the host could not read what it had recorded of your choices, and moved it aside\.\nChoices about older details and clearings that were under way may have been lost\.$/,
    );
    expect(
      mark.closest('h3, [class*="heading"]'),
      'it is beside the title of the section',
    ).not.toBeNull();
    expect(container.querySelector('[data-ov-glyph="status-warning"]')).not.toBeNull();
    expectNoProse(container);
    // The rows are there whatever the host lost.
    expect(await controls()).toHaveLength(1);
    cleanup();

    const intact = clientOf([entry('east')]);
    shown(intact);
    await controls();
    expect(screen.queryByRole('img', { name: 'Record lost' })).toBeNull();
    expect(intact.lost).toHaveBeenCalledTimes(1);
  });

  it('reads the list again when the host says that its record changed, so that the count moves, and never by the clock', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
    let asked = 0;
    const client = clientOf([]);
    client.list.mockImplementation(async () => {
      asked += 1;
      return [entry('east', { state: 'clearing', removed: 100 * asked })];
    });
    const { container } = shown(client);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const before = asked;
    expect(container.querySelector('[data-ov-part="deleted"] b')).toHaveTextContent(
      (before * 100).toLocaleString('en-US'),
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
    });
    expect(asked, 'a clearing under way is not asked about by the clock').toBe(before);

    await act(async () => {
      graph.bindings.signal({ record: true });
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(asked, 'how far a clearing has gone is the host’s record').toBe(before + 1);
    expect(container.querySelector('[data-ov-part="deleted"] b')).toHaveTextContent(
      ((before + 1) * 100).toLocaleString('en-US'),
    );

    client.list.mockImplementation(async () => {
      asked += 1;
      return [entry('east', { state: 'cleared', removed: 500, finished: MARCH, compacted: true })];
    });
    await act(async () => {
      graph.bindings.signal({ recording: true });
      await vi.advanceTimersByTimeAsync(0);
    });
    const settled = asked;
    await act(async () => {
      graph.bindings.signal({ data: true });
      await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
    });
    expect(
      asked,
      'what the host says of the changes of the history is none of this list, and nothing is under way',
    ).toBe(settled);
  });

  it('stops following when the page goes', async () => {
    shown(clientOf([entry('east')]));
    await controls();
    expect(graph.bindings.held('info').length).toBeGreaterThan(0);

    cleanup();
    expect(graph.bindings.held()).toEqual([]);
  });

  it('lists a connection that was removed, by the name it had, with the menu that clears its history and no switch, and names it in the dialog of a connection that shares the history', async () => {
    const client = clientOf([
      entry('west', { also: shares('gone') }),
      entry('gone', { gone: true, name: 'Old cluster', also: shares('west') }),
    ]);
    const { container } = shown(client);
    await controls();

    const row = rowOf('Old cluster');
    expect(
      within(screen.getByRole('list', { name: 'Removed connections' })).getByText('Old cluster'),
    ).toBeInTheDocument();
    expect(within(row).getByRole('img', { name: 'Removed' })).toBeInTheDocument();
    expect(
      within(row).queryByRole('switch'),
      'nothing can record for a connection that was removed',
    ).toBeNull();
    expect(within(row).getByText('acme')).toBeInTheDocument();
    expectNoProse(container);

    // The dialog of the connection that shares the history names the removed one by its name and its id, with the glyph of a connection that is gone, and not by the id alone.
    const shared = await chooseClear('West cluster');
    const sharers = within(shared).getByRole('group', { name: 'Also clears for' });
    expect(sharers).toHaveTextContent('Old cluster (gone)');
    expect(sharers.querySelector('[data-ov-glyph="circle-dashed"]')).not.toBeNull();
    expect(sharers.querySelector('[data-ov-glyph="server"]')).toBeNull();
    fireEvent.click(within(shared).getByRole('button', { name: 'Cancel' }));

    // Its own menu clears it, for the connections the dialog showed, and the dialog says that it was removed.
    const dialog = await chooseClear('Old cluster');
    expect(within(dialog).getByText('Old cluster (gone)')).toBeInTheDocument();
    expect(dialog).toHaveTextContent('Removed connection');
    expect(within(dialog).getByRole('group', { name: 'Also clears for' })).toHaveTextContent(
      'West cluster',
    );
    fireEvent.click(within(dialog).getByRole('button', { name: 'Clear' }));
    await waitFor(() => {
      expect(client.clear).toHaveBeenCalledExactlyOnceWith({
        target: targetOf('gone'),
        also: shares('west'),
      });
    });
  });

  it('draws a removed connection once, as removed, though it is still among the recorded connections, and one that a plugin lists again as listed', async () => {
    const stillRecorded: RecordedClient = {
      ...recorded,
      snapshot: async (): Promise<HostSnapshot> => ({
        categories: {
          graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
            setting(
              'connections',
              'text',
              'Recorded connections',
              '',
              '[{"plugin":"acme","connection":"west"},{"plugin":"acme","connection":"gone"}]',
            ),
          ]),
        },
      }),
    };
    const client = clientOf([
      entry('gone', { gone: true, name: 'Old cluster' }),
      entry('east', { gone: true, name: 'Back again' }),
    ]);
    render(
      <MenuHost>
        <GraphHistoryConnections
          level="h3"
          settings={stillRecorded}
          connections={names}
          access={unread}
          clear={client}
          compact={async () => undefined}
          cost={roomy}
        />
      </MenuHost>,
    );
    await controls();

    expect(screen.getAllByText('Old cluster')).toHaveLength(1);
    expect(
      screen.queryByRole('img', { name: 'Not listed' }),
      'it is not one of the recorded connections that no plugin lists: it was removed',
    ).toBeNull();
    expect(
      screen.queryByText('Back again'),
      'East is listed by its plugin again, so it is drawn as listed, by the name its plugin gives it',
    ).toBeNull();
    expect(within(rowOf('East cluster')).getByRole('switch')).toBeInTheDocument();
    expect(
      within(rowOf('Old cluster')).getByRole('switch', { name: 'Record history of Old cluster' }),
      'it is still among the recorded ones, so it records at once if it comes back, and its switch is there to turn that off',
    ).toBeInTheDocument();
    expect(within(rowOf('East cluster')).queryByRole('img', { name: 'Removed' })).toBeNull();
  });

  it('draws a connection that a plugin lists again as listed in its own dialog and in the dialogs of the connections that share its history, whatever the host says of it until it records again', async () => {
    shown(
      clientOf([
        entry('west', { also: shares('east') }),
        entry('east', { gone: true, name: 'Back again', also: shares('west') }),
      ]),
    );
    await controls();

    const shared = await chooseClear('West cluster');
    const sharers = within(shared).getByRole('group', { name: 'Also clears for' });
    expect(
      sharers,
      'by the name its plugin gives it, with no id and no mark of a connection that is gone',
    ).toHaveTextContent(/^Also clears forEast cluster$/);
    expect(sharers.querySelector('[data-ov-glyph="server"]')).not.toBeNull();
    expect(sharers.querySelector('[data-ov-glyph="circle-dashed"]')).toBeNull();
    fireEvent.click(within(shared).getByRole('button', { name: 'Cancel' }));

    const own = await chooseClear('East cluster');
    expect(own).toHaveTextContent('East cluster');
    expect(own).toHaveTextContent('Connection');
    expect(own).not.toHaveTextContent('Removed connection');
    expect(own).not.toHaveTextContent('Back again');
  });

  it('tells a connection that was removed from one of the same name that is there, by the glyph of a removed connection and by its id, in the dialog of a connection that shares the history with both', async () => {
    const client = clientOf([
      entry('west', { also: shares('east', 'gone') }),
      entry('east', { also: shares('gone', 'west') }),
      entry('gone', { gone: true, name: 'East cluster', also: shares('east', 'west') }),
    ]);
    shown(client);
    await controls();

    const dialog = await chooseClear('West cluster');

    const live = within(dialog)
      .getByText('East cluster (east)')
      .closest('[data-ov-shape="static"]');
    const removed = within(dialog)
      .getByText('East cluster (gone)')
      .closest('[data-ov-shape="static"]');
    expect(
      live?.querySelector('[data-ov-glyph="server"]'),
      'the one that is there keeps the glyph of a connection',
    ).not.toBeNull();
    expect(
      removed?.querySelector('[data-ov-glyph="circle-dashed"]'),
      'the one that was removed has the glyph of a removed one',
    ).not.toBeNull();
    const alone = clientOf([
      entry('west', { also: shares('gone') }),
      entry('gone', { gone: true, name: 'East cluster', also: shares('west') }),
    ]);
    cleanup();
    shown(alone);
    await controls();
    expect(
      within(await chooseClear('West cluster')).getByRole('group', { name: 'Also clears for' }),
      'a removed connection is told by its id even when no other connection of the dialog has its name',
    ).toHaveTextContent('East cluster (gone)');
  });

  it('says what is being done to the history of a removed connection while it is cleared, with no menu to clear it again', async () => {
    const { container } = shown(
      clientOf([
        entry('gone', { gone: true, name: 'Old cluster', state: 'clearing', removed: 300 }),
      ]),
    );

    expect(await screen.findByRole('img', { name: 'Clearing' })).toBeInTheDocument();
    const row = rowOf('Old cluster');
    expect(within(row).queryByRole('button', { name: /^More about / })).toBeNull();
    expect(row.querySelector('[data-ov-part="deleted"]')).toHaveTextContent('300 deleted');
    expectNoProse(container);
  });

  it('offers nothing and asks nothing of the host when it is given no service to clear with', async () => {
    const { container } = render(
      <MenuHost>
        <GraphHistoryConnections
          level="h3"
          settings={recorded}
          connections={names}
          access={unread}
        />
      </MenuHost>,
    );

    expect(await screen.findByText('East cluster')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^More about / })).toBeNull();
    expect(container.querySelector('[data-ov-part="clear-line"]')).toBeNull();
    expect(screen.queryByRole('img', { name: 'Record lost' })).toBeNull();
  });
});
