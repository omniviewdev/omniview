import type { DetailPageDefinition, DetailSource, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { act, cleanup, render, screen } from '@testing-library/react';
import { Profiler, useState, useSyncExternalStore, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DetailPage } from '../../page/DetailPage';
import { LATE_SECTIONS_MS } from '../../page/lateSections';
import { useSectionCome, useSectionRelease } from '../../page/sectionCome';
import { HostSection } from './HostSection';

// The places the host keeps for its own sections of an Overview, over an invented widget page: what a contributor adds under them is on screen at once where the window knows the heights, and waits a moment where it does not. The window remembers a height by
// the section's `kind`, which each test names anew.

const definition: DetailPageDefinition = { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] };
const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  tabs: { overview: { kind: 'overview', sections: [{ id: 'details', kind: 'kv', title: 'Details', rows: [{ label: 'Site', cell: { kind: 'text', text: 'north' } }] }] } },
};
const ready: DetailSource = { state: { kind: 'ready' }, view, refreshing: false, refresh: async () => undefined };

/** A host section that answers when the test says: with a body of `height` pixels, or with nothing to draw. */
function answer() {
  let said: number | 'nothing' | undefined;
  const listeners = new Set<() => void>();
  return {
    give: (next: number | 'nothing') => {
      act(() => {
        said = next;
        for (const listener of listeners) {
          listener();
        }
      });
    },
    Section: ({ id }: { readonly id: string }) => {
      const has = useSyncExternalStore((listener) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      }, () => said);
      const expected = useSectionCome(has !== undefined, has === 'nothing', 'list');
      const release = useSectionRelease();
      const [more, setMore] = useState(false);
      if (has === undefined) {
        return null;
      }

      if (has === 'nothing') {
        return expected ? <div data-detail-section={id}><div>{id}: none</div></div> : null;
      }

      return (
        <div data-detail-section={id}>
          <div data-ov-part="body" data-height={has}>
            {id} has come{more ? ' with more' : ''}
            <button type="button" onClick={() => {
              release();
              setMore(true);
            }}>Show all</button>
          </div>
        </div>
      );
    },
  };
}

const page = (sections: readonly ReactNode[]) => (
  <DetailPage
    definition={definition}
    params={{ name: 'lathe-4' }}
    source={ready}
    relationships={sections.length === 0 ? undefined : <>{sections}</>}
    renderStrip={(strip) => <div>{strip.header}{strip.panel(<p>from a contributor</p>)}</div>}
  />
);

/** A host section as the page draws it: with a `kind`, one that keeps its place; without, one that is waited for. */
const host = (id: string, kind: string | undefined, children: ReactNode, object = 'one') => (
  <HostSection key={id} id={id} title={`Title of ${id}`} identity={object} keeps={kind === undefined ? undefined : { kind, layout: 'list' }}>{children}</HostSection>
);

/** Whether the text is in a part that is not shown yet (DetailPage.module.css). */
const waits = (text: string) => screen.getByText(text).closest('[data-waiting] [data-late]') !== null;

/** The height the place of a section is kept at (`first`: the one the stylesheet has for a kind never drawn), or none. */
const kept = (kind: string) => {
  const place = document.querySelector<HTMLElement>(`[data-kind="${kind}"]`)!;
  return place.hasAttribute('data-held') ? place.style.getPropertyValue('--_held') || 'first' : undefined;
};

const titled = (id: string) => screen.queryByRole('heading', { name: `Title of ${id}` });

const pass = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
  // jsdom lays nothing out: an element is as high as the test says.
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(() => new DOMRect(0, 0, 0, 0));
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function height(this: Element) {
    return Number(this.getAttribute('data-height') ?? 0);
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a section that is waited for', () => {
  it('holds a contributor\'s card until it has come, on every visit', () => {
    for (const visit of [1, 2]) {
      const section = answer();
      const drawn = render(page([host('quick', undefined, <section.Section id="quick" />)]));
      // The page's own sections are not held.
      expect(waits('north')).toBe(false);
      pass(50);
      expect([visit, waits('from a contributor')]).toEqual([visit, true]);
      section.give(120);
      expect(waits('from a contributor')).toBe(false);
      expect(titled('quick')).toBeNull();
      drawn.unmount();
    }
  });

  it('is waited for no longer than the limit', () => {
    const section = answer();
    render(page([host('quick', undefined, <section.Section id="quick" />)]));
    pass(LATE_SECTIONS_MS - 1);
    expect(waits('from a contributor')).toBe(true);
    pass(1);
    expect(waits('from a contributor')).toBe(false);
  });

  it('is none where the page has no section of the host', () => {
    render(page([]));
    expect(waits('from a contributor')).toBe(false);
  });
});

