import { act, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { mountWindow, teardown, type MountedWindow } from './testing';

// What the notification centre reads, and what it holds back (ch16 S81, S89a): a row that was in sight for a second, in the window in front (`useSeen`, the rule of the runs); opening a row, acting on it or dismissing it reads it
// at once; and while it is open the toast stack waits.

afterEach(teardown);

const bell = (): HTMLElement => screen.getByRole('button', { name: /^Notifications/ });
const dialog = (): HTMLElement => screen.getByRole('dialog', { name: 'Notifications' });
const rows = (): HTMLElement[] => [
  ...dialog().querySelectorAll<HTMLElement>('[data-notices-part="row"]'),
];
const unread = (m: MountedWindow): number => m.f.store.getSnapshot().counts.unread;
const toasts = (): HTMLElement[] => [
  ...document.querySelectorAll<HTMLElement>('[data-notices-part="toast"]'),
];

/** Lays the list out: 90 px of it are in view, `from` px down, and each row is 40 px. */
function layOut(from = 0): (to: number) => void {
  let top = from;
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
    this: HTMLElement,
  ) {
    const at = [...document.querySelectorAll('[data-notices-part="row"]')].indexOf(this);
    return this.dataset.noticesPart === 'centreScroll'
      ? new DOMRect(0, 0, 400, 90)
      : at < 0
        ? new DOMRect()
        : new DOMRect(0, at * 40 - top, 400, 40);
  });
  vi.spyOn(HTMLElement.prototype, 'scrollTop', 'get').mockImplementation(() => top);
  return (to) => {
    top = to;
    act(() => {
      document
        .querySelector('[data-notices-part="centreScroll"]')
        ?.dispatchEvent(new Event('scroll'));
    });
  };
}

const left = (m: MountedWindow): string[] =>
  m.f.store
    .getSnapshot()
    .recent.filter((record) => record.unread)
    .map((record) => record.title);

