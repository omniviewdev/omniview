import { describe, expect, it, vi } from 'vitest';
import type { ConnectionsApi, SeenMove, StateRecord } from './api';
import { boot, cloudPage, doneId, pageTabOf } from '../../../shell/core/tabs/testing';
import { unusedVerbs } from '../home/homeTesting';
import type { PluginEntry } from '../../loader/pluginStore';
import { MOVES_SLOT } from '../../../shell/session';
import { windowSeenMoves } from './seenMoves';
import { labelOf } from '../../../shell/connections/labels';
import { createConnectionsStore } from './store';
import { createConnectionVerbs } from './verbs';
import { faceOf } from '../../../shell/connections/words';

// What one window knows of a connection that now points elsewhere; `PluginHost.moved.test.tsx` has what two windows draw of it.

const SENTENCE = 'This connection now points at another cluster.';
/** What the notice and its question begin with. */
const NAMED = 'North now points at another cluster.';

const at = (server: string): StateRecord['connection'] => ({
  id: 'north',
  name: 'North',
  labels: { 'acme.server': server },
});
const connected: StateRecord = { connection: at('https://a'), readiness: 'CONNECTED' };
const moved: StateRecord = {
  connection: at('https://b'),
  readiness: 'DISCONNECTED',
  moved: true,
  moveID: 'move-1',
};

function host(
  first: StateRecord,
  seenMoves?: ConnectionsApi['seenMoves'],
  plugin = 'acme',
  options?: Parameters<typeof createConnectionsStore>[1],
) {
  let record = first;
  let beside: readonly StateRecord[] = [];
  // What the host finds once it has taken an answer.
  let after: StateRecord | undefined;
  const asked: string[] = [];
  const api: ConnectionsApi = {
    ...unusedVerbs,
    ...(seenMoves === undefined ? {} : { seenMoves }),
    states: async () => ({ [plugin]: [record, ...beside] }),
    start: async () => {
      asked.push('start');
      record = { ...record, readiness: 'CONNECTED' };
      return { status: 'CONNECTED' };
    },
    accept: async (_plugin: string, _key: string, move: string) => {
      asked.push(`accept ${move}`);
      record = after ?? { ...record, moved: false };
    },
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api, options);
  return {
    api,
    asked,
    store,
    movesAgain: (next: StateRecord) => {
      after = next;
    },
    says: async (next: StateRecord, ...others: readonly StateRecord[]) => {
      record = next;
      beside = others;
      await store.changed();
    },
    north: () => store.getSnapshot().connections[0],
  };
}

