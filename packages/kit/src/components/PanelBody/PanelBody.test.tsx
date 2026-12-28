import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SectionCard } from '../SectionCard';
import { PanelBody, absent, notKnown, type PanelRead, type Selected } from './PanelBody';

type Pool = { readonly name: string; readonly covered?: readonly string[] };

const AT = '2026-12-27T14:02:00Z';
const read = <T,>(data: T, state: Partial<PanelRead['state']> = {}): PanelRead<T> => ({
  data,
  state: { phase: 'ready', freshness: 'live', coverage: 'complete', asOf: AT, ...state },
});
const nothing = (phase: string, more: Partial<PanelRead['state']> = {}) =>
  read<readonly Pool[] | undefined>(undefined, { phase, asOf: undefined, ...more });
const names = (pools: readonly Pool[]) => pools.map((pool) => pool.name);

const drawn = (
  one: unknown,
  select: (...pools: ReadonlyArray<readonly Pool[]>) => Selected<readonly string[]> = names,
) => (
  <SectionCard title="Limits" meta="Acme Cost" mark={{ icon: 'box' }} rows={5}>
    <PanelBody read={one as PanelRead<readonly Pool[]>} select={select} empty="No limits">
      {(said) => <p>{said.join(', ')}</p>}
    </PanelBody>
  </SectionCard>
);

const body = () => document.querySelector<HTMLElement>('[data-ov-part="body"]')!;
const lane = () => document.querySelector<HTMLElement>('[data-ov-part="lane"]')!;
const unknown = () => screen.queryByRole('img', { name: /^Not known/ });
const readAt = `Read ${new Date(AT).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })}`;

afterEach(() => {
  vi.useRealTimers();
});

