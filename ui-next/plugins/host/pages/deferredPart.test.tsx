import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PlacementReportContext } from '../../../page/PlacementBoundary';
import { deferredPart, PartBoundary } from './deferredPart';
import { lazyPart } from './lazyPart';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const Words = ({ text }: { readonly text: string }) => <p>{text}</p>;
const Page = () => (
  <>
    <button type="button" disabled>
      Not now
    </button>
    <input aria-label="Search" />
  </>
);

/** A window whose page cannot be loaded `times` times. */
function lost(times: number, page: () => ReactNode = Page) {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  const load = vi.fn<() => Promise<{ Page: () => ReactNode }>>().mockResolvedValue({ Page: page });
  for (let time = 0; time < times; time += 1) {
    load.mockRejectedValueOnce(new Error('chunk not found'));
  }

  const Part = deferredPart(lazyPart(load), (part) => part.Page);
  const report = vi.fn();
  render(
    <PlacementReportContext value={report}>
      <button type="button">Elsewhere</button>
      <div data-testid="place">
        <PartBoundary
          placement="test"
          fallback={(retry) => (
            <p>
              <button type="button" onClick={retry}>
                Retry {load.mock.calls.length}
              </button>
            </p>
          )}
        >
          <Part />
        </PartBoundary>
      </div>
    </PlacementReportContext>,
  );
  return { load, report };
}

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
      <PartBoundary
        placement="test"
        fallback={(retry) => (
          <button type="button" onClick={retry}>
            Retry {load.mock.calls.length}
          </button>
        )}
      >
        <Part text="here" />
      </PartBoundary>,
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

  it('keeps the place of somebody at the keyboard: on the next Retry, then on the page', async () => {
    lost(2);
    const user = userEvent.setup();
    const retry = await screen.findByRole('button', { name: 'Retry 1' });
    // What fails by itself takes the focus from nobody.
    expect(document.body).toHaveFocus();
    retry.focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('button', { name: 'Retry 2' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('textbox', { name: 'Search' })).toHaveFocus();
  });

  it('goes to the place of a page without a control, for as long as it is there', async () => {
    lost(1, () => 'No problems');
    const user = userEvent.setup();
    (await screen.findByRole('button', { name: 'Retry 1' })).focus();
    await user.keyboard('{Enter}');
    await screen.findByText('No problems');
    const place = screen.getByTestId('place');
    expect(place).toHaveFocus();
    await user.tab({ shift: true });
    expect(screen.getByRole('button', { name: 'Elsewhere' })).toHaveFocus();
    expect(place).not.toHaveAttribute('tabindex');
  });

  it('leaves somebody who went elsewhere there, and a press that took no focus without one', async () => {
    lost(2);
    const retry = await screen.findByRole('button', { name: 'Retry 1' });
    // As WebKit does it.
    fireEvent.click(retry);
    const next = await screen.findByRole('button', { name: 'Retry 2' });
    expect(document.body).toHaveFocus();
    next.focus();
    fireEvent.click(next);
    screen.getByRole('button', { name: 'Elsewhere' }).focus();
    await screen.findByRole('textbox', { name: 'Search' });
    expect(screen.getByRole('button', { name: 'Elsewhere' })).toHaveFocus();
  });

  it('reports each failure to the window', async () => {
    const { report } = lost(1);
    await screen.findByRole('button', { name: 'Retry 1' });
    expect(report).toHaveBeenCalledOnce();
  });
});
