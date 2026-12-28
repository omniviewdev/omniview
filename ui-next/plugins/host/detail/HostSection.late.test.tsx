import type {
  DetailPageDefinition,
  DetailSource,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { act, cleanup, render, screen } from '@testing-library/react';
import { Profiler, useSyncExternalStore, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DetailPage } from '../../../page/DetailPage';
import { LATE_SECTIONS_MS, useSectionCome } from '../../../page/lateSections';
import { HostSection } from './HostSection';

// Where an Overview puts what the host and other plugins add to it, and how long it holds it back, over an invented widget page: Findings is waited for, so that a contributor's card under it is not pushed; Relationships is not, and is the last card.

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};
const facts = (id: string, title: string, value: string, placement?: 'aside') => ({
  id,
  kind: 'kv' as const,
  title,
  placement,
  rows: [{ label: 'Value', cell: { kind: 'text' as const, text: value } }],
});
const view = (aside: boolean): DetailView => ({
  state: { role: 'running', label: 'Running' },
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        facts('details', 'Details', 'north'),
        ...(aside ? [facts('beside', 'Beside', 'south', 'aside')] : []),
      ],
    },
  },
});
const sources: Record<'alone' | 'aside', DetailSource> = {
  alone: {
    state: { kind: 'ready' },
    view: view(false),
    refreshing: false,
    refresh: async () => undefined,
  },
  aside: {
    state: { kind: 'ready' },
    view: view(true),
    refreshing: false,
    refresh: async () => undefined,
  },
};

/** A host section that answers when the test says. */
function answer() {
  let said = false;
  const listeners = new Set<() => void>();
  return {
    give: () => {
      act(() => {
        said = true;
        for (const listener of listeners) {
          listener();
        }
      });
    },
    Section: ({ name }: { readonly name: string }) => {
      const has = useSyncExternalStore(
        (listener) => {
          listeners.add(listener);
          return () => listeners.delete(listener);
        },
        () => said,
      );
      useSectionCome(has);
      return has ? <p>{name} has come</p> : null;
    },
  };
}

const host = (id: string, awaited: boolean, children: ReactNode) => (
  <HostSection id={id} title={id} identity="one" awaited={awaited}>
    {children}
  </HostSection>
);

type Drawn = {
  readonly findings?: ReactNode;
  readonly relationships?: ReactNode;
  readonly aside?: boolean;
};
const page = ({ findings, relationships, aside = false }: Drawn) => (
  <DetailPage
    definition={definition}
    params={{ name: 'lathe-4' }}
    source={sources[aside ? 'aside' : 'alone']}
    hostSections={findings && host('findings', true, findings)}
    relationships={relationships && host('relationships', false, relationships)}
    renderStrip={(strip) => (
      <div>
        {strip.header}
        {strip.panel(<p>from a contributor</p>)}
      </div>
    )}
  />
);

/** Whether the text is in a part that is not shown yet (DetailPage.module.css). */
const waits = (text: string) =>
  screen.getByText(text).closest('[data-waiting] [data-late]') !== null;

const follows = (first: string, then: string) =>
  (screen.getByText(first).compareDocumentPosition(screen.getByText(then)) &
    Node.DOCUMENT_POSITION_FOLLOWING) !==
  0;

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
});

describe('a section that is waited for', () => {
  it("holds a contributor's card until it has come, on every visit", () => {
    for (const visit of [1, 2]) {
      const findings = answer();
      const drawn = render(page({ findings: <findings.Section name="findings" /> }));
      // The page's own sections are not held.
      expect(waits('north')).toBe(false);
      pass(50);
      expect([visit, waits('from a contributor')]).toEqual([visit, true]);
      findings.give();
      expect(waits('from a contributor')).toBe(false);
      drawn.unmount();
    }
  });

  it('is waited for no longer than the limit', () => {
    render(page({ findings: <span /> }));
    pass(LATE_SECTIONS_MS - 1);
    expect(waits('from a contributor')).toBe(true);
    pass(1);
    expect(waits('from a contributor')).toBe(false);
  });

  it('is none where the page has no section that answers at once', () => {
    const relationships = answer();
    render(page({ relationships: <relationships.Section name="links" /> }));
    expect(waits('from a contributor')).toBe(false);
  });

  it('draws the page no more often', () => {
    const findings = answer();
    let commits = 0;
    const count = () => {
      commits++;
    };

    render(
      <Profiler id="page" onRender={count}>
        {page({ findings: <findings.Section name="findings" /> })}
      </Profiler>,
    );
    pass(50);
    const before = commits;
    findings.give();
    // The section's own commit, and no other.
    expect(commits).toBe(before + 1);
  });
});

describe('Relationships', () => {
  it.each(['alone', 'aside'] as const)(
    'is the last card of a page, the side sections %s',
    (layout) => {
      const relationships = answer();
      render(
        page({ relationships: <relationships.Section name="links" />, aside: layout === 'aside' }),
      );
      pass(50);
      relationships.give();
      expect(follows('from a contributor', 'links has come')).toBe(true);
      if (layout === 'aside') {
        expect(follows('south', 'links has come')).toBe(true);
      }
    },
  );

  it('is not seen before what stands above it', () => {
    const findings = answer();
    const relationships = answer();
    render(
      page({
        findings: <findings.Section name="findings" />,
        relationships: <relationships.Section name="links" />,
      }),
    );
    pass(50);
    relationships.give();
    expect(waits('links has come')).toBe(true);
    findings.give();
    expect(waits('links has come')).toBe(false);
    expect(waits('from a contributor')).toBe(false);
  });
});
