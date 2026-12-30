import { describe, expect, it } from 'vitest';
import { restorePanel } from './persist';
import { checkInvariants } from './state';
import { boot, session, tool, type Harness } from './testing';

// Two tools on screen at once: a log beside a shell. Each keeps its own strip and its own session on screen.

const HOST_TOOLS = [
  tool('terminal', 'Terminal', 10),
  tool('logs', 'Logs', 20),
  tool('problems', 'Problems', 30),
];

function paired(): Harness {
  const h = boot({ hostTools: HOST_TOOLS });
  h.store.openSession(session('terminal', 'host', 'shell 1', { state: 'running' })); // s1
  h.store.openSession(session('terminal', 'host', 'shell 2', { state: 'running' })); // s2
  h.store.openSession(session('logs', 'host', 'log 1', { state: 'running' })); // s3
  h.store.openSession(session('logs', 'host', 'log 2', { state: 'running' })); // s4
  h.store.showBeside('logs', 'terminal');
  return h;
}

const drawn = (h: Harness) => {
  const state = h.snapshot();
  const { selectors } = h.store;
  const on = selectors.activeTool(state);
  const layout = on === null ? null : selectors.paneLayout(state, on);
  expect(checkInvariants(state)).toEqual([]);
  return {
    word: on,
    panes: layout?.panes.map((one) => one.session),
    keyboard: selectors.shown(state)?.session,
    shown: state.order.filter((id) => selectors.isShown(state, id)),
  };
};

describe('two tools side by side', () => {
  it('are the session each has on screen, both mounted, with the word and the keyboard where they were', () => {
    const h = paired();
    expect(drawn(h)).toEqual({
      word: 'logs',
      panes: ['s4', 's2'],
      keyboard: 's4',
      shown: ['s2', 's4'],
    });
    expect(h.snapshot().mounted).toEqual(expect.arrayContaining(['s2', 's4']));
  });

  it('are refused while one of the two has no session', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'log'));
    expect(h.store.showBeside('logs', 'terminal').status).toBe('refused');
    expect(h.store.showBeside('logs', 'logs').status).toBe('refused');
    expect(h.snapshot().pair).toBeNull();
  });

  it('go on with the keyboard in the other, and the strip stays that of the chosen word', () => {
    const h = paired();
    h.store.focusPane('terminal', 'terminal');
    expect(drawn(h)).toMatchObject({ word: 'logs', panes: ['s4', 's2'], keyboard: 's2' });
  });

  it('fill only the pane of the kind of the chosen session', () => {
    const h = paired();
    h.store.focusPane('terminal', 'terminal');
    h.store.activateSession('s3');
    expect(drawn(h)).toMatchObject({ word: 'logs', panes: ['s3', 's2'], keyboard: 's3' });
    h.store.revealSession('s1');
    expect(drawn(h)).toMatchObject({ word: 'terminal', panes: ['s3', 's1'], keyboard: 's1' });
  });

  it('stand aside for a third tool and come back with either word', () => {
    const h = paired();
    h.store.activateTool('problems');
    expect(drawn(h)).toMatchObject({ word: 'problems', shown: [] });
    h.store.show({ tool: 'terminal' });
    expect(drawn(h)).toMatchObject({ word: 'terminal', panes: ['s4', 's2'], keyboard: 's2' });
  });

  it('end with the session that closes, and leave the other on screen', () => {
    const h = paired();
    h.store.closeSession('s4');
    expect(h.snapshot().pair).toBeNull();
    expect(drawn(h)).toMatchObject({ word: 'terminal', panes: ['s2'], shown: ['s2'] });
  });

  it('stay when a session that is not on screen closes', () => {
    const h = paired();
    h.store.closeSession('s3');
    expect(drawn(h)).toMatchObject({ panes: ['s4', 's2'] });
  });

  it('end where one is to stand alone', () => {
    const h = paired();
    h.store.showAlone('terminal');
    expect(h.snapshot().pair).toBeNull();
    expect(drawn(h)).toMatchObject({ word: 'terminal', panes: ['s2'] });
  });

  it('end where one of them is split: its own panes have the room', () => {
    const h = paired();
    h.store.splitPane('terminal', { plugin: 'host', title: 'shell 3' }, { extent: 1000 });
    expect(h.snapshot().pair).toBeNull();
    expect(drawn(h)).toMatchObject({ word: 'terminal', panes: ['s2', 's5'] });
  });

  it('are refused while one of them has panes of its own', () => {
    const h = paired();
    h.store.splitPane('terminal', { plugin: 'host', title: 'shell 3' }, { extent: 1000 });
    const before = h.snapshot();
    expect(h.store.showBeside('logs', 'terminal')).toMatchObject({ status: 'refused' });
    expect(h.snapshot()).toBe(before);
  });

  it('share the room as the sash says, neither under what its row needs', () => {
    const h = paired();
    h.store.moveSash('logs', 0, 0.6, 1400);
    expect(h.snapshot().pair?.share).toBeCloseTo(0.6);
    h.store.moveSash('logs', 0, 0.01, 1400);
    expect(h.snapshot().pair?.share).toBeCloseTo(360 / 1400);
    h.store.fitPanes('terminal', 720);
    expect(h.snapshot().pair?.share).toBeCloseTo(0.5);
    h.store.equalisePanes('terminal', 1400);
    expect(h.snapshot().pair?.share).toBe(0.5);
  });

  it('come back with the window', () => {
    const h = paired();
    h.store.moveSash('logs', 0, 0.6, 1400);
    const back = restorePanel(JSON.parse(JSON.stringify(h.store.serialise())), { now: 1 });
    expect(back).toMatchObject({
      ok: true,
      repaired: false,
      state: { pair: { tools: ['logs', 'terminal'], share: 0.6 } },
    });
  });

  it.each([
    'logs',
    { tools: ['logs'], share: 0.5 },
    { tools: ['logs', 'logs'], share: 0.5 },
    { tools: ['logs', 'terminal'], share: 2 },
  ])('are left out where what was saved is not two tools and a share: %j', (pair) => {
    const back = restorePanel({ ...paired().store.serialise(), pair }, { now: 1 });
    expect(back).toMatchObject({ ok: true, repaired: true, state: { pair: null } });
    expect(back.ok && Object.keys(back.state.sessions)).toHaveLength(4);
  });

  it('is nothing a panel without them saves', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    expect(Object.keys(h.store.serialise())).not.toContain('pair');
  });
});

