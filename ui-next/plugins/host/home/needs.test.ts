import { describe, expect, it } from 'vitest';
import type { HostConnection } from '../../../shell/connections/types';
import { createActivityFeed, type ActivityRecordLike } from '../../../shell/panel/activity';
import { createOperations } from '../../../shell/panel/operations';
import type { Operation, OperationsSnapshot } from '../../../shell/panel/operations/types';
import { task, type TaskOptions } from '../../../shell/panel/operations/testing';
import type { LoadFailure } from '../../loader/failure';
import type { PluginEntry } from '../../loader/pluginStore';
import { homeModelOf } from './homeModel';
import { connection, readyEntry } from './homeTesting';
import {
  endOf,
  loadedIn,
  needsOf,
  stillThere,
  waitingRuns,
  type Need,
  type NeedFacts,
} from './needs';

const acme = readyEntry('acme', 'Acme');
const beta = readyEntry('beta', 'Beta');
const NOW = new Date(2026, 11, 27, 12, 0);

const factsOf = (
  connections: readonly HostConnection[],
  over: Partial<NeedFacts> = {},
): NeedFacts => {
  const entries = over.entries ?? [acme, beta];
  return {
    asks: [],
    entries,
    connections,
    rows: homeModelOf(
      entries,
      { connections, read: new Set(['acme', 'beta']), failed: false },
      undefined,
      undefined,
      NOW,
    ).rows,
    runs: [],
    canLoad: true,
    canOpen: true,
    canSet: true,
    ...over,
  };
};

const said = (needs: readonly Need[]) =>
  needs.map(({ text, detail, why, verb }) => [text, detail, why, verb].join(' | '));
const of = (...connections: readonly HostConnection[]) =>
  said(needsOf(factsOf(connections), undefined, NOW));

describe('what waits on the Credentials page', () => {
  const mismatch = connection('acme', 'a', 'one', 'failed', { code: 'CREDENTIAL_TARGET_MISMATCH' });

  it('is said in the words of that page, with the way to it, for as long as it is so', () => {
    const [need] = needsOf(factsOf([], { credentials: { count: 1, label: '' } }), undefined, NOW);
    expect(said([need])).toEqual(['Credentials | 1 needs your action |  | Open Credentials']);
    expect(need.act).toEqual({ do: 'credentials' });
    expect(need.away).toBeUndefined();
    expect(of()).toEqual([]);
  });

  it('is said once: a connection whose credential was refused has its own line', () => {
    const needs = (count: number) =>
      said(needsOf(factsOf([mismatch], { credentials: { count, label: '' } }), undefined, NOW)).map(
        (line) => line.split(' | ')[0],
      );
    expect(needs(1)).toEqual(['one']);
    expect(needs(3)).toEqual(['one', 'Credentials']);
  });
});

