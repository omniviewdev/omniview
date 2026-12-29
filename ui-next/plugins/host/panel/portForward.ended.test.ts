import type { PortForwardSessionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { describe, expect, it, vi } from 'vitest';
import { createPageLife, type PageLife } from '../pages/pageLife';
import { portsOf, type PortForwardStart } from './portForward';
import { createForwardLedger } from './portLedger';
import { ledgerWorld } from './portTesting';

// How a page hears that its forward ended (`PortForwardSessionV1.ended`): by the host's word or by the window's.

function setup() {
  const world = ledgerWorld();
  let made = 0;
  const start = vi.fn<PortForwardStart>(async () => {
    made += 1;
    const id = `forward-${String(made)}`;
    return { id, local_port: 40_000 + made };
  });
  const forwarding = { start, stop: vi.fn(async () => undefined), ...world.deps, revealPortsTool: () => undefined, userActivation: () => true };
  const ledger = createForwardLedger(world.deps, { connection: 64, window: 128 });
  const forward = async (connection = 'north', life?: PageLife) => portsOf(forwarding, ledger, 'acme', connection, life).forward({ resourceId: 'alpha', remotePort: 80 });
  return { ...world, start, forward };
}

const flush = async () => new Promise((settle) => {
  setTimeout(settle);
});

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

  it('says that the plugin stopped where the host tells of the end first', async () => {
    const world = setup();
    const heard = hear(await world.forward());
    world.ended('forward-1', 'FAILED', 'PLUGIN_STOPPED');
    world.stopped('acme');
    await flush();
    expect(heard).toEqual(['plugin']);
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

  it('says that a tunnel broke, also where nobody waited yet, and one that had ended before its start had answered', async () => {
    const world = setup();
    const waited = hear(await world.forward());
    const unread = await world.forward();
    let answer: (value: { id: string; local_port: number }) => void = () => undefined;
    world.start.mockImplementationOnce(async () => new Promise((settle) => {
      answer = settle;
    }));
    const starting = world.forward();
    for (const id of ['forward-1', 'forward-2', 'early']) {
      world.ended(id, 'FAILED');
    }

    answer({ id: 'early', local_port: 1234 });
    const late = [hear(unread), hear(await starting)];
    await flush();
    world.closed('forward-1');
    await flush();
    expect([waited, ...late]).toEqual([['failed'], ['failed'], ['failed']]);
  });

  it('says that the connection went, and that nothing says why', async () => {
    const world = setup();
    const north = hear(await world.forward('north'));
    const south = hear(await world.forward('south'));
    world.away.add('north');
    world.ended('forward-1', 'STOPPED');
    world.ended('forward-2', 'STOPPED');
    await flush();
    expect([north, south]).toEqual([['connection'], ['unknown']]);
  });

  it('reads the host\'s list when the window\'s events came back after a gap, and at no other time', async () => {
    const world = setup();
    const broken = hear(await world.forward());
    const runs = hear(await world.forward());
    const unlisted = hear(await world.forward());
    await flush();
    expect(world.list).not.toHaveBeenCalled();
    world.list.mockResolvedValueOnce([{ id: 'forward-1', state: 'FAILED' }, null, { id: 'forward-2', state: 'ACTIVE' }]);
    world.reconnected();
    await flush();
    expect([broken, runs, unlisted]).toEqual([['failed'], [], []]);
  });

  it('does not call a page that went away, and tells the page that is still there', async () => {
    const world = setup();
    const page = createPageLife();
    const gone = hear(await world.forward('north', page));
    const here = hear(await world.forward('south'));
    page.end();
    const late = hear(await world.forward('north', page));
    for (const id of ['forward-1', 'forward-2', 'forward-3']) {
      world.closed(id);
    }

    await flush();
    expect([gone, late, here]).toEqual([[], [], ['stopped']]);
    expect(world.listening()).toEqual({ closed: 0, plugins: 0 });
  });

  it('tells 50 forwards apart and leaves nothing behind', async () => {
    const world = setup();
    const heard = [];
    for (let index = 0; index < 50; index += 1) {
      heard.push(hear(await world.forward()));
    }

    for (let index = 1; index <= 25; index += 1) {
      world.closed(`forward-${String(index)}`);
    }

    world.stopped('acme');
    await flush();
    expect(heard).toEqual([...Array.from({ length: 25 }, () => ['stopped']), ...Array.from({ length: 25 }, () => ['plugin'])]);
    expect(world.listening()).toEqual({ closed: 0, plugins: 0 });
  });
});
