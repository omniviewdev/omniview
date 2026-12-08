import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { GraphHistoryCompaction } from './GraphHistoryCompaction';

// Compacting is the one thing about the history a person starts: one press, one call, a plain answer about how it went, and the words about what it asks of the disk before it.

afterEach(cleanup);

const roomy = async () => ({ fileBytes: 1_000_000_000, neededBytes: 2_000_000_000, freeBytes: 50_000_000_000, freeKnown: true });

describe('GraphHistoryCompaction', () => {
  it('compacts once when the button is pressed, shows that it is running, and says when it is done', async () => {
    const gate = Promise.withResolvers<void>();
    const compact = vi.fn(async () => gate.promise);
    render(<GraphHistoryCompaction level="h3" compact={compact} cost={roomy} />);

    fireEvent.click(screen.getByRole('button', { name: 'Compact history' }));
    const running = await screen.findByRole('button', { name: 'Compact history' });
    await waitFor(() => {
      expect(running).toHaveAttribute('aria-busy', 'true');
    });
    expect(running).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(running);

    expect(compact).toHaveBeenCalledTimes(1);
    gate.resolve();
    expect(await screen.findByText('The history was compacted.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Compact history' })).not.toHaveAttribute('aria-disabled');
  });

  it('says it could not, and that the history is as it was, when the host refuses', async () => {
    render(<GraphHistoryCompaction level="h3" compact={async () => Promise.reject(new Error('UNAVAILABLE'))} cost={roomy} />);

    fireEvent.click(screen.getByRole('button', { name: 'Compact history' }));

    await waitFor(() => {
      expect(screen.getByText('The history could not be compacted. It is as it was.')).toBeInTheDocument();
    });
  });

  it('says what compacting needs of the disk and what the disk has, from the host’s own figures, and that it can take minutes', async () => {
    render(<GraphHistoryCompaction level="h3" cost={roomy} />);

    expect(await screen.findByText('The history’s file is 1.0 GB. Compacting needs free disk space of up to twice that, 2.0 GB, and can take minutes on a history that large. 50 GB is free on the disk that holds the history.')).toBeInTheDocument();
    expect(screen.queryByText(/Only .* is free/)).not.toBeInTheDocument();
  });

  it('warns when the disk has less free than compacting may need, and still lets a person go on', async () => {
    const compact = vi.fn(async () => undefined);
    const tight = async () => ({ fileBytes: 1_000_000_000, neededBytes: 2_000_000_000, freeBytes: 1_500_000_000, freeKnown: true });
    render(<GraphHistoryCompaction level="h3" compact={compact} cost={tight} />);

    expect(await screen.findByText('Only 1.5 GB is free on the disk that holds the history, and compacting may need up to 2.0 GB. If it runs out of room it stops, and the history is as it was.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Compact history' }));

    expect(compact).toHaveBeenCalledTimes(1);
  });

  it('does not guess the free space of a disk the host could not read', async () => {
    const unread = async () => ({ fileBytes: 1_000_000_000, neededBytes: 2_000_000_000, freeBytes: 0, freeKnown: false });
    render(<GraphHistoryCompaction level="h3" cost={unread} />);

    expect(await screen.findByText(/How much is free on the disk that holds the history is not known\./)).toBeInTheDocument();
    expect(screen.queryByText(/Only .* is free/)).not.toBeInTheDocument();
  });

  it('says what compacting needs in terms of the file when the host cannot read its size, and when there is no file', async () => {
    const { unmount } = render(<GraphHistoryCompaction level="h3" cost={async () => Promise.reject(new Error('UNAVAILABLE'))} />);
    expect(await screen.findByText('Compacting needs free disk space of up to twice the size of the history’s file; the size could not be read.')).toBeInTheDocument();
    unmount();

    render(<GraphHistoryCompaction level="h3" cost={async () => ({ fileBytes: 0, neededBytes: 0, freeBytes: 7_000_000_000, freeKnown: true })} />);
    expect(await screen.findByText('The history has no file yet, so there is nothing to compact.')).toBeInTheDocument();
  });

  it('reads the cost again once the history was compacted, as its file is another size then', async () => {
    const cost = vi.fn(roomy);
    render(<GraphHistoryCompaction level="h3" compact={async () => undefined} cost={cost} />);
    await screen.findByText(/50 GB is free/);

    fireEvent.click(screen.getByRole('button', { name: 'Compact history' }));

    await waitFor(() => {
      expect(cost).toHaveBeenCalledTimes(2);
    });
  });
});
