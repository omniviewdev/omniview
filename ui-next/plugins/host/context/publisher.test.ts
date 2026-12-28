import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PageContextV1 } from '../../../shell/core/context';
import { publishPageContext, type PageShared, type PageSharingHost } from './publisher';

// What leaves the window of the record of the page on screen, over a record source and a host that the test holds: every call of the host waits until the test answers it.

type Call = {
  readonly method: 'wants' | 'publish';
  readonly document: string;
  readonly record?: string;
  answer: (sharing?: string) => Promise<void>;
  refuse: () => Promise<void>;
};

const settle = async () => {
  await vi.advanceTimersByTimeAsync(0);
};

const page = (title: string, extra: Partial<PageContextV1> = {}): PageContextV1 => ({
  v: 1,
  visit: 1,
  page: { plugin: 'acme', contribution: 'widgets', kind: 'list', title, crumbs: ['Widgets'] },
  unsaved: false,
  ...extra,
});

function sourceOf(initial: PageContextV1 | undefined) {
  let record = initial;
  const listeners = new Set<() => void>();
  const source = {
    reads: 0,
    listeners,
    get: () => {
      source.reads += 1;
      return record;
    },
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    show: async (next: PageContextV1 | undefined) => {
      record = next;
      for (const listener of listeners) {
        listener();
      }

      await settle();
    },
  };
  return source;
}

function hostOf() {
  const calls: Call[] = [];
  const order: string[] = [];
  let listener: (() => void) | undefined;
  const call = async <T>(method: Call['method'], document: string, record?: string): Promise<T> => {
    order.push(method);
    const { promise, resolve, reject } = Promise.withResolvers<T>();
    calls.push({
      method,
      document,
      ...(record === undefined ? {} : { record }),
      answer: async (sharing) => {
        resolve(sharing as T);
        await settle();
      },
      refuse: async () => {
        reject(new Error('refused'));
        await settle();
      },
    });

    return promise;
  };

  const host: PageSharingHost = {
    wants: async (document) => call<string>('wants', document),
    publish: async (document, record) => call<void>('publish', document, record),
    onWants: (heard) => {
      order.push('listen');
      listener = heard;
      return () => {
        listener = undefined;
      };
    },
  };
  return {
    host,
    calls,
    order,
    listening: () => listener !== undefined,
    /** The host's word that it wants another amount. */
    say: async () => {
      listener?.();
      await settle();
    },
    /** The call that was made last. */
    last: (): Call => {
      const made = calls.at(-1);
      if (made === undefined) {
        throw new Error('the host was not called');
      }

      return made;
    },
    records: () => calls.filter((made) => made.method === 'publish').map((made) => made.record),
  };
}

let documents = 0;

function start(initial: PageContextV1 | undefined = page('one')) {
  const source = sourceOf(initial);
  const host = hostOf();
  const told: Array<PageShared | undefined> = [];
  const stop = publishPageContext(source, host.host, {
    newDocument: () => {
      documents += 1;
      return `document-${String(documents)}`;
    },
    told: (shared) => {
      told.push(shared);
    },
  });
  return { source, host, stop, told };
}

/** A publisher that was told the level and whose first record, if it sends one, was accepted. */
async function started(sharing = 'selection', initial: PageContextV1 | undefined = page('one')) {
  const made = start(initial);
  await settle();
  await made.host.last().answer(sharing);
  if (made.host.last().method === 'publish') {
    await made.host.last().answer();
  }

  return made;
}

const sent = (record: PageContextV1) => JSON.stringify(record);

beforeEach(() => {
  documents = 0;
  vi.useFakeTimers();
});

afterEach(() => {
  // Nothing here waits on a clock.
  expect(vi.getTimerCount()).toBe(0);
  vi.useRealTimers();
});

