import type { DetailPageDefinition, DetailSource, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { act, cleanup, render, screen } from '@testing-library/react';
import { Profiler, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DetailPage } from '../../page/DetailPage';
import { LATE_SECTIONS_MS, useSectionCome } from '../../page/lateSections';
import { HostSection } from './HostSection';

// What an Overview draws beside its own sections is shown together: the host's sections, which are read after the page's first paint, and what a contributor adds under them, over an invented widget page.

const definition: DetailPageDefinition = { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] };
const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  tabs: { overview: { kind: 'overview', sections: [{ id: 'details', kind: 'kv', title: 'Details', rows: [{ label: 'Site', cell: { kind: 'text', text: 'north' } }] }] } },
};
const ready: DetailSource = { state: { kind: 'ready' }, view, refreshing: false, refresh: async () => undefined };

/** A host section's answer, which the test gives. */
function answer() {
  let come = false;
  const listeners = new Set<() => void>();
  return {
    give: () => {
      act(() => {
        come = true;
        for (const listener of listeners) {
          listener();
        }
      });
    },
    Section: ({ id }: { readonly id: string }) => {
      const has = useSyncExternalStore((listener) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      }, () => come);
      useSectionCome(has);
      return has ? <p>{id} has come</p> : null;
    },
  };
}

const page = (sections: readonly React.ReactNode[]) => (
  <DetailPage
    definition={definition}
    params={{ name: 'lathe-4' }}
    source={ready}
    relationships={sections.length === 0 ? undefined : <>{sections}</>}
    renderStrip={(strip) => <div>{strip.header}{strip.panel(<p>from a contributor</p>)}</div>}
  />
);

const host = (id: string, children: React.ReactNode) => <HostSection key={id} id={id} title={id} identity="one">{children}</HostSection>;

/** Whether the text is in a part that is not shown yet (DetailPage.module.css). */
const waits = (text: string) => screen.getByText(text).closest('[data-waiting] [data-late]') !== null;

const pass = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('what comes late in an Overview', () => {
  it('shows a contributor\'s card with the host\'s sections, once each of them has come, and on the next visit again', () => {
    const first = answer();
    const second = answer();
    const sections = () => [host('first', <first.Section id="first" />), host('second', <second.Section id="second" />)];
    const visit = render(page(sections()));
    // The page's own sections are not held.
    expect(waits('north')).toBe(false);
    expect(waits('from a contributor')).toBe(true);
    pass(50);
    first.give();
    expect(waits('first has come')).toBe(true);
    expect(waits('from a contributor')).toBe(true);
    second.give();
    expect(waits('first has come')).toBe(false);
    expect(waits('second has come')).toBe(false);
    expect(waits('from a contributor')).toBe(false);

    visit.unmount();
    const again = answer();
    render(page([host('first', <again.Section id="first" />)]));
    expect(waits('from a contributor')).toBe(true);
  });

  it('waits no longer than its limit for a section that never answers', () => {
    const silent = answer();
    render(page([host('silent', <silent.Section id="silent" />)]));
    pass(LATE_SECTIONS_MS - 1);
    expect(waits('from a contributor')).toBe(true);
    pass(1);
    expect(waits('from a contributor')).toBe(false);
  });

  it('waits for nothing where the page has no section of the host', () => {
    render(page([]));
    expect(waits('from a contributor')).toBe(false);
  });

  it('draws the page no more often for being shown', () => {
    const only = answer();
    let commits = 0;
    const count = () => {
      commits++;
    };

    render(<Profiler id="page" onRender={count}>{page([host('only', <only.Section id="only" />)])}</Profiler>);
    pass(50);
    const before = commits;
    only.give();
    expect(waits('from a contributor')).toBe(false);
    // The section's own commit, and no other.
    expect(commits).toBe(before + 1);
  });
});