describe('the connections that wait for a person', () => {
  it('are those whose start failed: the name, what is wrong and where, why, and what can solve it', () => {
    expect(
      of(
        connection('acme', 'a', 'one', 'forbidden', { reason: 'No access.' }),
        connection('acme', 'b', 'two', 'certificate'),
        connection('acme', 'c', 'three', 'unreachable'),
        connection('acme', 'd', 'four', 'failed', { code: 'CONFLICT' }),
      ),
    ).toEqual([
      'one | Access denied · Acme | No access. | Settings',
      'two | Certificate problem · Acme |  | Settings',
      'three | Not responding · Acme |  | Retry',
      'four | Connection failed · Acme |  | Start over',
    ]);
  });

  it('are reviewed in the app, where that has a place for all of its connections, when trying again does not help', () => {
    if (acme.phase !== 'ready') {
      throw new Error('it is ready');
    }

    const landed: PluginEntry = {
      ...acme,
      contribution: { ...acme.contribution, landing: 'clusters' },
    };
    const [need] = needsOf(
      factsOf([connection('acme', 'a', 'one', 'certificate')], { entries: [landed] }),
    );
    expect(need).toMatchObject({ verb: 'Review', act: { do: 'app', plugin: 'acme' } });
  });

  it('say that they failed again, and when, and only after another start', () => {
    const at = (failure: string) =>
      factsOf([connection('acme', 'a', 'one', 'failed', { failure, reason: 'No route.' })]);
    const first = needsOf(at('r1'), undefined, NOW);
    expect(needsOf(at('r1'), first, NOW)).toBe(first);
    const again = needsOf(at('r2'), first, NOW);
    expect(said(again)).toEqual([
      'one | Failed again today 12:00 PM · Connection failed · Acme | No route. | Retry',
    ]);
    expect(needsOf(at('r2'), again, new Date(2026, 11, 27, 12, 9))).toBe(again);
  });

  it('are not those that the person put away, until another start fails or the cause changes', () => {
    const at = (key: string, over: Parameters<typeof connection>[4], state = 'failed' as const) =>
      connection('acme', key, `n-${key}`, state, over);
    const bad = [at('a', { failure: 'r1' }), at('b', { failure: 'r2' })];
    const signIns = ['c', 'd'].map((key) =>
      connection('acme', key, `n-${key}`, 'unauthorized', { failure: `r-${key}` }),
    );
    const all = needsOf(factsOf([...bad, ...signIns]));
    const away = new Map(all.flatMap(({ away: put = [] }) => put.map((one) => [one.of, one.as])));
    expect(needsOf(factsOf([...bad, ...signIns], { away }))).toEqual([]);
    expect(
      said(
        needsOf(
          factsOf(
            [at('a', { failure: 'r9' }), bad[1], signIns[0], { ...signIns[1], failure: 'r9' }],
            { away },
          ),
        ),
      ),
    ).toEqual([
      'n-d | Needs sign-in · Acme |  | Sign in',
      'n-a | Connection failed · Acme |  | Retry',
    ]);
  });

  it('are none that work, that nobody started, that the host still asks, or whose plugin did not say', () => {
    expect(
      of(
        connection('acme', 'a', 'one'),
        connection('acme', 'b', 'two', 'disconnected', { held: true }),
        connection('acme', 'c', 'three', 'unreachable', { since: 5 }),
        connection('acme', 'd', 'four', 'failed', { since: 5 }),
        connection('acme', 'e', 'five', 'failed', { unanswered: true }),
        connection('acme', 'f', 'six', 'connecting'),
      ),
    ).toEqual([]);
  });

  it('are one that the host no longer starts because its plugin keeps stopping', () => {
    expect(of(connection('acme', 'a', 'one', 'failed', { held: true }))).toHaveLength(1);
  });

  it('are one line for the sign-ins of an app, also of a first start', () => {
    expect(
      of(
        ...['a', 'b', 'c', 'd'].map((key) => connection('acme', key, `n-${key}`, 'unauthorized')),
        connection('beta', 'z', 'solo', 'unauthorized', { since: 5 }),
      ),
    ).toEqual([
      'n-a, n-b and 2 more | Needs sign-in · Acme |  | Sign in',
      'solo | Needs sign-in · Beta |  | Sign in',
    ]);
  });

  it('say another system before all others, and a refused credential apart', () => {
    expect(
      of(
        connection('acme', 'a', 'one', 'failed', { code: 'CREDENTIAL_UNUSABLE' }),
        connection('acme', 'b', 'two', 'unauthorized'),
        connection('acme', 'c', 'three', 'disconnected', { moved: 'm1' }),
      ),
    ).toEqual([
      'three | Reaches another system now · Acme |  | Review',
      'two | Needs sign-in · Acme |  | Sign in',
      'one | A credential needs you |  | Open Credentials',
    ]);
  });

  it('are none of an app that does not run: its own line says it', () => {
    const failure: LoadFailure = { kind: 'broken', message: '', detail: '' };
    const failed: PluginEntry = { id: 'beta', name: 'Beta', phase: 'failed', failure };
    const connections = [connection('beta', 'z', 'solo', 'failed')];
    expect(said(needsOf(factsOf(connections, { entries: [acme, failed] })))).toEqual([
      'Beta did not load |  |  | Retry',
    ]);
  });

  it('stay while what was pressed is under way, and are the same list while they say the same', () => {
    const bad = [
      connection('acme', 'a', 'one', 'failed'),
      connection('acme', 'b', 'two', 'unauthorized'),
      connection('acme', 'c', 'three', 'unauthorized'),
    ];
    const first = needsOf(factsOf(bad));
    expect(needsOf(factsOf(bad), first)).toBe(first);
    const pressed = needsOf(
      factsOf(bad.map((one) => ({ ...one, state: 'connecting' as const }))),
      first,
    );
    expect(pressed.map(({ id, busy }) => [id, busy])).toEqual(
      [first[0], first[1]].map(({ id }) => [id, true]),
    );
    expect(
      needsOf(factsOf(bad.map((one) => ({ ...one, state: 'connected' as const }))), pressed),
    ).toEqual([]);
  });
});

