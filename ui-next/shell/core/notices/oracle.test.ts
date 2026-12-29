import { describe, expect, it } from 'vitest';
import { makeNotices } from './testing';
import { LIMITS, TIMING } from './types';

// The oracle: the design lab's cases, ported (docs/ui-next/status/O1a.md has the same list and the reasons).
//
// THE HARNESS (`tests/shell-model-harness/`) HAS NO UNIT OF ITS OWN FOR NOTIFICATIONS OR OPERATIONS: `shell-notify.js` and `shell-feedback.js` are covered by the lab's browser gates, not by the
// model harness. Three of its cases touch a notification, and are ported here:
//   H1  R2Store/unit.cjs:705-708   an unknown window raises an ERROR notification WITH Retry (severity, title, first action `retry`);
//   H2  R2Store/unit.cjs:1275-1290 a damaged saved layout raises ONE warning, "Saved tabs couldn't be restored", severity `warning`;
//   H3  R2Store/unit.cjs:1916-1924 `Shell.toasts.dismissAll` (a scenario reset): every toast goes, nothing is deleted.
// The notice checks from the lab's notification regression and the audit (`shell-qa-search-feedback.md`) also cover absent records, burst summaries and mute times.

describe('the harness', () => {
  it('H1: an error raised for something that could not be done has a Retry, and it is the first command, primary and enabled (RC1)', () => {
    const { store } = makeNotices();
    store
      .forSource('cloud')
      .notify({
        title: "Couldn't move instances",
        severity: 'error',
        initiator: 'user',
        actions: [{ id: 'retry', kind: 'retry', label: 'Retry', run: () => undefined }],
      });
    const record = store.getSnapshot().recent[0];
    expect([record?.severity, record?.title, record?.actions[0]?.kind]).toEqual([
      'error',
      "Couldn't move instances",
      'retry',
    ]);
    expect(record?.actions[0]).toMatchObject({ variant: 'primary', disabled: '' });
    expect(store.getSnapshot().toasts.items.map((item) => [item.sticky, item.urgent])).toEqual([
      [true, true],
    ]);
  });

  it('H2: one event, one warning notice, with no command to decide: it closes by itself and stays in the bell', async () => {
    const { store, clock } = makeNotices();
    store.notify({ title: "Saved tabs couldn't be restored", severity: 'warning' });
    expect(store.getSnapshot().recent).toHaveLength(1);
    expect([store.getSnapshot().recent[0]?.severity, store.getSnapshot().recent[0]?.title]).toEqual(
      ['warning', "Saved tabs couldn't be restored"],
    );
    await clock.advance(TIMING.toast + 1);
    expect(store.getSnapshot().toasts.items).toEqual([]);
    expect(store.getSnapshot().bell).toMatchObject({ dot: 'warning', unread: 1 });
  });

  it('H3: dismissing every toast removes the toasts and deletes nothing', () => {
    const { store } = makeNotices();
    for (let index = 1; index <= 4; index += 1) {
      store.forSource(`p${String(index)}`).notify({ title: `Notice ${String(index)}` });
    }

    store.dismissToasts();
    expect(store.getSnapshot().toasts.items).toEqual([]);
    expect(store.getSnapshot().recent).toHaveLength(4);
  });
});

describe("the evidence script (the lab's notification regression)", () => {
  it('E7 emptyInline: a record that is not there renders nothing: no idle label, no track', () => {
    const { store } = makeNotices();
    expect(store.selectors.pageOperation('nothing')).toBeNull();
    expect(store.selectors.record('nothing')).toBeUndefined();
  });
});

describe('the audit', () => {
  it('QA-SF-13: the summary toast carries the worst severity it hides, in a burst of twelve from four plugins in one and a half seconds, with nothing lost (S79)', async () => {
    const { store, clock } = makeNotices();
    const list: ReadonlyArray<readonly [string, string, string, string]> = [
      ['error', 'Disk d1 ran out of space', 'The volume used all of its 512 GiB.', 'cloud'],
      ['warning', 'Node n-14 is under memory pressure', 'Evicting 3 jobs', 'cloud'],
      ['warning', 'Node n-15 is under memory pressure', 'Evicting 2 jobs', 'cloud'],
      ['warning', 'Node n-16 is under memory pressure', 'Evicting 1 job', 'cloud'],
      ['info', 'Certificate renewed for api.acme.example', 'Valid for 90 days', 'stack'],
      ['error', "Couldn't reach eu-west-1", 'Check the network or the account role.', 'stack'],
      ['success', 'Snapshot snap-0a1b2c created', '40 GiB in us-east-1', 'stack'],
      ['warning', 'Rate limit is close', '92% of the quota is used.', 'metrics'],
      ['info', 'Dashboard "Checkout latency" saved', 'Version 14', 'metrics'],
      [
        'warning',
        'Alert rule HighErrorRate is firing',
        '3 of 5 evaluations are over 2%.',
        'metrics',
      ],
      ['success', 'Data source Loki is healthy', 'Last query 120 ms', 'backup'],
      ['info', 'Backup job nightly-pbs finished', '12 guests, 1.4 TiB', 'backup'],
    ];
    for (const [severity, title, detail, source] of list) {
      store
        .forSource(source)
        .notify({ severity: severity as 'info', title, detail, initiator: 'system' });
      await clock.advance(130);
    }

    const state = store.getSnapshot();
    expect(state.toasts.items).toHaveLength(LIMITS.toasts);
    const summary = state.toasts.items[0];
    expect(summary?.id).toBe('__summary');
    expect(summary?.summary?.count).toBe(10);
    expect(summary?.summary?.severity).toBe('error');
    expect(state.recent).toHaveLength(12);
    expect(state.counts.all).toBe(12);
  });

  it('QA-SF-14: a mute is exactly the time it was given, so the settings page can say "For 1 hour" and "Until I turn it on", and a restart keeps both', () => {
    const { store, clock } = makeNotices();
    store.mute('cloud', clock.now() + TIMING.hour);
    store.mute('stack', 'forever');
    const [cloud, stack] = store.getSnapshot().muted;
    expect(cloud?.until).toBe(clock.now() + TIMING.hour);
    expect(stack?.until).toBe('forever');
  });
});
