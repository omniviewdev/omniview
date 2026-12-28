import { act, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import type * as React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { LayoutAnswer } from './layoutClient';
import { runJob, type EngineJob } from './layoutJob';
import { LATE_MS, newPatience, OVERDUE_MS, patientSetter } from './patientSetter';
import type { CanvasNode, GraphCanvasProps } from './types';

/** While `never` is set the page is too busy to finish any transition: each one starts and is never committed. */
const page = vi.hoisted(() => ({ never: false }));
vi.mock('react', async (original) => {
  const react = await original<typeof React>();
  return {
    ...react,
    startTransition: (scope: () => void) => {
      if (!page.never) {
        react.startTransition(scope);
      }
    },
  };
});

const requests = vi.hoisted(
  () => [] as Array<{ readonly job: EngineJob; readonly answer: LayoutAnswer; answered: boolean }>,
);
vi.mock('./layoutClient', () => ({
  layoutEngine: () => ({
    open: () => ({
      request(job: EngineJob, answer: LayoutAnswer) {
        requests.push({ job, answer, answered: false });
        return () => undefined;
      },
    }),
  }),
}));

const pass = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  page.never = false;
  requests.length = 0;
  vi.useFakeTimers({
    toFake: [
      'performance',
      'setTimeout',
      'clearTimeout',
      'requestAnimationFrame',
      'cancelAnimationFrame',
    ],
  });
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('a value that waits for its transition', () => {
  /** What was set outside a transition: the mocked page never commits one. */
  function setter() {
    page.never = true;
    const seen: string[] = [];
    const patience = newPatience();
    const make = () =>
      patientSetter<string>((value) => {
        seen.push(value);
      }, patience);
    return { seen, make, ...make() };
  }

  it('is set outside it when its time is over, the newest one, on the clock of the first', () => {
    const { seen, soon } = setter();
    soon('a');
    vi.advanceTimersByTime(OVERDUE_MS - 50);
    soon('b');
    vi.advanceTimersByTime(49);
    expect(seen).toEqual([]);
    vi.advanceTimersByTime(1);
    expect(seen).toEqual(['b']);
    vi.advanceTimersByTime(LATE_MS);
    expect(seen).toEqual(['b']);
  });

  it('never replaces what was set outside a transition after it, such as a failure', () => {
    const { seen, soon, now } = setter();
    soon('a');
    now('failed');
    vi.advanceTimersByTime(OVERDUE_MS);
    expect(seen).toEqual(['failed']);
  });

  it('stops waiting when it is committed, and not when an older one is', () => {
    const { seen, soon, committed } = setter();
    soon('a');
    soon('b');
    committed('a');
    vi.advanceTimersByTime(OVERDUE_MS);
    expect(seen).toEqual(['b']);

    const other = setter();
    other.soon('a');
    other.committed('a');
    vi.advanceTimersByTime(OVERDUE_MS);
    expect(other.seen).toEqual([]);
  });

  it('is not late while the values before it are committed one after the other, and is once they stop', () => {
    const { seen, soon, committed } = setter();
    soon('0');
    for (let i = 1; i <= 8; i += 1) {
      vi.advanceTimersByTime(50);
      soon(String(i));
      vi.advanceTimersByTime(10);
      committed(String(i - 1));
    }

    expect(seen).toEqual([]);
    vi.advanceTimersByTime(OVERDUE_MS - 1);
    expect(seen).toEqual([]);
    vi.advanceTimersByTime(1);
    expect(seen).toEqual(['8']);
  });

  it('takes the others of its canvas out of transitions for a while', () => {
    const { seen, make, soon } = setter();
    soon('a');
    vi.advanceTimersByTime(OVERDUE_MS);
    const other = make();
    vi.advanceTimersByTime(LATE_MS - 1);
    other.soon('b');
    expect(seen).toEqual(['a', 'b']);
    vi.advanceTimersByTime(1);
    other.soon('c');
    expect(seen).toEqual(['a', 'b']);
  });

  it('sets nothing once it is stopped', () => {
    const { seen, soon, stop } = setter();
    soon('a');
    stop();
    vi.advanceTimersByTime(OVERDUE_MS);
    expect(seen).toEqual([]);
  });
});

describe('GraphCanvas on a page too busy to finish a transition', () => {
  const props = (
    ids: readonly string[],
  ): Extract<GraphCanvasProps, { readonly state: 'ready' }> => ({
    state: 'ready',
    label: 'Busy',
    layout: 'flow',
    kinds: SAMPLE_KINDS,
    nouns: SAMPLE_NOUNS,
    onSelect: vi.fn(),
    centreId: ids[0],
    nodes: ids.map((id): CanvasNode => ({
      id,
      label: id,
      kind: 'application',
      step: 1,
      state: 'present',
      form: 'card',
    })),
    edges: ids
      .slice(1)
      .map((id) => ({ id: `hub>${id}`, from: ids[0]!, to: id, role: 'flow', state: 'present' })),
  });
  const drawn = (root: HTMLElement) =>
    Array.from(
      root.querySelectorAll<HTMLElement>('[data-ov-camera] [data-ov-form][data-ov-id]'),
      ({ dataset }) => dataset.ovId,
    ).sort();
  const answer = () => {
    const entry = requests.find(({ answered }) => !answered)!;
    entry.answered = true;
    act(() => {
      entry.answer.done(runJob(entry.job));
    });
  };

  const settle = () => {
    while (requests.some(({ answered }) => !answered)) {
      answer();
    }
  };

  const modelOf = (job: EngineJob | undefined) =>
    job?.op === 'layout' ? [...job.model.byId.keys()].sort() : undefined;

  it('mounts no drawing with itself, then its body and its first drawing within the wait of one value', () => {
    page.never = true;
    const { container } = render(<GraphCanvas {...props(['hub', 'a'])} />);
    pass(OVERDUE_MS - 1);
    expect(screen.queryByRole('group', { name: 'Busy' })).toBeNull();
    expect(requests).toEqual([]);
    pass(1);
    expect(screen.queryByRole('group', { name: 'Busy' })).not.toBeNull();
    settle();
    expect(drawn(container)).toEqual(['a', 'hub']);
  });

  it('mounts its body with an update that comes before its first run', () => {
    page.never = true;
    const { rerender } = render(<GraphCanvas {...props(['hub', 'a'])} />);
    expect(screen.queryByRole('group', { name: 'Busy' })).toBeNull();
    rerender(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    expect(screen.queryByRole('group', { name: 'Busy' })).not.toBeNull();
  });

  it('measures its box within the wait of one value', () => {
    const reports = new Set<() => void>();
    vi.stubGlobal('ResizeObserver', function ResizeObserver(report: () => void) {
      reports.add(report);
      return {
        observe: () => undefined,
        unobserve: () => undefined,
        disconnect: () => reports.delete(report),
      };
    });
    render(<GraphCanvas {...props(['hub', 'a'])} />);
    page.never = true;
    act(() => {
      for (const report of reports) {
        report();
      }
    });
    expect(screen.queryByRole('toolbar')).toBeNull();
    pass(OVERDUE_MS);
    expect(screen.queryByRole('toolbar')).not.toBeNull();
  });

  it('draws the newest answer once the first has waited its time', () => {
    const { container, rerender } = render(<GraphCanvas {...props(['hub', 'a'])} />);
    settle();
    expect(drawn(container)).toEqual(['a', 'hub']);
    page.never = true;
    rerender(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    answer();
    expect(requests).toHaveLength(3);
    pass(OVERDUE_MS - 50);
    rerender(<GraphCanvas {...props(['hub', 'a', 'c'])} />);
    answer();
    pass(49);
    expect(requests).toHaveLength(4);
    pass(1);
    expect(modelOf(requests.at(-1)?.job)).toEqual(['a', 'c', 'hub']);
    settle();
    expect(drawn(container)).toEqual(['a', 'c', 'hub']);
  });

  it.each([
    ['no banner', undefined],
    ['a banner', <p key="banner">Read at 12:01</p>],
  ])('keeps its transitions after a mount that was in time, with %s', (_, overlay) => {
    const { container, rerender } = render(
      <GraphCanvas {...props(['hub', 'a'])} overlay={overlay} />,
    );
    settle();
    expect(drawn(container)).toEqual(['a', 'hub']);
    pass(OVERDUE_MS + 50);
    page.never = true;
    rerender(<GraphCanvas {...props(['hub', 'a', 'b'])} overlay={overlay} />);
    answer();
    // The shape waits in its transition: its layout is not asked for yet.
    expect(requests).toHaveLength(3);
  });

  it('ignores an older answer that comes after it went, and in StrictMode still draws', () => {
    const { container, rerender, unmount } = render(
      <StrictMode>
        <GraphCanvas {...props(['hub', 'a'])} />
      </StrictMode>,
    );
    settle();
    expect(drawn(container)).toEqual(['a', 'hub']);
    rerender(
      <StrictMode>
        <GraphCanvas {...props(['hub', 'a', 'b'])} />
      </StrictMode>,
    );
    rerender(
      <StrictMode>
        <GraphCanvas {...props(['hub', 'a', 'c'])} />
      </StrictMode>,
    );
    unmount();
    answer();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('leaves no wait behind when it goes', () => {
    const { unmount, rerender } = render(<GraphCanvas {...props(['hub', 'a'])} />);
    settle();
    page.never = true;
    rerender(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    const before = vi.getTimerCount();
    answer();
    expect(vi.getTimerCount()).toBe(before + 1);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('shows a banner without waiting', () => {
    page.never = true;
    render(<GraphCanvas {...props(['hub', 'a'])} overlay={<p>Read at 12:01</p>} />);
    expect(screen.getByText('Read at 12:01')).toBeTruthy();
  });
});
