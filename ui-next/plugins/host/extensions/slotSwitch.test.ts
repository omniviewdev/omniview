import { describe, expect, it, vi } from 'vitest';
import { createSlotSwitch, slotsAnnouncement } from './slotSwitch';

// The slot overlay's switch (EX5b). Its chord is the keymap's: `shell/core/keymap/golden.test.ts` records it.

describe('the switch', () => {
  it('is off at start, turns on and off, and tells a listener of each change and of nothing else', () => {
    const overlay = createSlotSwitch();
    const told = vi.fn();
    const stop = overlay.subscribe(told);
    expect(overlay.on).toBe(false);
    expect(overlay.toggle()).toBe(true);
    overlay.set(true);
    expect(told).toHaveBeenCalledOnce();
    expect(overlay.getSnapshot()).toBe(true);
    expect(overlay.toggle()).toBe(false);
    expect(told).toHaveBeenCalledTimes(2);
    stop();
    overlay.toggle();
    expect(told).toHaveBeenCalledTimes(2);
  });

  it('is its own for each window: two are two switches', () => {
    const [a, b] = [createSlotSwitch(), createSlotSwitch()];
    a.set(true);
    expect(b.on).toBe(false);
  });

  it('says what it came to, and where the list of the places is for a person who cannot see the numbers', () => {
    expect(slotsAnnouncement(true)).toBe(
      'Extension slots shown. The list of them is at the end of the window.',
    );
    expect(slotsAnnouncement(false)).toBe('Extension slots hidden.');
  });
});
