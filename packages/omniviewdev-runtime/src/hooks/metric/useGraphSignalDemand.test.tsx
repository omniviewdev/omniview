import { StrictMode } from 'react';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  useGraphSignalDemand,
  type GraphSignalDemand,
  type GraphSignalSubject,
} from './useGraphSignalDemand';

const empty: GraphSignalDemand = { subjects: [], measures: [] };
const measures = ['latency'];

function subject(
  id: string,
  connection = 'route-a',
  incarnation = 'instance-1',
): GraphSignalSubject {
  return {
    id,
    resource: {
      pluginID: 'inventory',
      addressKey: id,
      route: { connection },
      reference: {
        address: {
          provider: 'inventory',
          authority: 'account',
          type: 'objects',
          scope: [],
          id: `object-${id}`,
        },
        incarnation,
      },
    },
  };
}

type Props = {
  readonly subjects: readonly GraphSignalSubject[];
  readonly measures: readonly string[] | 'catalog';
  readonly enabled?: boolean;
};

function renderDemand(initialProps: Props, wrapper?: typeof StrictMode) {
  return renderHook(
    ({ subjects, measures, enabled }: Props) => useGraphSignalDemand(subjects, measures, enabled),
    { initialProps, ...(wrapper === undefined ? {} : { wrapper }) },
  );
}

