import { beforeEach, describe, expect, it, vi } from 'vitest';
import { tellArrival, type Arrival } from './arrival';
import type { Release } from './core/types';
import type { NewsSetting } from './core/view';
import { change, RELEASES } from './fixtures';
import { keepSeenIn, readSeen, writeSeen } from './seen';

type Kept = { readonly id: string; readonly name: string; readonly read: boolean };

const start = async (
  version: string,
  more: Partial<Arrival> = {},
  setting: NewsSetting | undefined = 'large',
  kept: readonly Kept[] = [],
) => {
  const notify = vi.fn<(input: { readonly title: string; readonly detail?: string }) => void>();
  const remove = vi.fn<(id: string) => void>();
  const open = vi.fn<() => boolean>(() => true);
  await tellArrival({
    version,
    hasRunBefore: true,
    untouched: () => true,
    ranOldInterface: async () => false,
    releases: async () => RELEASES,
    setting: async () => setting,
    platform: 'linux',
    notices: {
      notify,
      remove,
      getSnapshot: () => ({ active: [], recent: kept }),
    } as unknown as Arrival['notices'],
    open,
    ...more,
  });
  return {
    tabs: open.mock.calls.length,
    said: notify.mock.calls.map(([{ title, detail }]) => `${title}: ${detail ?? ''}`),
    removed: remove.mock.calls.map(([id]) => id),
  };
};

const NOTHING = { tabs: 0, said: [], removed: [] };

/** 0.37.0, the release that brought this memory, and a patch of it. */
const LATER: readonly Release[] = [
  ...RELEASES.slice(0, 1),
  {
    version: '0.38.0',
    base: '0.37.0',
    areas: {},
    changes: [
      change('whats-new', { kind: 'new', highlight: 1 }),
      change('search-2', { kind: 'improved', highlight: 2 }),
      change('login', { kind: 'changed', action: 'Sign in again.' }),
    ],
  },
  { version: '0.38.1', areas: {}, changes: [change('small')] },
];
const later = { releases: async () => LATER };

/** The slot of the main window. */
const slot = (kept?: string) => {
  const host = {
    kept,
    read: async () => host.kept,
    write: async (text: string) => {
      host.kept = text;
    },
  };
  keepSeenIn(host);
  return host;
};

let host = slot();
beforeEach(() => {
  host = slot();
});

describe('a window that knows too little, or is in use', () => {
  it('tells nothing and writes nothing where it is not known whether Omniview ran before', async () => {
    expect(await start('0.38.0', { ...later, hasRunBefore: undefined })).toEqual(NOTHING);
    expect(readSeen()).toBeUndefined();
  });

  it('judges by what the host holds, not by what this window saw before', async () => {
    host.kept = JSON.stringify({ version: '0.37.0', done: [] });
    expect(await start('0.37.0')).toEqual(NOTHING);
    expect(readSeen()?.version).toBe('0.37.0');
  });

  it('tells nothing and writes nothing where the record of the host cannot be read', async () => {
    const write = vi.fn(async () => undefined);
    keepSeenIn({ read: async () => Promise.reject(new Error('down')), write });
    await expect(start('0.37.0')).rejects.toThrow('down');
    expect(write).not.toHaveBeenCalled();
  });

  it('leaves the notice where the window does not take the tab, and tells it once', async () => {
    void writeSeen({ version: '0.36.0', done: [] });
    const { said } = await start('0.37.0', { open: () => false });
    expect(said).toHaveLength(1);
    expect(await start('0.37.0')).toEqual(NOTHING);
  });

  it('shows a notice in place of the tab once the person is at work', async () => {
    void writeSeen({ version: '0.36.0', done: [] });
    const { tabs, said } = await start('0.37.0', { untouched: () => false });
    expect(tabs).toBe(0);
    expect(said).toHaveLength(1);
  });
});

