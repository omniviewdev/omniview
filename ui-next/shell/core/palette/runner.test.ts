import { describe, expect, it } from 'vitest';
import type { Owner } from './results';
import { createRunner, type AsyncSource, type Runner } from './runner';
import { after, answer, manualClock, resource, type ManualClock } from './testing';
import type { Candidate, Provider, ProviderAnswer, SearchScope } from './types';

// Provider work debounces, stays bounded, and delivers one complete batch to the store. The test clock drives every delay.

const scope: SearchScope = { plugin: null, chips: [], scope: null, kind: 'all' };

type Call = { readonly query: string; readonly signal: AbortSignal; readonly at: number };

function setup(clock: ManualClock) {
  const changes: number[] = [];
  const errors: Array<{ readonly where: string }> = [];
  const runner: Runner = createRunner({
    scheduler: clock.scheduler,
    onAnswer: () => undefined,
    onSettled: () => changes.push(clock.now()),
    onError: (_error, where) => errors.push({ where }),
  });
  return { runner, changes, errors };
}

function source(id: string, search: Provider['search'], local?: true): AsyncSource {
  const owner: Owner = {
    provider: id,
    plugin: id.split(':')[0] ?? id,
    pluginName: 'Stack',
    section: `${id}:section`,
  };
  const provider: Provider = {
    id,
    plugin: owner.plugin,
    section: { id: 'section', title: 'Resources' },
    search,
    local,
  };
  return { id, provider, owner, pluginName: 'Stack', title: id, limit: 20 };
}

/** A provider that takes `ms` of the clock and answers with `rows(query)`, recording each call. */
function slow(
  clock: ManualClock,
  ms: number,
  rows: (query: string) => readonly Candidate[],
  calls: Call[] = [],
  honour = true,
): Provider['search'] {
  return async (query, _scope, signal) => {
    calls.push({ query, signal, at: clock.now() });
    return after(clock, ms, rows(query), honour ? signal : undefined);
  };
}

const named = (query: string): readonly Candidate[] => [resource(`${query}-1`, `${query}-api`)];

