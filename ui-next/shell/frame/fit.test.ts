import { describe, expect, it } from 'vitest';
import { fitUnits, type FitUnit } from './fit';

const room = { gap: 6, more: 92, slot: 192 };
const tray = (id: string, over: Partial<FitUnit> = {}): FitUnit => ({
  id,
  open: 300,
  shut: 150,
  kept: true,
  ...over,
});
const chip = (id: string, over: Partial<FitUnit> = {}): FitUnit => ({
  id,
  open: 120,
  kept: true,
  ...over,
});
const fit = (units: readonly FitUnit[], width: number) => {
  const { folded, gone } = fitUnits(units, { ...room, width });
  return { folded: [...folded], gone: [...gone] };
};

describe('what stands in the row of places', () => {
  it('is everything while there is room', () => {
    expect(fit([tray('a'), tray('b'), chip('c')], 738)).toEqual({ folded: [], gone: [] });
  });

  it('folds the last folder first, and one that was unfolded by hand last', () => {
    expect(fit([tray('a'), tray('b'), chip('c')], 737).folded).toEqual(['b', 'a']);
    const three = (hand?: 'unfolded') => [tray('a'), tray('b'), tray('c', { hand })];
    expect(fit(three(), 900).folded).toEqual(['c', 'b']);
    expect(fit(three('unfolded'), 900).folded).toEqual(['b', 'a']);
  });

  it('keeps folded what the person folded', () => {
    expect(fit([tray('a', { hand: 'folded' }), tray('b')], 2000).folded).toEqual(['a']);
  });

  it('sends away last what is the way back', () => {
    const units = ['a', 'b', 'set'].map((id) => chip(id, { open: 400, last: id === 'set' }));
    expect(fit(units, 1110)).toEqual({ folded: [], gone: ['b'] });
    expect(fit(units, 705).gone).toEqual(['b', 'a']);
  });

  it('sends away whole units, those with nothing kept first', () => {
    const units = [tray('a'), tray('b', { kept: false }), tray('c'), chip('d')];
    expect(fit(units, 610)).toEqual({ folded: ['c', 'b', 'a'], gone: ['b', 'd'] });
  });

  it('leaves none where there is room for none', () => {
    expect(fit([tray('a'), chip('b')], 100).gone).toEqual(['b', 'a']);
  });
});
