import React from 'react';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type * as Runtime from '@omniviewdev/runtime';

import { projectResourceRows } from '../rows';
import { FIXTURE_CONNECTION_ID, FIXTURE_RESOURCE_TYPE, makeHostRecord } from '../testing/fixture';
import { ActionMenuScope, ActionMenuTrigger } from './ActionMenu';

// The menu and its items are real. Native admission begins at the mutation hook.
const mutations = vi.hoisted(() => ({ mutate: vi.fn() }));
vi.mock('@omniviewdev/runtime', async (original) => ({
  ...await original<typeof Runtime>(),
  useResourceMutations: () => ({ mutation: mutations }),
}));
vi.mock('@/providers/BottomDrawer/events', () => ({ bottomDrawerChannel: { emit: vi.fn() } }));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

function showScope(count: number) {
  const rows = projectResourceRows(Array.from({ length: count }, (_, index) => makeHostRecord(index + 1)));
  render(
    <ActionMenuScope actions={{}} plugin="fixture" connection={FIXTURE_CONNECTION_ID} resource={FIXTURE_RESOURCE_TYPE}>
      {rows.map((row) => <ActionMenuTrigger key={row.record.key} row={row} />)}
    </ActionMenuScope>,
  );
  return rows;
}

describe('resource row actions', () => {
  it('hands the exact row to native deletion without an in-page approval', async () => {
    const user = userEvent.setup();
    const rows = showScope(2);
    const triggers = screen.getAllByRole('button', { name: 'Resource actions' });
    expect(triggers).toHaveLength(2);
    // Rows that were never opened mount no popup.
    expect(screen.queryByRole('menuitem')).toBeNull();

    for (const [index, row] of rows.entries()) {
      await user.click(triggers[index]);
      await user.click(await screen.findByRole('menuitem', { name: 'Delete' }));
      expect(mutations.mutate).toHaveBeenCalledTimes(index + 1);
      expect(mutations.mutate).toHaveBeenLastCalledWith({
        route: row.record.route,
        reference: row.record.record.reference,
        operation: 'delete',
        input: { kind: 'null' },
      });
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    }
  });

  it('dismisses the open menu when the page scrolls', async () => {
    const user = userEvent.setup();
    showScope(1);

    await user.click(screen.getByRole('button', { name: 'Resource actions' }));
    expect(await screen.findByRole('menuitem', { name: 'Delete' })).toBeTruthy();

    act(() => {
      window.dispatchEvent(new Event('scroll'));
    });

    await waitFor(() => {
      expect(screen.queryByRole('menuitem', { name: 'Delete' })).toBeNull();
    });
  });

  it('requires the scope that owns the menu', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const [row] = projectResourceRows([makeHostRecord(1)]);

    expect(() => render(<ActionMenuTrigger row={row} />)).toThrow('Resource row actions require ActionMenuScope.');

    error.mockRestore();
  });
});