describe('the runner', () => {
  it('asks a provider 150 ms after the last keystroke, and holds a pending answer for it until then', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const calls: Call[] = [];
    runner.begin({ query: 'cart', scope }, [source('stack:a', slow(clock, 300, named, calls))], {
      immediate: false,
    });
    expect(runner.answers().map((a) => a.state)).toEqual(['pending']);
    expect(runner.pending()).toBe(1);
    await clock.advance(149);
    expect(calls).toHaveLength(0);
    await clock.advance(1);
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({ query: 'cart', at: 150 });
    expect(runner.inFlight()).toBe(1);
    await clock.advance(299);
    expect(runner.answers()[0]?.state).toBe('pending');
    await clock.advance(1);
    const [done] = runner.answers();
    expect(done).toMatchObject({ state: 'ready', query: 'cart', ms: 300, attempts: 0 });
    expect(done?.rows.map((row) => row.title)).toEqual(['cart-api']);
    expect(runner.pending()).toBe(0);
    expect(runner.inFlight()).toBe(0);
  });

  it('asks at once when told to (a chip entered, a kind chosen): no debounce', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const calls: Call[] = [];
    runner.begin({ query: '', scope }, [source('stack:a', slow(clock, 10, named, calls))], {
      immediate: true,
    });
    await clock.advance(0);
    expect(calls).toHaveLength(1);
  });

  it('reports one settled frame after both lanes answer, not after the local lane or individual remotes', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const local = source('host:index', slow(clock, 10, named), true);
    const sources = [
      source('stack:early', slow(clock, 10, named)),
      local,
      source('stack:late', slow(clock, 40, named)),
    ];
    runner.begin({ query: 'car', scope }, sources, { immediate: false });
    await clock.advance(34);
    expect(runner.answers().map((item) => item.state)).toEqual(['pending', 'ready', 'pending']);
    expect(runner.refresh(local.id)).toBe(false);
    expect(changes).toEqual([]);
    await clock.advance(126);
    expect(changes).toEqual([]);
    await clock.advance(30);
    expect(changes).toEqual([190]);
    expect(runner.answers().map((item) => item.rows[0]?.title)).toEqual([
      'car-api',
      'car-api',
      'car-api',
    ]);
  });

  it('asks once for fifty keystrokes: each one moves the debounce, and no superseded request is ever made', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const calls: Call[] = [];
    const a = source('stack:a', slow(clock, 300, named, calls));
    for (let key = 1; key <= 50; key += 1) {
      runner.begin({ query: 'q'.repeat(key), scope }, [a], { immediate: false });
      await clock.advance(20);
    }

    expect(calls).toHaveLength(0);
    await clock.advance(150);
    expect(calls).toHaveLength(1);
    expect(calls[0]?.query).toBe('q'.repeat(50));
    await clock.advance(300);
    expect(runner.answers()[0]?.rows.map((row) => row.title)).toEqual([`${'q'.repeat(50)}-api`]);
  });

  it('aborts a request the query supersedes and never delivers its answer, even from a provider that ignores the signal', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const honoured: Call[] = [];
    const ignored: Call[] = [];
    const sources = [
      source('stack:honours', slow(clock, 300, named, honoured)),
      source('stack:ignores', slow(clock, 300, named, ignored, false)),
    ];
    runner.begin({ query: 'ca', scope }, sources, { immediate: false });
    await clock.advance(150);
    expect(honoured).toHaveLength(1);
    runner.begin({ query: 'car', scope }, sources, { immediate: false });
    expect(honoured[0]?.signal.aborted).toBe(true);
    expect(ignored[0]?.signal.aborted).toBe(true);
    // Both old requests are still running as far as the ignoring provider is concerned, and will answer in 150 ms: the answer is for 'ca'.
    await clock.advance(150);
    expect(runner.answers().map((a) => a.rows.length)).toEqual([0, 0]);
    expect(runner.answers().map((a) => a.state)).toEqual(['pending', 'pending']);
    expect(changes).toEqual([]);
    await clock.advance(300);
    expect(runner.answers().map((a) => a.query)).toEqual(['car', 'car']);
    expect(runner.answers().map((a) => a.rows[0]?.title)).toEqual(['car-api', 'car-api']);
    expect(honoured.map((c) => c.query)).toEqual(['ca', 'car']);
    await clock.advance(6000);
    expect(changes).toEqual([600]);
  });

  it('does not include answers from the previous query in the replacement batch', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const a = source('stack:a', slow(clock, 100, named));
    runner.begin({ query: 'car', scope }, [a], { immediate: false });
    await clock.advance(250);
    expect(runner.answers()[0]).toMatchObject({ state: 'ready', query: 'car' });
    runner.begin({ query: 'cart', scope }, [a], { immediate: false });
    expect(runner.answers()[0]).toMatchObject({ state: 'pending', query: 'cart', rows: [] });
    await clock.advance(250);
    expect(runner.answers()[0]).toMatchObject({ state: 'ready', query: 'cart' });
    expect(runner.answers()[0]?.rows.map((row) => row.title)).toEqual(['cart-api']);
  });

  it('drops sources that the new request no longer asks', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const a = source('stack:a', slow(clock, 10, named));
    const b = source('cloud:b', slow(clock, 10, named));
    runner.begin({ query: 'car', scope }, [a, b], { immediate: false });
    await clock.advance(200);
    runner.begin({ query: 'car', scope }, [a], { immediate: false });
    expect(runner.answers().map((x) => x.id)).toEqual(['stack:a']);
  });

  it('starts ready sources in queue order as slots free up', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const started: number[] = [];
    const sources = Array.from({ length: 6 }, (_, index) =>
      source(`p${String(index)}:x`, async (query, _scope, signal) => {
        started.push(index);
        return after(clock, 100, named(query), signal);
      }),
    );
    runner.begin({ query: 'car', scope }, sources, { immediate: false });
    await clock.advance(150);
    expect(started).toEqual([0, 1, 2, 3]);
    expect(runner.inFlight()).toBe(4);
    await clock.advance(100);
    expect(started).toEqual([0, 1, 2, 3, 4, 5]);
    expect(runner.inFlight()).toBeLessThanOrEqual(4);
    await clock.advance(100);
    expect(runner.answers().every((a) => a.state === 'ready')).toBe(true);
  });

  it('settles one deadline for running and queued sources without losing answers already in', async () => {
    const clock = manualClock();
    const { runner, changes, errors } = setup(clock);
    const ignored: Call[] = [];
    const running: AbortSignal[] = [];
    const queued: Call[] = [];
    const stuck = Array.from({ length: 3 }, (_, index) =>
      source(`stuck${String(index)}:x`, async (_query, _scope, signal) => {
        running.push(signal);
        return new Promise<never>(() => undefined);
      }),
    );
    const sources = [
      source('host:index', slow(clock, 10, named), true),
      source('stack:ignores', slow(clock, 5500, named, ignored, false)),
      ...stuck,
      source('stack:queued', slow(clock, 100, named, queued)),
    ];
    runner.begin({ query: 'car', scope }, sources, { immediate: false });
    await clock.advance(5149);
    expect(runner.inFlight()).toBe(4);
    expect(runner.pending()).toBe(5);
    expect(changes).toEqual([]);
    await clock.advance(1);
    expect(changes).toEqual([5150]);
    expect(runner.pending()).toBe(0);
    expect(runner.answers()[0]?.rows[0]?.title).toBe('car-api');
    expect(
      runner
        .answers()
        .slice(1)
        .map(({ state }) => state),
    ).toEqual(Array.from({ length: 5 }, () => 'timeout'));
    expect(runner.answers()[1]).toMatchObject({ word: 'Timed out', ms: 5000, rows: [] });
    expect(runner.answers()[1]?.message).toContain('5 seconds');
    expect(runner.answers()[5]).toMatchObject({ word: 'Timed out', ms: 0, rows: [] });
    expect(running.every((signal) => signal.aborted)).toBe(true);
    expect(ignored[0]?.signal.aborted).toBe(true);
    expect(queued).toEqual([]);
    expect(errors).toEqual([]);

    expect(runner.retry('stack:queued')).toBe(true);
    await clock.advance(100);
    expect(queued[0]).toMatchObject({ query: 'car', at: 5150 });
    expect(runner.answers()[5]).toMatchObject({ state: 'ready', attempts: 1 });
    await clock.advance(400);
    expect(changes).toEqual([5150, 5250]);
    expect(runner.answers()[1]).toMatchObject({ state: 'timeout', rows: [] });
  });

  it('rejects results that miss the source or batch deadline even when the timer callbacks lag', async () => {
    const clock = manualClock();
    let elapsedWithoutTimers = 0;
    const now = () => clock.now() + elapsedWithoutTimers;
    const { runner, changes } = setup({ ...clock, now, scheduler: { ...clock.scheduler, now } });
    const local = Promise.withResolvers<readonly Candidate[]>();
    const queued = Promise.withResolvers<readonly Candidate[]>();
    const calls: Call[] = [];
    const siblings = Array.from({ length: 3 }, (_, index) =>
      source(
        `stack:${String(index)}`,
        slow(clock, 4750, () => named(`sibling-${String(index)}`)),
      ),
    );
    const sources = [
      source('host:index', async () => local.promise, true),
      ...siblings,
      source('stack:queued', async (query, _scope, signal) => {
        calls.push({ query, signal, at: now() });
        return queued.promise;
      }),
    ];
    runner.begin({ query: 'car', scope }, sources, { immediate: false });
    await clock.advance(4900);
    expect(calls[0]?.at).toBe(4900);

    // The tasks that dispatch timeout callbacks have not run yet, but time has moved on.
    elapsedWithoutTimers = 125;
    local.resolve(named('late-local'));
    await clock.flush();
    expect(runner.answers()[0]).toMatchObject({ state: 'timeout', rows: [] });
    expect(changes).toEqual([]);

    elapsedWithoutTimers = 251;
    queued.resolve(named('late-queued'));
    await clock.flush();
    expect(changes).toEqual([5151]);
    expect(runner.answers()[4]).toMatchObject({ state: 'timeout', rows: [] });
    expect(
      runner
        .answers()
        .slice(1, 4)
        .map((sibling) => sibling.rows[0]?.title),
    ).toEqual(['sibling-0-api', 'sibling-1-api', 'sibling-2-api']);
    await clock.advance(300);
    expect(changes).toEqual([5151]);
  });

  it('contains a provider that throws, rejects, or answers nonsense: its answer is an error, the others are not touched', async () => {
    const clock = manualClock();
    const { runner, changes, errors } = setup(clock);
    const sources = [
      source('stack:throws', () => {
        throw new Error('boom');
      }),
      source('stack:rejects', async () =>
        Promise.reject(
          Object.assign(new Error('Service is starting. Try again.'), { word: 'Starting' }),
        ),
      ),
      source('stack:nonsense', async () => Promise.resolve('hello' as never)),
      source('stack:fine', slow(clock, 10, named)),
    ];
    runner.begin({ query: 'car', scope }, sources, { immediate: false });
    await clock.advance(200);
    const [throws, rejects, nonsense, fine] = runner.answers();
    expect(throws).toMatchObject({ state: 'error', word: 'Unavailable', message: 'boom' });
    expect(rejects).toMatchObject({
      state: 'error',
      word: 'Starting',
      message: 'Service is starting. Try again.',
    });
    expect(nonsense?.state).toBe('error');
    expect(fine).toMatchObject({ state: 'ready' });
    expect(fine?.rows).toHaveLength(1);
    expect(errors.map((e) => e.where)).toEqual([
      'search() of stack:throws',
      'search() of stack:rejects',
      'search() of stack:nonsense',
    ]);
    expect(runner.pending()).toBe(0);
    expect(changes).toEqual([160]);
  });

  it('retries one source at once, and counts the attempt (S72)', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    let calls = 0;
    const flaky = source('stack:flaky', async () => {
      calls += 1;
      return calls === 1 ? Promise.reject(new Error('down')) : Promise.resolve(named('car'));
    });
    runner.begin({ query: 'car', scope }, [flaky], { immediate: false });
    await clock.advance(200);
    expect(runner.answers()[0]?.state).toBe('error');
    expect(runner.retry('stack:flaky')).toBe(true);
    expect(runner.answers()[0]).toMatchObject({ state: 'pending', attempts: 1 });
    await clock.advance(0);
    expect(runner.answers()[0]).toMatchObject({ state: 'ready', attempts: 1 });
    expect(runner.retry('stack:unknown')).toBe(false);
  });

  it('retries every failed source under the same concurrency cap and settles once', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const retried: number[] = [];
    const sources = Array.from({ length: 5 }, (_, index) =>
      source(`stack:${String(index)}`, async (query, _scope, signal) => {
        if (clock.now() === 0) {
          throw new Error('down');
        }

        retried.push(index);
        return after(clock, 10, named(query), signal);
      }),
    );
    const fine: Call[] = [];
    runner.begin(
      { query: 'car', scope },
      [...sources, source('stack:fine', slow(clock, 10, named, fine))],
      { immediate: true },
    );
    await clock.advance(10);
    expect(changes).toEqual([10]);
    expect(runner.retryAll()).toBe(5);
    expect(runner.inFlight()).toBe(4);
    expect(retried).toEqual([0, 1, 2, 3]);
    await clock.advance(10);
    expect(retried).toEqual([0, 1, 2, 3, 4]);
    expect(changes).toEqual([10]);
    await clock.advance(10);
    expect(changes).toEqual([10, 30]);
    expect(runner.answers().map(({ attempts }) => attempts)).toEqual([1, 1, 1, 1, 1, 0]);
    expect(fine).toHaveLength(1);
  });

  it('keeps at most the first twenty rows, says how many there were, and drops the invalid and the duplicates (S71)', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const list: unknown[] = Array.from({ length: 5000 }, (_, index) =>
      resource(`r${String(index)}`, `cart-${String(index)}`),
    );
    list.splice(1, 0, null, { id: 'bad', kind: 'planet', title: 'x' }, resource('r0', 'cart-0'));
    const big = source('stack:big', async () => Promise.resolve(answer(list as Candidate[])));
    runner.begin({ query: 'cart', scope }, [big], { immediate: false });
    await clock.advance(200);
    const [done] = runner.answers();
    expect(done?.rows).toHaveLength(17);
    expect(done).toMatchObject({ state: 'limited', limited: 5003, invalid: 2 });
  });

  it("says a provider's own words: partial results, a message, no live updates", async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const extra: ProviderAnswer = {
      rows: named('car'),
      partial: true,
      live: false,
      message: 'One connection did not answer.',
    };
    runner.begin(
      { query: 'car', scope },
      [source('stack:partial', async () => Promise.resolve(extra))],
      { immediate: false },
    );
    await clock.advance(200);
    expect(runner.answers()[0]).toMatchObject({
      state: 'partial',
      live: false,
      message: 'One connection did not answer.',
    });
  });

  it('waits for an ordinary slow source without intermediate notifications', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    runner.begin({ query: 'car', scope }, [source('stack:slow', slow(clock, 4700, named))], {
      immediate: false,
    });
    await clock.advance(4849);
    expect(changes).toEqual([]);
    await clock.advance(1);
    expect(changes).toEqual([4850]);
    expect(runner.answers()[0]).toMatchObject({ state: 'ready', ms: 4700 });
  });

  it('times the early local run out on its own clock without settling the remote lane', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const local = source('host:index', async () => new Promise<never>(() => undefined), true);
    runner.begin(
      { query: 'car', scope },
      [local, source('stack:later', slow(clock, 4900, named))],
      { immediate: false },
    );
    await clock.advance(5024);
    expect(runner.answers().map(({ state }) => state)).toEqual(['timeout', 'pending']);
    expect(changes).toEqual([]);
    await clock.advance(26);
    expect(changes).toEqual([5050]);
    expect(runner.answers()[1]?.rows[0]?.title).toBe('car-api');
  });

  it('keeps a local refresh pending until it settles, and fences an invalidated refresh that ignores abort', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const calls: Call[] = [];
    const local = source(
      'host:index',
      async (query, _scope, signal) => {
        calls.push({ query, signal, at: clock.now() });
        const attempt = calls.length;
        return after(clock, attempt === 2 ? 500 : 10, named(`${query}-${String(attempt)}`));
      },
      true,
    );
    runner.begin({ query: 'car', scope }, [local], { immediate: true });
    await clock.advance(10);
    expect(changes).toEqual([10]);
    expect(runner.refresh(local.id)).toBe(true);
    expect(runner.pending()).toBe(1);
    expect(runner.refresh(local.id)).toBe(false);
    expect(runner.refresh(local.id, true)).toBe(true);
    expect(calls[1]?.signal.aborted).toBe(true);
    expect(changes).toEqual([10]);
    await clock.advance(10);
    expect(changes).toEqual([10, 20]);
    expect(runner.answers()[0]?.rows[0]?.title).toBe('car-3-api');
    await clock.advance(500);
    expect(changes).toEqual([10, 20]);
    expect(runner.answers()[0]?.rows[0]?.title).toBe('car-3-api');
  });

  it('settles an empty source set immediately and fences the displaced request', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const calls: Call[] = [];
    runner.begin(
      { query: 'car', scope },
      [source('stack:old', slow(clock, 300, named, calls, false))],
      { immediate: true },
    );
    await clock.advance(50);
    runner.begin({ query: '', scope }, [], { immediate: false });
    expect(changes).toEqual([50]);
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(runner.answers()).toEqual([]);
    await clock.advance(6000);
    expect(changes).toEqual([50]);
  });

  it('forgets a plugin that left: its requests are aborted, its answers dropped, and a late answer goes nowhere (PO1)', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const calls: Call[] = [];
    const leaving = source('gone:a', slow(clock, 600, named, calls, false));
    const staying = source('stack:b', slow(clock, 300, named));
    runner.begin({ query: 'car', scope }, [leaving, staying], { immediate: false });
    await clock.advance(500);
    expect(changes).toEqual([]);
    expect(runner.forget((s) => s.owner.plugin === 'gone')).toBe(true);
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(runner.answers().map((a) => a.id)).toEqual(['stack:b']);
    expect(changes).toEqual([500]);
    await clock.advance(300);
    expect(runner.answers().map((a) => [a.id, a.state])).toEqual([['stack:b', 'ready']]);
    expect(changes).toEqual([500]);
    expect(runner.forget((s) => s.owner.plugin === 'gone')).toBe(false);
  });

  it('stops everything: the requests aborted, the timers gone, the answers dropped', async () => {
    const clock = manualClock();
    const { runner, changes } = setup(clock);
    const calls: Call[] = [];
    runner.begin({ query: 'car', scope }, [source('stack:a', slow(clock, 300, named, calls))], {
      immediate: false,
    });
    await clock.advance(200);
    runner.stop();
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(runner.answers()).toEqual([]);
    expect(clock.pending()).toBe(0);
    await clock.advance(1000);
    expect(runner.answers()).toEqual([]);
    expect(changes).toEqual([]);
  });

  it('a request that ends and a request that is superseded each free their place at once', async () => {
    const clock = manualClock();
    const { runner } = setup(clock);
    const calls: Call[] = [];
    const sources = Array.from({ length: 5 }, (_, index) =>
      source(`p${String(index)}:x`, slow(clock, 1000, named, calls)),
    );
    runner.begin({ query: 'a', scope }, sources, { immediate: true });
    await clock.advance(1);
    expect(runner.inFlight()).toBe(4);
    runner.begin({ query: 'ab', scope }, sources, { immediate: true });
    expect(runner.inFlight()).toBe(0);
    await clock.advance(1);
    expect(runner.inFlight()).toBe(4);
  });
});
