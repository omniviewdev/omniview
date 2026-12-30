import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../palette/testing';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { NOT_LIVE } from '../../core/history/NotLive';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphDouble, type GraphDouble } from '../../../testing/graphDouble';
import { GraphHistoryCompaction } from './GraphHistoryCompaction';

// What the view binds is what the double of the host says of it (`graph`, made for each test).
const hub = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => hub.use?.(binding),
}));

// Compacting is the one thing about the history a person starts: one press, one call, two numbers beside the button (what it needs and what the disk has free, red when the disk has less), and no sentence on the page. The words are a tip
// and a description; when the disk has less free than compacting may need, a confirm dialog says so when the button is pressed.

beforeAll(installDialog);
let graph: GraphDouble;
beforeEach(() => {
  graph = createGraphDouble();
  hub.use = graph.bindings.use as (binding: unknown) => unknown;
});
afterEach(cleanup);

const roomy = async () => ({
  fileBytes: 1_000_000_000,
  neededBytes: 2_000_000_000,
  freeBytes: 50_000_000_000,
  freeKnown: true,
});
const tight = async () => ({
  fileBytes: 1_000_000_000,
  neededBytes: 2_000_000_000,
  freeBytes: 1_500_000_000,
  freeKnown: true,
});
const cost = (container: HTMLElement) =>
  container.querySelector<HTMLElement>('[data-ov-part="cost"]');

