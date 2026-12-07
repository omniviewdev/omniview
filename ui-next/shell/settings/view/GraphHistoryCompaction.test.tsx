import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { GraphHistoryCompaction } from './GraphHistoryCompaction';

// Compacting is the one thing about the history a person starts: one press, one call, and a plain answer about how it went.

afterEach(cleanup);

describe('GraphHistoryCompaction', () => {
  it('compacts once when the button is pressed, shows that it is running, and says when it is done', async () => {
    const gate = Promise.withResolvers<void>();
    const compact = vi.fn(async () => gate.promise);
    render(<GraphHistoryCompaction level="h3" compact={compact} />);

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
    render(<GraphHistoryCompaction level="h3" compact={async () => Promise.reject(new Error('UNAVAILABLE'))} />);

    fireEvent.click(screen.getByRole('button', { name: 'Compact history' }));

    await waitFor(() => {
      expect(screen.getByText('The history could not be compacted. It is as it was.')).toBeInTheDocument();
    });
  });
});
