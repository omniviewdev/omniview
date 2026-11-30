import { describe, expect, it, vi } from 'vitest';
import { createSlotSwitch, slotsAnnouncement, slotsChordOf, slotsChordText } from './slotSwitch';

// The slot overlay's switch and chord (EX5b).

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
    expect(slotsAnnouncement(true)).toBe('Extension slots shown. The list of them is at the end of the window.');
    expect(slotsAnnouncement(false)).toBe('Extension slots hidden.');
  });
});

const key = (code: string, mods: Partial<Record<'metaKey' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'isComposing' | 'defaultPrevented', boolean>> = {}) =>
  ({ code, metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, ...mods });

describe('the chord', () => {
  it('is Command Shift E on a Mac and Control Shift E elsewhere, by the physical key', () => {
    expect(slotsChordOf(key('KeyE', { metaKey: true, shiftKey: true }), 'mac')).toBe(true);
    expect(slotsChordOf(key('KeyE', { ctrlKey: true, shiftKey: true }), 'other')).toBe(true);
    expect(slotsChordOf(key('KeyE', { ctrlKey: true, shiftKey: true }), 'mac')).toBe(false);
    expect(slotsChordText('mac')).toBe('⌘⇧E');
    expect(slotsChordText('other')).toBe('Ctrl+Shift+E');
  });

  it.each([
    ['without Shift', key('KeyE', { metaKey: true })],
    ['with Option', key('KeyE', { metaKey: true, shiftKey: true, altKey: true })],
    ['on another key', key('KeyF', { metaKey: true, shiftKey: true })],
    ['while an input method composes', key('KeyE', { metaKey: true, shiftKey: true, isComposing: true })],
    ['when something already took the key', key('KeyE', { metaKey: true, shiftKey: true, defaultPrevented: true })],
  ])('is not the chord %s', (_why, event) => {
    expect(slotsChordOf(event, 'mac')).toBe(false);
  });
});
