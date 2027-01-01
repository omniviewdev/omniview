import { HOST_OWNER, PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import { ChromeItemsProvider } from '../../../shell/chrome/hostItems';
import type { HostOffer } from '../../../shell/chrome/hostBars';
import type { BarFace } from '../../../shell/chrome/itemFace';
import {
  ExtensionAuthority,
  type ExtensionOutlet,
  type ExtensionSource,
} from '../extensions/extensionAuthority';
import { offerBars } from './hostOffers';
import { arrive, GatedBars, pass, StartedBars, stubFrames } from './testing';

// What the window itself offers to its bars stands in them as a plugin's item does, through the same authority, and differs from one in what a person can do to it and what it costs the plugins: no switch takes it away, and it takes no place of theirs.

const STATUS = PLACEMENTS['status-bar'];
const POINT = `${HOST_OWNER}/${STATUS.hostPoint.id}`;
const PLACE = 'chrome/status-bar';

/** An item of the window that shows what the test says. */
function said(face: BarFace<'status-bar'> | null = { text: 'on', icon: 'download' }) {
  let now = face;
  const watching = new Set<(face: BarFace<'status-bar'> | null) => void>();
  const run = vi.fn();
  const item: HostOffer<'status-bar'> = {
    title: 'Beacon',
    watch: (emit, { signal }) => {
      watching.add(emit);
      signal.addEventListener('abort', () => watching.delete(emit), { once: true });
      emit(now);
    },
    run,
  };
  return {
    item,
    run,
    watching,
    say: (next: BarFace<'status-bar'> | null) => {
      now = next;
      for (const emit of [...watching]) {
        emit(next);
      }
    },
  };
}

/** A plugin that offers items at the status bar. */
function peer(id: string, offers: readonly string[]): ExtensionSource {
  return {
    id,
    generation: 'one',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers: offers.map((offer) => ({
        id: offer,
        label: offer,
        kind: 'item',
        protocol: STATUS.hostPoint.protocol,
        requests: [],
      })),
      bindings: offers.map((offer) => ({ offer, target: POINT })),
    }),
  };
}

const OUTLET: ExtensionOutlet = {
  point: POINT,
  owner: HOST_OWNER,
  placement: 'status-bar',
  ready: true,
  visible: true,
  subject: HOST_OWNER,
  visit: {},
  place: PLACE,
  context: { plugin: 'unit' },
};
const shownBy = (authority: ExtensionAuthority): readonly string[] =>
  authority.eligible(authority.setPlacement({}, OUTLET)!).map((binding) => binding.offer);

let authority: ExtensionAuthority;
beforeEach(({ signal }) => {
  authority = new ExtensionAuthority();
  stubFrames(signal);
});
afterEach(() => {
  cleanup();
  authority.dispose();
  vi.unstubAllGlobals();
});