describe("a window's word of a connection that moved", () => {
  it('stands until this window dismisses it, whoever answered the move, and not while the host waits', async () => {
    const h = host(connected);
    await h.store.refresh();
    expect(h.north().notice).toBeUndefined();

    await h.says(moved);
    expect(h.north().notice).toEqual({ id: 'move-1', from: 'https://a', to: 'https://b' });
    expect(h.north().reason).toBe(SENTENCE);
    expect(faceOf(h.north())).toEqual({ role: 'attention', word: 'Moved' });
    await expect(h.store.connect('acme', 'north')).resolves.toEqual({
      status: 'failed',
      state: 'failed',
      reason: SENTENCE,
      moved: true,
    });
    h.store.moves()!.dismiss('acme', 'north');
    expect(h.north().notice).toBeDefined();
    expect(h.asked).toEqual([]);

    // Another window answered.
    await h.says({ ...moved, moved: false, readiness: 'CONNECTED' });
    expect(h.north().notice?.id).toBe('move-1');
    h.store.moves()!.dismiss('acme', 'north');
    expect(h.north().notice).toBeUndefined();
    await h.store.changed();
    expect(h.north().notice).toBeUndefined();
  });

  it('is owed to a window that only reads the move once it is answered, and not to one that opens after', async () => {
    const before = host(connected);
    await before.store.refresh();
    await before.says({ ...connected, connection: at('https://b'), moveID: 'move-1' });
    expect(before.north().notice).toEqual({ id: 'move-1', from: 'https://a', to: 'https://b' });

    const after = host({ ...connected, moveID: 'move-1' });
    await after.store.refresh();
    expect(after.north().notice).toBeUndefined();
  });

  it('keeps the address its pages were read at over a further move', async () => {
    const h = host(connected);
    await h.store.refresh();
    await h.says(moved);
    await h.says({ ...moved, connection: at('https://c'), moveID: 'move-2' });

    expect(h.north().notice).toEqual({ id: 'move-2', from: 'https://a', to: 'https://c' });
  });

  it("asks Reconnect of a plugin's Connect, and starts only on that yes", async () => {
    const h = host(connected);
    await h.store.refresh();
    await h.says({ ...moved, held: true });
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });

    const answer = verbs.connect('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.confirmLabel).toBe('Reconnect');
    });
    expect(verbs.questions.getSnapshot()?.message).toBe(
      `${NAMED} Was https://a, now https://b. Reconnect resets its agent access and data sources. Port forwards on it are stopped.`,
    );
    expect(h.asked).toEqual([]);

    verbs.questions.confirm();
    await expect(answer).resolves.toEqual({ ok: true });
    expect(h.asked).toEqual(['accept move-1', 'start']);
    expect(h.north().notice).toBeUndefined();
  });

  it('says which of two that are called the same it asks about', async () => {
    const h = host(connected);
    await h.store.refresh();
    await h.says(
      { ...moved, held: true },
      { ...connected, connection: { ...at('https://z'), id: 'other' } },
    );
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });
    void verbs.connect('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.confirmLabel).toBe('Reconnect');
    });
    const label = labelOf(h.north());
    expect(label).toMatch(/^North \(/);
    expect(verbs.questions.getSnapshot()?.subject?.name).toBe(label);
    expect(verbs.questions.getSnapshot()?.message).toContain(label);
    verbs.questions.cancel();
  });

  it('asks about it by the label the picker has, also where the other of its name is gone from the list', async () => {
    const h = host(connected, undefined, 'acme', {
      named: () => [{ plugin: 'acme', key: 'old', name: 'North' }],
    });
    await h.store.refresh();
    await h.says({ ...moved, held: true });
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });
    void verbs.connect('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.confirmLabel).toBe('Reconnect');
    });
    const label = labelOf(h.north());
    expect(label).toMatch(/^North \(/);
    expect(verbs.questions.getSnapshot()?.subject?.name).toBe(label);
    verbs.questions.cancel();
  });

  it('keeps the word of a further move that its Reconnect did not answer', async () => {
    const h = host(connected);
    await h.store.refresh();
    await h.says(moved);
    // The host takes the answer, and finds that the connection moved again since.
    h.movesAgain({ ...moved, connection: at('https://c'), moveID: 'move-2' });

    await expect(h.store.moves()!.reconnect('acme', 'north', 'move-1')).resolves.toMatchObject({
      status: 'failed',
      moved: true,
    });
    expect(h.north().notice?.id).toBe('move-2');
    expect(h.asked).toEqual(['accept move-1']);
  });

  it('says that the address is the same where another cluster came up behind it', async () => {
    const h = host(connected);
    await h.store.refresh();
    await h.says({ ...moved, connection: at('https://a'), moveCause: 'replaced' });
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });

    void verbs.connect('acme', 'north');

    expect(verbs.questions.getSnapshot()?.message).toContain(
      `${NAMED} Its address is still https://a.`,
    );
  });

  it.each([
    [
      'only the certificate differs, at the same address',
      { ...moved, connection: at('https://a') },
      'https://a',
    ],
    ['the host could not compare at all', { ...moved, moveCause: 'unchecked' }, 'https://b'],
  ])('says that it could not check where %s', async (_case, next, address) => {
    const h = host(connected);
    await h.store.refresh();
    await h.says(next);
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });

    void verbs.connect('acme', 'north');

    const message = verbs.questions.getSnapshot()?.message;
    expect(message).toContain('Could not check whether North is the same cluster.');
    expect(message).toContain(address);
    expect(message).not.toContain('another cluster');
  });

  // An account that a profile names has the label `account_id`, and one that only signing in tells has none.
  const signIn = (account?: string): StateRecord => ({
    ...connected,
    connection: {
      id: 'north',
      name: 'North',
      labels: account === undefined ? {} : { account_id: account },
    },
    reaches: 'account',
  });
  const asked = (account: string | undefined, move: string, cause?: string): StateRecord => ({
    ...signIn(account),
    readiness: 'DISCONNECTED',
    moved: true,
    moveID: move,
    moveCause: cause,
  });
  const wordsOf = (h: ReturnType<typeof host>): string => {
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });
    void verbs.connect('acme', 'north');
    return (verbs.questions.getSnapshot()?.message ?? '').replace(/ Reconnect resets.*$/, '');
  };

  it.each([
    [
      'both are named',
      '0815',
      asked('4711', 'move-1'),
      'North now points at another account. Was 0815, now 4711.',
    ],
    [
      'the new one is not named',
      '0815',
      asked(undefined, 'move-1', 'replaced'),
      'North now points at another account. Was 0815.',
    ],
    [
      'the old one is not named',
      undefined,
      asked('4711', 'move-1'),
      'North now points at another account. The account is now 4711.',
    ],
    [
      'neither is named',
      undefined,
      asked(undefined, 'move-1', 'replaced'),
      'North now points at another account.',
    ],
    [
      'the list still names the old one',
      '0815',
      asked('0815', 'move-1', 'replaced'),
      'North now points at another account.',
    ],
    [
      'only the settings name one, and signing in found another',
      undefined,
      asked('4711', 'move-1', 'replaced'),
      'North now points at another account.',
    ],
    [
      'the settings name a third one, and signing in found another',
      '0815',
      asked('4711', 'move-1', 'replaced'),
      'North now points at another account. Was 0815.',
    ],
    [
      'the host does not know the earlier one',
      '0815',
      asked('4711', 'move-1', 'unchecked'),
      'Could not check whether North is the same account. Was 0815, now 4711.',
    ],
  ])('names the accounts where %s', async (_case, before, next, words) => {
    const h = host(signIn(before));
    await h.store.refresh();
    await h.says(next);

    expect(wordsOf(h)).toBe(words);
  });

  it('does not say that a cluster is another one where its plugin names no address', async () => {
    const h = host({ ...signIn(), reaches: 'cluster' });
    await h.store.refresh();
    await h.says({ ...asked(undefined, 'move-1'), reaches: 'cluster' });

    expect(wordsOf(h)).toBe('Could not check whether North is the same cluster.');
  });

  it('says that another system is another one though its address stayed', async () => {
    const system = (record: StateRecord): StateRecord => ({
      ...record,
      connection: at('https://a'),
      reaches: 'system',
    });
    const h = host(system(signIn()));
    await h.store.refresh();
    await h.says(system(asked(undefined, 'move-1')));

    expect(wordsOf(h)).toBe('North now points at another system. Its address is still https://a.');
  });

  it('never gives an address as an account, once the plugin says that it reaches accounts', async () => {
    const labels = (account: string) => ({ 'acme.server': 'https://a', account_id: account });
    const before: StateRecord = {
      ...connected,
      connection: { id: 'north', name: 'North', labels: labels('0815') },
    };
    const next = asked('4711', 'move-1');
    const h = host(before);
    await h.store.refresh();
    await h.says(next);
    expect(wordsOf(h)).toBe('North now points at another account. Was 0815, now 4711.');

    // A window that comes back knows no more than the address it had kept.
    const back = host(next, {
      read: async () => ({
        made: false,
        seen: { [JSON.stringify(['acme', 'north'])]: { seen: '', at: 'https://a' } },
      }),
      write: () => undefined,
    });
    await back.store.refresh();
    expect(wordsOf(back)).toBe('North now points at another account. The account is now 4711.');

    // The word changes while the question waits.
    const waiting = host(connected);
    await waiting.store.refresh();
    await waiting.says({ ...moved, connection: at('https://b') });
    await waiting.says({ ...next, moveID: moved.moveID });
    expect(wordsOf(waiting)).toBe('North now points at another account. The account is now 4711.');
  });

  it('says that it changed again where the later account is not named', async () => {
    const h = host(signIn('0815'));
    await h.store.refresh();
    await h.says(asked('4711', 'move-1'));
    await h.says(asked(undefined, 'move-2'));

    expect(wordsOf(h)).toBe('North now points at another account. Was 0815. It changed again.');
  });

  it('reads otherwise once the account changed again before the answer', async () => {
    const named = host(signIn('0815'));
    await named.store.refresh();
    await named.says(asked('4711', 'move-1'));
    await named.says(asked('4712', 'move-2'));
    expect(wordsOf(named)).toBe('North now points at another account. Was 0815, now 4712.');

    const half = host(signIn('0815'));
    await half.store.refresh();
    await half.says(asked(undefined, 'move-1', 'replaced'));
    await half.says(asked(undefined, 'move-2', 'replaced'));
    expect(wordsOf(half)).toBe('North now points at another account. Was 0815. It changed again.');

    const settings = host(signIn('0815'));
    await settings.store.refresh();
    await settings.says(asked('4711', 'move-1', 'replaced'));
    await settings.says(asked('4712', 'move-2', 'replaced'));
    expect(wordsOf(settings)).toBe(
      'North now points at another account. Was 0815. It changed again.',
    );

    const stale = host(signIn('0815'));
    await stale.store.refresh();
    await stale.says(asked('0815', 'move-1', 'replaced'));
    await stale.says(asked('0815', 'move-2', 'replaced'));
    expect(wordsOf(stale)).toBe('North now points at another account. It changed again.');

    const unnamed = host(signIn());
    await unnamed.store.refresh();
    await unnamed.says(asked(undefined, 'move-1', 'replaced'));
    await unnamed.says(asked(undefined, 'move-2', 'replaced'));
    expect(wordsOf(unnamed)).toBe('North now points at another account. It changed again.');
    // The same question read once more is no other change.
    await unnamed.says(asked(undefined, 'move-2', 'replaced'));
    expect(wordsOf(unnamed)).toBe('North now points at another account. It changed again.');
  });

  it('says what its plugin connects to in the word of the host', async () => {
    const h = host({ ...connected, reaches: 'account' });
    await h.store.refresh();
    await h.says({ ...moved, reaches: 'account' });
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });
    const question = () => {
      void verbs.connect('acme', 'north');
      return verbs.questions.getSnapshot()?.message;
    };

    expect(h.north().reason).toBe('This connection now points at another account.');
    await expect(h.store.connect('acme', 'north')).resolves.toMatchObject({
      reason: 'This connection now points at another account.',
    });
    expect(question()).toContain('North now points at another account.');

    await h.says({ ...moved, moveID: 'move-2', moveCause: 'unchecked', reaches: 'system' });
    expect(h.north().reason).toBe('This connection now points at another system.');
    h.movesAgain({ ...moved, moveID: 'move-3', reaches: 'account' });
    await expect(h.store.moves()!.reconnect('acme', 'north', 'move-2')).resolves.toMatchObject({
      reason: 'This connection now points at another account.',
    });
  });

  it('does not bring back a notice this window dismissed when a later move is undone before anyone answered', async () => {
    const h = host(connected);
    await h.store.refresh();
    await h.says(moved);
    await h.says({ ...moved, moved: false });
    h.store.moves()!.dismiss('acme', 'north');

    await h.says({ ...moved, connection: at('https://c'), moveID: 'move-2' });
    await h.says({ ...moved, moved: false });

    expect(h.north().notice).toBeUndefined();
  });

  it('says where the connection points now, and nothing of where it was, in a window that did not know it before', async () => {
    const h = host(moved);
    await h.store.refresh();
    await vi.waitFor(() => {
      expect(h.north().notice).toBeDefined();
    });
    const verbs = createConnectionVerbs({
      store: h.store,
      api: h.api,
      reach: () => ({ tabs: 0, sessions: 0 }),
    });

    void verbs.connect('acme', 'north');

    expect(verbs.questions.getSnapshot()?.message).toContain(
      'Could not check whether North is the same cluster. Its address is now https://b. Reconnect',
    );
  });
});

