import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { heldDrafts } from '../shell/core/drafts';
import { dropDrafts } from '../shell/core/keptDrafts';
import { draftHook } from './draftHook';

// What a new version of a plugin gets of what an earlier load of it kept.

afterEach(() => {
  cleanup();
  dropDrafts(() => true);
});

const load = (plugin = 'acme') => draftHook(plugin, new AbortController().signal, false);

function typed<T>(initial: T, value: T): void {
  const useDraft = load();
  const view = renderHook(() => useDraft('New view', initial));
  act(() => {
    view.result.current[1](value);
  });
  view.unmount();
}

describe('a kept draft that a new load reads', () => {
  it('is the value that was typed where it has the shape that the form opens with', () => {
    typed({ name: '', tags: [''] }, { name: 'north', tags: ['a'] });
    const useDraft = load();
    expect(renderHook(() => useDraft('New view', { name: '', tags: [''] })).result.current[0]).toEqual({ name: 'north', tags: ['a'] });
  });

  it('is let go of where the form opens with another shape, and is read by parse where it has one', () => {
    typed({ name: '' }, { name: 'north' });
    const useParsing = load();
    const parsed = renderHook(() => useParsing('New view', { title: '' }, (kept) => ({ title: (kept as { name: string }).name })));
    expect(parsed.result.current[0]).toEqual({ title: 'north' });
    parsed.unmount();
    dropDrafts(() => true);

    typed({ name: '' }, { name: 'north' });
    const useDraft = load();
    expect(renderHook(() => useDraft('New view', { name: '', note: '' })).result.current[0]).toEqual({ name: '', note: '' });
    expect(heldDrafts()).toEqual([]);
  });

  it('may be null, which is not the value that the form opens with', () => {
    typed<string | null>('all', null);
    const useDraft = load();
    expect(renderHook(() => useDraft<string | null>('New view', 'all', (kept) => kept as string | null)).result.current[0]).toBeNull();
  });

  it('is nothing to another plugin', () => {
    typed('', 'north');
    const useDraft = load('other');
    expect(renderHook(() => useDraft('New view', '')).result.current[0]).toBe('');
  });
});