describe('two tools side by side, whatever else is done to the panel', () => {
  it('keep every rule of the model, and are on screen whole or not at all', () => {
    let seed = 7;
    const next = (below: number): number => {
      seed = (Math.imul(seed, 1_103_515_245) + 12_345) & 0x7f_ff_ff_ff;
      return (seed >>> 8) % below;
    };

    let drawnPairs = 0;
    for (let round = 0; round < 60; round += 1) {
      const h = boot({ hostTools: HOST_TOOLS });
      const { store } = h;
      for (let operation = 0; operation < 80; operation += 1) {
        const state = h.snapshot();
        const name = ['terminal', 'logs', 'problems'][next(3)];
        const id = state.order[next(Math.max(1, state.order.length))] ?? 'none';
        [
          () =>
            store.openSession(session(name, 'host', `t${String(next(3))}`), {
              reveal: next(2) === 0,
            }),
          () => store.showBeside('logs', 'terminal'),
          () => store.showBeside('logs', 'terminal'),
          () => store.showAlone(name),
          () => store.activateSession(id),
          () => store.revealSession(id),
          () => store.activateTool(name),
          () => store.closeSession(id),
          () => store.focusPane(name, ['logs', 'terminal', 'p1', 'p2'][next(4)]),
          () => store.splitPane(name, { plugin: 'host', title: 'split' }, { extent: 1000 }),
          () => store.leavePane(id),
          () => store.moveSash(name, next(2), next(10) / 10, 1400),
          () => store.fitPanes(name, 300 + next(900)),
          () => store.toggle(),
          () => store.reorderSession(id, next(4)),
        ][next(15)]();
        const after = h.snapshot();
        expect(checkInvariants(after)).toEqual([]);
        const shown = after.order.filter((one) => store.selectors.isShown(after, one));
        const on = store.selectors.shown(after);
        expect(shown.every((one) => after.mounted.includes(one))).toBe(true);
        expect(on?.session == null || shown.includes(on.session)).toBe(true);
        const tool = store.selectors.activeTool(after);
        if (after.open && after.pair !== null && tool !== null && tool !== 'problems') {
          const tools = new Set(shown.map((one) => after.sessions[one].tool));
          const split = Object.keys(after.panes).some((one) => one !== 'problems');
          const both = ['logs', 'terminal'].every(
            (one) => store.selectors.sessionIds(after, one).length > 0,
          );
          expect(tools.size).toBe(both && !split ? 2 : shown.length === 0 ? 0 : 1);
          drawnPairs += tools.size === 2 ? 1 : 0;
        }

        const back = restorePanel(JSON.parse(JSON.stringify(store.serialise())), { now: 1 });
        expect(back).toMatchObject({ ok: true, repaired: false });
      }
    }

    expect(drawnPairs).toBeGreaterThan(200);
  });
});
