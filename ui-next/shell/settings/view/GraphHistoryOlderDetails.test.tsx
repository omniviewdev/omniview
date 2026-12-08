import type { GraphHistoryConnectionOlderDetails, GraphHistoryOlderDetails } from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ConnectionsClient } from '../connectionsService';
import { GraphHistoryOlderDetails as View, type GraphHistoryOlderDetailsClient } from './GraphHistoryOlderDetails';

// A person is told what the history still holds of a type that is now sensitive, and chooses. Nothing is sent before the choice, and a choice names exactly the questions the notice showed: each type, with the instant its details stopped being recorded from.

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const MARCH = '1772366400000000'; // 2026-03-01 12:00 UTC.
const APRIL = '1775044800000000'; // 2026-04-01 12:00 UTC.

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
const connection = (types: readonly GraphHistoryOlderDetails[]): GraphHistoryConnectionOlderDetails => ({ pluginID: 'acme', connection: 'c1', types });
const names: ConnectionsClient = {
  list: async () => [{ plugin: 'acme', connections: [{ id: 'c1', name: 'North' }, { id: 'c2', name: 'South' }, { id: 'c3', name: 'East' }] }],
  onChanged: () => () => undefined,
};
const decision = (...types: string[]) => ({ target: { pluginID: 'acme', route: { connection: 'c1' } }, types: types.map((type) => ({ type, stopped: MARCH })) });