function advance(ms: number): void {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

const idsOf = (demand: GraphSignalDemand): readonly string[] => demand.subjects.map(({ id }) => id);

let visibility: DocumentVisibilityState;
function setVisibility(state: DocumentVisibilityState): void {
  act(() => {
    visibility = state;
    document.dispatchEvent(new Event('visibilitychange'));
  });
}

beforeEach(() => {
  vi.useFakeTimers({ now: 0, toFake: ['Date', 'performance', 'setTimeout', 'clearTimeout'] });
  visibility = 'visible';
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => visibility === 'hidden');
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('what a publication holds', () => {
  it('publishes the latest viewport after 120 ms of quiet', () => {
    const first = { subjects: [subject('first')], measures };
    const latest = { subjects: [subject('latest')], measures };
    const { result, rerender } = renderDemand({ ...first, enabled: true });

    advance(80);
    rerender({ ...latest, enabled: true });
    advance(119);
    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual(latest);
  });

  it('holds only what the latest call named: a node that left the view is not in the next publication', () => {
    const { result, rerender } = renderDemand({
      subjects: [subject('a'), subject('b'), subject('c')],
      measures,
      enabled: true,
    });
    advance(120);
    expect(idsOf(result.current)).toEqual(['a', 'b', 'c']);

    advance(1);
    rerender({ subjects: [subject('c'), subject('d')], measures, enabled: true });
    advance(249);
    expect(idsOf(result.current)).toEqual(['c', 'd']);
  });

  it('selects 256 subjects in id order after removing duplicates', () => {
    const unique = Array.from({ length: 260 }, (_, index) =>
      subject(`node-${String(index).padStart(3, '0')}`),
    );
    const preferred = unique.slice(0, 256);
    const duplicates = [...preferred].reverse().flatMap((member) => [member, subject(member.id)]);
    const { result, rerender } = renderDemand({
      subjects: [...duplicates, ...unique.slice(256)],
      measures,
      enabled: true,
    });

    advance(120);
    expect(result.current).toEqual({ subjects: preferred, measures });
    const published = result.current;
    rerender({ subjects: [...unique], measures: [...measures], enabled: true });
    advance(250);
    expect(result.current).toBe(published);
  });

  it('keeps the first 256 distinct subjects in view, not the 256 with the smallest ids', () => {
    // The caller lists node-256 first and node-000 last. The 257th in view is the one that is left out, although its id sorts first.
    const inView = Array.from({ length: 257 }, (_, index) =>
      subject(`node-${String(256 - index).padStart(3, '0')}`),
    );
    const { result } = renderDemand({ subjects: inView, measures, enabled: true });

    advance(120);
    const ids = idsOf(result.current);
    expect(ids).toHaveLength(256);
    expect(ids).not.toContain('node-000');
    expect(ids[0]).toBe('node-001');
    expect(ids[255]).toBe('node-256');
  });

  it('holds each metric id once, in order, and never the empty id', () => {
    const subjects = [subject('first')];
    const { result } = renderDemand({
      subjects,
      measures: ['throughput', '', 'latency', 'throughput'],
      enabled: true,
    });

    advance(120);
    expect(result.current).toEqual({ subjects, measures: ['latency', 'throughput'] });
  });

  it('asks for nothing when the only metric id is empty', () => {
    const { result } = renderDemand({
      subjects: [subject('first')],
      measures: [''],
      enabled: true,
    });

    expect(vi.getTimerCount()).toBe(0);
    advance(500);
    expect(result.current).toEqual(empty);
  });

  it.each([
    { change: 'route', next: subject('same', 'route-b') },
    { change: 'incarnation', next: subject('same', 'route-a', 'instance-2') },
  ])('publishes a changed $change under the same graph id', ({ next }) => {
    const original = { subjects: [subject('same')], measures };
    const replacement = { subjects: [next], measures };
    const { result, rerender } = renderDemand({ ...original, enabled: true });
    advance(120);
    expect(result.current).toEqual(original);

    rerender({ ...replacement, enabled: true });
    advance(249);
    expect(result.current.subjects).not.toContainEqual(next);
    advance(1);
    expect(result.current).toEqual(replacement);
  });

  it('neither publishes nor arms another timer for a render that asks the same', () => {
    const { result, rerender } = renderDemand({
      subjects: [subject('same')],
      measures,
      enabled: true,
    });
    for (let render = 0; render < 10; render += 1) {
      rerender({ subjects: [subject('same')], measures: [...measures], enabled: true });
    }
    expect(vi.getTimerCount()).toBe(1);

    advance(120);
    const published = result.current;
    expect(idsOf(published)).toEqual(['same']);
    for (let render = 0; render < 10; render += 1) {
      rerender({ subjects: [subject('same')], measures: [...measures], enabled: true });
    }
    expect(vi.getTimerCount()).toBe(0);
    advance(1_000);
    expect(result.current).toBe(published);
  });
});

describe('how often a publication is made', () => {
  it('publishes at 250 ms even when the viewport keeps changing', () => {
    const { result, rerender } = renderDemand({
      subjects: [subject('first')],
      measures,
      enabled: true,
    });
    advance(100);
    rerender({ subjects: [subject('second')], measures, enabled: true });
    advance(100);
    rerender({ subjects: [subject('third')], measures, enabled: true });
    advance(49);
    const latest = { subjects: [subject('latest')], measures: ['throughput'] };
    rerender({ ...latest, enabled: true });

    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual(latest);
  });

  it('keeps at least 250 ms between publications of subject or measure changes', () => {
    const first = { subjects: [subject('first')], measures };
    const expanded = { ...first, subjects: [...first.subjects, subject('second')] };
    const { result, rerender } = renderDemand({ ...first, enabled: true });
    advance(120);
    expect(result.current).toEqual(first);

    advance(1);
    rerender({ ...expanded, enabled: true });
    advance(248);
    expect(result.current).toEqual(first);
    advance(1);
    expect(result.current).toEqual(expanded);

    const updated = { ...expanded, measures: ['throughput'] };
    rerender({ ...updated, enabled: true });
    advance(249);
    expect(result.current.measures).not.toContain('throughput');
    advance(1);
    expect(result.current).toEqual(updated);
  });

  it.each([
    // Never quiet for the 120 ms a publication waits for: only the 250 ms after the first change publishes it.
    { pattern: 'never goes quiet', every: 40, least: 2 },
    // Quiet for just long enough after each change: only the 250 ms between publications holds them back.
    { pattern: 'goes quiet after each change', every: 130, least: 3 },
  ])(
    'publishes at most once per 250 ms, and still publishes, when the viewport $pattern',
    ({ every, least }) => {
      const { result, rerender } = renderDemand({
        subjects: [subject('n-0')],
        measures,
        enabled: true,
      });
      const published: number[] = [];
      let seen = result.current;
      // The fake clock moves a millisecond at a time, so that each publication is seen at the millisecond it was made.
      for (let ms = 1; ms <= 800; ms += 1) {
        if ((ms - 1) % every === every - 1) {
          rerender({ subjects: [subject(`n-${String(ms)}`)], measures, enabled: true });
        }
        advance(1);
        if (result.current !== seen) {
          seen = result.current;
          published.push(ms);
        }
      }

      expect(published.length).toBeGreaterThanOrEqual(least);
      // The change at 0 is published no later than 250 ms after it.
      expect(published[0]).toBeLessThanOrEqual(250);
      for (let index = 1; index < published.length; index += 1) {
        expect((published[index] ?? 0) - (published[index - 1] ?? 0)).toBeGreaterThanOrEqual(250);
      }
    },
  );
});

describe('when nothing is published', () => {
  it.each(['disabled', 'hidden'] as const)('does not publish when mounted %s', (mode) => {
    if (mode === 'hidden') {
      setVisibility('hidden');
    }
    const requested = { subjects: [subject('first')], measures };
    const { result } = renderDemand(
      mode === 'hidden' ? { ...requested, enabled: true } : requested,
    );

    expect(vi.getTimerCount()).toBe(0);
    advance(500);
    expect(result.current).toEqual(empty);
  });

  it.each(['disabled', 'hidden'] as const)(
    'revokes demand when %s and restarts without stale subjects',
    (mode) => {
      const original = { subjects: [subject('same')], measures };
      const queued = { ...original, subjects: [...original.subjects, subject('leaving')] };
      const latest = {
        subjects: [subject('same', 'route-b', 'instance-2')],
        measures: ['throughput'],
      };
      const { result, rerender } = renderDemand({ ...original, enabled: true });
      advance(120);
      expect(result.current).toEqual(original);
      advance(1);
      rerender({ ...queued, enabled: true });
      advance(100);

      if (mode === 'disabled') {
        rerender({ ...queued, enabled: false });
      } else {
        setVisibility('hidden');
      }
      expect(result.current).toEqual(empty);
      expect(vi.getTimerCount()).toBe(0);
      rerender({ ...latest, enabled: mode !== 'disabled' });
      advance(100);
      expect(result.current).toEqual(empty);

      if (mode === 'disabled') {
        rerender({ ...latest, enabled: true });
      } else {
        setVisibility('visible');
      }
      // The old publication was due before the fresh quiet period ends.
      advance(119);
      expect(result.current).toEqual(empty);
      advance(1);
      expect(result.current).toEqual(latest);
    },
  );

  it.each(['subjects', 'measures'] as const)(
    'revokes published demand when %s becomes empty',
    (field) => {
      const original = { subjects: [subject('first')], measures };
      const { result, rerender } = renderDemand({ ...original, enabled: true });
      advance(120);
      expect(result.current).toEqual(original);

      rerender({ ...original, [field]: [], enabled: true });
      expect(result.current).toEqual(empty);
      advance(250);
      expect(result.current).toEqual(empty);
    },
  );

  it('cancels pending work on unmount and gives a new mount only its own demand', () => {
    const old = renderDemand({ subjects: [subject('same')], measures, enabled: true });
    advance(80);
    old.unmount();
    expect(vi.getTimerCount()).toBe(0);

    const latest = {
      subjects: [subject('same', 'route-b', 'instance-2')],
      measures: ['throughput'],
    };
    const { result } = renderDemand({ ...latest, enabled: true });
    advance(119);
    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual(latest);
  });

  it('publishes once under StrictMode, whose effects run twice', () => {
    const demand = { subjects: [subject('same')], measures };
    const { result } = renderDemand({ ...demand, enabled: true }, StrictMode);

    expect(vi.getTimerCount()).toBe(1);
    advance(119);
    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual(demand);
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('discovery', () => {
  it('debounces catalog discovery and stops it when explicit selection is empty', () => {
    const subjects = [subject('first')];
    const catalog = { subjects, measures: 'catalog', enabled: true } as const;
    const { result, rerender } = renderDemand(catalog);
    advance(119);
    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual({ subjects, measures: [] });

    rerender({ ...catalog, subjects: [...subjects, subject('pending')] });
    advance(100);
    rerender({ ...catalog, measures: [] });
    expect(result.current).toEqual(empty);
    advance(250);
    expect(result.current).toEqual(empty);
  });

  it('revokes stale demand when switching between catalog and explicit measures', () => {
    const subjects = [subject('first')];
    const initial = { subjects, measures };
    const catalog = { subjects, measures: 'catalog', enabled: true } as const;
    const { result, rerender } = renderDemand({ ...initial, enabled: true });
    advance(120);
    expect(result.current).toEqual(initial);

    advance(1);
    rerender(catalog);
    expect(result.current).toEqual(empty);
    advance(248);
    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual({ subjects, measures: [] });

    advance(1);
    rerender({ ...catalog, subjects: [...subjects, subject('pending')] });
    advance(150);
    const explicit = { subjects, measures: ['throughput'] };
    rerender({ ...explicit, enabled: true });
    expect(result.current).toEqual(empty);
    // The canceled catalog update would fall before the new quiet period ends.
    advance(119);
    expect(result.current).toEqual(empty);
    advance(1);
    expect(result.current).toEqual(explicit);
  });
});
