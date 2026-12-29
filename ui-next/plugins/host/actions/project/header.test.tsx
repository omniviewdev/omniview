import { MenuHost, PageHeader, type PageHeaderCommands } from '@omniviewdev/kit';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ActionItemV1 } from '../types';
import { projectHeader } from './header';

const popoverRule = document.createElement('style');
beforeAll(() => {
  // jsdom does not apply the browser's :popover-open display rule.
  popoverRule.textContent = '[popover][data-test-popover-open] { display: block !important; }';
  document.head.append(popoverRule);
});
afterAll(() => {
  popoverRule.remove();
});
afterEach(cleanup);

function action(id: string, label: string, options: Partial<ActionDescriptor> = {}): ActionItemV1 {
  const descriptor: ActionDescriptor = {
    id,
    label,
    description: '',
    icon: 'box',
    scope: 'type',
    streaming: false,
    effect: 'write',
    ...options,
  };
  return {
    ref: { action: id, target: { pluginID: 'fixture', route: { connection: 'current' } } },
    descriptor,
  };
}

const openMore = () => {
  fireEvent.click(screen.getByRole('button', { name: 'More actions for Items' }));
  return within(screen.getByRole('menu'));
};

function renderHeader(
  items: readonly ActionItemV1[],
  select: (item: ActionItemV1) => void,
  own?: PageHeaderCommands,
  scope: 'type' | 'instance' = 'type',
) {
  return render(
    <MenuHost>
      <PageHeader title="Items" commands={projectHeader(own, items, scope, select)} />
    </MenuHost>,
  );
}

describe('resource actions in the page header', () => {
  it('uses the primary slot once, sorts overflow, and keeps destructive actions out of the primary slot', () => {
    const remove = action('remove', 'Remove collection', {
      effect: 'destructive',
      presentation: { primary: true },
      order: -100,
    });
    const restore = action('restore', 'Restore collection', {
      group: 'maintenance',
      order: 20,
      presentation: { primary: true },
    });
    const exportItems = action('export', 'Export collection', {
      group: 'data',
      order: 99,
      presentation: { primary: true },
    });
    const inspect = action('inspect', 'Review collection', { group: 'maintenance', order: 10 });
    const hidden = action('hidden', 'Hidden action', {
      hidden: true,
      presentation: { primary: true },
    });
    const callerOnly = action('private', 'Caller-only action', {
      effect: 'read',
      confirmation: { title: 'Proceed?', label: 'Proceed' },
    });
    const instance = action('restart', 'Restart item', {
      scope: 'instance',
      presentation: { primary: true },
    });
    const select = vi.fn();
    renderHeader([remove, restore, instance, exportItems, hidden, callerOnly, inspect], select);

    const primary = screen.getByRole('button', { name: 'Export collection' });
    expect(primary.getAttribute('data-ov-variant')).toBe('primary');
    expect(screen.queryByRole('button', { name: 'Restore collection' })).toBeNull();
    fireEvent.click(primary);
    expect(select).toHaveBeenLastCalledWith(exportItems);

    const menu = openMore();
    expect(menu.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
      'Review collection',
      'Restore collection',
      'Remove collection',
    ]);
    expect(menu.getByRole('separator').nextElementSibling?.textContent).toBe('Remove collection');
    fireEvent.click(menu.getByRole('menuitem', { name: 'Restore collection' }));
    expect(select).toHaveBeenLastCalledWith(restore);
  });

  it('promotes an enabled primary and keeps the unavailable alternative in sorted overflow', () => {
    const inspect = action('inspect', 'Review changes', { order: 10 });
    const apply = {
      ...action('apply', 'Apply changes', { order: 20, presentation: { primary: true } }),
      disabledReason: 'No current representation',
    };
    const compare = action('compare', 'Compare changes', { order: 30 });
    const retry = action('retry', 'Retry changes', { order: 40, presentation: { primary: true } });
    const select = vi.fn();
    renderHeader([retry, compare, apply, inspect], select);

    expect(screen.queryByRole('button', { name: 'Apply changes' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Retry changes' }));
    expect(select).toHaveBeenCalledExactlyOnceWith(retry);

    const menu = openMore();
    expect(menu.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
      'Review changes',
      'Apply changes',
      'Compare changes',
    ]);
    const unavailable = menu.getByRole('menuitem', { name: 'Apply changes' });
    expect(unavailable).toHaveAttribute('aria-disabled', 'true');
    expect(unavailable).toHaveAttribute('aria-description', 'No current representation');
    fireEvent.click(unavailable);
    expect(select).toHaveBeenCalledTimes(1);
  });

  it('preserves local session activation and owner overflow, without repeating a command ID', () => {
    const openSession = vi.fn();
    const chooseReplica = vi.fn();
    const removeLocal = vi.fn();
    const select = vi.fn();
    const exportItem = action('export', 'Export item', {
      scope: 'instance',
      presentation: { primary: true },
    });
    renderHeader(
      [
        action('launch', 'Backend session action', {
          scope: 'instance',
          presentation: { primary: true },
        }),
        action('replicas', 'Backend replicas action', { scope: 'instance' }),
        action('refresh', 'Backend refresh action', { scope: 'instance' }),
        action('list-only', 'List-only action', { presentation: { primary: true } }),
        exportItem,
        exportItem,
      ],
      select,
      {
        primary: { id: 'launch', label: 'Open session', onSelect: openSession },
        menu: [
          {
            id: 'replicas',
            label: 'Choose replica',
            items: [
              { kind: 'action', id: 'replica-1', label: 'Replica one', onSelect: chooseReplica },
            ],
          },
          { id: 'delete', label: 'Remove item', destructive: true, onSelect: removeLocal },
        ],
      },
      'instance',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open session' }));
    expect(openSession).toHaveBeenCalledOnce();
    expect(select).not.toHaveBeenCalled();

    const menu = openMore();
    expect(menu.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
      'Choose replica',
      'Export item',
      'Remove item',
    ]);
    fireEvent.click(menu.getByRole('menuitem', { name: 'Export item' }));
    expect(select).toHaveBeenCalledExactlyOnceWith(exportItem);

    fireEvent.click(openMore().getByRole('menuitem', { name: 'Choose replica' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Replica one' }));
    expect(chooseReplica).toHaveBeenCalledOnce();
  });

  it('shows the unavailable reason without making the action usable', () => {
    const select = vi.fn();
    renderHeader(
      [
        {
          ...action('apply', 'Apply changes', { presentation: { primary: true } }),
          disabledReason: 'No current representation',
        },
      ],
      select,
    );
    const apply = screen.getByRole('button', { name: 'Apply changes' });
    expect(
      screen.getByText('No current representation', { selector: ':not([hidden])' }),
    ).toBeVisible();
    expect(apply).toHaveAccessibleDescription('No current representation');
    expect(apply).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(apply);
    expect(select).not.toHaveBeenCalled();
  });
});
