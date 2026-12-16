import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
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
});

describe('the slot a detail page is given', () => {
  it('is one section for one object: another record of the same name is another section, and binds once', async () => {
    const { source, double, asked } = createSourceDouble(ANSWER);
    hub.use = double.use as (binding: unknown) => unknown;
    const refreshes = createRefreshes();
    const view = render(<RelationshipsSlot source={source} request={REQUEST} refreshes={refreshes} />);
    // The section is read after the page's first paint: it is drawn when its code has come.
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // The binding is made with the authority that is current for the kind, not the one the reference was saved under.
    expect(asked[0]).toMatchObject({ target: { pluginID: 'acme', route: { connection: 'north' }, reference: { address: { authority: 'current' } } }, up: 1, down: 1 });

    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, address: { ...REQUEST.reference.address } } }} refreshes={refreshes} />);
    expect(asked).toHaveLength(1);
    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'two' } }} refreshes={refreshes} />);
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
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
