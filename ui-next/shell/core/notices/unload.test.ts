import { describe, expect, it } from 'vitest';
import { makeNotices } from './testing';
import { TIMING } from './types';

// When a plugin leaves, its notices' callbacks become unavailable, its old producer is refused, and a new producer starts clean.

const route = { plugin: 'cloud', contribution: 'instances', params: { id: 'i-1' } };

describe("a plugin leaves: its notices' actions are marked unavailable (never a dead button)", () => {
  it("shows the action of its code disabled with the reason, and keeps what is data: a route and a command are the host's to answer", () => {
    const { store } = makeNotices();
    let ran = 0;
    store.forSource('cloud').notify({
      title: 'Disk is filling',
      severity: 'warning',
      actions: [
        {
          id: 'fix',
          label: 'Fix it',
          run: () => {
            ran += 1;
          },
        },
        { id: 'go', label: 'Open instance', route },
        { id: 'cmd', label: 'Sign in', command: { id: 'host.signIn' } },
      ],
    });
    store.removePlugin('cloud');
    const actions = store.getSnapshot().recent[0]?.actions ?? [];
    expect(Object.fromEntries(actions.map((action) => [action.id, action.disabled]))).toEqual({
      fix: "Cloud isn't running.",
      go: '',
      cmd: '',
    });
    expect(store.run('n1', 'fix')).toEqual({
      status: 'refused',
      reason: 'disabled',
      message: "Cloud isn't running.",
    });
    expect(ran).toBe(0);
  });

  it('says why in words under the text, for a surface that has room (X9)', () => {
    const { store } = makeNotices();
    store
      .forSource('cloud')
      .notify({
        title: 'Connection failed',
        severity: 'error',
        initiator: 'user',
        actions: [{ kind: 'retry', run: () => undefined }],
      });
    store.removePlugin('cloud');
    expect(store.getSnapshot().recent[0]).toMatchObject({
      reason: "Retry is unavailable. Cloud isn't running.",
    });
  });

  it('leaves no action that is both enabled and without a way to act: every action either acts or says why not', () => {
    const { store } = makeNotices();
    const cloud = store.forSource('cloud');
    cloud.notify({ title: 'A', actions: [{ id: 'a', label: 'A', run: () => undefined }] });
    cloud.notify({
      title: 'B',
      severity: 'error',
      actions: [
        { kind: 'retry', run: () => undefined },
        { id: 'b', label: 'B', run: () => undefined },
      ],
    });
    store.removePlugin('cloud');
    for (const record of [...store.getSnapshot().recent, ...store.getSnapshot().active]) {
      for (const action of record.actions) {
        const acts = action.route !== undefined || action.command !== undefined;
        expect({ id: action.id, ok: acts || action.disabled !== '' }).toEqual({
          id: action.id,
          ok: true,
        });
      }
    }
  });

  it('asks the host again for what it answers (a route to a plugin that is now off), when the plugin leaves', () => {
    const { store, off } = makeNotices();
    store
      .forSource('stack')
      .notify({
        title: 'See the instance',
        actions: [{ id: 'go', label: 'Open instance', route }],
      });
    off.add('cloud');
    store.removePlugin('cloud');
    expect(store.getSnapshot().recent[0]?.actions[0]).toMatchObject({
      id: 'go',
      disabled: 'cloud is turned off',
    });
  });

  it('takes the decision away from a toast that waited on it: a warning closes by itself now, and stays unread; an error stays (S77: a failure must not vanish)', async () => {
    const { store, clock } = makeNotices();
    const fix = { id: 'fix', label: 'Fix it', run: () => undefined };
    store
      .forSource('cloud')
      .notify({ title: 'Disk is filling', severity: 'warning', actions: [fix] });
    store.forSource('cloud').notify({ title: 'Disk is full', severity: 'error', actions: [fix] });
    expect(store.getSnapshot().toasts.items.map((item) => item.sticky)).toEqual([true, true]);
    store.removePlugin('cloud');
    expect(store.getSnapshot().toasts.items.map((item) => item.sticky)).toEqual([false, true]);
    await clock.advance(TIMING.toast + 1);
    expect(store.getSnapshot().toasts.items.map((item) => item.record?.name)).toEqual([
      'Disk is full',
    ]);
    expect(store.getSnapshot().recent.map((record) => record.unread)).toEqual([true, true]);
  });

  it('keeps what is in the history: the notices stay, readable, and may still be cleared', () => {
    const { store } = makeNotices();
    store.forSource('cloud').notify({ title: 'Disk is full' });
    store.removePlugin('cloud');
    expect(store.getSnapshot().recent).toHaveLength(1);
    expect(store.clear({ source: 'cloud' }).removed).toBe(1);
  });
});

describe('a plugin that left cannot post (epoch fencing)', () => {
  it('refuses notices and errors from a producer made before the plugin left', () => {
    const { store } = makeNotices();
    const stale = store.forSource('cloud');
    store.removePlugin('cloud');
    expect(stale.notify({ title: 'Zombie' })).toMatchObject({
      id: '',
      refused: expect.stringContaining('cloud') as string,
    });
    expect(
      stale.fromError({ type: 'omniview:internal', title: 'Error', status: 500, detail: 'x' }),
    ).toMatchObject({ id: '' });
    expect(store.getSnapshot().recent).toEqual([]);
  });

  it('starts clean when the plugin comes back: a new producer works, its old actions say they did not survive', () => {
    const { store } = makeNotices();
    store
      .forSource('cloud')
      .notify({ title: 'Old', actions: [{ id: 'fix', label: 'Fix it', run: () => undefined }] });
    store.removePlugin('cloud');
    const fresh = store.forSource('cloud');
    expect(fresh.notify({ title: 'New' })).toMatchObject({ refused: '' });
    const [created, old] = store.getSnapshot().recent;
    expect(created?.name).toBe('New');
    expect(old?.actions[0]).toMatchObject({ id: 'fix', disabled: 'Not available after restart' });
  });

  it('gives it a new budget: what it posted before it left does not count against it', () => {
    const { store } = makeNotices();
    const first = store.forSource('cloud');
    for (let index = 0; index < 20; index += 1) {
      first.notify({ title: `Notice ${String(index)}` });
    }

    store.removePlugin('cloud');
    expect(store.forSource('cloud').notify({ title: 'After' }).record?.count).toBe(1);
    expect(store.getSnapshot().recent[0]).toMatchObject({ name: 'After' });
  });

  it('is not the host: its producer is never fenced', () => {
    const { store } = makeNotices();
    const host = store.forSource('host');
    store.removePlugin('host');
    expect(host.notify({ title: 'Still here' }).refused).toBe('');
  });
});
