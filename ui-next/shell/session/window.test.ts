import { describe, expect, it, vi } from 'vitest';
import {
  HOST_KNOWS_WITHIN_MS,
  hostKnowsPage,
  resolveWindowName,
  SESSION_SLOT,
  SUPPLIED_SLOT,
  ranOldInterface,
  takeSuppliedSession,
  windowStorage,
  type WindowState,
} from './window';

// The session kept in the slots of the window the host's Go side holds for it (`backend/window`: `GetState` and `SaveState`, persisted to `windows.json` in the instance's state root). The
// client and the window's name are injected, so what is under test is the mapping: which slot, what is written, what is asked, and when.

type Calls = {
  readonly get: string[];
  readonly save: Array<readonly [name: string, slot: string, text: string]>;
};

function world(slots: Readonly<Record<string, string | undefined>> = {}) {
  const calls: Calls = { get: [], save: [] };
  const client: WindowState = {
    GetState: async (name) => {
      calls.get.push(name);
      return slots;
    },
    SaveState: async (name, slot, text) => {
      calls.save.push([name, slot, text]);
    },
  };
  const named = vi.fn(async () => 'main');
  return { calls, client, named, storage: windowStorage({ client, name: named }) };
}

describe("the session in a window's slots", () => {
  it('reads the session slot of the window the runtime names', async () => {
    const { storage, calls, named } = world({ session: '{"version":1}' });
    expect(await storage.read()).toBe('{"version":1}');
    expect(calls.get).toEqual(['main']);
    expect(named).toHaveBeenCalledTimes(1);
  });

  it("answers nothing when the window has no session yet, and never reads another slot: the old shell's `pages` and `drawer` are not the session", async () => {
    const { storage } = world({ pages: '{"version":1}', drawer: '{}' });
    expect(await storage.read()).toBeUndefined();
  });

  it('writes the text to the session slot of the window', async () => {
    const { storage, calls } = world();
    await storage.write('{"version":1}');
    expect(calls.save).toEqual([['main', SESSION_SLOT, '{"version":1}']]);
  });

  it('keeps text aside in a slot of the name it is given, as a JSON string: the host holds a slot as JSON, and what is kept may not be', async () => {
    const { storage, calls } = world();
    await storage.keep('session.invalid.1700000000000', '{"version":');
    expect(calls.save).toEqual([
      ['main', 'session.invalid.1700000000000', JSON.stringify('{"version":')],
    ]);
    const [, , written] = calls.save[0] ?? [];
    expect(JSON.parse(written ?? '')).toBe('{"version":');
  });

  it("asks the runtime for the window's name once, however many calls it makes", async () => {
    const { storage, named } = world();
    await storage.read();
    await storage.write('{}');
    await storage.keep('a', 'b');
    expect(named).toHaveBeenCalledTimes(1);
  });

  it('rejects, for the session to word, when the window cannot be named or its slots cannot be read', async () => {
    const unnamed = windowStorage({
      client: world().client,
      name: async () => Promise.reject(new Error('no runtime')),
    });
    await expect(unnamed.read()).rejects.toThrow('no runtime');
    const broken = windowStorage({
      client: {
        GetState: async () => Promise.reject(new Error('unknown window "main"')),
        SaveState: async () => undefined,
      },
      name: async () => 'main',
    });
    await expect(broken.read()).rejects.toThrow('unknown window');
  });

  it('asks again for the name after a failure to give it: a runtime that was not ready yet may be', async () => {
    let answers = 0;
    const storage = windowStorage({
      client: world({ session: '{}' }).client,
      name: async () => {
        answers += 1;
        if (answers === 1) {
          throw new Error('not ready');
        }

        return 'main';
      },
    });
    await expect(storage.read()).rejects.toThrow('not ready');
    expect(await storage.read()).toBe('{}');
  });
});

// A page the host serves to a browser (server mode: development, the seam check) is no native window: the host names it for the connection (`browser-4`), and the window service knows only the
// windows it created, `main` among them. Such a page keeps its session in the main window's slots.
describe('the name of the window a page is in', () => {
  const windows =
    (...names: string[]) =>
    async () =>
      names.map((name) => ({ name }));

  it("is the name the runtime gives when the window service knows it: the app's own window", async () => {
    expect(await resolveWindowName({ name: async () => 'main', list: windows('main') })).toBe(
      'main',
    );
    expect(
      await resolveWindowName({ name: async () => 'w-1a2b', list: windows('main', 'w-1a2b') }),
    ).toBe('w-1a2b');
  });

  it('is `main` when the window service does not know it: a browser tab the host serves', async () => {
    expect(await resolveWindowName({ name: async () => 'browser-4', list: windows('main') })).toBe(
      'main',
    );
  });

  it('rejects when the runtime cannot name the window or the service cannot list its windows: the session then starts empty and saves nothing', async () => {
    await expect(
      resolveWindowName({
        name: async () => Promise.reject(new Error('no runtime')),
        list: windows('main'),
      }),
    ).rejects.toThrow('no runtime');
    await expect(
      resolveWindowName({
        name: async () => 'main',
        list: async () => Promise.reject(new Error('the service is down')),
      }),
    ).rejects.toThrow('the service is down');
  });
});

