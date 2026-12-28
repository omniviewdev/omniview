import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { loadScopes, restoreScopes } from './persist';
import { MAX_CHOICES, MAX_VALUE_LENGTH, MAX_VALUES, SCOPES_VERSION } from './selection';
import { zones } from './testing';

// What a window keeps of the choices of its connections, and what it believes of what it finds: the place is the host's and is not trusted.

const saved = (choices: unknown) => JSON.stringify({ version: SCOPES_VERSION, choices });
const choice = (values: unknown, over: Record<string, unknown> = {}) => ({
  plugin: 'acme',
  connection: 'k1',
  dimension: 'zone',
  values,
  ...over,
});

describe('reading what was saved', () => {
  it('reads a valid document', () => {
    const { choices, problems } = restoreScopes(
      saved([
        choice(['north', 'south']),
        choice(['gold'], { connection: 'k2', dimension: 'tier' }),
      ]),
    );

    expect(choices).toEqual([
      { plugin: 'acme', connection: 'k1', dimension: 'zone', values: ['north', 'south'] },
      { plugin: 'acme', connection: 'k2', dimension: 'tier', values: ['gold'] },
    ]);
    expect(problems).toEqual([]);
  });

  it('reads nothing saved as no choices, with nothing to say', () => {
    expect(restoreScopes(undefined)).toEqual({ choices: [], problems: [] });
  });

  it.each([
    ['text that is not JSON', 'not json'],
    ['JSON that is not a document', '[1,2]'],
    ['a document with no version', JSON.stringify({ choices: [] })],
    [
      'a document of a newer version',
      JSON.stringify({ version: SCOPES_VERSION + 1, choices: [choice(['north'])] }),
    ],
    ['a list of choices that is not a list', saved('north')],
  ])('reads %s as no choices, and says so', (_name, text) => {
    const { choices, problems } = restoreScopes(text);

    expect(choices).toEqual([]);
    expect(problems).toHaveLength(1);
  });

  it.each([
    ['text that is not JSON', 'not json', 'unreadable'],
    ['a document with no version', JSON.stringify({ choices: [] }), 'unreadable'],
    [
      'a document of a newer version',
      JSON.stringify({ version: SCOPES_VERSION + 1, choices: [] }),
      'foreign-version',
    ],
  ] as const)('says why %s cannot be used', (_name, text, reason) => {
    expect(restoreScopes(text).reason).toBe(reason);
  });

  it('gives no reason for text that was read, even with choices dropped, or for nothing saved', () => {
    expect(restoreScopes(saved([null, choice(['north'])])).reason).toBeUndefined();
    expect(restoreScopes(undefined).reason).toBeUndefined();
  });

  it('drops a choice that is damaged and keeps the others', () => {
    const { choices, problems } = restoreScopes(
      saved([
        null,
        'north',
        choice('north'),
        choice(['north'], { plugin: 4 }),
        choice(['north'], { connection: '' }),
        choice(['north'], { dimension: undefined }),
        choice(['south']),
      ]),
    );

    expect(choices).toEqual([
      { plugin: 'acme', connection: 'k1', dimension: 'zone', values: ['south'] },
    ]);
    expect(problems.length).toBeGreaterThan(0);
  });

  it('keeps the values that are text and drops the rest, each once and in order', () => {
    const { choices } = restoreScopes(
      saved([choice(['south', 4, null, 'north', '', 'south', { a: 1 }])]),
    );

    expect(choices).toEqual([
      { plugin: 'acme', connection: 'k1', dimension: 'zone', values: ['north', 'south'] },
    ]);
  });

  it('drops a choice that holds no value that can be read, rather than keep an empty one', () => {
    expect(restoreScopes(saved([choice([]), choice([4, ''])])).choices).toEqual([]);
  });

  it('keeps at most 256 values of at most 253 characters, and drops the rest', () => {
    const many = Array.from(
      { length: MAX_VALUES + 3 },
      (_, index) => `z${String(index).padStart(4, '0')}`,
    );
    const { choices } = restoreScopes(
      saved([choice([...many, 'x'.repeat(MAX_VALUE_LENGTH + 1), 'y'.repeat(MAX_VALUE_LENGTH)])]),
    );

    expect(choices).toHaveLength(1);
    expect(choices[0]?.values).toHaveLength(MAX_VALUES);
    expect(choices[0]?.values.every((value) => value.length <= MAX_VALUE_LENGTH)).toBe(true);
  });

  it('keeps no more choices than the limit', () => {
    const { choices } = restoreScopes(
      saved(
        Array.from({ length: MAX_CHOICES + 2 }, (_, index) =>
          choice(['north'], { connection: `k${String(index)}` }),
        ),
      ),
    );

    expect(choices).toHaveLength(MAX_CHOICES);
  });

  it('takes a name that the prototype also has as a name like any other', () => {
    const { choices } = restoreScopes(
      saved([choice(['north'], { plugin: '__proto__', connection: 'constructor' })]),
    );

    expect(choices).toEqual([
      { plugin: '__proto__', connection: 'constructor', dimension: 'zone', values: ['north'] },
    ]);
  });
});

