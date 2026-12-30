import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import type * as Detail from './detail';
import { SchemaObjectGate } from './detailGate';

// The chunk of the page fails to load as often as a test says.
const chunk = vi.hoisted(() => ({ lost: 0 }));
vi.mock(
  './detail',
  () =>
    ({
      get SchemaObject() {
        if (chunk.lost > 0) {
          chunk.lost--;
          throw new Error('Failed to fetch dynamically imported module');
        }

        return () => <p>The object</p>;
      },
    }) satisfies Record<keyof typeof Detail, unknown>,
);

// The stand-in page reads none of them.
const props = Object.create(null) as Detail.SchemaObjectProps;

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("the code of the host's page of an object", () => {
  it('is loaded anew by Retry after it failed, and says that it is on its way', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    chunk.lost = 1;
    render(
      <PlacementBoundary
        placement="page"
        fallback={(retry) => (
          <button type="button" onClick={retry}>
            Retry
          </button>
        )}
      >
        <SchemaObjectGate {...props} />
      </PlacementBoundary>,
    );
    expect(screen.getByRole('status', { name: 'Loading the page' })).toHaveAttribute(
      'aria-busy',
      'true',
    );

    await userEvent.click(await screen.findByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('The object')).toBeVisible();
  });
});
