import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ConflictBanner } from './ConflictBanner';

const names = (id: string): string => id.toUpperCase();

describe('the conflict banner', () => {
  it('draws nothing without conflicts', () => {
    const { container } = render(
      <ConflictBanner conflicts={[]} nameOf={names} onReveal={vi.fn()} onShowAll={vi.fn()} />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it('names three rows as links to them, and the rest as one link that shows only the conflicts', async () => {
    const user = userEvent.setup();
    const onReveal = vi.fn();
    const onShowAll = vi.fn();
    render(
      <ConflictBanner
        conflicts={[
          { chord: 'Mod+J', rows: ['a', 'b', 'c'] },
          { chord: 'Mod+K', rows: ['c', 'd', 'e'] },
        ]}
        nameOf={names}
        onReveal={onReveal}
        onShowAll={onShowAll}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'B' }));
    expect(onReveal).toHaveBeenCalledWith('b');
    expect(screen.queryByRole('button', { name: 'D' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '2 more' }));
    expect(onShowAll).toHaveBeenCalledOnce();
    expect(screen.getByText(/share shortcuts\./u)).toBeVisible();
  });
});
