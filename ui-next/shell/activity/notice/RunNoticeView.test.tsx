import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { task } from '../../panel/operations/testing';
import { fit } from './model';
import { RunNoticeView } from './RunNoticeView';
import { follow, START, wait } from './testing';

beforeEach(() => {
  vi.useFakeTimers({ now: START });
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

/** Whether a dialog has the window: the layer draws no notice then. */
function cover() {
  let isOn = false;
  const heard = new Set<() => void>();
  return {
    get: () => isOn,
    subscribe: (listener: () => void) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
    set: (on: boolean) => {
      isOn = on;
      heard.forEach((listener) => {
        listener();
      });
    },
  };
}

function mount() {
  const covered = cover();
  const f = follow();
  f.runs.attach();
  function Window() {
    const notice = useSyncExternalStore(f.runs.subscribe, f.runs.getSnapshot);
    const isCovered = useSyncExternalStore(covered.subscribe, covered.get);
    return notice === undefined || isCovered ? null : <RunNoticeView notice={notice} first actions={f.runs} />;
  }

  render(<Window />);
  const later = async (ms: number) => act(async () => {
    await wait(ms);
  });
  return { ...f, later, covered, run: async (id: string, state: 'failed' | 'succeeded') => {
    act(() => {
      f.begin(id);
    });
    await later(200_000);
    act(() => {
      f.end(id, state);
    });
    await later(1100);
  } };
}

const notice = () => screen.queryByRole('status');

describe('how long a success stays', () => {
  it('goes after its time, though the notice before it was closed under the pointer', async () => {
    const f = mount();
    await f.run('one', 'failed');
    fireEvent.pointerEnter(notice()!);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss: one' }));
    expect(notice()).toBeNull();
    await f.run('two', 'succeeded');
    expect(notice()).not.toBeNull();
    await f.later(8000);
    expect(notice()).toBeNull();
  });

  it.each([
    ['the pointer', () => {
      fireEvent.pointerEnter(notice()!);
    }, () => {
      fireEvent.pointerLeave(notice()!);
    }],
    ['the focus', () => {
      act(() => {
        screen.getByRole('button', { name: /^one/u }).focus();
      });
    }, () => {
      act(() => {
        (document.activeElement as HTMLElement).blur();
      });
    }],
  ] as const)('stays while it has %s, and then its whole time again', async (_what, enter, leave) => {
    const f = mount();
    await f.run('one', 'succeeded');
    await f.later(6000);
    enter();
    await f.later(60_000);
    expect(notice()).not.toBeNull();
    leave();
    await f.later(7000);
    expect(notice()).not.toBeNull();
    await f.later(1100);
    expect(notice()).toBeNull();
  });

  it('goes after its time, though a dialog came over it under the pointer', async () => {
    const f = mount();
    await f.run('one', 'succeeded');
    fireEvent.pointerEnter(notice()!);
    act(() => {
      f.covered.set(true);
    });
    act(() => {
      f.covered.set(false);
    });
    expect(notice()).not.toBeNull();
    await f.later(8100);
    expect(notice()).toBeNull();
  });

  it('stays while the focus goes from one of its controls to the other', async () => {
    const f = mount();
    await f.run('one', 'succeeded');
    act(() => {
      screen.getByRole('button', { name: /^one/u }).focus();
    });
    act(() => {
      screen.getByRole('button', { name: 'Dismiss: one' }).focus();
    });
    await f.later(60_000);
    expect(notice()).not.toBeNull();
  });
});

describe('what a long line keeps', () => {
  const VERB = 'Upgrade payments-reconciliation-worker-europe-west-4-primary-canary-blue-group-b';
  const CAUSE = 'timed out after 5 minutes: 2 of 6 instances of the new version are not ready';

  it('keeps the object and the connection whole, both ends of what is done, and the cause', () => {
    const row = { ...task('a'), title: VERB, object: 'orders-api', target: 'north' };
    const line = fit({ class: 'failed', rows: [row as never], title: `${VERB} orders-api`, object: 'orders-api', place: 'north', word: 'failed', cause: CAUSE, stays: true });
    expect(line.object).toBe('orders-api');
    expect(line.place).toBe('north');
    expect(line.before).toMatch(/^Upgrade .*….*group-b $/u);
    expect(line.cause).toBe(CAUSE);
  });

  it('cuts nothing that has room, and a very long object last', () => {
    expect(fit({ class: 'failed', rows: [], title: 'Restart web now', object: 'web', place: 'north', word: 'failed', cause: 'exit status 1', stays: true }))
      .toEqual({ before: 'Restart ', object: 'web', after: ' now', place: 'north', word: 'failed', cause: 'exit status 1' });
    const long = 'payments-reconciliation-worker-europe-west';
    expect(fit({ class: 'failed', rows: [], title: `Upgrade ${long}`, object: long, place: 'production-europe-west-4-primary', word: 'failed', cause: CAUSE, stays: true }).object).toBe(long);
  });

  it('cuts a cause at its end, after a word, and has it whole on hover', () => {
    const cause = `Not ready: Deployment checkout has 1 of 3 instances. ${'The new version did not start. '.repeat(6)}Rolled back to r1`;
    const of = { class: 'failed', rows: [], title: 'Upgrade checkout', object: 'checkout', place: 'north', word: 'failed', cause, raw: 'exit status 1', stays: true } as const;
    const drawn = fit(of).cause;
    expect(drawn).toMatch(/^Not ready: Deployment checkout has 1 of 3 instances\. .*\w…$/u);
    expect(cause.startsWith(drawn.slice(0, -1))).toBe(true);
    expect(cause.charAt(drawn.length - 1)).toMatch(/[ .]/u);
    expect(drawn.length).toBeGreaterThan(90);
    const { container } = render(<RunNoticeView notice={of} first actions={{ open: vi.fn(), answer: vi.fn(), close: vi.fn() }} />);
    expect(container.innerHTML).toContain(`failed: ${cause}\nexit status 1`);
  });
});