describe('what the window offers to its bars, in the authority', () => {
  it('is there before the switches are told, with every extension off, and when it is named as off', () => {
    authority.dispose();
    authority = new ExtensionAuthority({ awaitSwitches: true });
    offerBars(authority, { status: { beacon: said().item } });
    expect(shownBy(authority)).toEqual(['host/beacon']);

    authority.setSwitches({ enabled: false, disabled: new Set() });
    expect(shownBy(authority)).toEqual(['host/beacon']);

    authority.setSwitches({ enabled: true, disabled: new Set(['host/beacon']) });
    expect(shownBy(authority)).toEqual(['host/beacon']);
  });

  it('takes no place of a plugin, and no number of plugins takes its own', async () => {
    const { contributor, surface } = STATUS.caps;
    const plugins = Array.from({ length: surface + 1 }, (_, i) => peer(`a${String(i)}`, ['x']));
    await authority.replaceSources(plugins);
    const alone = shownBy(authority);
    expect(alone).toHaveLength(surface);

    const keys = Array.from({ length: contributor + 1 }, (_, i) => `beacon${String(i)}`);
    offerBars(authority, { status: Object.fromEntries(keys.map((key) => [key, said().item])) });
    expect(shownBy(authority)).toEqual([...alone, ...keys.map((key) => `host/${key}`)]);

    // First in the bar, it leaves the plugins the places they had.
    authority.setArrangement(PLACE, { order: ['host/beacon0'], hidden: new Set() });
    expect(shownBy(authority)).toEqual([
      'host/beacon0',
      ...alone,
      ...keys.slice(1).map((key) => `host/${key}`),
    ]);
  });

  it('is ordered and hidden by a person, and a hidden one is not watched', async () => {
    await authority.replaceSources([peer('zeta', ['x'])]);
    offerBars(authority, { status: { beacon: said().item } });
    expect(shownBy(authority)).toEqual(['host/beacon', 'zeta/x']);

    authority.setArrangement(PLACE, { order: ['zeta/x'], hidden: new Set() });
    expect(shownBy(authority)).toEqual(['zeta/x', 'host/beacon']);

    authority.setArrangement(PLACE, { order: [], hidden: new Set(['host/beacon']) });
    expect(shownBy(authority)).toEqual(['zeta/x']);
    const lease = authority.setPlacement({}, OUTLET)!;
    const binding = authority.point(POINT).find(({ offer }) => offer === 'host/beacon')!;
    expect(authority.beginDemand(lease, binding)).toBeUndefined();
  });

  it('is in no list of what plugins add', async () => {
    await authority.replaceSources([peer('zeta', ['x'])]);
    offerBars(authority, { status: { beacon: said().item } });
    authority.setPlacement({}, OUTLET);

    const listed = authority.catalogue().points.find(({ point }) => point === POINT)!;
    expect(listed.entries.map(({ offer }) => offer)).toEqual(['zeta/x']);
    const slot = authority.slots().find(({ point }) => point === POINT)!;
    expect(slot.filledBy.map(({ offer }) => offer)).toEqual(['zeta/x']);
  });

  it('is offered while it has something to show, stays when plugins are read again, and goes with the window', async () => {
    const { item, say, watching } = said(null);
    const stop = offerBars(authority, { status: { beacon: item } });
    expect(shownBy(authority)).toEqual([]);

    say({ text: 'on' });
    expect(shownBy(authority)).toEqual(['host/beacon']);
    const [binding] = authority.point(POINT);
    say({ text: 'still on' });
    await authority.replaceSources([peer('zeta', ['x'])]);
    authority.clearSources();
    expect(authority.point(POINT)).toEqual([binding]);
    expect(authority.point(POINT)[0]).toBe(binding);

    say(null);
    expect(shownBy(authority)).toEqual([]);

    say({ text: 'on' });
    stop();
    expect(shownBy(authority)).toEqual([]);
    expect(watching.size).toBe(0);
  });
});

const bar = () => screen.getByRole('contentinfo', { name: 'Status bar' });
const button = (name: RegExp) => within(bar()).queryByRole('button', { name });

describe('what the window offers to its bars, drawn', () => {
  it('shows what it says now, and a press runs it at once, as often as it is pressed', async () => {
    const { item, run, say } = said();
    offerBars(authority, { status: { beacon: item } });
    render(
      <ChromeItemsProvider>
        <StartedBars authority={authority} />
      </ChromeItemsProvider>,
    );
    await arrive(() => button(/Beacon, on/) !== null, 'the item');

    fireEvent.click(button(/Beacon, on/)!);
    fireEvent.click(button(/Beacon, on/)!);
    expect(run).toHaveBeenCalledTimes(2);

    act(() => {
      say({ text: 'later' });
    });
    await arrive(() => button(/Beacon, later/) !== null, 'its next words');
    act(() => {
      say(null);
    });
    await arrive(() => button(/Beacon/) === null, 'the item to go');
  });

  it('is said on the console when it cannot be drawn, and is no fault of an extension', async () => {
    const console_ = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    onTestFinished(() => {
      console_.mockRestore();
    });
    const failed = vi.spyOn(authority.diagnostics, 'failed');
    // What a face has to be is the window's own types' to hold: this one draws nothing that React takes.
    const broken = { text: { not: 'text' } } as unknown as BarFace<'status-bar'>;
    offerBars(authority, { status: { beacon: said(broken).item } });
    render(
      <ChromeItemsProvider>
        <StartedBars authority={authority} />
      </ChromeItemsProvider>,
    );
    const told = () =>
      console_.mock.calls.some(([line]) => String(line).startsWith('[placements]'));
    await arrive(told, 'the console');
    expect(failed).not.toHaveBeenCalled();
  });

  it('is a mark when it has nothing to run', async () => {
    const { item } = said();
    offerBars(authority, { status: { beacon: { ...item, run: undefined } } });
    render(
      <ChromeItemsProvider>
        <StartedBars authority={authority} />
      </ChromeItemsProvider>,
    );
    await arrive(() => within(bar()).queryByText('on') !== null, 'the item');
    expect(button(/Beacon/)).toBeNull();
  });

  it('costs the bar nothing while it has nothing to show, and comes when it has', async () => {
    const { item, say } = said(null);
    offerBars(authority, { status: { beacon: item } });
    render(
      <ChromeItemsProvider>
        <GatedBars authority={authority} />
      </ChromeItemsProvider>,
    );
    await pass();
    expect(within(bar()).queryByRole('toolbar')).toBeNull();

    act(() => {
      say({ text: 'on' });
    });
    await arrive(() => button(/Beacon, on/) !== null, 'the item');
  });
});