describe('PanelBody', () => {
  it('draws what the read says once it is there', () => {
    render(drawn(read([{ name: 'general' }])));
    expect(screen.getByText('general')).toBeTruthy();
    expect(body().textContent).not.toMatch(/Read |Partial/);
  });

  it('is bars named for the panel while nothing has been read, asks the plugin of nothing, and after 5 s says not known', () => {
    vi.useFakeTimers();
    const select = vi.fn<() => readonly string[]>(() => []);
    render(drawn(nothing('loading'), select));
    expect(screen.getByRole('status', { name: 'Loading Limits' })).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(unknown()).toBeTruthy();
    expect(select).not.toHaveBeenCalled();
  });

  it('says there is none for a proven absence and for a live, whole, empty list', () => {
    const { rerender } = render(drawn(read([]), () => absent));
    expect(body().textContent).toBe('—No limits');
    rerender(drawn(read([]), () => []));
    expect(body().textContent).toBe('—No limits');
  });

  it.each([
    ['partial', { coverage: 'partial' }],
    ['cut', { truncated: 'limit' }],
    ['stale', { freshness: 'stale' }],
  ])('says not known, not none, for an empty list of a read that is %s', (_, state) => {
    render(drawn(read([], state), () => []));
    expect(unknown()).toBeTruthy();
    expect(body().textContent).not.toContain('No limits');
  });

  it.each([
    ['an absence', absent],
    ['an empty list', [] as readonly string[]],
  ])('never first draws none from a stale read, also for %s', (_, said) => {
    render(drawn(read([], { freshness: 'stale' }), () => said as Selected<readonly string[]>));
    expect(unknown()).toBeTruthy();
  });

  it.each([
    ['covered', read([{ name: 'a', covered: ['/spec/limits'] }])],
    ['a record read in part', read({ name: 'a', record: { coverage: { kind: 'partial' } } })],
    ['partial', read({ name: 'a' }, { coverage: 'partial' })],
    ['of unknown coverage', read({ name: 'a' }, { coverage: 'unknown' })],
    ['cut', read([{ name: 'a' }], { truncated: 'limit' })],
  ])('believes no absence in a read that is %s', (_, one) => {
    render(drawn(one, () => absent));
    expect(unknown()).toBeTruthy();
    expect(body().textContent).not.toContain('No limits');
  });

  it('keeps a proven none for the data that proved it and for no other', () => {
    const empty: readonly Pool[] = [];
    const { rerender } = render(drawn(read(empty), () => []));
    rerender(drawn(read(empty, { freshness: 'paused' }), () => []));
    expect(body().textContent).toContain('—No limits');
    rerender(drawn(read<readonly Pool[]>([], { freshness: 'stale' }), () => []));
    expect(unknown()).toBeTruthy();
  });

  // The runtime says `unknown` coverage itself, of a failure it saw and of a panel shown again after the hidden pause: that is not partial.
  it('keeps a proven none and marks no list partial while the runtime does not know the coverage', () => {
    const empty: readonly Pool[] = [];
    const { rerender } = render(drawn(read(empty), () => []));
    for (const state of [
      { phase: 'failed', freshness: 'stale', coverage: 'unknown' },
      { phase: 'loading', freshness: 'paused', coverage: 'unknown' },
    ]) {
      rerender(drawn(read(empty, state), () => []));
      expect(body().textContent).toContain('—No limits');
      expect(body().textContent).not.toContain('Partial');
    }

    rerender(drawn(read([{ name: 'general' }], { phase: 'failed', coverage: 'unknown' })));
    expect(body().textContent).toContain(readAt);
    expect(body().textContent).not.toContain('Partial');
  });

  it('draws not known for children that draw an empty list', () => {
    render(
      <SectionCard title="Limits" rows={5}>
        <PanelBody read={read(['a'])} empty="No limits">
          {() => []}
        </PanelBody>
      </SectionCard>,
    );
    expect(unknown()).toBeTruthy();
  });

  it('asks every failed read again from the heading, and says partial beside when it was read', () => {
    const first = vi.fn<() => Promise<void>>(async () => undefined);
    const second = vi.fn<() => Promise<void>>(async () => undefined);
    const data = [{ name: 'a' }];
    const failed = (refresh: () => Promise<void>) => ({
      ...read(data, { phase: 'failed', coverage: 'partial', error: { message: 'x' } }),
      refresh,
    });
    const select = ((a: readonly Pool[], b: readonly Pool[]) => names([...a, ...b])) as unknown as (
      ...pools: ReadonlyArray<readonly Pool[]>
    ) => readonly string[];
    render(drawn([failed(first), failed(second)], select));
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect([first.mock.calls.length, second.mock.calls.length]).toEqual([1, 1]);
    expect(body().textContent).toContain(`${readAt} · Partial`);
  });

  it.each([
    ['not known', nothing('not-found'), 'Not known'],
    [
      'not shared',
      nothing('denied', { error: { message: 'x', reason: 'not_lent' } }),
      'Not shared',
    ],
    [
      'a share that was taken back',
      nothing('denied', { error: { message: 'x', code: 'GRANT_DENIED' } }),
      'Not shared',
    ],
    ['no access', nothing('denied', { error: { message: 'x', code: 'FORBIDDEN' } }), 'No access'],
    ['refused with no reason', nothing('denied'), 'No access'],
  ])('says %s in words beside the glyph', (_, one, words) => {
    render(drawn(one));
    expect(body().textContent).toBe(words);
  });

  it('keeps a none that was proven when the read turns stale or paused, and says when it was read', () => {
    const empty: readonly Pool[] = [];
    const { rerender } = render(drawn(read(empty), () => []));
    for (const freshness of ['paused', 'stale', 'live']) {
      rerender(drawn(read(empty, { freshness }), () => []));
      expect([freshness, body().textContent]).toEqual([
        freshness,
        freshness === 'live' ? '—No limits' : `—No limits${readAt}`,
      ]);
    }
  });

  it.each([
    ['not an object read, whose empty list proves nothing', read({ name: 'a' }), () => []],
    [
      'a value left out of a record, and nothing found',
      read([{ name: 'a', covered: ['/spec/limits'] }]),
      () => [],
    ],
    ['notKnown', read([]), () => notKnown],
    ['undefined', read([]), () => undefined],
    [
      'a select that throws',
      read([]),
      () => {
        throw new Error('a mistake of the plugin');
      },
    ],
  ])('says not known for %s', (_, one, select) => {
    render(drawn(one, select as () => Selected<readonly string[]>));
    expect(unknown()).toBeTruthy();
  });

  it.each([
    [
      'denied',
      { error: { message: 'You may not read NodePools.' } },
      'No access: You may not read NodePools.',
    ],
    ['not-found', {}, 'Not known: It is not there.'],
    ['replaced', {}, 'Not known: It is not there.'],
  ])('takes a filled body away when the read is %s', (phase, more, name) => {
    const { rerender } = render(drawn(read([{ name: 'general' }])));
    rerender(drawn(read([{ name: 'general' }], { phase, ...more })));
    expect(screen.queryByText('general')).toBeNull();
    expect(screen.getByRole('img', { name })).toBeTruthy();
  });

  it.each(['failed', 'unavailable'])(
    'says whose panel did not load when the read is %s with nothing held, and asks again on Retry',
    (phase) => {
      const refresh = vi.fn<() => Promise<void>>(async () => undefined);
      render(drawn({ ...nothing(phase), refresh }));
      expect(body().textContent).toBe('Acme Cost did not load. Retry');
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(refresh).toHaveBeenCalledTimes(1);
    },
  );

  it('keeps what was read when the next read fails, says when it was read, and offers Retry', () => {
    const refresh = vi.fn<() => Promise<void>>(async () => undefined);
    const { rerender } = render(drawn(read([{ name: 'general' }])));
    rerender(
      drawn({
        ...read([{ name: 'general' }], {
          phase: 'failed',
          freshness: 'stale',
          error: { message: 'It broke.' },
        }),
        refresh,
      }),
    );
    expect(screen.getByText('general')).toBeTruthy();
    expect(body().textContent).toContain(readAt);
    // The heading is as it was: what is said of the data stands under it, so that the card stays as high as it is.
    expect(lane().textContent).toBe('LimitsAcme Cost');
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refresh).toHaveBeenCalledTimes(1);
    rerender(drawn(read([{ name: 'general' }])));
    expect(body().textContent).not.toContain('Read ');
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  });

  it.each([
    ['partial', { coverage: 'partial' }, 'Partial'],
    ['cut', { truncated: 'limit' }, 'Partial'],
    ['stale', { freshness: 'stale' }, readAt],
  ])('keeps a mark on a filled body whose read is %s', (_, state, said) => {
    render(drawn(read([{ name: 'general' }], state)));
    expect(screen.getByText('general')).toBeTruthy();
    expect(body().textContent).toContain(said);
  });

  it('waits for every read, asks nothing before all have data, and the worst of them speaks', () => {
    const both = vi.fn<(first: readonly Pool[], second: readonly Pool[]) => readonly string[]>(
      (first, second) => names([...first, ...second]),
    );
    const select = both as unknown as (
      ...pools: ReadonlyArray<readonly Pool[]>
    ) => readonly string[];
    const { rerender } = render(drawn([read([{ name: 'a' }]), nothing('loading')], select));
    expect(screen.getByRole('status', { name: 'Loading Limits' })).toBeTruthy();
    rerender(drawn([nothing('loading'), nothing('denied')], select));
    expect(screen.getByRole('img', { name: /^No access/ })).toBeTruthy();
    expect(both).not.toHaveBeenCalled();
    rerender(drawn([read([{ name: 'a' }]), read([{ name: 'b' }])], select));
    expect(screen.getByText('a, b')).toBeTruthy();
  });

  it.each(['loading', 'idle', 'ready', 'failed', 'denied', 'unavailable', 'not-found', 'replaced'])(
    'is never an empty body while the read is %s',
    (phase) => {
      render(drawn(phase === 'ready' ? read([]) : nothing(phase), () => []));
      expect(
        body().textContent !== '' || body().querySelector('[role="status"], [role="img"]') !== null,
      ).toBe(true);
    },
  );

  it('draws not known for children that draw nothing', () => {
    render(
      <SectionCard title="Limits" rows={5}>
        <PanelBody read={read(['a'])} empty="No limits">
          {() => null}
        </PanelBody>
      </SectionCard>,
    );
    expect(unknown()).toBeTruthy();
  });
});
