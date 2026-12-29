import { act, cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { agreeDrafts, heldDrafts, watchLostDrafts } from '../shell/core/drafts';
import { dropDrafts } from '../shell/core/keptDrafts';
import { draftHook } from './draftHook';
import { DiscardTyped } from './DraftOffer';
import { DraftPlace, type DraftPlaceValue } from './draftPlace';

// The rules of what the window keeps of a form (`useDraft`), beside the ones a whole window is needed for (`host/PluginHost.drafts.test.tsx`).

afterEach(() => {
  cleanup();
  dropDrafts(() => true);
  vi.restoreAllMocks();
});

const loaded = (plugin = 'acme', development = false) => {
  const control = new AbortController();
  return {
    useDraft: draftHook(plugin, control.signal, development),
    end: () => {
      control.abort();
    },
  };
};

const load = (plugin?: string) => loaded(plugin).useDraft;

function typed<T>(initial: T, value: T): void {
  const useDraft = load();
  const view = renderHook(() => useDraft('New view', initial));
  act(() => {
    view.result.current[1](value);
  });
  view.unmount();
}

const at = (page: string): DraftPlaceValue => ({
  tab: 'tab',
  page,
  owner: 'acme',
  offer: undefined,
  connection: undefined,
  where: () => page,
});
const placed = (page: string) => ({
  wrapper: ({ children }: { readonly children: ReactNode }) =>
    createElement(DraftPlace, { value: at(page) }, children),
});

describe('a kept draft that a new load reads', () => {
  it('is the value that was typed where it has the shape that the form opens with', () => {
    typed({ name: '', tags: [''] }, { name: 'north', tags: ['a'] });
    const useDraft = load();
    expect(
      renderHook(() => useDraft('New view', { name: '', tags: [''] })).result.current[0],
    ).toEqual({ name: 'north', tags: ['a'] });
  });

  it('is read by parse where the form has one', () => {
    typed({ name: '' }, { name: 'north' });
    const useDraft = load();
    expect(
      renderHook(() =>
        useDraft(
          'New view',
          { title: '' },
          { parse: (kept) => ({ title: (kept as { name: string }).name }) },
        ),
      ).result.current[0],
    ).toEqual({ title: 'north' });
  });

  it('is said lost where the load cannot read it, also of an installed plugin', async () => {
    const lost = vi.fn();
    const stop = watchLostDrafts(lost);
    typed({ name: '' }, { name: 'north' });
    const useDraft = load();
    const view = renderHook(() => useDraft('New view', { name: '', note: '' }));
    expect(view.result.current[0]).toEqual({ name: '', note: '' });
    await act(async () => undefined);
    expect(lost).toHaveBeenCalledExactlyOnceWith('acme', undefined);
    expect(heldDrafts()).toEqual([]);
    stop();
  });

  it('is nothing to another plugin', () => {
    typed('', 'north');
    const useDraft = load('other');
    expect(renderHook(() => useDraft('New view', '')).result.current[0]).toBe('');
  });
});

describe('a value that a new load could not read', () => {
  it.each([
    ['a choice over nothing', null, 'a'],
    ['a key that the opening value has not', { name: '' }, { name: 'a', note: 'b' }],
  ])(
    'is not kept, so that an update waits for it: %s',
    (_which, initial: unknown, value: unknown) => {
      vi.spyOn(console, 'warn').mockImplementation(() => undefined);
      const useDraft = load();
      const view = renderHook(() => useDraft<unknown>('Pick', initial));
      act(() => {
        view.result.current[1](value);
      });
      expect(view.result.current[0]).toEqual(value);
      expect(heldDrafts()).toHaveLength(1);
      expect(heldDrafts()[0]).not.toHaveProperty('kept');
    },
  );

  it('is judged by its JSON, which makes a `NaN` `null`: it is not kept', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const useDraft = load();
    const view = renderHook(() => useDraft('Port', 80));
    act(() => {
      view.result.current[1](Number.NaN);
    });
    expect(view.result.current[0]).toBeNaN();
    expect(heldDrafts()[0]).not.toHaveProperty('kept');
  });

  it('is not said lost by a new load of a plugin in development where a person agreed to lose it', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const lost = vi.fn();
    const stop = watchLostDrafts(lost);
    const { useDraft, end } = loaded('acme', true);
    const form = renderHook(() => useDraft<string | null>('Pick', null));
    act(() => {
      form.result.current[1]('a');
    });
    agreeDrafts(heldDrafts().map(({ id }) => id));
    end();
    form.unmount();
    await act(async () => undefined);
    expect(lost).not.toHaveBeenCalled();
    expect(heldDrafts()).toEqual([]);
    stop();
  });

  it('is shown as it is, also `undefined`, as state is', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const useDraft = load();
    const view = renderHook(() => useDraft<string | undefined>('Pick', 'all'));
    act(() => {
      view.result.current[1](undefined);
    });
    expect(view.result.current[0]).toBeUndefined();
  });

  it('is what takes the window over its sum, and no more is kept', () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const useDraft = load();
    for (let form = 0; form < 9; form++) {
      const view = renderHook(() => useDraft('Text', '', { of: String(form) }));
      act(() => {
        view.result.current[1]('x'.repeat(1_048_000));
      });
    }

    expect(heldDrafts().map((draft) => draft.kept === true)).toEqual([
      ...Array<boolean>(8).fill(true),
      false,
    ]);
    expect(warned).toHaveBeenCalledOnce();
  });
});