describe('what became of what waited', () => {
  const end = (need: Need | undefined, connections: readonly HostConnection[], over = {}) =>
    endOf(need!, { ...factsOf(connections, over), read: new Set(['acme', 'beta']), isSaid: true });
  const [failed] = needsOf(factsOf([connection('acme', 'a', 'one', 'failed')]));

  it('is done where the connection says so, and else what it is now', () => {
    expect(end(failed, [connection('acme', 'a', 'one')])).toBe('Done');
    expect(end(failed, [connection('acme', 'a', 'one', 'disconnected')])).toBe('Disconnected');
    expect(end(failed, [])).toBe('Gone');
    expect(
      endOf(failed, { ...factsOf([]), read: new Set(), isSaid: true }),
      'its app did not say its connections',
    ).toBe('Not known now');
  });

  it('is done for the sign-ins of an app only where each has one', () => {
    const two = ['a', 'b'].map((key) => connection('acme', key, key, 'unauthorized'));
    const [need] = needsOf(factsOf(two));
    const now = (state: 'connected' | 'disconnected') => [
      connection('acme', 'a', 'a'),
      connection('acme', 'b', 'b', state),
    ];
    expect(end(need, now('connected'))).toBe('Done');
    expect(end(need, now('disconnected'))).toBe('Disconnected');
  });

  it('is done for a plugin that runs, and for a loss that the host answered', () => {
    const load: Need = { id: 'l', text: '', verb: '', act: { do: 'load', plugin: 'beta' } };
    const failure: LoadFailure = { kind: 'broken', message: '', detail: '' };
    expect(end(load, [])).toBe('Done');
    expect(end(load, [], { entries: [acme] })).toBe('Gone');
    expect(
      end(load, [], { entries: [{ id: 'beta', name: 'Beta', phase: 'failed', failure }] }),
    ).toBe('Not loaded');
    const lost: Need = { id: 'k', text: '', verb: '', act: { do: 'confirm', noted: 1 } };
    expect(end(lost, [])).toBe('Done');
    expect(endOf(lost, { ...factsOf([]), read: new Set(), isSaid: false })).toBe('Not known now');
  });
});

describe('what this window alone keeps of what was put away', () => {
  it('is over for a plugin that did not fail, and for nothing else', () => {
    const failure: LoadFailure = { kind: 'broken', message: '', detail: '' };
    const isOver = loadedIn([acme, { id: 'beta', name: 'Beta', phase: 'failed', failure }]);
    expect(isOver('load:acme')).toBe(true);
    expect(isOver('load:beta')).toBe(false);
    expect(isOver('failed:["acme","a"]')).toBe(false);
  });

  it('is over for a plugin that starts again, so that its next failure is told', () => {
    const again: LoadFailure = { kind: 'unloaded', cause: 'reloaded', message: '' };
    const isOver = loadedIn([{ id: 'beta', name: 'Beta', phase: 'failed', failure: again }]);
    expect(isOver('load:beta')).toBe(true);
  });
});

describe('what is kept of what was put away', () => {
  it('is of what is there, and of what nobody can say now', () => {
    const there = stillThere({
      ...factsOf([connection('acme', 'a', 'one')]),
      read: new Set(['acme']),
    });
    expect(there('failed:["acme","a"]')).toBe(true);
    expect(there('failed:["acme","x"]')).toBe(false);
    expect(there('moved:["beta","x"]'), 'beta did not say its connections').toBe(true);
    expect(there('failed:["removed","x"]'), 'the app is not there').toBe(false);
    expect(there('run:7')).toBe(false);
  });
});

describe('the runs that wait for a person', () => {
  const runsOf = (...records: readonly ActivityRecordLike[]) => {
    const done = async (): Promise<undefined> => Promise.resolve(undefined);
    const control = createActivityFeed({
      cancel: done,
      markRead: done,
      clear: done,
      restore: done,
    });
    const operations = createOperations({
      feed: control.feed,
      resolve: {
        plugin: (id) => ({ id: id ?? 'host', name: 'Alpha' }),
        connection: () => 'prod-us',
      },
    });
    operations.attach();
    control.push(records);
    return waitingRuns(operations);
  };
  const run = (
    id: string,
    options: TaskOptions,
    over: Partial<ActivityRecordLike> = {},
  ): ActivityRecordLike => ({
    ...task(id, { source: { pluginID: 'alpha', connectionID: 'p' }, ...options }),
    actor: { kind: 'you' },
    ...over,
  });

  it('are a question, and one that a person started that failed and that nobody looked at', () => {
    const read = runsOf(
      run('q', { title: 'Drain' }, { asking: true }),
      run('f', { title: 'Restart', state: 'failed' }),
      run('seen', { title: 'Seen', state: 'failed', read: true }),
      run('going', { title: 'Going' }),
      run('agent', { title: 'Agent', state: 'failed' }, { actor: { kind: 'agent' } }),
      run('own', { title: 'Own', state: 'failed' }, { actor: undefined }),
    );
    expect(said(needsOf(factsOf([], { runs: read() }), undefined, NOW))).toEqual([
      'Drain asks a question | prod-us |  | Answer',
      'Restart failed | prod-us |  | Open',
    ]);
    expect(read()).toBe(read());
  });

  it('are the batch alone for its members, but for one that went on after it', () => {
    const read = (outlived: boolean) => {
      const base = { source: { name: 'Alpha' }, state: 'failed', active: false } as const;
      const rows = [
        { ...base, id: 'all', batch: { kind: 'parent' } },
        {
          ...base,
          id: 'one',
          unread: true,
          batch: { kind: 'child', parentId: 'all', ...(outlived ? { outlived } : {}) },
        },
      ] as unknown as readonly Operation[];
      const snapshot = { rows } as unknown as OperationsSnapshot;
      return waitingRuns({ getSnapshot: () => snapshot })();
    };

    expect(read(false)).toEqual([]);
    expect(read(true).map(({ id }) => id)).toEqual(['one']);
  });
});