describe('what the centre reads', () => {
  const opened = async (count: number): Promise<MountedWindow> => {
    const m = mountWindow({ timers: true });
    act(() => {
      for (let index = 0; index < count; index += 1) {
        m.f.store.notify({ title: `Notice ${String(index)}`, source: `p${String(index)}` });
      }
    });
    await m.flush();
    await m.user.click(bell());
    return m;
  };

  it('is what was in sight for a second, and no row moves for it', async () => {
    const scroll = layOut();
    const m = await opened(5);
    await m.pass(900);
    expect(left(m)).toHaveLength(5);
    await m.pass(200);
    await m.flush();
    expect(left(m)).toEqual(['Notice 2', 'Notice 1', 'Notice 0']);
    expect(rows().map((row) => row.hasAttribute('data-unread'))).toEqual([
      false,
      false,
      true,
      true,
      true,
    ]);
    scroll(80);
    await m.pass(1100);
    expect(left(m)).toEqual(['Notice 0']);
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(left(m)).toEqual(['Notice 0']);
  });

  it('is not what many messages in one line hold, until that line is open and they are in sight', async () => {
    const scroll = layOut();
    const m = mountWindow({ timers: true });
    const read = vi.fn();
    const told = (id: string, at: number, pile?: string) => ({
      id,
      pile,
      source: 'acme',
      from: { id: 'acme', name: 'Acme' },
      title: id,
      detail: '',
      severity: 'error' as const,
      at: Date.now() - 10_000 + at,
      read: false,
      asks: false,
      rank: 4 as const,
      toastOnly: false,
      actions: [],
    });
    act(() => {
      m.f.store.drawRuns({
        rows: () => [
          told('single', 9),
          ...Array.from({ length: 5 }, (_, index) =>
            told(`m${String(index)}`, index, 'acme|error|process'),
          ),
        ],
        subscribe: () => () => undefined,
        read,
        clear: vi.fn(),
        restore: vi.fn(),
      });
    });
    await m.flush();
    await m.user.click(bell());
    expect(rows()).toHaveLength(2);
    await m.pass(5000);
    expect(read.mock.calls).toEqual([[['single']]]);
    expect(rows()[1]).toHaveAttribute('data-unread');
    await m.user.click(within(rows()[1]).getByRole('button', { expanded: false }));
    await m.pass(5000);
    // Two rows are in view: the single one and the line. What it holds is under them.
    expect(read).toHaveBeenCalledOnce();
    scroll(80);
    await m.pass(1100);
    expect(read.mock.calls.slice(1)).toEqual([[['m4', 'm3']]]);
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(read).toHaveBeenCalledTimes(2);
  });

  it('is nothing that was in sight for less, or while the window is not in front', async () => {
    const scroll = layOut();
    const front = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    const m = await opened(5);
    await m.pass(5000);
    expect(left(m)).toHaveLength(5);
    front.mockReturnValue(true);
    window.dispatchEvent(new Event('focus'));
    await m.pass(500);
    scroll(200);
    await m.pass(500);
    act(() => {
      m.centre.close();
    });
    await m.pass(5000);
    expect(left(m)).toHaveLength(5);
  });

  it('counts a record from the moment it came', async () => {
    layOut();
    const m = await opened(1);
    await m.pass(500);
    act(() => {
      m.f.store.notify({ title: 'Came just now', source: 'stack' });
    });
    await m.pass(600);
    expect(left(m)).toEqual(['Came just now']);
  });

  it('is all of it with Mark all as read', async () => {
    const m = await opened(51);
    await m.user.click(within(dialog()).getByRole('button', { name: 'Mark all as read' }));
    expect(left(m)).toEqual([]);
    expect(rows()).toHaveLength(51);
  });

  it('is a row at once when it is opened, which stays where it was with the focus, past the first fifty too', async () => {
    const m = await opened(51);
    const row = rows()[50];
    await m.user.click(within(row).getByRole('button', { expanded: false }));
    expect(left(m)).not.toContain('Notice 0');
    expect(rows()[50]).toBe(row);
    expect(row).toHaveAttribute('data-expanded');
    expect(row?.contains(document.activeElement)).toBe(true);
  });

  it('reads a row at once when one of its actions is pressed', async () => {
    const run = vi.fn();
    const m = mountWindow();
    act(() => {
      m.f.store.notify({
        title: 'Timed out',
        severity: 'error',
        source: 'cloud',
        actions: [{ id: 'again', label: 'Retry', kind: 'retry', run }],
      });
    });
    await m.flush();
    await m.user.click(bell());
    await m.user.click(within(rows()[0]).getByRole('button', { expanded: false }));
    await m.user.click(within(rows()[0]).getByRole('button', { name: 'Retry' }));
    expect(run).toHaveBeenCalledTimes(1);
    expect(unread(m)).toBe(0);
  });

  it('does not read a record of a source it is narrowed away from: it was not listed', async () => {
    const m = mountWindow({ timers: true });
    act(() => {
      m.f.store.notify({ title: 'Timed out', severity: 'error', source: 'cloud' });
      m.f.store.notify({ title: 'Snapshot created', severity: 'success', source: 'stack' });
    });
    await m.flush();
    act(() => {
      m.centre.filter('stack');
    });
    await m.user.click(bell());
    await m.pass(1500);
    expect(left(m)).toEqual(['Timed out']);
  });
});

describe('the toast stack while the centre is open', () => {
  it('waits while it is open, and is back when it closes before the records were read', async () => {
    const m = mountWindow();
    act(() => {
      m.f.store.notify({
        title: 'Timed out',
        severity: 'error',
        source: 'cloud',
        initiator: 'user',
      });
    });
    await m.flush();
    expect(toasts()).toHaveLength(1);
    await m.user.click(bell());
    expect(toasts()).toHaveLength(0);
    await m.pass(500);
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(toasts()).toHaveLength(1);
  });

  it('does not bring back a toast whose record the centre read', async () => {
    const m = mountWindow({ timers: true });
    act(() => {
      m.f.store.notify({
        title: 'Timed out',
        severity: 'error',
        source: 'cloud',
        initiator: 'user',
      });
    });
    await m.flush();
    await m.user.click(bell());
    await m.pass(1500);
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(toasts()).toHaveLength(0);
  });

  it("is opened by the summary toast's Show, which the window has now that it has a centre", async () => {
    const m = mountWindow();
    act(() => {
      for (let index = 1; index <= 5; index += 1) {
        m.f.store.notify({
          title: `Notice ${String(index)}`,
          severity: 'error',
          source: `p${String(index)}`,
        });
      }
    });

    await m.flush();
    const show = within(toasts()[0]).getByRole('button', { name: 'Show' });
    await m.user.click(show);
    expect(m.centre.getSnapshot().open).toBe(true);
    expect(screen.getByRole('dialog', { name: 'Notifications' })).toBeInTheDocument();
    expect(toasts()).toHaveLength(0);
  });

  it('has no Show on the summary toast in a window that has no centre: a button that opens nothing is a stub', async () => {
    const m = mountWindow({ noCentre: true });
    act(() => {
      for (let index = 1; index <= 5; index += 1) {
        m.f.store.notify({
          title: `Notice ${String(index)}`,
          severity: 'error',
          source: `p${String(index)}`,
        });
      }
    });

    await m.flush();
    expect(within(toasts()[0]).queryByRole('button', { name: 'Show' })).toBeNull();
  });
});

