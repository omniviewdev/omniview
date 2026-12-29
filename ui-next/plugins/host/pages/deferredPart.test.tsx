import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import { deferredPart } from './deferredPart';
import { lazyPart } from './lazyPart';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const Words = ({ text }: { readonly text: string }) => <p>{text}</p>;

describe('a component whose code is a part', () => {
  it("is read again by a boundary's Retry, as often as it takes", async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const load = vi
      .fn<() => Promise<{ Words: typeof Words }>>()
      .mockRejectedValueOnce(new Error('chunk not found'))
      .mockRejectedValueOnce(new Error('chunk not found'))
      .mockResolvedValue({ Words });
    const Part = deferredPart(lazyPart(load), (part) => part.Words);
    const user = userEvent.setup();
    render(
      <PlacementBoundary
        placement="test"
        fallback={(retry) => (
          <button type="button" onClick={retry}>
            Retry {load.mock.calls.length}
          </button>
        )}
      >
        <Part text="here" />
      </PlacementBoundary>,
    );
    await user.click(await screen.findByRole('button', { name: 'Retry 1' }));
    await user.click(await screen.findByRole('button', { name: 'Retry 2' }));
    expect(await screen.findByText('here')).toBeInTheDocument();
    expect(load).toHaveBeenCalledTimes(3);
  });

  it('says what stands in its place until its code is here, and nothing once it is', async () => {
    const load = lazyPart(async () => Promise.resolve({ Words }));
    const Part = deferredPart(load, (part) => part.Words, 'Loading');
    const first = render(<Part text="here" />);
    expect(screen.getByText('Loading')).toBeInTheDocument();
    await screen.findByText('here');
    first.unmount();
    render(<Part text="again" />);
    expect(screen.getByText('again')).toBeInTheDocument();
    expect(screen.queryByText('Loading')).toBeNull();
  });
});