describe('a value that no later load gets', () => {
  const drawnAgain = <T,>(useDraft: ReturnType<typeof load>, title: string, initial: T) =>
    renderHook(() => useDraft(title, initial));

  it('is there when its form is drawn again, though it took the window over its sum', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const useDraft = load();
    const form = drawnAgain(useDraft, 'Text', '');
    act(() => {
      form.result.current[1]('original');
    });
    // Eight values of about a megabyte and one that fills the window to its sum exactly.
    for (let other = 0; other < 9; other++) {
      const fill = renderHook(() => useDraft('Fill', '', { of: String(other) }));
      act(() => {
        fill.result.current[1](
          'x'.repeat(other < 8 ? 1_048_000 : 8_388_608 - 8 * 1_048_002 - '"original"'.length - 2),
        );
      });
    }

    act(() => {
      form.result.current[1]('original, and more');
    });
    form.unmount();
    await act(async () => undefined);
    expect(drawnAgain(useDraft, 'Text', '').result.current[0]).toBe('original, and more');
    expect(heldDrafts().filter((draft) => draft.kept !== true)).toHaveLength(1);
  });

  it('is there when its form is drawn again, though it has another shape than the opening value', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const useDraft = load();
    const form = drawnAgain<string | null>(useDraft, 'Pick', null);
    act(() => {
      form.result.current[1]('a');
    });
    form.unmount();
    await act(async () => undefined);
    expect(drawnAgain<string | null>(useDraft, 'Pick', null).result.current[0]).toBe('a');
  });

  it('goes when its load ends', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { useDraft, end } = loaded();
    const form = renderHook(() => useDraft<string | null>('Pick', null));
    act(() => {
      form.result.current[1]('a');
    });
    form.unmount();
    act(() => {
      end();
    });
    expect(heldDrafts()).toEqual([]);
  });
});

describe('what a form is for', () => {
  it('keeps two things of one page apart, and warns a plugin in development of two forms with one key', () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { useDraft } = loaded('acme', true);
    const port80 = renderHook(() => useDraft('Port forward', '', { of: '80' }));
    const port443 = renderHook(() => useDraft('Port forward', '', { of: '443' }));
    act(() => {
      port80.result.current[1]('8080');
    });
    expect(port443.result.current[0]).toBe('');
    expect(warned).not.toHaveBeenCalled();

    const second = renderHook(() => useDraft('Port forward', '', { of: '80' }));
    expect(second.result.current[0]).toBe('8080');
    expect(warned).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('with `of`'));
  });
});

describe('a change that comes late', () => {
  it('does nothing from a form that is gone, and a clear of it only what that form wrote', () => {
    const { useDraft } = loaded();
    const first = renderHook(() => useDraft('New view', ''), placed('a'));
    const [, set, clear] = first.result.current;
    act(() => {
      set('old');
    });
    first.unmount();

    const second = renderHook(() => useDraft('New view', ''), placed('a'));
    act(() => {
      second.result.current[1]('new');
    });
    act(() => {
      set('late');
      clear();
    });
    expect(second.result.current[0]).toBe('new');
  });

  it('brings nothing back after its tab is closed', () => {
    const { useDraft } = loaded();
    const form = renderHook(() => useDraft('New view', ''), placed('a'));
    const [, set] = form.result.current;
    act(() => {
      set('north');
    });
    form.unmount();
    dropDrafts(() => true);
    act(() => {
      set('late');
    });
    expect(heldDrafts()).toEqual([]);
  });

  it('clears what the form sent where nothing was written since, though the form is gone by then', () => {
    const { useDraft } = loaded();
    const form = renderHook(() => useDraft('New view', ''), placed('a'));
    const [, set, clear] = form.result.current;
    act(() => {
      set('sent');
    });
    form.unmount();
    act(() => {
      clear();
    });
    expect(heldDrafts()).toEqual([]);
  });

  it('does nothing once its load has ended, not even a clear', () => {
    const { useDraft, end } = loaded();
    const form = renderHook(() => useDraft('New view', ''));
    const [, set, clear] = form.result.current;
    act(() => {
      set('north');
    });
    end();
    act(() => {
      set('late');
      clear();
    });
    expect(form.result.current[0]).toBe('north');
  });
});

describe('a kept text and what it is asked about with', () => {
  it('is no draft once the form opens with it', async () => {
    typed('', 'north');
    const useDraft = load();
    renderHook(() => useDraft('New view', 'north'));
    await act(async () => undefined);
    expect(heldDrafts()).toEqual([]);
  });

  it('keeps the plugin of the page it was typed on, whatever its tab shows by now', () => {
    typedAt('a', 'north', 'peer');
    const [draft] = heldDrafts([{ id: 'tab', title: 'Another', plugin: 'peer' }], () => 'another');
    expect(draft).toMatchObject({ plugin: 'peer', owner: 'acme', kept: true });
  });
});

describe('Discard what was typed', () => {
  it('drops what was typed at the place of the notice, and nothing of another page in the tab', () => {
    typedAt('a', 'first');
    typedAt('b', 'second');
    render(
      createElement(
        DraftPlace,
        { value: at('b') },
        createElement(DiscardTyped, { plugin: 'acme', offer: undefined }),
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Discard what was typed' }));
    expect(heldDrafts().map(({ title }) => title)).toEqual(['New view · a']);
  });
});

function typedAt(page: string, value: string, plugin?: string): void {
  const useDraft = load(plugin);
  const view = renderHook(() => useDraft('New view', ''), placed(page));
  act(() => {
    view.result.current[1](value);
  });
  view.unmount();
}