type Answers = { readonly remove?: GraphHistoryConnectionOlderDetails; readonly keep?: GraphHistoryConnectionOlderDetails };
/** A host that remembers: what it lists is what it last said, and a choice answers with the connection as it stands after it. */
const clientOf = (entries: readonly GraphHistoryConnectionOlderDetails[], answers: Answers = {}) => {
  let standing = entries;
  const answer = (given: GraphHistoryConnectionOlderDetails | undefined): GraphHistoryConnectionOlderDetails => {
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

const roomy = async () => ({ fileBytes: 1_000_000_000, neededBytes: 2_000_000_000, freeBytes: 50_000_000_000, freeKnown: true });
const shown = (client: GraphHistoryOlderDetailsClient, compact: () => Promise<void> = async () => undefined, cost = roomy) => render(<View level="h3" client={client} connections={names} compact={compact} cost={cost} />);

describe('GraphHistoryOlderDetails', () => {
  it('says which connection, plugin and types, what the history still holds, what each choice does, offers removing first, and sends nothing before a choice', async () => {
    const client = clientOf([connection([type('Widget', 'awaiting'), type('Sprocket', 'awaiting')])]);
    shown(client);

    expect(await screen.findByText('North')).toBeInTheDocument();
    expect(screen.getByText('A connection of the acme plugin')).toBeInTheDocument();
    expect(screen.getByText(/Older details of Widget and Sprocket are still in the history\./)).toBeInTheDocument();
    expect(screen.getByText(/acme now marks Widget and Sprocket sensitive, so from now on Omniview records only the identity and relationships of their resources: no labels and no details\./)).toBeInTheDocument();
    expect(screen.getByText(/Labels and details recorded before Mar 1, 2026.* can still be read there\. Nothing is removed until you choose\./)).toBeInTheDocument();
    expect(screen.getByText('Deletes the labels and recorded details of those older versions. Identity, times and relationships stay.')).toBeInTheDocument();
    expect(screen.getByText('Older details of a type now marked sensitive stay readable in the history. Nothing new is recorded with details either way.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove older details' })).toHaveAttribute('data-ov-variant', 'primary');
    expect(screen.getByRole('button', { name: 'Keep what was already recorded' })).toHaveAttribute('data-ov-variant', 'secondary');
    expect(client.remove).not.toHaveBeenCalled();
    expect(client.keep).not.toHaveBeenCalled();
  });

  it('says it cannot tell, and that older details may be there, when the history was written before the host kept a record of how it recorded each type', async () => {
    const unknown: GraphHistoryOlderDetails = { type: 'acme::Sprocket', name: 'Sprocket', state: 'awaiting', stopped: '', decided: '', before: '', removed: 0, finished: '', compacted: false, also: [], previous: false };
    shown(clientOf([connection([unknown])]));

    expect(await screen.findByText(/Older details of Sprocket may still be in the history\./)).toBeInTheDocument();
    expect(screen.getByText(/The history may hold labels and details recorded earlier: Omniview cannot tell, because the history was written before it kept a record of how it recorded each type\./)).toBeInTheDocument();
    expect(screen.queryByText(/are still in the history/)).not.toBeInTheDocument();
  });

  it('removes exactly the types it named, and shows the removal under way from what the host answers', async () => {
    const client = clientOf([connection([type('Widget', 'awaiting'), type('Gadget', 'kept'), type('Sprocket', 'awaiting')])], {
      remove: connection([type('Widget', 'removing'), type('Gadget', 'kept'), type('Sprocket', 'removing')]),
    });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove older details' }));

    expect(await screen.findByText('Removing older details.')).toBeInTheDocument();
    expect(client.remove).toHaveBeenCalledExactlyOnceWith(decision('acme::Widget', 'acme::Sprocket'));
    expect(client.keep).not.toHaveBeenCalled();
    expect(screen.getByText('Older details kept.')).toBeInTheDocument();
  });

  it('keeps what was recorded when asked to, for the types it named only, and says they stay readable', async () => {
    const client = clientOf([connection([type('Widget', 'awaiting'), type('Sprocket', 'awaiting')])], {
      keep: connection([type('Widget', 'kept', { decided: APRIL }), type('Sprocket', 'kept', { decided: APRIL })]),
    });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Keep what was already recorded' }));

    expect(await screen.findByText(/You chose on Apr 1, 2026.* to keep the older labels and details of Widget and Sprocket\. They stay readable in the history\. You can still remove them\./)).toBeInTheDocument();
    expect(client.keep).toHaveBeenCalledExactlyOnceWith(decision('acme::Widget', 'acme::Sprocket'));
    expect(client.remove).not.toHaveBeenCalled();
  });

  it('lets a person remove what they chose to keep', async () => {
    const client = clientOf([connection([type('Sprocket', 'kept', { decided: APRIL })])], { remove: connection([type('Sprocket', 'removing')]) });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove them' }));

    expect(await screen.findByText('Removing older details.')).toBeInTheDocument();
    expect(client.remove).toHaveBeenCalledExactlyOnceWith(decision('acme::Sprocket'));
  });

  it('shows the progress of a removal and why it stopped, and lets a person stop it and keep the rest', async () => {
    const client = clientOf([connection([type('Widget', 'removing', { removed: 4200 }), type('Sprocket', 'removing', { removed: 800, failure: 'limit' })])], {
      keep: connection([type('Widget', 'kept', { removed: 4200 }), type('Sprocket', 'kept', { removed: 800 })]),
    });
    shown(client);

    expect(await screen.findByText(/5,000 versions of Widget and Sprocket have lost their labels and details so far\./)).toBeInTheDocument();
    expect(screen.getByText(/The history has no room to go on, so the removal paused\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Stop and keep the rest' }));

    expect(await screen.findByText('Older details kept.')).toBeInTheDocument();
    expect(client.keep).toHaveBeenCalledExactlyOnceWith(decision('acme::Widget', 'acme::Sprocket'));
    expect(client.remove).not.toHaveBeenCalled();
  });

  it('asks again while a removal is under way, so that its progress moves', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let asked = 0;
    const client = clientOf([]);
    client.list.mockImplementation(async () => {
      asked += 1;
      return [connection([type('Sprocket', 'removing', { removed: 100 * asked })])];
    });
    shown(client);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const before = asked;
    expect(screen.getByText(new RegExp(`${before * 100} versions of Sprocket have lost their labels and details so far`))).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });

    expect(asked).toBe(before + 1);
    expect(screen.getByText(new RegExp(`${(before + 1) * 100} versions of Sprocket have lost their labels and details so far`))).toBeInTheDocument();
  });

  it('says when the removal ended and how many versions it reached, and offers to compact until the history was compacted', async () => {
    const compact = vi.fn(async () => undefined);
    const client = clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]);
    shown(client, compact);

    expect(await screen.findByText(/On Apr 1, 2026.*, 12 versions of Sprocket lost their labels and details\. The removed details may stay in the history’s files until the history is compacted\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Compact now' }));

    await waitFor(() => {
      expect(client.list).toHaveBeenCalledTimes(2);
    });
    expect(compact).toHaveBeenCalledTimes(1);
  });

  it('says the removed details are gone from the files too once the history was compacted, and offers nothing then', async () => {
    shown(clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL, compacted: true })])]));

    expect(await screen.findByText(/The removed details are gone from the history’s files too\./)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Compact now' })).not.toBeInTheDocument();
    expect(screen.queryByText(/Compacting needs/)).not.toBeInTheDocument();
  });

  it('says so when the history could not be compacted', async () => {
    shown(clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]), async () => Promise.reject(new Error('UNAVAILABLE')));

    fireEvent.click(await screen.findByRole('button', { name: 'Compact now' }));

    expect(await screen.findByText('The history could not be compacted. It is as it was.')).toBeInTheDocument();
  });

  it('says it could not list what the history holds, instead of showing nothing', async () => {
    const client = clientOf([]);
    client.list.mockRejectedValue(new Error('UNAVAILABLE'));
    shown(client);

    expect(await screen.findByText(/Older details could not be listed\. Whether the history holds details of a type now marked sensitive is not known\./)).toBeInTheDocument();
  });

  it('says a choice could not be saved, and asks the host again what it holds', async () => {
    const client = clientOf([connection([type('Sprocket', 'awaiting')])]);
    client.remove.mockRejectedValue(new Error('FORBIDDEN'));
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove older details' }));

    expect(await screen.findByText('The choice could not be saved. The list shows what the host holds.')).toBeInTheDocument();
    await waitFor(() => {
      expect(client.list.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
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

  it('says what compacting needs of the disk from the host’s figures, before it offers to compact', async () => {
    shown(clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]));

    expect(await screen.findByText(/Compacting needs up to 2\.0 GB of free disk space \(50 GB is free\) and can take minutes; recording pauses while it runs\./)).toBeInTheDocument();
    expect(screen.queryByText(/may not be enough/)).not.toBeInTheDocument();
  });

  it('says that the disk may not have room, and still offers to compact, when it has less free than compacting may need', async () => {
    const tight = async () => ({ fileBytes: 1_000_000_000, neededBytes: 2_000_000_000, freeBytes: 1_500_000_000, freeKnown: true });
    shown(clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]), async () => undefined, tight);

    expect(await screen.findByText(/Compacting needs up to 2\.0 GB of free disk space \(only 1\.5 GB is free, which may not be enough\) and can take minutes; recording pauses while it runs\./)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Compact now' })).not.toHaveAttribute('aria-disabled');
  });

  it('does not guess the free space of a disk the host could not read, and says what compacting needs without figures when the cost is unknown', async () => {
    const unread = async () => ({ fileBytes: 1_000_000_000, neededBytes: 2_000_000_000, freeBytes: 0, freeKnown: false });
    const { unmount } = shown(clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]), async () => undefined, unread);

    expect(await screen.findByText(/Compacting needs up to 2\.0 GB of free disk space \(how much is free is not known\) and can take minutes/)).toBeInTheDocument();
    expect(screen.queryByText(/\b0 B\b|only .* is free/)).not.toBeInTheDocument();
    unmount();

    shown(clientOf([connection([type('Sprocket', 'removed', { removed: 12, finished: APRIL })])]), async () => undefined, async () => Promise.reject(new Error('UNAVAILABLE')));
    expect(await screen.findByText(/Compacting needs free disk space of up to twice the size of the history’s file and can take minutes; recording pauses while it runs\./)).toBeInTheDocument();
  });

  it('says, on a removal that is under way, what stopping it does, so that the keep choice is never offered without its warning', async () => {
    shown(clientOf([connection([type('Widget', 'removing', { removed: 4200, before: MARCH })])]));

    expect(await screen.findByText(/If you stop it, the older details that are not removed yet stay readable in the history, and what was removed stays removed\./)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Stop and keep the rest' })).toBeInTheDocument();
  });

  it('says that nothing has been removed yet while the removal has not begun, and what stopping it does then', async () => {
    shown(clientOf([connection([type('Sprocket', 'removing')])]));

    expect(await screen.findByText(/Nothing has been removed yet\. The removal begins as soon as no connection to this history records details of Sprocket, then goes on a little at a time while Omniview runs, and after a restart\./)).toBeInTheDocument();
    expect(screen.getByText(/If you stop it, the older details that are not removed yet stay readable in the history\.$/)).toBeInTheDocument();
    expect(screen.queryByText(/lost their labels and details so far|has lost its labels and details so far/)).not.toBeInTheDocument();
  });

  it('says, once a removal was stopped, how many versions already lost their details and that only the rest stay readable', async () => {
    const { unmount } = shown(clientOf([connection([type('Widget', 'kept', { removed: 4200, decided: APRIL }), type('Sprocket', 'kept', { removed: 800, decided: APRIL })])]));

    expect(await screen.findByText(/to keep the rest of the older labels and details of Widget and Sprocket\. 5,000 versions already lost their labels and details and stay removed\. The rest stay readable in the history\. You can still remove them\./)).toBeInTheDocument();
    expect(screen.queryByText(/They stay readable/)).not.toBeInTheDocument();
    unmount();

    shown(clientOf([connection([type('Sprocket', 'kept', { removed: 1, decided: APRIL })])]));
    expect(await screen.findByText(/1 version already lost its labels and details and stays removed\./)).toBeInTheDocument();
  });

  it('names the other connections that record into the same history, so that a choice is never read as one about this connection alone', async () => {
    const { unmount } = shown(clientOf([connection([type('Sprocket', 'awaiting', { also: [{ pluginID: 'acme', connection: 'c2' }, { pluginID: 'acme', connection: 'c3' }] })])]));

    expect(await screen.findByText(/This is also the history of South and East, so a choice here is a choice for those connections too\. Nothing is removed until you choose\./)).toBeInTheDocument();
    unmount();

    shown(clientOf([connection([type('Sprocket', 'kept', { decided: APRIL, also: [{ pluginID: 'acme', connection: 'c2' }] })])]));
    expect(await screen.findByText(/This is also the history of South, so a choice here is a choice for that connection too\./)).toBeInTheDocument();
  });

  it('says when the older details are in the history the connection used before, and not otherwise', async () => {
    const { unmount } = shown(clientOf([connection([type('Sprocket', 'kept', { decided: APRIL, previous: true })])]));

    expect(await screen.findByText(/The older details of Sprocket are in the history this connection used before: it records into another one now\./)).toBeInTheDocument();
    unmount();

    shown(clientOf([connection([type('Sprocket', 'kept', { decided: APRIL })])]));
    expect(await screen.findByText(/You chose on Apr 1, 2026/)).toBeInTheDocument();
    expect(screen.queryByText(/used before/)).not.toBeInTheDocument();
  });

  it('sends, for each type, the instant its question was shown from, so that the host can tell a question that changed from the one that was shown', async () => {
    const client = clientOf([connection([type('Widget', 'awaiting', { stopped: MARCH }), type('Sprocket', 'awaiting', { stopped: APRIL })])], { keep: connection([]) });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Keep what was already recorded' }));

    await waitFor(() => {
      expect(client.keep).toHaveBeenCalledTimes(1);
    });
    expect(client.keep).toHaveBeenCalledWith({
      target: { pluginID: 'acme', route: { connection: 'c1' } },
      types: [
        { type: 'acme::Widget', stopped: MARCH },
        { type: 'acme::Sprocket', stopped: APRIL },
      ],
    });
  });

  it('says that the older details changed since the person looked when the host refuses the choice for that, and asks the host again what it holds', async () => {
    const client = clientOf([connection([type('Sprocket', 'awaiting')])]);
    client.remove.mockRejectedValue({ code: 'RESET_REQUIRED', title: 'Reset required', message: 'The older details of this type changed since you looked.' });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Remove older details' }));

    expect(await screen.findByText(/changed since you looked, so nothing was changed\. The list shows what the host holds now\./)).toBeInTheDocument();
    expect(screen.queryByText('The choice could not be saved. The list shows what the host holds.')).not.toBeInTheDocument();
    await waitFor(() => {
      expect(client.list.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
  });

  it('asks the host again after a choice, since a choice about a history is a choice for every connection that records into it', async () => {
    const client = clientOf([connection([type('Sprocket', 'awaiting')])], { keep: connection([type('Sprocket', 'kept', { decided: APRIL })]) });
    shown(client);

    fireEvent.click(await screen.findByRole('button', { name: 'Keep what was already recorded' }));

    expect(await screen.findByText('Older details kept.')).toBeInTheDocument();
    await waitFor(() => {
      expect(client.list).toHaveBeenCalledTimes(2);
    });
  });
});
