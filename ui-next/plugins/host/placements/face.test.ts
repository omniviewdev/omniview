import { describe, expect, it } from 'vitest';
import { sameFace } from './face';

describe('faces', () => {
  it('are the same when they say the same, in whatever order they came, and not when one member differs', () => {
    expect(sameFace({ text: 'a', icon: 'box' }, { icon: 'box', text: 'a' })).toBe(true);
    expect(sameFace(undefined, undefined)).toBe(true);
    expect(sameFace({ text: 'a' }, undefined)).toBe(false);
    expect(sameFace({ text: 'a' }, { text: 'b' })).toBe(false);
    expect(sameFace({ text: 'a' }, { text: 'a', busy: true })).toBe(false);
    expect(sameFace({ text: 'a', busy: true }, { text: 'a', icon: 'box' })).toBe(false);
  });
});
