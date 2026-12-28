import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { readRestoreSession } from './restoreSession';
import { setting } from '../../../shell/settings/model/testing';
import type { HostSnapshot } from '../../../shell/settings/model/types';

const snapshotOf = (value: unknown): HostSnapshot => ({
  categories: {
    general: {
      id: 'general',
      label: '',
      description: '',
      icon: '',
      settings: {
        restoreSession: {
          ...setting('restoreSession', 'toggle', 'Reopen tabs on launch', '', true),
          value,
        },
      },
    },
  },
});

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('whether the window reopens the tabs it had', () => {
  it('is what the host holds, and an explicit off is the only thing that turns it off', async () => {
    expect(await readRestoreSession(async () => Promise.resolve(snapshotOf(false)))).toBe(false);
    expect(await readRestoreSession(async () => Promise.resolve(snapshotOf(true)))).toBe(true);
    for (const odd of ['false', 0, null, undefined]) {
      expect(await readRestoreSession(async () => Promise.resolve(snapshotOf(odd)))).toBe(true);
    }

    expect(
      await readRestoreSession(async () =>
        Promise.resolve({ categories: {} } as unknown as HostSnapshot),
      ),
    ).toBe(true);
  });

  it('is on when the host fails, and when it does not answer in time: a window never loses its tabs for want of an answer', async () => {
    const warn = vi.fn();
    expect(await readRestoreSession(async () => Promise.reject(new Error('down')), { warn })).toBe(
      true,
    );
    expect(warn).toHaveBeenCalledTimes(1);

    const late = readRestoreSession(async () => new Promise<HostSnapshot>(() => undefined), {
      warn,
      deadline: 1500,
    });
    await vi.advanceTimersByTimeAsync(1500);
    expect(await late).toBe(true);
  });
});
