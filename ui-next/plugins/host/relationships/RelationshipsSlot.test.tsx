import type { GraphHistoryNeighbourhood } from '@omniviewdev/runtime/models';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { createRefreshes } from './refreshes';
import { RelationshipsSlot } from './RelationshipsSlot';
import { createSourceDouble, link, REQUEST } from './testing';

// The slot a detail page is given: the section in a boundary of its own, read after the page's first paint, and one section for one object. The window's sources are a fake hub that answers at once.

const ANSWER = neighbourhood([node('widgets', 'alpha', 0), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]);

afterEach(() => {
  cleanup();
});

/** Lets what an answer that nobody waits for any longer does reach the screen, if it could. */
const settled = async (): Promise<void> => {
  for (let turn = 0; turn < 8; turn += 1) {
    await Promise.resolve();
  }
};

describe('the slot a detail page is given', () => {
  it('is one section for one object: another record of the same name is another section, and reads once', async () => {
    const { source, asked } = createSourceDouble(() => ANSWER);
    const refreshes = createRefreshes();
    const view = render(<RelationshipsSlot source={source} request={REQUEST} refreshes={refreshes} />);
    // The section is read after the page's first paint: it is drawn when its code has come.
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });

    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, address: { ...REQUEST.reference.address } } }} refreshes={refreshes} />);
    expect(asked).toHaveLength(1);
    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'two' } }} refreshes={refreshes} />);
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
  });

  it('draws nothing of an answer for the object the page left, whenever it comes, and what the object the page is at says', async () => {
    const answers = new Map<string, PromiseWithResolvers<GraphHistoryNeighbourhood>>();
    const { source } = createSourceDouble(async (request) => {
      const held = Promise.withResolvers<GraphHistoryNeighbourhood>();
      answers.set(request.target.reference?.address.id ?? '', held);
      return held.promise;
    });
    const refreshes = createRefreshes();
    const view = render(<RelationshipsSlot source={source} request={REQUEST} refreshes={refreshes} />);
    await waitFor(() => {
      expect(answers.has('alpha')).toBe(true);
    });

    view.rerender(<RelationshipsSlot source={source} request={{ ...REQUEST, reference: { address: { ...REQUEST.reference.address, id: 'beta' } } }} refreshes={refreshes} />);
    await waitFor(() => {
      expect(answers.has('beta')).toBe(true);
    });

    // The answer for the object the page left comes after the page moved on.
    answers.get('alpha')?.resolve(neighbourhood([node('widgets', 'alpha', 0), node('gadgets', 'from-alpha', 1)], [link(0, 1, 'uses')]));
    await settled();
    expect(screen.queryByText('from-alpha')).toBeNull();
    answers.get('beta')?.resolve(neighbourhood([node('widgets', 'beta', 0), node('gadgets', 'from-beta', 1)], [link(0, 1, 'uses')]));
    expect(await screen.findByText('from-beta')).toBeInTheDocument();
    expect(screen.queryByText('from-alpha')).toBeNull();
  });

  it('is the section\'s failure, in its own card with a Retry, when what it draws throws: the page around it stays', async () => {
    const { source } = createSourceDouble(() => ANSWER);
    const failing = { ...source, changes: { ...source.changes, onChange: () => {
      throw new Error('The follower cannot be reached.');
    } } };
    // The boundary reports what it caught to the console, which this test asserts by the exact words of the page.
    const reported = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(
      <div>
        <p>the rest of the page</p>
        <RelationshipsSlot source={failing} request={REQUEST} refreshes={createRefreshes()} />
      </div>,
    );

    expect(await screen.findByText('Relationships failed to display.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(screen.getByText('the rest of the page')).toBeInTheDocument();
    expect(reported).toHaveBeenCalled();
    reported.mockRestore();
  });
});