describe('GraphHistoryCompaction', () => {
  it('draws what compacting needs and what the disk has free as two numbers beside the button, and no sentence', async () => {
    const { container } = render(<GraphHistoryCompaction level="h3" cost={roomy} />);

    await waitFor(() => {
      expect(cost(container)).not.toBeNull();
    });
    expect(cost(container)?.textContent).toBe('needs 2.0 GB·50 GB free');
    expect(cost(container)?.getAttribute('data-ov-state')).toBe('enough');
    expect(screen.getByRole('button', { name: 'Compact' })).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Not enough room' })).toBeNull();
    expectNoProse(container);
  });

  it('keeps what the numbers are, and that recording pauses, in the tip and the description of the button', async () => {
    const { container } = render(<GraphHistoryCompaction level="h3" cost={roomy} />);

    await waitFor(() => {
      expect(cost(container)).not.toBeNull();
    });
    const button = screen.getByRole('button', { name: 'Compact' });
    expect(button.getAttribute('data-ov-tip')).toContain('The history’s file is 1.0 GB.');
    expect(button.getAttribute('data-ov-tip')).toContain('recording pauses while it runs');
    expect(button).toHaveAccessibleDescription(/The history’s file is 1\.0 GB\./);
  });

  it('compacts once when the button is pressed, shows that it is running, and marks that it is done', async () => {
    const gate = Promise.withResolvers<void>();
    const compact = vi.fn(async () => gate.promise);
    render(<GraphHistoryCompaction level="h3" compact={compact} cost={roomy} />);

    fireEvent.click(await screen.findByRole('button', { name: 'Compact' }));
    const running = screen.getByRole('button', { name: 'Compact' });
    await waitFor(() => {
      expect(running).toHaveAttribute('aria-busy', 'true');
    });
    expect(running).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(running);

    expect(compact).toHaveBeenCalledTimes(1);
    gate.resolve();
    expect(await screen.findByRole('img', { name: 'Compacted' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Compact' })).not.toHaveAttribute('aria-disabled');
  });

  it('marks a compaction the host refused, says the history is as it was, and offers it again', async () => {
    const compact = vi.fn(async () => Promise.reject(new Error('UNAVAILABLE')));
    const { container } = render(
      <GraphHistoryCompaction level="h3" compact={compact} cost={roomy} />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Compact' }));

    const mark = await screen.findByRole('img', { name: 'Not compacted' });
    expect(mark.getAttribute('data-ov-tip')).toContain('It is as it was.');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expectNoProse(container);
  });

  it('draws the free number red, with its mark, and asks before compacting when the disk has less free than compacting may need', async () => {
    const compact = vi.fn(async () => undefined);
    const { container } = render(
      <GraphHistoryCompaction level="h3" compact={compact} cost={tight} />,
    );

    await waitFor(() => {
      expect(cost(container)?.getAttribute('data-ov-state')).toBe('short');
    });
    expect(screen.getByRole('img', { name: 'Not enough room' })).toBeInTheDocument();
    expectNoProse(container);

    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    const dialog = await screen.findByRole('dialog');
    expect(
      within(dialog).getByText(
        'Only 1.5 GB is free on the disk that holds the history, and compacting may need up to 2.0 GB.',
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText('If it runs out of room it stops, and the history is as it was.'),
    ).toBeInTheDocument();
    expect(compact).not.toHaveBeenCalled();

    // A person who leaves the dialog has compacted nothing; one who goes on has.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(compact).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Compact' }),
    );
    await waitFor(() => {
      expect(compact).toHaveBeenCalledTimes(1);
    });
  });

  it('does not guess the free space or the size of a history the host could not read', async () => {
    const unread = async () => ({
      fileBytes: 1_000_000_000,
      neededBytes: 2_000_000_000,
      freeBytes: 0,
      freeKnown: false,
    });
    const compact = vi.fn(async () => undefined);
    const { container, unmount } = render(
      <GraphHistoryCompaction level="h3" compact={compact} cost={unread} />,
    );

    await waitFor(() => {
      expect(cost(container)?.getAttribute('data-ov-state')).toBe('unknown');
    });
    expect(cost(container)?.textContent).toBe('needs 2.0 GB·? free');
    expect(cost(container)?.getAttribute('data-ov-tip')).toContain(
      'How much is free on the disk that holds the history is not known.',
    );
    expect(container.textContent).not.toMatch(/\b0 B\b/);
    // Not knowing is no reason to refuse: nothing asks first.
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(compact).toHaveBeenCalledTimes(1);
    unmount();

    const { container: other } = render(
      <GraphHistoryCompaction
        level="h3"
        cost={async () => Promise.reject(new Error('UNAVAILABLE'))}
      />,
    );
    await waitFor(() => {
      expect(cost(other)).not.toBeNull();
    });
    expect(cost(other)?.textContent).toBe('needs ?·? free');
    expect(cost(other)?.getAttribute('data-ov-tip')).toContain(
      'The size of the history’s file could not be read.',
    );
  });

  it('has nothing to compact when the history has no file: the button says so and does nothing', async () => {
    const compact = vi.fn(async () => undefined);
    const { container } = render(
      <GraphHistoryCompaction
        level="h3"
        compact={compact}
        cost={async () => ({
          fileBytes: 0,
          neededBytes: 0,
          freeBytes: 7_000_000_000,
          freeKnown: true,
        })}
      />,
    );

    await waitFor(() => {
      expect(cost(container)?.getAttribute('data-ov-state')).toBe('empty');
    });
    const button = screen.getByRole('button', { name: 'Compact' });
    expect(button).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(button);
    expect(compact).not.toHaveBeenCalled();
    expectNoProse(container);
  });

  it('reads the cost again once the history was compacted, as its file is another size then', async () => {
    const read = vi.fn(roomy);
    render(<GraphHistoryCompaction level="h3" compact={async () => undefined} cost={read} />);
    await screen.findByRole('button', { name: 'Compact' });

    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));

    await waitFor(() => {
      expect(read).toHaveBeenCalledTimes(2);
    });
  });
  it('reads the figures on open and again when the host says that what Info says of the history changed, and never by the clock', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'setInterval', 'clearTimeout', 'clearInterval'] });
    try {
      let read = 0;
      const growing = async () => {
        read += 1;
        return {
          fileBytes: read * 1_000_000_000,
          neededBytes: read * 2_000_000_000,
          freeBytes: 50_000_000_000,
          freeKnown: true,
        };
      };

      const { container } = render(<GraphHistoryCompaction level="h3" cost={growing} />);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(cost(container)?.textContent).toBe('needs 2.0 GB·50 GB free');

      await act(async () => {
        await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
      });
      expect(read, 'nothing asks the host by the clock').toBe(1);

      await act(async () => {
        graph.bindings.signal({ data: true });
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(read, 'the size of the history is not what data or the record say').toBe(1);

      await act(async () => {
        graph.bindings.signal({ recording: true });
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(read).toBe(2);
      expect(cost(container)?.textContent).toBe('needs 4.0 GB·50 GB free');

      cleanup();
      expect(graph.bindings.held()).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('GraphHistoryCompaction, when the window is not told of changes', () => {
  it('draws the mark of a page that is not live beside the title, once the window has not been told for a while, and no sentence', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      graph.bindings.live(false);
      const { container } = render(<GraphHistoryCompaction level="h3" cost={roomy} />);
      await waitFor(() => {
        expect(cost(container)).not.toBeNull();
      });
      expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();

      await act(async () => {
        vi.advanceTimersByTime(10_000);
      });
      expect(screen.getByRole('img', { name: NOT_LIVE })).toBeInTheDocument();
      expectNoProse(container);

      await act(async () => {
        graph.bindings.live(true);
      });
      expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});
