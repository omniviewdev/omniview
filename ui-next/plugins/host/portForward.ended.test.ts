import type { PortForwardSessionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPageLife, type PageLife } from './pageLife';
import { CHECK_MS, MAX_FAILED_READS, READ_TIMEOUT_MS } from './portEnds';
import { portsOf, type PortForwardStart } from './portForward';
import { createForwardLedger } from './portLedger';
import { ledgerWorld } from './portTesting';

// How a page hears that its forward ended (`PortForwardSessionV1.ended`): by the host's word, by the window's, or from the host's list where nobody has a word for it.

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

function setup() {
  const world = ledgerWorld();
  let made = 0;
  const start = vi.fn<PortForwardStart>(async () => {
    made += 1;
    const id = `forward-${String(made)}`;
    world.listed.add(id);
    return { id, local_port: 40_000 + made };
  });
  const forwarding = { start, stop: vi.fn(async () => undefined), ...world.deps, revealPortsTool: () => undefined, userActivation: () => true };
  const ledger = createForwardLedger(world.deps, { connection: 64, window: 128 });
  const forward = async (connection = 'north', life?: PageLife) => portsOf(forwarding, ledger, 'acme', connection, life).forward({ resourceId: 'alpha', remotePort: 80 });
  return { ...world, start, forward };
}

const flush = async () => vi.advanceTimersByTimeAsync(0);

/** The reasons a session's `ended` was heard with. */
function hear({ ended }: PortForwardSessionV1) {
  const heard: string[] = [];
  void ended?.then(({ reason }) => heard.push(reason), () => heard.push('rejected'));
  return heard;
}