describe('the tabs of a connection that moved', () => {
  it('draw their pages anew once for the move, also one that is behind another, whose page would keep what was typed in it', async () => {
    let record: StateRecord = connected;
    const api: ConnectionsApi = {
      ...unusedVerbs,
      states: async () => ({ cloud: [record] }),
      start: async () => ({ status: 'CONNECTED' }),
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
    };
    const store = createConnectionsStore(api);
    const h = boot({ home: false });
    const behind = h.open(cloudPage('instances', { connection: 'north' }));
    const front = doneId(
      h.store.open(cloudPage('volumes', { connection: 'north' }), { how: 'new' }),
    );
    const other = doneId(
      h.store.open(cloudPage('volumes', { connection: 'south' }), { how: 'new' }),
    );
    h.store.activate(front);
    const list = { kind: 'list', definition: { title: 'Instances' } };
    const entries = [
      {
        id: 'cloud',
        phase: 'ready',
        contribution: { home: 'instances', pages: { instances: list, volumes: list } },
      },
    ] as unknown as readonly PluginEntry[];
    store.onMoves((moves) => {
      moves.watch(store, h.store, { getSnapshot: () => entries, subscribe: () => () => undefined });
    });
    await store.refresh();
    const generations = () =>
      [behind, front, other].map((id) => pageTabOf(h, id).location.generation);
    expect(generations()).toEqual([0, 0, 0]);

    record = moved;
    await store.changed();
    expect(generations()).toEqual([1, 1, 0]);

    h.store.activate(behind);
    record = { ...moved, moved: false };
    await store.changed();
    store.moves()!.dismiss('cloud', 'north');
    expect(generations()).toEqual([1, 1, 0]);
  });
});