// ONE PRESENTER (the lead's ruling of 2026-11-21; core/notices/lifetime.test.ts has the model's side): the list presents what it lists, so while it is open nothing is drawn twice.
describe('one presenter: the list and the toasts', () => {
  it('puts a notice that arrives while it is open in the list, raises no toast for it, and tells it once', async () => {
    const m = mountWindow();
    act(() => {
      m.f.store.notify({ title: 'First', source: 'cloud' });
    });
    await m.flush();
    await m.user.click(bell());
    const told = (): number =>
      m.announcer.assertive.getSnapshot().serial + m.announcer.polite.getSnapshot().serial;
    const before = told();
    act(() => {
      m.f.store.notify({
        title: 'Timed out',
        detail: 'The cluster did not answer.',
        severity: 'error',
        source: 'stack',
        initiator: 'user',
      });
    });
    await m.flush();
    expect(
      rows().map((row) => row.querySelector('[data-notices-part="rowTitle"]')?.textContent),
    ).toEqual(['Error: Timed out', 'Info: First']);
    expect(toasts()).toHaveLength(0);
    expect(m.announcer.assertive.getSnapshot().text).toContain('Timed out');
    expect(told()).toBe(before + 1);
    act(() => {
      m.centre.close();
    });
    await m.pass(500);
    expect(toasts().map((toast) => toast.getAttribute('aria-label'))).toEqual(['Info: First']);
    expect(told()).toBe(before + 1);
  });

  it('brings back a toast that was waiting with what it had left, when the centre closes before it read the record', async () => {
    const m = mountWindow();
    act(() => {
      m.f.store.notify({ title: 'Snapshot created', severity: 'success', source: 'cloud' });
    });
    await m.flush();
    await m.pass(7000);
    expect(toasts()).toHaveLength(1);
    await m.user.click(bell());
    expect(toasts()).toHaveLength(0);
    await m.pass(500);
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(toasts()).toHaveLength(1);
    await m.pass(1500);
    expect(toasts()).toHaveLength(1);
    await m.pass(600);
    expect(toasts()).toHaveLength(0);
  });

  it('does not bring back a timed toast whose record the centre read while it was open for a second', async () => {
    const m = mountWindow({ timers: true });
    act(() => {
      m.f.store.notify({ title: 'Snapshot created', severity: 'success', source: 'cloud' });
    });
    await m.flush();
    await m.pass(3000);
    await m.user.click(bell());
    await m.pass(1500);
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(toasts()).toHaveLength(0);
    await m.pass(10_000);
    expect(toasts()).toHaveLength(0);
    expect(unread(m)).toBe(0);
  });

  it('does not bring back a toast whose record was opened in the list: acting on a record reads it', async () => {
    const m = mountWindow();
    act(() => {
      m.f.store.notify({ title: 'Snapshot created', severity: 'success', source: 'cloud' });
    });
    await m.flush();
    await m.user.click(bell());
    await m.user.click(within(rows()[0]).getByRole('button', { expanded: false }));
    act(() => {
      m.centre.close();
    });
    await m.flush();
    expect(toasts()).toHaveLength(0);
  });
});
