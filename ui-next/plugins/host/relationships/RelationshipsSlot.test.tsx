import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LateSections } from '../../../page/lateSections';
import { fakeRecorded, incarnate, neighbourhood, node } from '../../../graph/testing';
import { windowGraphOf } from '../graphHost';
import { createRefreshes } from './refreshes';
import { RelationshipsSlot } from './RelationshipsSlot';
import { createSourceDouble, link, REQUEST } from './testing';

// The slot a detail page is given: the section in a boundary of its own, read after the page's first paint, and one section for one object. `useGraphBinding` is a double that says what the test says.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

const ANSWER = neighbourhood([node('widgets', 'alpha', 0), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]);
const OTHER = neighbourhood([node('widgets', 'beta', 0), node('gadgets', 'h', 1)], [link(0, 1, 'uses')]);

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// React starts the lazy import when the second frame commits. Wait for that
// import directly rather than racing a cold module transform against waitFor.
async function paintDetail() {
  await act(async () => {
    vi.advanceTimersToNextFrame();
    vi.advanceTimersToNextFrame();
  });
  await act(async () => {
    await vi.dynamicImportSettled();
  });
}

describe('the slot a detail page is given', () => {
  it('holds what stands under it until it has its answer', async () => {
    const { source, double } = createSourceDouble(ANSWER);
    hub.use = double.use as (binding: unknown) => unknown;
    vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
    render(
      <LateSections>
        <RelationshipsSlot source={source} request={REQUEST} refreshes={createRefreshes()} />
        <div data-late=""><p>under it</p></div>
      </LateSections>,
    );
    expect(screen.getByText('under it').closest('[data-waiting] [data-late]')).not.toBeNull();
    await paintDetail();
    await waitFor(() => {
      expect(screen.getByText('under it').closest('[data-waiting] [data-late]')).toBeNull();
    });
    expect(screen.getByRole('heading', { name: 'Relationships' })).toBeInTheDocument();
  });

  it('is one section for one object: another record of the same name is another section, and binds once', async () => {
    const { source, double, asked } = createSourceDouble(ANSWER);
    hub.use = double.use as (binding: unknown) => unknown;
    const refreshes = createRefreshes();
    vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
    const view = render(<RelationshipsSlot source={source} request={REQUEST} refreshes={refreshes} />);
    expect(asked).toHaveLength(0);
    await paintDetail();
    expect(asked).toHaveLength(1);
    // The binding is made with the authority that is current for the kind, not the one the reference was saved under.
    expect(asked[0]).toMatchObject({ target: { pluginID: 'acme', route: { connection: 'north' }, reference: { address: { authority: 'current' } } }, up: 1, down: 1 });

    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, address: { ...REQUEST.reference.address } } }} refreshes={refreshes} />);
    expect(asked).toHaveLength(1);
    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'two' } }} refreshes={refreshes} />);
    expect(asked).toHaveLength(1);
    await paintDetail();
    expect(asked).toHaveLength(2);
  });

  it('does not start graph reads for a replacement abandoned before its first paint, even with the section loaded', async () => {
    const { source, double, asked } = createSourceDouble(ANSWER);
    hub.use = double.use as (binding: unknown) => unknown;
    const refreshes = createRefreshes();
    const view = render(<RelationshipsSlot source={source} request={REQUEST} refreshes={refreshes} />);
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });

    const resolve = vi.spyOn(source.authority, 'resolve');
    const catalog = vi.spyOn(source, 'catalog');
    const next = { ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'next' } };
    vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
    try {
      view.rerender(<RelationshipsSlot source={source} request={next} refreshes={refreshes} />);
      act(() => {
        vi.advanceTimersToNextFrame();
      });
      view.unmount();
      act(() => {
        vi.advanceTimersToNextFrame();
      });
      expect(resolve).not.toHaveBeenCalled();
      expect(catalog).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
      resolve.mockRestore();
      catalog.mockRestore();
    }
  });

  it('opens only the page’s centre in the Graph page and loses that action without rebinding when recording is withdrawn', async () => {
    const centre = incarnate(node('widgets', 'alpha', 0, 'live', [['bay', 'east']]), 'one');
    const reference = { ...centre.resource.reference, address: { ...centre.resource.reference.address, authority: 'saved' } };
    const request = { ...REQUEST, reference };
    const far = node('gadgets', 'g', 1);
    const linked = { ...far, resource: { ...far.resource, pluginID: 'other', route: { connection: 'south' } } };
    const { source, double, calls } = createSourceDouble(neighbourhood([centre, linked], [link(0, 1, 'uses')]));
    hub.use = double.use as (binding: unknown) => unknown;
    const resolve = vi.spyOn(source.authority, 'resolve');
    const catalog = vi.spyOn(source, 'catalog');
    const connection = { plugin: request.plugin, connection: request.connection };
    const { source: recorded } = fakeRecorded([connection]);
    const open = vi.fn<Parameters<typeof windowGraphOf>[1]>(() => ({ ok: true }) as const);
    const hosts = windowGraphOf({ ...source, recorded: { ...recorded, markNoticed: async () => undefined }, offered: () => true }, open);
    const refreshes = createRefreshes();
    const section = () => (
      <RelationshipsSlot source={hosts.relationships} request={request} refreshes={refreshes} show={hosts.showOf(hosts.getSnapshot(), request.plugin, request.connection)} />
    );

    const user = userEvent.setup();
    const view = render(section());
    await user.click(await screen.findByRole('radio', { name: 'Graph' }));
    await user.click(await screen.findByRole('button', { name: 'Open in Graph' }));
    expect(open).toHaveBeenCalledExactlyOnceWith({ contribution: 'graph', params: { ...connection, resource: addressKey(reference.address) } });

    await recorded.record(connection, false);
    view.rerender(section());
    expect(screen.getByRole('radio', { name: 'Graph' })).toBeChecked();
    expect(screen.queryByRole('button', { name: 'Open in Graph' })).toBeNull();
    expect(resolve).toHaveBeenCalledTimes(1);
    // Once for the page's plugin and once for the other plugin the answer reaches, and no more for the section's staying drawn or the grant going.
    expect(catalog).toHaveBeenCalledTimes(2);
    expect(double.asked).toHaveLength(1);
    expect(double.infos).toHaveLength(1);
    expect(double.refreshed()).toBe(0);
    for (const reads of Object.values(calls)) {
      expect(reads).toHaveLength(0);
    }
  });

  it('draws nothing of the object the page left: the next object is another section, which draws when the host says of its own binding, and what it says is its own', async () => {
    const { source, double } = createSourceDouble(ANSWER);
    // What the host says is of the binding that was asked: the next object's binding says nothing until the host answers it.
    const said = new Map<string | undefined, GraphNeighbourhood | undefined>([[undefined, ANSWER]]);
    hub.use = (binding) => {
      const given = binding as RuntimeApi.GraphBinding | undefined;
      const result = double.use(given);
      return given?.read === 'neighbourhood' ? { ...result, data: said.get(given.request.target.reference?.incarnation) } : result;
    };

    const refreshes = createRefreshes();
    const view = render(<RelationshipsSlot source={source} request={REQUEST} refreshes={refreshes} />);
    expect(await within(await screen.findByRole('list', { name: 'Uses' })).findByText('g')).toBeInTheDocument();

    await act(async () => {
      view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'two' } }} refreshes={refreshes} />);
    });
    expect(screen.queryByRole('list', { name: 'Uses' })).toBeNull();

    await act(async () => {
      said.set('two', OTHER);
      double.say(OTHER);
    });
    const list = await screen.findByRole('list', { name: 'Uses' });
    expect(within(list).getByText('h')).toBeInTheDocument();
    expect(within(list).queryByText('g')).toBeNull();
  });

  it('is the section\'s failure, in its own card with a Retry, when what it draws throws: the page around it stays', async () => {
    const { source } = createSourceDouble(ANSWER);

    hub.use = () => {
      throw new Error('The binding cannot be read.');
    };

    // The boundary reports what it caught to the console, which this test asserts by the exact words of the page.
    const reported = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(
      <div>
        <p>the rest of the page</p>
        <RelationshipsSlot source={source} request={REQUEST} refreshes={createRefreshes()} />
      </div>,
    );

    expect(await screen.findByText('Relationships failed to display.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(screen.getByText('the rest of the page')).toBeInTheDocument();
    expect(reported).toHaveBeenCalled();
    reported.mockRestore();
  });
});