describe('after an update', () => {
  it('opens the page once, after a large one', async () => {
    void writeSeen({ version: '0.36.0', done: ['old'] });
    expect((await start('0.37.0')).tabs).toBe(1);
    expect(readSeen()).toEqual({
      version: '0.37.0',
      from: '0.36.0',
      newest: '0.37.0',
      toDo: ['access'],
      done: ['old'],
    });
    expect(await start('0.37.0')).toEqual(NOTHING);
  });

  it('shows a notice after a patch, and nothing after one that nobody notices', async () => {
    void writeSeen({ version: '0.37.0', done: [] });
    expect(await start('0.37.1')).toEqual({
      ...NOTHING,
      said: ['Omniview 0.37.1 is installed: Fix all'],
    });
    expect((await start('0.37.2')).said).toEqual(['Omniview 0.37.2 is installed: The leak']);
    expect(await start('0.37.3', {}, 'always')).toEqual(NOTHING);
  });

  it('names what has to be done, and says it whatever the setting', async () => {
    void writeSeen({ version: '0.36.0', done: [] });
    expect((await start('0.37.0', {}, 'never')).said).toEqual([
      'Omniview 0.37.0 is installed: To do: The access',
    ]);
  });

  it('follows the setting, and opens no tab where it cannot be read', async () => {
    void writeSeen({ version: '0.37.0', done: [] });
    expect((await start('0.37.1', {}, 'always')).tabs).toBe(1);
    void writeSeen({ version: '0.37.0', done: [] });
    expect(await start('0.37.1', {}, 'never')).toEqual(NOTHING);
    void writeSeen({ version: '0.36.0', done: [] });
    const { tabs, said } = await start('0.37.0', { setting: async () => undefined });
    expect([tabs, said.length]).toEqual([0, 1]);
  });

  it('says nothing for a nightly, for a version older than the notes and after a way back', async () => {
    for (const version of ['0.38.0-nightly.4', '0.35.0', '0.36.0', '0.37.0']) {
      void writeSeen({ version: '0.37.1', done: [] });
      expect(await start(version)).toEqual(NOTHING);
    }
  });

  it('says what a patch of an older line asks for, to somebody who came back to it', async () => {
    const lines: readonly Release[] = [
      ...LATER.slice(0, 2),
      { version: '0.39.0', base: '0.38.0', areas: {}, changes: [change('graph')] },
      {
        version: '0.38.1',
        base: '0.38.0',
        areas: {},
        changes: [change('rights', { kind: 'changed', action: 'Allow it again.' })],
      },
    ];
    const releases = async () => lines;
    void writeSeen({
      version: '0.39.0',
      from: '0.38.0',
      newest: '0.39.0',
      toDo: ['login'],
      done: [],
    });
    // Closed before it was said: it is said at the next start.
    await expect(
      start('0.38.1', {
        releases: async () => {
          throw new Error('closed');
        },
      }),
    ).rejects.toThrow('closed');
    expect((await start('0.38.1', { releases })).said).toEqual([
      'Omniview 0.38.1 is installed: To do: The rights',
    ]);
    expect(readSeen()?.toDo).toEqual(['login', 'rights']);
    expect(await start('0.38.1', { releases })).toEqual(NOTHING);
    // What it had on the way is not asked for again.
    void writeSeen({ ...readSeen()!, version: '0.39.0' });
    expect(await start('0.38.0', { releases })).toEqual(NOTHING);
    // A candidate that nobody wrote of came from the release before it.
    void writeSeen({ version: '0.39.1-rc.1', done: [] });
    expect((await start('0.38.1', { releases })).said).toHaveLength(1);
    // The build of the older line knows nothing of the newer one.
    const line = { releases: async () => lines.filter(({ version }) => version !== '0.39.0') };
    for (const before of [
      { version: '0.39.0', from: '0.38.0', newest: '0.39.0' },
      { version: '0.39.0', from: '0.37.0' },
      { version: '0.39.0' },
    ]) {
      void writeSeen({ ...before, done: [] });
      expect((await start('0.38.1', line)).said).toHaveLength(1);
      expect(await start('0.38.1', line)).toEqual(NOTHING);
    }
    // Somebody who had it, and who did it, is not asked again.
    void writeSeen({ version: '0.39.0', from: '0.38.1', done: [] });
    expect(await start('0.38.1', line)).toEqual(NOTHING);
    void writeSeen({ version: '0.39.0', from: '0.38.2', toDo: ['rights'], done: ['rights'] });
    expect(await start('0.38.1', line)).toEqual(NOTHING);
  });

  it('says nothing of what a way back asks for where that cannot be kept', async () => {
    const lines = {
      releases: async () => [
        ...LATER.slice(0, 2),
        { ...LATER[2], changes: [change('rights', { action: 'Allow it.' })] },
      ],
    };
    const before = { version: '0.39.0', from: '0.38.0', newest: '0.39.0', done: [] };
    void writeSeen(before);
    const full = vi.spyOn(host, 'write').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    expect((await start('0.38.1', lines)).said).toEqual([]);
    full.mockRestore();
  });

  it('says nothing again on the way forward after a way back, and keeps what was ticked', async () => {
    void writeSeen({ version: '0.37.0', done: [] });
    expect((await start('0.38.0', later)).tabs).toBe(1);
    void writeSeen({ ...readSeen()!, done: ['login'] });
    expect(await start('0.37.0', later)).toEqual(NOTHING);
    expect(await start('0.38.0', later)).toEqual(NOTHING);
    expect(readSeen()?.done).toEqual(['login']);
  });

  it('tells of a release what is new since the last one, whatever pre-releases ran in between', async () => {
    void writeSeen({ version: '0.37.0', done: [] });
    for (const version of ['0.38.0-rc.1', '0.38.0-rc.2', '0.0.0-nightly.20260101.1']) {
      expect(await start(version, later)).toEqual(NOTHING);
    }

    expect((await start('0.38.0', later)).tabs).toBe(1);
    expect(readSeen()).toMatchObject({ from: '0.37.0', newest: '0.38.0' });
    await start('0.39.0-rc.1', later);
    expect(await start('0.38.0', later)).toEqual(NOTHING);
  });

  it('tells of a version that nobody wrote of what the ones before it brought', async () => {
    void writeSeen({ version: '0.37.0', done: [] });
    expect((await start('0.38.4', later)).tabs).toBe(1);
  });
});

