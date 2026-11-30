import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AdmittedRecord } from './inspectRecord';
import type { QuickViewHeld } from './inspectors';
import { QuickView } from './QuickView';

// The panel of a quick view (LH4c): the page's own primary command is held to the quick view on screen, so a press that finds it replaced or dropped calls nothing.

const view = (live: () => boolean, onSelect: () => void): QuickViewHeld => ({
  live,
  close: vi.fn(),
  record: { title: 'Widget alpha', icon: undefined, meta: undefined, status: undefined, rows: undefined, notice: undefined, primary: { label: 'Open', onSelect, disabledReason: undefined, busy: undefined }, menu: undefined, onClose: undefined } satisfies AdmittedRecord,
});

afterEach(cleanup);

describe('the quick view\'s panel', () => {
  it('calls the page\'s primary command only while its quick view is the one on screen', async () => {
    const onSelect = vi.fn();
    let onScreen = true;
    render(<QuickView view={view(() => onScreen, onSelect)} />);
    const user = userEvent.setup();

    await user.click(screen.getByRole('button', { name: 'Open' }));
    expect(onSelect).toHaveBeenCalledOnce();

    onScreen = false;
    await user.click(screen.getByRole('button', { name: 'Open' }));
    expect(onSelect).toHaveBeenCalledOnce();
  });

  it('asks the held quick view to close when the person presses Close', async () => {
    const held = view(() => true, vi.fn());
    render(<QuickView view={held} />);

    await userEvent.setup().click(screen.getByRole('button', { name: 'Close' }));

    expect(held.close).toHaveBeenCalledOnce();
  });
});
