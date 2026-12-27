import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { SectionCard } from '../SectionCard';
import { PanelBody, type PanelRead } from './PanelBody';

type Pool = { readonly name: string; readonly covered?: readonly string[] };

const read = <T,>(data: T, state: Partial<PanelRead['state']> = {}): PanelRead<T> => ({ data, state: { phase: 'ready', coverage: 'complete', asOf: '2026-12-27T14:02:00Z', ...state } });
const names = (pools: readonly Pool[]) => pools.map((pool) => pool.name);

const drawn = (one: unknown, select: (...pools: ReadonlyArray<readonly Pool[]>) => readonly string[] | null | undefined = names) => (
  <SectionCard title="Limits" meta="Acme Cost" mark={{ icon: 'box' }} rows={5}>
    <PanelBody read={one as PanelRead<readonly Pool[]>} select={select} empty="No limits">{(said) => <p>{said.join(', ')}</p>}</PanelBody>
  </SectionCard>
);

const body = () => document.querySelector<HTMLElement>('[data-ov-part="body"]')!;
const lane = () => document.querySelector<HTMLElement>('[data-ov-part="lane"]')!;

describe('PanelBody', () => {
  it('draws what the read says once it is there', () => {
    render(drawn(read([{ name: 'general' }])));
    expect(screen.getByText('general')).toBeTruthy();
  });

  it('is bars named for the panel while nothing has been read, and asks the plugin of nothing', () => {
    const select = vi.fn<() => readonly string[]>(() => []);
    render(drawn(read(undefined, { phase: 'loading', asOf: undefined }), select));
    expect(screen.getByRole('status', { name: 'Loading Limits' })).toBeTruthy();
    expect(select).not.toHaveBeenCalled();
  });

  it.each([['an empty list', [] as readonly string[]], ['null', null]])('says there is none for %s of a whole read', (_, none) => {
    render(drawn(read([]), () => none));
    expect(body().textContent).toBe('—No limits');
  });

  it.each([
    ['partial', { coverage: 'partial' }],
    ['of unknown coverage', { coverage: 'unknown' }],
    ['cut', { truncated: 'limit' }],
  ])('says not known, not none, where the read is %s', (_, state) => {
    render(drawn(read([], state), () => []));
    expect(screen.getByRole('img', { name: /^Not known/ })).toBeTruthy();
    expect(body().textContent).not.toContain('No limits');
  });

  it.each([
    ['a value is left out of a record', [{ name: 'a', covered: ['/spec/limits'] }]],
    ['a record was read in part', [{ name: 'a', record: { coverage: { kind: 'partial' } } }]],
  ])('says not known where %s and nothing was found', (_, pools) => {
    render(drawn(read(pools), () => []));
    expect(screen.getByRole('img', { name: /^Not known/ })).toBeTruthy();
  });

  it('says not known where the plugin answers undefined', () => {
    render(drawn(read([]), () => undefined));
    expect(screen.getByRole('img', { name: /^Not known/ })).toBeTruthy();
  });

  it.each([
    ['denied', { phase: 'denied', error: { message: 'You may not read NodePools.' } }, 'Not shared: You may not read NodePools.'],
    ['not found', { phase: 'not-found' }, 'Not known: It is not there.'],
    ['unavailable', { phase: 'unavailable', error: { message: 'The cluster cannot be reached.' } }, 'Not known: The cluster cannot be reached.'],
  ])('draws a %s read as its picture with the reason in its name, never as none', (_, state, name) => {
    render(drawn(read(undefined, { ...state, asOf: undefined })));
    expect(screen.getByRole('img', { name })).toBeTruthy();
  });

  it('says whose panel did not load, and asks again on Retry', () => {
    const refresh = vi.fn<() => void>();
    render(drawn({ ...read(undefined, { phase: 'failed', asOf: undefined }), refresh }));
    expect(body().textContent).toBe('Acme Cost did not load. Retry');
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('keeps what was read when the next read fails, and says in the heading when it was read', () => {
    const { rerender } = render(drawn(read([{ name: 'general' }])));
    rerender(drawn(read([{ name: 'general' }], { phase: 'failed', freshness: 'stale', error: { message: 'It broke.' } })));
    expect(screen.getByText('general')).toBeTruthy();
    const at = new Date('2026-12-27T14:02:00Z').toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
    expect(lane().textContent).toContain(`Read ${at}`);
    rerender(drawn(read([{ name: 'general' }])));
    expect(lane().textContent).not.toContain('Read ');
  });

  it('waits for every read, and the worst of them speaks', () => {
    const waiting = read(undefined, { phase: 'loading', asOf: undefined });
    const both = (first: readonly Pool[], second: readonly Pool[]) => names([...first, ...second]);
    const { rerender } = render(drawn([read([{ name: 'a' }]), waiting], both));
    expect(screen.getByRole('status', { name: 'Loading Limits' })).toBeTruthy();
    rerender(drawn([waiting, read(undefined, { phase: 'denied', asOf: undefined })], both));
    expect(screen.getByRole('img', { name: /^Not shared/ })).toBeTruthy();
    rerender(drawn([read([{ name: 'a' }]), read([{ name: 'b' }])], both));
    expect(screen.getByText('a, b')).toBeTruthy();
  });

  it('takes what is linked as a read: its rows when ready, not known or not shared otherwise', () => {
    const linked = (value: Record<string, unknown>) => (
      <SectionCard title="NodeClaim" rows={5}>
        <PanelBody read={value as PanelRead<readonly string[]>} empty="No NodeClaim">{(rows) => <p>{rows.join()}</p>}</PanelBody>
      </SectionCard>
    );
    const { rerender } = render(linked({ state: 'ready', rows: ['claim-a'], coverage: { partial: false }, truncated: false }));
    expect(screen.getByText('claim-a')).toBeTruthy();
    rerender(linked({ state: 'ready', rows: [], coverage: { partial: false }, truncated: false }));
    expect(body().textContent).toBe('—No NodeClaim');
    rerender(linked({ state: 'ready', rows: [], coverage: { partial: true }, truncated: false }));
    expect(screen.getByRole('img', { name: /^Not known/ })).toBeTruthy();
    rerender(linked({ state: 'ready', rows: [], coverage: { partial: false }, truncated: false, notLent: ['nodeclaims'] }));
    expect(screen.getByRole('img', { name: /^Not shared/ })).toBeTruthy();
    rerender(linked({ state: 'not-recorded' }));
    expect(screen.getByRole('img', { name: /^Not known/ })).toBeTruthy();
  });

  it.each(['loading', 'idle', 'ready', 'failed', 'denied', 'unavailable', 'not-found', 'replaced'])('is never an empty body while the read is %s', (phase) => {
    render(drawn(read(phase === 'ready' ? [] : undefined, { phase, asOf: phase === 'ready' ? '2026-12-27T14:02:00Z' : undefined }), () => []));
    expect(body().textContent !== '' || body().querySelector('[role="status"], [role="img"]') !== null).toBe(true);
  });

  it('draws not known for children that draw nothing', () => {
    render(
      <SectionCard title="Limits" rows={5}>
        <PanelBody read={read(['a'])} empty="No limits">{() => null}</PanelBody>
      </SectionCard>,
    );
    expect(screen.getByRole('img', { name: /^Not known/ })).toBeTruthy();
  });
});