describe('a computer that kept no version', () => {
  it('is new where nothing ran before: nothing is told', async () => {
    expect(await start('0.37.0', { hasRunBefore: false })).toEqual(NOTHING);
    expect(readSeen()).toEqual({ version: '0.37.0', done: [] });
  });

  it('ran the release before the one that brought the memory, also where that one was skipped', async () => {
    expect((await start('0.38.1', later)).tabs).toBe(1);
    expect(readSeen()?.from).toBe('0.37.0');
  });

  it('ran 0.36.0 where only the old interface left something', async () => {
    const old = { ...later, hasRunBefore: false, ranOldInterface: async () => true };
    expect((await start('0.38.0', old)).tabs).toBe(1);
    expect(readSeen()?.from).toBe('0.36.0');
  });
});

describe('told once, and not lost', () => {
  it('is told at the next start where the notes could not be read', async () => {
    void writeSeen({ version: '0.36.0', done: [] });
    await expect(
      start('0.37.0', { releases: async () => Promise.reject(new Error('gone')) }),
    ).rejects.toThrow('gone');
    expect((await start('0.37.0')).tabs).toBe(1);
  });

  it('is told at the next start where the app was closed on the way', async () => {
    void writeSeen({ version: '0.36.0', done: [] });
    await new Promise<void>((reached) => {
      void start('0.37.0', {
        setting: async () => {
          reached();
          return new Promise<never>(() => undefined);
        },
      });
    });
    expect((await start('0.37.0')).tabs).toBe(1);
  });

  it('is told with the next version where that came first', async () => {
    void writeSeen({ version: '0.37.0', done: [] });
    await start('0.38.0', { releases: async () => Promise.reject(new Error('gone')) }).catch(
      () => undefined,
    );
    expect((await start('0.38.1', later)).tabs).toBe(1);
    expect(readSeen()?.from).toBe('0.37.0');
  });

  it('is not told where it would be at every start: nothing can be kept', async () => {
    void writeSeen({ version: '0.36.0', done: [] });
    const full = vi.spyOn(host, 'write').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    expect(await start('0.37.0')).toEqual(NOTHING);
    full.mockRestore();
    // The next window reads what is stored, and nothing of what this one held.
    host.kept = '{"version": "0.36.0", "done": []}';
    expect((await start('0.37.0')).tabs).toBe(1);
  });
});

describe('a notice of the start before', () => {
  const kept = (read: boolean): readonly Kept[] => [
    { id: '1', name: 'Omniview 0.37.0 is installed', read },
    { id: '2', name: 'Omniview 0.37.1 is available', read: false },
  ];

  it('is taken back, because its button does nothing any more', async () => {
    void writeSeen({ version: '0.37.0', from: '0.36.0', done: [] });
    expect(await start('0.37.0', {}, 'never', kept(true))).toEqual({ ...NOTHING, removed: ['1'] });
  });

  it('is said again while nobody read it and there is something to do', async () => {
    void writeSeen({ version: '0.37.0', from: '0.36.0', toDo: ['access'], done: [] });
    expect(await start('0.37.0', {}, 'never', kept(false))).toEqual({
      tabs: 0,
      said: ['Omniview 0.37.0 is installed: To do: The access'],
      removed: ['1'],
    });
    void writeSeen({ version: '0.37.0', from: '0.36.0', toDo: ['access'], done: ['access'] });
    expect((await start('0.37.0', {}, 'never', kept(false))).said).toEqual([]);
  });

  it('says it with the next version that came before anybody read it, also one that has no news', async () => {
    for (const [version, setting] of [
      ['0.37.1', 'large'],
      ['0.37.1', 'never'],
      ['0.37.3', 'never'],
      ['0.38.0-rc.1', 'large'],
    ] as const) {
      void writeSeen({ version: '0.37.0', newest: '0.37.0', toDo: ['access'], done: [] });
      const { said, removed } = await start(version, {}, setting, kept(false));
      expect(said).toEqual([`Omniview ${version} is installed: To do: The access`]);
      expect(removed).toEqual(['1']);
    }
  });

  it('stays until it is known what takes its place', async () => {
    void writeSeen({ version: '0.37.0', from: '0.36.0', toDo: ['access'], done: [] });
    const remove = vi.fn<(id: string) => void>();
    const failing = start(
      '0.37.0',
      {
        releases: async () => {
          expect(remove).not.toHaveBeenCalled();
          throw new Error('closed');
        },
        notices: {
          notify: vi.fn<() => void>(),
          remove,
          getSnapshot: () => ({ active: [], recent: kept(false) }),
        } as unknown as Arrival['notices'],
      },
      'large',
    );
    await expect(failing).rejects.toThrow('closed');
    expect(remove).not.toHaveBeenCalled();
  });

  it('does not say it to somebody who went back to a version without it', async () => {
    void writeSeen({ version: '0.38.0', newest: '0.38.0', toDo: ['login'], done: [] });
    expect((await start('0.37.0', later, 'large', kept(false))).said).toEqual([]);
  });
});
