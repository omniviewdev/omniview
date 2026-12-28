import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { QuickViewHeld } from './inspectors';
import { QuickView } from './QuickView';

// The panel of a quick view (LH4c): the page's own primary command is held to the quick view on screen, so a press that finds it replaced or dropped calls nothing; every part of the record reaches the panel.

const view = (live: () => boolean, panel: QuickViewHeld['record']['panel']): QuickViewHeld => ({
  live,
  close: vi.fn(),
  record: { panel, onClose: undefined },
});

afterEach(cleanup);

describe("the quick view's panel", () => {
  it("calls the page's primary command only while its quick view is the one on screen", async () => {
    const onSelect = vi.fn();
    let onScreen = true;
    render(
      <QuickView
        view={view(() => onScreen, { title: 'Widget alpha', primary: { label: 'Open', onSelect } })}
      />,
    );
    const user = userEvent.setup();

    await user.click(screen.getByRole('button', { name: 'Open' }));
    expect(onSelect).toHaveBeenCalledOnce();

    onScreen = false;
    await user.click(screen.getByRole('button', { name: 'Open' }));
    expect(onSelect).toHaveBeenCalledOnce();
  });

  it('draws every part of the record the page gave, and tells the panel why the primary command cannot run and that it is busy', () => {
    render(
      <QuickView
        view={view(() => true, {
          title: 'Widget alpha',
          icon: 'server',
          meta: 'north-1',
          status: { role: 'healthy', label: 'Ready' },
          rows: [{ label: 'ID', value: 'w-1', copyLabel: 'ID' }],
          notice: { tone: 'warning', title: 'Heads up', message: 'Careful.' },
          primary: { label: 'Open', onSelect: vi.fn(), disabledReason: 'No access.', busy: true },
          menu: { id: 'm', key: 'k' },
        })}
      />,
    );

    expect(screen.getByRole('heading', { level: 2, name: 'Widget alpha' })).toBeInTheDocument();
    expect(document.querySelector('[data-ov-glyph="server"]')).not.toBeNull();
    expect(screen.getByText('Ready')).toBeInTheDocument();
    expect(screen.getByText('north-1')).toBeInTheDocument();
    expect(screen.getByText('w-1')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Copy ID' })).toBeInTheDocument();
    expect(screen.getByText('Careful.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'More actions' })).toHaveAttribute(
      'data-ov-menu-key',
      'k',
    );
    const primary = screen.getByRole('button', { name: 'Open' });
    expect(primary).toHaveAttribute('aria-disabled', 'true');
    expect(primary).toHaveAttribute('aria-busy', 'true');
    expect(primary).toHaveAccessibleDescription('No access.');
  });
});