describe('a window that comes back after another one answered a move', () => {
  const answered: StateRecord = {
    connection: at('https://b'),
    readiness: 'CONNECTED',
    moveID: 'move-1',
  };

  /** The window's tabs as it restored them: a page of North, or none of it; and what its terminals and logs are told. */
  async function comesBack(
    saved: Readonly<Record<string, SeenMove>>,
    connection: string,
    then?: string,
  ) {
    const written: Array<Readonly<Record<string, SeenMove>>> = [];
    const told: string[] = [];
    const h = host(
      answered,
      {
        read: async () => ({ seen: saved, made: false }),
        write: (seen) => {
          written.push(seen);
        },
      },
      'cloud',
    );
    const tabs = boot({ home: false });
    tabs.open(cloudPage('instances', { connection }));
    if (then !== undefined) {
      tabs.store.open(cloudPage('volumes', { connection: then }));
    }

    h.store.onMoves((moves) => {
      moves.watch(
        h.store,
        tabs.store,
        { getSnapshot: () => [], subscribe: () => () => undefined },
        {
          sayMoved: (_plugin, _key, sentence) => {
            told.push(sentence);
            return { status: 'done' };
          },
        },
      );
    });
    await h.store.refresh();
    return { h, written, told };
  }

  const key = JSON.stringify(['cloud', 'north']);

  it('is told once, with the address it had', async () => {
    const window = await comesBack({ [key]: { seen: '', at: 'https://a' } }, 'north');
    expect(window.h.north().notice).toMatchObject({
      id: 'move-1',
      from: 'https://a',
      to: 'https://b',
    });
    expect(window.told).toEqual(['North now points at another cluster.']);

    window.h.store.moves()!.dismiss('cloud', 'north');
    expect(window.written.at(-1)).toEqual({ [key]: { seen: 'move-1', at: 'https://b' } });

    const again = await comesBack(window.written.at(-1)!, 'north');
    expect(again.h.north().notice).toBeUndefined();
  });

  it('that another window made is told nothing of what was answered before, then and after the next start', async () => {
    let slot: string | undefined;
    const storage = {
      name: async () => 'torn',
      client: {
        GetState: async (): Promise<Record<string, string>> =>
          slot === undefined ? {} : { [MOVES_SLOT]: slot },
        SaveState: async (_window: string, _slot: string, text: string) => {
          slot = text;
        },
      },
    };
    const startsWith = async (made: boolean) => {
      const h = host(answered, windowSeenMoves(storage, made), 'cloud');
      const tabs = boot({ home: false });
      tabs.open(cloudPage('instances', { connection: 'north' }));
      h.store.onMoves((moves) => {
        moves.watch(h.store, tabs.store, {
          getSnapshot: () => [],
          subscribe: () => () => undefined,
        });
      });
      await h.store.refresh();
      return h;
    };

    expect((await startsWith(true)).north().notice).toBeUndefined();
    await vi.waitFor(() => {
      expect(slot).toBeDefined();
    });
    expect((await startsWith(false)).north().notice).toBeUndefined();
  });

  it('is told of a connection it left by Back', async () => {
    const window = await comesBack({ [key]: { seen: '', at: 'https://a' } }, 'north', 'south');
    expect(window.h.north().notice?.id).toBe('move-1');
  });

  it('is told nothing of a connection it has no page of', async () => {
    const window = await comesBack({}, 'south');
    expect(window.h.north().notice).toBeUndefined();
  });
});