describe('ended', () => {
  it('says that the host closed it, once, though the host says it twice', async () => {
    const world = setup();
    const heard = hear(await world.forward());
    await flush();
    expect(heard).toEqual([]);
    world.closed('forward-1');
    world.closed('forward-1');
    world.stopped('acme');
    await flush();
    expect(heard).toEqual(['stopped']);
  });

  it('says it of a stop of its own', async () => {
    const world = setup();
    const session = await world.forward();
    const heard = hear(session);
    await session.stop();
    await flush();
    expect(heard).toEqual(['stopped']);
  });

  it('says it at once to one who asks after the end, each time', async () => {
    const world = setup();
    const session = await world.forward();
    world.closed('forward-1');
    const first = hear(session);
    const second = hear(session);
    await flush();
    expect([first, second]).toEqual([['stopped'], ['stopped']]);
    expect(world.list).not.toHaveBeenCalled();
  });

  it('says it of a forward that was closed before its start had answered', async () => {
    const world = setup();
    let answer: (value: { id: string; local_port: number }) => void = () => undefined;
    world.start.mockImplementationOnce(async () => new Promise((settle) => {
      answer = settle;
    }));
    const starting = world.forward();
    world.closed('early');
    answer({ id: 'early', local_port: 1234 });
    const heard = hear(await starting);
    await flush();
    expect(heard).toEqual(['stopped']);
  });

  it('says that the plugin went, also when it went before the start had answered', async () => {
    const world = setup();
    const heard = hear(await world.forward());
    let answer: (value: { id: string; local_port: number }) => void = () => undefined;
    world.start.mockImplementationOnce(async () => new Promise((settle) => {
      answer = settle;
    }));
    const starting = world.forward();
    world.stopped('acme');
    answer({ id: 'late', local_port: 1234 });
    const late = hear(await starting);
    await flush();
    expect([heard, late]).toEqual([['plugin'], ['plugin']]);
  });

  it('finds a tunnel that broke, which no event tells, also one that broke before anybody waited', async () => {
    const world = setup();
    const waited = hear(await world.forward());
    const unread = await world.forward();
    await flush();
    world.states.set('forward-1', 'FAILED').set('forward-2', 'FAILED');
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(waited).toEqual(['failed']);
    const late = hear(unread);
    await flush();
    expect(late).toEqual(['failed']);
  });

  it('says that the connection went, without waiting for the next look', async () => {
    const world = setup();
    const north = hear(await world.forward('north'));
    const south = hear(await world.forward('south'));
    await flush();
    world.states.set('forward-1', 'STOPPED');
    world.disconnect('north');
    await flush();
    expect([north, south]).toEqual([['connection'], []]);
  });

  it('does not take one missing answer, or a list that cannot be read, for an end', async () => {
    const world = setup();
    const heard = hear(await world.forward());
    await flush();
    world.list.mockRejectedValueOnce(new Error('no answer'));
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    world.states.set('forward-1', null);
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(heard).toEqual([]);
    world.states.delete('forward-1');
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    world.states.set('forward-1', null);
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(heard).toEqual([]);
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(heard).toEqual(['unknown']);
  });

  it('goes on after a read that is never answered, and hears of the end from the next', async () => {
    const world = setup();
    world.list.mockImplementationOnce(async () => new Promise(() => undefined));
    const heard = hear(await world.forward());
    await vi.advanceTimersByTimeAsync(READ_TIMEOUT_MS);
    world.states.set('forward-1', 'FAILED');
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(heard).toEqual(['failed']);
  });

  it('gives up on a list that cannot be read only after several failures in a row', async () => {
    const world = setup();
    const heard = hear(await world.forward());
    await flush();
    world.list.mockRejectedValueOnce(new Error('no answer'));
    await vi.advanceTimersByTimeAsync(CHECK_MS * 2);
    expect(heard).toEqual([]);
    world.list.mockImplementation(async () => new Promise(() => undefined));
    await vi.advanceTimersByTimeAsync((READ_TIMEOUT_MS + CHECK_MS) * MAX_FAILED_READS);
    expect(heard).toEqual(['unknown']);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('looks for nothing while nobody waits, and not while the window is hidden', async () => {
    const world = setup();
    const session = await world.forward();
    await vi.advanceTimersByTimeAsync(CHECK_MS * 3);
    expect([world.list.mock.calls.length, world.window.connections, vi.getTimerCount()]).toEqual([0, 0, 0]);
    hear(session);
    await flush();
    world.window.visible = false;
    world.list.mockClear();
    await vi.advanceTimersByTimeAsync(CHECK_MS * 3);
    expect(world.list).not.toHaveBeenCalled();
  });

  it('does not call a page that went away, looks for nothing for it, and tells the page that is still there', async () => {
    const world = setup();
    const page = createPageLife();
    const gone = hear(await world.forward('north', page));
    const here = hear(await world.forward('south'));
    await flush();
    page.end();
    world.list.mockClear();
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(world.list.mock.calls.map(([, connection]) => connection)).toEqual(['south']);
    const late = hear(await world.forward('north', page));
    for (const id of world.listed) {
      world.closed(id);
    }

    await flush();
    expect([gone, late, here]).toEqual([[], [], ['stopped']]);
    expect([world.listening(), vi.getTimerCount()]).toEqual([{ closed: 0, plugins: 0 }, 0]);
  });

  it('asks once for 50 forwards and leaves nothing behind', async () => {
    const world = setup();
    const heard = [];
    for (let index = 0; index < 50; index += 1) {
      heard.push(hear(await world.forward()));
    }

    await flush();
    world.list.mockClear();
    await vi.advanceTimersByTimeAsync(CHECK_MS);
    expect(world.list).toHaveBeenCalledTimes(1);
    expect(world.window.connections).toBe(1);
    for (let index = 1; index <= 25; index += 1) {
      world.closed(`forward-${String(index)}`);
    }

    world.stopped('acme');
    await flush();
    expect(heard).toEqual([...Array.from({ length: 25 }, () => ['stopped']), ...Array.from({ length: 25 }, () => ['plugin'])]);
    expect([world.window.connections, world.listening(), vi.getTimerCount()]).toEqual([0, { closed: 0, plugins: 0 }, 0]);
  });
});
