import { act, fireEvent, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { mount, teardown } from '../testing';

afterEach(teardown);

// A page that suspends is held back by React for up to 300 ms after its fallback.
it('draws a page with code of its own in the press that opens it, once Settings is open', async () => {
  await mount({ keymap: true });
  await act(async () => vi.dynamicImportSettled());

  fireEvent.click(screen.getByRole('treeitem', { name: 'Keymap' }));

  expect(screen.getByRole('tree', { name: 'Keymap' })).toBeInTheDocument();
});
