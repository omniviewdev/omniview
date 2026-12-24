import { describe, expect, it } from 'vitest';
import { elapsedSince, formatElapsed } from './formatElapsed';

describe('formatElapsed: a span in human units, two at most', () => {
  it('is seconds below a minute, then minutes with their seconds, hours with their minutes, days with their hours', () => {
    expect(formatElapsed(0)).toBe('0 s');
    expect(formatElapsed(7)).toBe('7 s');
    expect(formatElapsed(59)).toBe('59 s');
    expect(formatElapsed(60)).toBe('1 min');
    expect(formatElapsed(372)).toBe('6 min 12 s');
    expect(formatElapsed(3599)).toBe('59 min 59 s');
    expect(formatElapsed(3600)).toBe('1 h');
    expect(formatElapsed(3725)).toBe('1 h 2 min');
    expect(formatElapsed(86_400)).toBe('1 d');
    expect(formatElapsed(90_000)).toBe('1 d 1 h');
    expect(formatElapsed(86_400 * 3 + 4 * 3600 + 59 * 60 + 59)).toBe('3 d 4 h');
  });

  it('rounds to the second and never reads negative', () => {
    expect(formatElapsed(6.6)).toBe('7 s');
    expect(formatElapsed(-5)).toBe('0 s');
  });

  it('gives an empty text for a span that is not a finite number', () => {
    expect(formatElapsed(Number.NaN)).toBe('');
    expect(formatElapsed(Infinity)).toBe('');
  });

  it('says a finished span from its two instants', () => {
    const since = Date.UTC(2026, 10, 19, 20, 0, 0);
    const until = Date.UTC(2026, 10, 19, 20, 6, 12);
    expect(formatElapsed((until - since) / 1000)).toBe('6 min 12 s');
  });
});

describe('elapsedSince: a running span, for the age clock', () => {
  const start = Date.UTC(2026, 10, 19, 20, 0, 0);
  const at = (seconds: number) => elapsedSince(new Date(start), start + seconds * 1000 + 250);

  it('says the span in whole seconds, and when the text changes next: each second below an hour', () => {
    expect(at(7)).toEqual({ text: '7 s', changesAt: start + 8000 });
    expect(at(3599)).toEqual({ text: '59 min 59 s', changesAt: start + 3600 * 1000 });
  });

  it('changes each minute from an hour to a day, and each hour after', () => {
    expect(at(3600)).toEqual({ text: '1 h', changesAt: start + 3660 * 1000 });
    expect(at(86_399)).toEqual({ text: '23 h 59 min', changesAt: start + 86_400 * 1000 });
    expect(at(86_400)).toEqual({ text: '1 d', changesAt: start + (86_400 + 3600) * 1000 });
  });

  it('changes at the instant its text does and not before', () => {
    const { text, changesAt } = elapsedSince(new Date(start), start + 372_250);
    expect(text).toBe('6 min 12 s');
    expect(elapsedSince(new Date(start), changesAt - 1).text).toBe(text);
    expect(elapsedSince(new Date(start), changesAt).text).toBe('6 min 13 s');
  });

  it('reads 0 s until a start in the future comes', () => {
    expect(elapsedSince(new Date(start), start - 5000)).toEqual({ text: '0 s', changesAt: start });
  });

  it('reads empty and never changes for a start that is not a time', () => {
    expect(elapsedSince(new Date(Number.NaN), start)).toEqual({ text: '', changesAt: Infinity });
  });
});