/** A place to keep the choices as text, with what was written down. */
function place(initial?: string) {
  let text = initial;
  const writes: string[] = [];
  return {
    text: () => text,
    writes,
    storage: {
      read: vi.fn(async () => text),
      write: vi.fn(async (next: string) => {
        text = next;
        writes.push(next);
      }),
    },
  };
}

/** Every promise the writes wait on has answered. */
const drained = async (): Promise<void> => {
  await vi.runAllTimersAsync();
};

/** A page that goes away when `hide` is called. */
function lifecycle() {
  const listeners = new Set<() => void>();
  return {
    lifecycle: {
      onHide: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    },
    hide: () => {
      for (const listener of [...listeners]) {
        listener();
      }
    },
    count: () => listeners.size,
  };
}

describe('keeping the choices', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('starts from what the place held', async () => {
    const memory = place(saved([choice(['north'])]));

    const { store } = await loadScopes(memory.storage, { log: () => undefined });

    expect(store.get('acme', 'k1', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['north'] },
    ]);
  });

  it.each([
    ['text it cannot read', 'not json'],
    [
      'a document of a newer version',
      JSON.stringify({ version: SCOPES_VERSION + 1, choices: [choice(['north'])] }),
    ],
  ])(
    'starts with every value, says what it found, and never writes over %s',
    async (_name, text) => {
      const memory = place(text);
      const log = vi.fn();
      const page = lifecycle();

      const { store, attach } = await loadScopes(memory.storage, { log });
      const stop = attach({ lifecycle: page.lifecycle });
      expect(store.get('acme', 'k1', [zones])).toEqual([{ dimension: 'zone', match: 'any' }]);
      store.set('acme', 'k1', zones, ['south']);
      page.hide();
      stop();
      await drained();

      expect(store.get('acme', 'k1', [zones])).toEqual([
        { dimension: 'zone', match: 'oneOf', values: ['south'] },
      ]);
      expect(memory.writes).toEqual([]);
      expect(memory.text()).toBe(text);
      expect(log).toHaveBeenCalledTimes(1);
    },
  );

  it('writes over a document that was read but had damaged choices, which it repaired', async () => {
    const memory = place(saved([null, choice(['north'])]));
    const page = lifecycle();

    const { store, attach } = await loadScopes(memory.storage, { log: () => undefined });
    const stop = attach({ lifecycle: page.lifecycle });
    store.set('acme', 'k1', zones, ['south']);
    page.hide();
    stop();
    await drained();

    expect(memory.writes).toHaveLength(1);
  });

  it('writes the choices when the page is hidden, and what is written is read back as the same choices', async () => {
    const memory = place();
    const page = lifecycle();
    const { store, attach } = await loadScopes(memory.storage, { log: () => undefined });
    const stop = attach({ lifecycle: page.lifecycle });

    store.set('acme', 'k1', zones, ['south', 'north']);
    page.hide();
    await drained();

    expect(memory.writes).toHaveLength(1);
    const again = (await loadScopes(place(memory.text()).storage, { log: () => undefined })).store;
    expect(again.get('acme', 'k1', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['north', 'south'] },
    ]);
    stop();
  });

  it('writes what is owed when it is stopped, and then listens to nothing', async () => {
    const memory = place();
    const page = lifecycle();
    const { store, attach } = await loadScopes(memory.storage, { log: () => undefined });
    const stop = attach({ lifecycle: page.lifecycle });

    store.set('acme', 'k1', zones, ['north']);
    stop();
    await drained();
    store.set('acme', 'k1', zones, ['south']);
    page.hide();
    await drained();

    expect(memory.writes).toHaveLength(1);
    expect(page.count()).toBe(0);
  });

  it('writes nothing when nothing changed', async () => {
    const memory = place(saved([choice(['north'])]));
    const page = lifecycle();
    const { attach } = await loadScopes(memory.storage, { log: () => undefined });
    const stop = attach({ lifecycle: page.lifecycle });

    page.hide();
    stop();
    await drained();

    expect(memory.writes).toEqual([]);
  });

  it('starts with every value and writes nothing when the place cannot be read: a write would replace what it holds', async () => {
    const memory = place(saved([choice(['north'])]));
    memory.storage.read.mockRejectedValueOnce(new Error('the host is gone'));
    const log = vi.fn();
    const page = lifecycle();

    const { store, attach } = await loadScopes(memory.storage, { log });
    const stop = attach({ lifecycle: page.lifecycle });
    store.set('acme', 'k1', zones, ['south']);
    page.hide();
    stop();
    await drained();

    expect(store.get('acme', 'k1', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['south'] },
    ]);
    expect(memory.writes).toEqual([]);
    expect(log).toHaveBeenCalledTimes(1);
  });

  it('says a failed write once and keeps the window working', async () => {
    const memory = place();
    memory.storage.write.mockRejectedValueOnce(new Error('disk full'));
    const log = vi.fn();
    const page = lifecycle();
    const { store, attach } = await loadScopes(memory.storage, { log });
    const stop = attach({ lifecycle: page.lifecycle });

    store.set('acme', 'k1', zones, ['north']);
    page.hide();
    await drained();
    expect(log).toHaveBeenCalledTimes(1);
    expect(store.get('acme', 'k1', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['north'] },
    ]);
    stop();
  });
});
