import type {
  GraphHistoryConnectionOlderDetails,
  GraphHistoryOlderDetails,
} from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../palette/testing';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { NOT_LIVE } from '../../core/history/NotLive';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphDouble, type GraphDouble } from '../../../testing/graphDouble';
import type { ConnectionsClient } from '../connectionsService';
import {
  GraphHistoryOlderDetails as View,
  type GraphHistoryOlderDetailsClient,
} from './GraphHistoryOlderDetails';

// A person is told what the history still holds of a type that is now sensitive, and chooses. The page draws a row for each connection and state: a mark, the types as chips, a count, a bar and at most two buttons, and no sentence. What
// each choice does is said in a confirm dialog, when the person makes it: nothing is sent before the person confirms, and a choice names exactly the questions the row showed (each type, with the instant its details stopped being recorded from).

beforeAll(installDialog);
// What the view binds is what the double of the host says of it (`graph`, made for each test).
const hub = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => hub.use?.(binding),
}));

let graph: GraphDouble;
beforeEach(() => {
  graph = createGraphDouble();
  hub.use = graph.bindings.use as (binding: unknown) => unknown;
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const MARCH = '1772366400000000'; // 2026-03-01 12:00 UTC.
const APRIL = '1775044800000000'; // 2026-04-01 12:00 UTC.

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
const connection = (
  types: readonly GraphHistoryOlderDetails[],
): GraphHistoryConnectionOlderDetails => ({ pluginID: 'acme', connection: 'c1', types });
const names: ConnectionsClient = {
  list: async () => [
    {
      plugin: 'acme',
      connections: [
        { id: 'c1', name: 'North' },
        { id: 'c2', name: 'South' },
        { id: 'c3', name: 'East' },
      ],
    },
  ],
  onChanged: () => () => undefined,
};
const decision = (...types: string[]) => ({
  target: { pluginID: 'acme', route: { connection: 'c1' } },
  types: types.map((one) => ({ type: one, stopped: MARCH })),
});

type Answers = {
  readonly remove?: GraphHistoryConnectionOlderDetails;
  readonly keep?: GraphHistoryConnectionOlderDetails;
};
/** A host that remembers: what it lists is what it last said, and a choice answers with the connection as it stands after it. */
const clientOf = (
  entries: readonly GraphHistoryConnectionOlderDetails[],
  answers: Answers = {},
) => {
  let standing = entries;
  const answer = (
    given: GraphHistoryConnectionOlderDetails | undefined,
  ): GraphHistoryConnectionOlderDetails => {
    const after = given ?? connection([]);
    standing = [after];
    return after;
  };

  return {
    list: vi.fn<GraphHistoryOlderDetailsClient['list']>(async () => standing),
    remove: vi.fn<GraphHistoryOlderDetailsClient['remove']>(async () => answer(answers.remove)),
    keep: vi.fn<GraphHistoryOlderDetailsClient['keep']>(async () => answer(answers.keep)),
  };
};

const roomy = async () => ({
  fileBytes: 1_000_000_000,
  neededBytes: 2_000_000_000,
  freeBytes: 50_000_000_000,
  freeKnown: true,
});
const shown = (
  client: GraphHistoryOlderDetailsClient,
  compact: () => Promise<void> = async () => undefined,
  cost = roomy,
) => render(<View level="h3" client={client} connections={names} compact={compact} cost={cost} />);
const mark = (name: string) => screen.getByRole('img', { name });
const tipOf = (name: string) => mark(name).getAttribute('data-ov-tip') ?? '';

describe('GraphHistoryOlderDetails', () => {
  it('draws an awaiting row as a mark, the types and two buttons, and no sentence, and sends nothing before a choice', async () => {
    const client = clientOf([
      connection([type('Widget', 'awaiting'), type('Sprocket', 'awaiting')]),
    ]);
    const { container } = shown(client);

    expect(await screen.findByText('North')).toBeInTheDocument();
    expect(screen.getByText('acme')).toBeInTheDocument();
    expect(screen.getByRole('group', { name: 'Widget, Sprocket' })).toBeInTheDocument();
    expect(tipOf('Awaiting choice')).toMatch(
      /Details recorded before Mar 1, 2026.* are still in the history and can be read there\.\nNothing is removed until you choose\./,
    );
    expect(screen.getByRole('button', { name: 'Remove' })).toHaveAttribute(
      'data-ov-variant',
      'primary',
    );
    expect(screen.getByRole('button', { name: 'Keep' })).toHaveAttribute(
      'data-ov-variant',
      'secondary',
    );
    expect(screen.getByRole('button', { name: 'Remove' })).toHaveAccessibleDescription(
      'Remove older details of Widget, Sprocket of North',
    );
    expectNoProse(container);
    expect(client.remove).not.toHaveBeenCalled();
    expect(client.keep).not.toHaveBeenCalled();
  });

  it('marks what is not known, an earlier history and the connections that share the history, with no sentence', async () => {
    const { recorded: _unread, ...unknown } = type('Sprocket', 'awaiting', {
      stopped: '',
      previous: true,
      also: [
        { pluginID: 'acme', connection: 'c2' },
        { pluginID: 'acme', connection: 'c3' },
      ],
    });
    const { container } = shown(clientOf([connection([unknown])]));

    expect(await screen.findByText('North')).toBeInTheDocument();
    expect(tipOf('Not known')).toContain('Omniview cannot tell');
    expect(screen.getByText('Earlier history').getAttribute('data-ov-tip')).toContain(
      'the history this connection used before',
    );
    expect(screen.getByRole('group', { name: 'Same history' })).toHaveTextContent('SouthEast');
    expect(tipOf('Same history')).toBe(
      'Same history\nA choice here is a choice for these connections too.',
    );
    expect(tipOf('Awaiting choice')).toContain('Details recorded earlier are still in the history');
    expectNoProse(container);
  });

  it('asks before it removes: the dialog says what is deleted and what stays, and nothing is sent until it is confirmed', async () => {
    const client = clientOf(
      [
        connection([
          type('Widget', 'awaiting'),
          type('Sprocket', 'awaiting', { also: [{ pluginID: 'acme', connection: 'c2' }] }),
        ]),
      ],
      {
        remove: connection([
          type('Widget', 'removing', { before: MARCH }),
          type('Sprocket', 'removing', { before: MARCH }),
        ]),
      },
    );
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));

    const dialog = await screen.findByRole('dialog', { name: 'Remove older details' });
    expect(
      within(dialog).getByText('Deletes the labels and recorded details of those older versions.'),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('Identity, times and relationships stay.')).toBeInTheDocument();
    // The types the choice is for, and the connection whose history it is too.
    expect(within(dialog).getByText('Widget')).toBeInTheDocument();
    expect(within(dialog).getByText('South')).toBeInTheDocument();
    expect(client.remove).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(client.remove).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove' }),
    );

    expect(await screen.findByRole('img', { name: 'Removing' })).toBeInTheDocument();
    expect(client.remove).toHaveBeenCalledExactlyOnceWith(
      decision('acme::Widget', 'acme::Sprocket'),
    );
    expect(client.keep).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('warns that the older details stay readable before keeping them is final, and keeps exactly the types it named', async () => {
    const client = clientOf(
      [connection([type('Widget', 'awaiting'), type('Sprocket', 'awaiting')])],
      {
        keep: connection([
          type('Widget', 'kept', { decided: APRIL }),
          type('Sprocket', 'kept', { decided: APRIL }),
        ]),
      },
    );
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Keep' }));

    const dialog = await screen.findByRole('dialog', { name: 'Keep older details' });
    expect(
      within(dialog).getByText(
        'Older details of a type now marked sensitive stay readable in the history.',
      ),
    ).toBeInTheDocument();
    expect(client.keep).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Keep' }));

    expect(await screen.findByRole('img', { name: 'Kept' })).toBeInTheDocument();
    expect(client.keep).toHaveBeenCalledExactlyOnceWith(decision('acme::Widget', 'acme::Sprocket'));
    expect(client.remove).not.toHaveBeenCalled();
  });

  it('lets a person remove what they chose to keep, after the same warning', async () => {
    const client = clientOf([connection([type('Sprocket', 'kept', { decided: APRIL })])], {
      remove: connection([type('Sprocket', 'removing')]),
    });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Remove older details' })).getByRole(
        'button',
        { name: 'Remove' },
      ),
    );

    expect(await screen.findByRole('img', { name: 'Waiting' })).toBeInTheDocument();
    expect(client.remove).toHaveBeenCalledExactlyOnceWith(decision('acme::Sprocket'));
  });

  it('shows the count and why a removal paused, lets a person retry it at once, and stops it only after a dialog that says what stays', async () => {
    const client = clientOf(
      [
        connection([
          type('Widget', 'removing', { removed: 4200, before: MARCH }),
          type('Sprocket', 'removing', { removed: 800, before: MARCH, failure: 'limit' }),
        ]),
      ],
      {
        keep: connection([
          type('Widget', 'kept', { removed: 4200 }),
          type('Sprocket', 'kept', { removed: 800 }),
        ]),
      },
    );
    const { container } = shown(client);

    expect(await screen.findByText('removed')).toBeInTheDocument();
    expect(container.querySelector('[data-ov-part="removed"]')).toHaveTextContent('5,000 removed');
    expect(tipOf('Paused')).toContain('The history has no room to go on, so the removal paused.');
    expect(screen.getByRole('progressbar', { name: 'Removing older details' })).toBeInTheDocument();
    expectNoProse(container);

    // Retry asks the host to go on: it is the choice already made, so no dialog asks again.
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(client.remove).toHaveBeenCalledExactlyOnceWith(
        decision('acme::Widget', 'acme::Sprocket'),
      );
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('stops a removal in a dialog that says that what is not removed yet stays readable and what was removed stays removed', async () => {
    const client = clientOf(
      [connection([type('Widget', 'removing', { removed: 4200, before: MARCH })])],
      { keep: connection([type('Widget', 'kept', { removed: 4200 })]) },
    );
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Stop' }));

    const dialog = await screen.findByRole('dialog', { name: 'Stop removing' });
    expect(
      within(dialog).getByText(
        'The older details that are not removed yet stay readable in the history.',
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('What was removed stays removed.')).toBeInTheDocument();
    expect(client.keep).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Stop' }));

    expect(await screen.findByRole('img', { name: 'Kept' })).toBeInTheDocument();
    expect(client.keep).toHaveBeenCalledExactlyOnceWith(decision('acme::Widget'));
  });

  it('reads again when the host says that its record changed, so that the count moves, and never by the clock', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
    let asked = 0;
    const client = clientOf([]);
    client.list.mockImplementation(async () => {
      asked += 1;
      return [connection([type('Sprocket', 'removing', { removed: 100 * asked, before: MARCH })])];
    });
    const { container } = shown(client);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const before = asked;
    expect(container.querySelector('[data-ov-part="removed"] b')).toHaveTextContent(
      String(before * 100),
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
    });
    expect(asked, 'nothing asks the host by the clock').toBe(before);

    await act(async () => {
      graph.bindings.signal({ record: true });
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(
      asked,
      'how far a removal has gone is the host’s record, and nobody pressed anything',
    ).toBe(before + 1);
    expect(container.querySelector('[data-ov-part="removed"] b')).toHaveTextContent(
      String((before + 1) * 100),
    );

    await act(async () => {
      graph.bindings.signal({ recording: true });
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(asked, 'what a connection records says too').toBe(before + 2);

    await act(async () => {
      graph.bindings.signal({ data: true });
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(asked, 'what the host says of the changes of the history is none of this list').toBe(
      before + 2,
    );
  });

  it('reads once more when the host says so while it is reading, and stops following when the page goes', async () => {
    const gate = Promise.withResolvers<void>();
    let asked = 0;
    const client = clientOf([]);
    client.list.mockImplementation(async () => {
      asked += 1;
      if (asked === 2) {
        await gate.promise;
      }

      return [connection([type('Sprocket', 'removing', { removed: 100 * asked, before: MARCH })])];
    });
    shown(client);
    await waitFor(() => {
      expect(asked).toBe(1);
    });

    await act(async () => {
      graph.bindings.signal({ recording: true });
    });
    await waitFor(() => {
      expect(asked).toBe(2);
    });
    // The host says it again while the list is being read: it is read once more when that read ends, and not at once.
    await act(async () => {
      graph.bindings.signal({ recording: true });
    });
    expect(asked).toBe(2);
    gate.resolve();
    await waitFor(() => {
      expect(asked).toBe(3);
    });

    cleanup();
    expect(graph.bindings.held()).toEqual([]);
  });

  it('marks a list that could not be refreshed as out of date, and dims it, instead of showing it as current', async () => {
    const client = clientOf([
      connection([type('Sprocket', 'removing', { removed: 100, before: MARCH })]),
    ]);
    shown(client);
    await screen.findByText('North');
    expect(
      screen.queryByRole('img', {
        name: 'The list could not be refreshed. What is shown may be out of date.',
      }),
    ).toBeNull();

    client.list.mockRejectedValue(new Error('UNAVAILABLE'));
    await act(async () => {
      graph.bindings.signal({ recording: true });
    });

    expect(
      await screen.findByRole('img', {
        name: 'The list could not be refreshed. What is shown may be out of date.',
      }),
    ).toBeInTheDocument();
    expect(screen.getByText('North').closest('ul')?.getAttribute('data-ov-stale')).toBe('true');
  });

  it('draws the mark of a page that is not live when the window is no longer told of changes, and takes it away when it is told again', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const client = clientOf([
      connection([type('Sprocket', 'removing', { removed: 100, before: MARCH })]),
    ]);
    shown(client);
    await screen.findByText('North');

    await act(async () => {
      graph.bindings.live(false);
    });
    await act(async () => {
      vi.advanceTimersByTime(10_000);
    });
    expect(await screen.findByRole('img', { name: NOT_LIVE })).toBeInTheDocument();

    await act(async () => {
      graph.bindings.live(true);
    });
    await waitFor(() => {
      expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();
    });
  });

  it('offers to compact a removed row until the history was compacted, and asks first when the disk has less free than compacting may need', async () => {
    const compact = vi.fn(async () => undefined);
    const { container } = shown(
      clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]),
      compact,
    );

    expect(await screen.findByRole('img', { name: 'Removed' })).toBeInTheDocument();
    expect(container.querySelector('[data-ov-part="removed"]')).toHaveTextContent('12 removed');
    expect(tipOf('Removed')).toContain(
      'They may stay in the history’s files until it is compacted.',
    );
    expectNoProse(container);
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));

    await waitFor(() => {
      expect(compact).toHaveBeenCalledTimes(1);
    });
    cleanup();

    const tight = async () => ({
      fileBytes: 1_000_000_000,
      neededBytes: 2_000_000_000,
      freeBytes: 1_500_000_000,
      freeKnown: true,
    });
    const careful = vi.fn(async () => undefined);
    shown(
      clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]),
      careful,
      tight,
    );
    await screen.findByRole('img', { name: 'Removed' });
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Compact' })).not.toHaveAttribute('aria-disabled');
    });
    // The cost is read after the row is drawn: wait for it, so that the press asks.
    await act(async () => undefined);
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    const dialog = await screen.findByRole('dialog', { name: 'Compact history' });
    expect(
      within(dialog).getByText(
        'Only 1.5 GB is free on the disk that holds the history, and compacting may need up to 2.0 GB.',
      ),
    ).toBeInTheDocument();
    expect(careful).not.toHaveBeenCalled();
  });

  it('draws a removal that was compacted as done, and offers nothing then', async () => {
    shown(
      clientOf([
        connection([
          type('Sprocket', 'removed', { removed: 12, finished: APRIL, compacted: true }),
        ]),
      ]),
    );

    expect(await screen.findByRole('img', { name: 'Removed' })).toBeInTheDocument();
    expect(tipOf('Removed')).toContain(
      'The removed details are gone from the history’s files too.',
    );
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('tells that it could not list what the history holds in a state of its own, and never as nothing to say', async () => {
    const client = clientOf([]);
    client.list.mockRejectedValue(new Error('UNAVAILABLE'));
    const { container } = shown(client);

    expect(await screen.findByText('Can’t list older details')).toBeInTheDocument();
    expect(
      container.querySelector('[data-ov-part="empty-state"]')?.getAttribute('data-ov-tip'),
    ).toContain('is not known');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expectNoProse(container);
  });

  it('keeps the dialog open with the reason when a choice could not be saved, and asks the host again what it holds', async () => {
    const client = clientOf([connection([type('Sprocket', 'awaiting')])]);
    client.remove.mockRejectedValue(new Error('FORBIDDEN'));
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove' }),
    );

    expect(await screen.findByText('The choice could not be saved.')).toBeInTheDocument();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    await waitFor(() => {
      expect(client.list.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
  });

  it('closes the dialog and says, in one line, that the older details changed when the host refuses the choice for that', async () => {
    const client = clientOf([connection([type('Sprocket', 'awaiting')])]);
    client.remove.mockRejectedValue({
      code: 'RESET_REQUIRED',
      title: 'Reset required',
      message: 'The older details of this type changed since you looked.',
    });
    const { container } = shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove' }),
    );

    expect(await screen.findByText('Older details changed')).toBeInTheDocument();
    expect(screen.getByText('Nothing was changed.')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(container.querySelectorAll('[data-ov-part="notice"]')).toHaveLength(1);
    expectNoProse(container);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(container.querySelector('[data-ov-part="notice"]')).toBeNull();
  });

  it('shows nothing when the host has nothing to say', async () => {
    const quiet = clientOf([connection([])]);
    const { container } = shown(quiet);
    await waitFor(() => {
      expect(quiet.list).toHaveBeenCalled();
    });
    await act(async () => undefined);

    expect(container).toBeEmptyDOMElement();
  });

  it('draws one row for each state of a connection, in the order of what needs a person first', async () => {
    const { container } = shown(
      clientOf([
        connection([
          type('A', 'kept', { decided: APRIL }),
          type('B', 'awaiting'),
          type('C', 'removed', { removed: 1, finished: APRIL, compacted: true }),
          type('D', 'removing'),
        ]),
      ]),
    );

    await screen.findByText('North');
    const states = [...container.querySelectorAll('[data-ov-part="older-row"]')].map((row) =>
      row.getAttribute('data-ov-state'),
    );
    expect(states).toEqual(['awaiting', 'removing', 'removed', 'kept']);
    expectNoProse(container);
  });

  it('tints only the row that waits for a choice: a removal that stopped has a glyph of its own and is not drawn as one, and each row has one word beside its mark', async () => {
    const { container } = shown(
      clientOf([
        connection([
          type('Widget', 'awaiting'),
          type('Gadget', 'removing', { removed: 5, before: MARCH, failure: 'limit' }),
        ]),
      ]),
    );

    await screen.findByText('North');
    const rows = new Map(
      [...container.querySelectorAll('[data-ov-part="older-row"]')].map((row) => [
        row.getAttribute('data-ov-state'),
        row,
      ]),
    );
    expect(rows.get('awaiting')?.getAttribute('data-ov-tone')).toBe('warning');
    expect(rows.get('removing')?.hasAttribute('data-ov-tone')).toBe(false);
    // Two warnings are not one mark: the choice is the warning glyph, and the removal that stopped is the pause.
    expect(rows.get('awaiting')?.querySelector('[data-ov-glyph="status-warning"]')).not.toBeNull();
    expect(rows.get('removing')?.querySelector('[data-ov-glyph="pause"]')).not.toBeNull();
    expect(rows.get('removing')?.querySelector('[data-ov-glyph="status-warning"]')).toBeNull();
    expect(rows.get('awaiting')?.querySelector('[data-ov-part="state-word"]')).toHaveTextContent(
      'Choose',
    );
    expect(rows.get('removing')?.querySelector('[data-ov-part="state-word"]')).toHaveTextContent(
      'Paused',
    );
    expectNoProse(container);
  });
});