describe('the publisher of the page context', () => {
  it('listens before it asks, and sends nothing before it is answered', async () => {
    const { source, host } = start();
    await settle();
    await source.show(page('two'));

    expect(host.order).toEqual(['listen', 'wants']);
    expect(source.reads).toBe(0);
    await host.last().answer('page');
    expect(host.records()).toEqual([sent(page('two'))]);
    expect(host.calls.map((call) => call.document)).toEqual(['document-1', 'document-1']);
  });

  it('computes and sends nothing while sharing is off', async () => {
    const { source, host } = await started('off');

    await source.show(page('two'));
    expect(host.records()).toEqual([]);
    expect(source.reads).toBe(0);
    expect(source.listeners.size).toBe(0);
  });

  it('sends each change once, and an equal record not at all', async () => {
    const { source, host } = await started();

    await source.show(page('one'));
    await source.show(page('two'));
    await host.last().answer();
    await source.show(page('two'));

    expect(host.records()).toEqual([sent(page('one')), sent(page('two'))]);
  });

  it('keeps one call in flight and sends the latest after it', async () => {
    const { source, host } = await started();
    await source.show(page('two'));

    for (let change = 0; change < 1000; change += 1) {
      await source.show(page(`change ${String(change)}`));
    }

    expect(host.records()).toHaveLength(2);
    await host.last().answer();
    expect(host.records()).toEqual([
      sent(page('one')),
      sent(page('two')),
      sent(page('change 999')),
    ]);
  });

  it('clears the record when the window has none', async () => {
    const { source, host } = await started();

    await source.show(undefined);
    expect(host.last().record).toBe('');
  });

  it('sends the current record once when sharing is turned on, and stops listening to the window when it is turned off', async () => {
    const { source, host } = await started('off');

    await host.say();
    await host.last().answer('page');
    await host.last().answer();
    expect(host.records()).toEqual([sent(page('one'))]);

    await host.say();
    await host.last().answer('off');
    await source.show(page('two'));
    expect(host.records()).toHaveLength(1);
    expect(source.listeners.size).toBe(0);
  });

  it('sends again on every word of the host, though nothing changed', async () => {
    const { host } = await started('page');

    await host.say();
    await host.last().answer('page');
    await host.last().answer();
    expect(host.records()).toEqual([sent(page('one')), sent(page('one'))]);
  });

  it('sends the record again that was in flight when the host asked for it', async () => {
    const { source, host } = await started('page');
    await source.show(page('two'));

    await host.say();
    await host.last().answer();
    await host.last().answer('page');
    expect(host.records()).toEqual([sent(page('one')), sent(page('two')), sent(page('two'))]);
  });

  it('asks again for the level that changed while the question was open', async () => {
    const { host } = start();
    await settle();

    await host.say();
    await host.last().answer('off');
    expect(host.last().method).toBe('wants');
    await host.last().answer('page');
    expect(host.records()).toEqual([sent(page('one'))]);
  });

  // Any code of the window can raise an event of that name, so it only makes the publisher ask.
  it('takes the level from the host’s answer, never from the event', async () => {
    const { host, told } = await started('page');

    await host.say();
    expect(host.last()).toMatchObject({ method: 'wants', document: 'document-1' });
    await host.last().answer('page');
    expect(told.at(-1)?.sharing).toBe('page');
    expect(host.last().method).toBe('publish');
  });

  it('leaves the selection out while only the page is shared', async () => {
    const subject = { kind: 'connection', route: { connection: 'north' } } as const;
    const selected = page('one', { selection: { count: 1, subjects: [subject] } });
    const { host } = await started('page', selected);
    expect(host.records()).toEqual([sent(page('one'))]);

    await host.say();
    await host.last().answer('selection');
    expect(host.last().record).toBe(sent(selected));
  });

  it('sends half a character as the replacement character, in every text that a person reads', async () => {
    const half = '\ud83d';
    const subject = {
      kind: 'connection',
      route: { connection: 'north' },
      label: `a${half}`,
    } as const;
    const { host } = await started(
      'selection',
      page(`title ${half}`, {
        page: {
          plugin: 'acme',
          contribution: 'widgets',
          kind: 'list',
          title: `title ${half}`,
          crumbs: [`crumb ${half}`],
        },
        subject,
        focus: subject,
        selection: { count: 1, subjects: [subject] },
        panel: { tool: 'logs', subject },
      }),
    );

    const record = host.records()[0] ?? '';
    expect(record).not.toMatch(/\\ud83d/i);
    expect(record.match(/\ufffd/g)).toHaveLength(6);
  });

  it('takes a new name and asks again when a send is refused, once', async () => {
    const { source, host } = await started();
    await source.show(page('two'));

    await host.last().refuse();
    expect(host.last()).toMatchObject({ method: 'wants', document: 'document-2' });
    await host.last().answer('selection');
    expect(host.last()).toMatchObject({
      method: 'publish',
      document: 'document-2',
      record: sent(page('two')),
    });
    await host.last().refuse();
    expect(host.calls).toHaveLength(5);

    // The next change is another try.
    await source.show(page('three'));
    expect(host.last()).toMatchObject({ method: 'wants', document: 'document-3' });
    await host.last().answer('selection');
    expect(host.last()).toMatchObject({
      method: 'publish',
      document: 'document-3',
      record: sent(page('three')),
    });
  });

  it('asks once more when the first question is refused, and again after the next change', async () => {
    const { source, host } = start();
    await settle();

    await host.last().refuse();
    expect(host.last()).toMatchObject({ method: 'wants', document: 'document-2' });
    await host.last().refuse();
    expect(host.calls).toHaveLength(2);

    await source.show(page('two'));
    expect(host.last()).toMatchObject({ method: 'wants', document: 'document-3' });
    await host.last().answer('off');
    expect(host.records()).toEqual([]);
    expect(source.listeners.size).toBe(0);
  });

  it('sends nothing again for a send that is refused after sharing was turned off', async () => {
    const { source, host } = await started();
    await source.show(page('two'));

    await host.say();
    await host.last().refuse();
    await host.last().answer('off');
    expect(host.calls).toHaveLength(4);
    expect(source.listeners.size).toBe(0);
  });

  it('clears the record when it is stopped, and then sends nothing more and listens to nothing', async () => {
    const { source, host, stop } = await started();
    await source.show(page('two'));
    await source.show(page('three'));

    stop();
    await settle();
    // The clear follows the call that is open.
    expect(host.records()).toHaveLength(2);
    await host.last().answer();
    expect(host.last()).toMatchObject({ method: 'publish', document: 'document-1', record: '' });
    await host.last().answer();
    await host.say();
    expect(host.records()).toEqual([sent(page('one')), sent(page('two')), '']);
    expect(source.listeners.size).toBe(0);
    expect(host.listening()).toBe(false);
  });

  it('says what the host last accepted, and not what is on its way', async () => {
    vi.setSystemTime(1000);
    const { source, host, told } = await started('page');
    expect(told.at(-1)).toEqual({ sharing: 'page', sent: { record: sent(page('one')), at: 1000 } });

    vi.setSystemTime(2000);
    await source.show(page('two'));
    expect(told.at(-1)?.sent?.record).toBe(sent(page('one')));
    await host.last().answer();
    expect(told.at(-1)).toEqual({ sharing: 'page', sent: { record: sent(page('two')), at: 2000 } });

    await source.show(undefined);
    await host.last().answer();
    expect(told.at(-1)).toEqual({ sharing: 'page', sent: undefined });
  });

  it('says nothing is shared while sharing is off, and nothing was sent after a send that is refused', async () => {
    const { source, host, told } = await started('page');
    await source.show(page('two'));
    await host.last().refuse();
    expect(told.at(-1)).toEqual({ sharing: 'page', sent: undefined });

    await host.say();
    // The question asked after the refusal was older than the word, so it is asked again.
    await host.last().answer('page');
    await host.last().answer('off');
    expect(told.at(-1)).toBeUndefined();
  });

  it('has nothing to clear when it is stopped while nothing is shared', async () => {
    const { host, stop } = await started('off');

    stop();
    await settle();
    expect(host.records()).toEqual([]);
  });
});