describe('a section that keeps its place', () => {
  it('of a kind not seen yet keeps none when it comes in time', () => {
    const section = answer();
    render(page([host('usual', 'new a', <section.Section id="usual" />)]));
    pass(50);
    expect(waits('from a contributor')).toBe(true);
    section.give(80);
    expect(waits('from a contributor')).toBe(false);
    expect(kept('new a')).toBeUndefined();
    expect(titled('usual')).toBeNull();
  });

  it('of a kind not seen yet keeps the first height under its title once the limit is over, and the section fills it', () => {
    const section = answer();
    render(page([host('usual', 'new b', <section.Section id="usual" />)]));
    pass(LATE_SECTIONS_MS);
    expect(waits('from a contributor')).toBe(false);
    expect(kept('new b')).toBe('first');
    expect(titled('usual')).toBeVisible();
    section.give(340);
    expect(screen.getByText('usual has come')).toBeInTheDocument();
    expect(kept('new b')).toBe('first');
    expect(titled('usual')).toBeNull();
  });

  /** A visit of an object that draws the section at `height`, and leaves. */
  const visit = (kind: string, height: number | 'nothing', object = 'one') => {
    const section = answer();
    const drawn = render(page([host('seen', kind, <section.Section id="seen" />, object)]));
    pass(50);
    section.give(height);
    drawn.unmount();
  };

  it('has the card at once, under a place of the height the section was drawn at', () => {
    visit('seen a', 150);
    const section = answer();
    render(page([host('seen', 'seen a', <section.Section id="seen" />, 'two')]));
    expect(waits('from a contributor')).toBe(false);
    expect(kept('seen a')).toBe('151px');
    expect(titled('seen')).toBeVisible();
    pass(50);
    section.give(400);
    expect(kept('seen a')).toBe('151px');
    expect(titled('seen')).toBeNull();
  });

  it('takes the height of the object before that of the kind', () => {
    visit('seen b', 150);
    visit('seen b', 400, 'two');
    const drawn = render(page([host('seen', 'seen b', null)]));
    expect(kept('seen b')).toBe('151px');
    drawn.unmount();
    render(page([host('seen', 'seen b', null, 'three')]));
    expect(kept('seen b')).toBe('401px');
  });

  it('gives the section its own height once the person asks it for more', () => {
    visit('seen c', 150);
    const section = answer();
    render(page([host('seen', 'seen c', <section.Section id="seen" />)]));
    pass(50);
    section.give(150);
    act(() => {
      screen.getByRole('button', { name: 'Show all' }).click();
    });
    expect(screen.getByText(/with more/)).toBeInTheDocument();
    expect(kept('seen c')).toBeUndefined();
  });

  it('says there are none in the place of an object that has nothing now, and keeps the others of its kind their place', () => {
    visit('seen d', 300);
    const section = answer();
    const drawn = render(page([host('seen', 'seen d', <section.Section id="seen" />, 'two')]));
    pass(50);
    section.give('nothing');
    expect(screen.getByText('seen: none')).toBeInTheDocument();
    expect(kept('seen d')).toBe('301px');
    drawn.unmount();
    const again = render(page([host('seen', 'seen d', null, 'two')]));
    expect(kept('seen d')).toBeUndefined();
    expect(titled('seen')).toBeNull();
    expect(waits('from a contributor')).toBe(false);
    again.unmount();
    render(page([host('seen', 'seen d', null, 'three')]));
    expect(kept('seen d')).toBe('301px');
  });

  it('keeps none for a kind that has only ever had nothing', () => {
    visit('seen e', 'nothing');
    render(page([host('seen', 'seen e', null, 'two')]));
    expect(kept('seen e')).toBeUndefined();
    expect(waits('from a contributor')).toBe(false);
  });

  it('draws the page no more often for an answer in its place', () => {
    visit('seen f', 150);
    const section = answer();
    let commits = 0;
    const count = () => {
      commits++;
    };

    render(<Profiler id="page" onRender={count}>{page([host('seen', 'seen f', <section.Section id="seen" />)])}</Profiler>);
    pass(50);
    const before = commits;
    section.give(150);
    // The section's own commit, and no other.
    expect(commits).toBe(before + 1);
  });
});