describe('a page of a browser that is not yet a window of the host', () => {
  /** Whether `promise` has settled, once everything already queued has run. */
  const settled = async (promise: Promise<void>): Promise<boolean> =>
    Promise.race([
      promise.then(() => true),
      new Promise<boolean>((resolve) => setTimeout(resolve, 0, false)),
    ]);
  /** An events socket that opens when the test says so. */
  const socket = () => {
    let waiting: Array<() => void> = [];
    return {
      nextOpening: async () =>
        new Promise<void>((resolve) => {
          waiting.push(resolve);
        }),
      open: () => {
        for (const opened of waiting) {
          opened();
        }

        waiting = [];
      },
    };
  };

  it('asks again at every opening of its events socket until the host lists a window for it', async () => {
    const { nextOpening, open } = socket();
    const list = vi
      .fn<() => Promise<ReadonlyArray<{ name: string }>>>()
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([])
      .mockResolvedValue([{ name: 'browser-4' }]);
    const known = hostKnowsPage(list, nextOpening);
    expect(await settled(known)).toBe(false);
    // It opened and dropped before the host registered it: the list is still empty, and the next opening is waited for.
    open();
    expect(await settled(known)).toBe(false);
    open();
    await known;
    expect(list).toHaveBeenCalledTimes(3);
  });

  it('does not wait when the host lists a window for it, or cannot be asked', async () => {
    const { nextOpening } = socket();
    await hostKnowsPage(async () => [{ name: 'browser-4' }], nextOpening);
    await hostKnowsPage(async () => Promise.reject(new Error('no host')), nextOpening);
  });

  it.each([
    ['lists no window, and the events socket never opens', async () => []],
    ['never answers the list', async () => new Promise<never>(() => undefined)],
  ])('is waited for no longer than the limit when the host %s', async (_what, list) => {
    vi.useFakeTimers();
    try {
      let done = false;
      void hostKnowsPage(list, socket().nextOpening).then(() => {
        done = true;
      });
      await vi.advanceTimersByTimeAsync(HOST_KNOWS_WITHIN_MS - 1);
      expect(done).toBe(false);
      await vi.advanceTimersByTimeAsync(1);
      expect(done).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('a session that the action opening the window handed to it', () => {
  it('is taken once: the mark is read and cleared, so the next start restores as any other', async () => {
    const { calls, client, named } = world({ [SUPPLIED_SLOT]: 'true' });
    expect(await takeSuppliedSession({ client, name: named })).toBe(true);
    expect(calls.save).toEqual([['main', SUPPLIED_SLOT, 'false']]);
  });

  it('is not there for a window without the mark, or one that already gave it up', async () => {
    for (const slots of [{}, { [SUPPLIED_SLOT]: 'false' }]) {
      const { calls, client, named } = world(slots);
      expect(await takeSuppliedSession({ client, name: named })).toBe(false);
      expect(calls.save).toEqual([]);
    }
  });

  it("is no mark when the window cannot be read: the person's choice decides", async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const client: WindowState = {
      GetState: async () => Promise.reject(new Error('down')),
      SaveState: async () => undefined,
    };
    expect(await takeSuppliedSession({ client, name: async () => 'main' })).toBe(false);
    expect(warn).toHaveBeenCalledTimes(1);
    warn.mockRestore();
  });
});

describe('the interface before 0.37.0', () => {
  it.each([
    [{}, false],
    [{ session: '{}' }, false],
    [{ pages: '{}' }, true],
    [{ drawer: '{}' }, true],
  ])('left %j: %s', async (slots, ran) => {
    const { client, named } = world(slots);
    expect(await ranOldInterface({ client, name: named })).toBe(ran);
  });

  it('left nothing where the window cannot be read', async () => {
    const client: WindowState = {
      GetState: async () => Promise.reject(new Error('down')),
      SaveState: async () => undefined,
    };
    expect(await ranOldInterface({ client, name: async () => 'main' })).toBe(false);
  });
});
