import { describe, expect, it, vi } from 'vitest';
import type { MenuItem } from './items';
import { withheldMenuItems } from './withheld';

const REASON = 'Items may be out of date. Showing the last results received. Refresh to update.';

describe("the items of a row's menu while its rows may be out of date", () => {
  it('keeps every item where it was, unavailable for the reason, and gives none of them anything to run', () => {
    const run = vi.fn();
    const items: readonly MenuItem[] = [
      {
        kind: 'action',
        id: 'edit',
        label: 'Edit',
        icon: 'copy',
        destructive: false,
        onSelect: run,
      },
      { kind: 'separator', id: 'rule' },
      { kind: 'checkbox', id: 'pin', label: 'Pin', checked: true, onChange: run },
      {
        kind: 'radio',
        id: 'sort',
        value: 'a',
        onChange: run,
        options: [
          { id: 'a', label: 'A' },
          { id: 'b', label: 'B', disabled: 'Not here' },
        ],
      },
      {
        kind: 'submenu',
        id: 'more',
        label: 'More',
        items: [{ kind: 'action', id: 'copy', label: 'Copy', onSelect: run }],
      },
      {
        kind: 'group',
        id: 'danger',
        label: 'Danger',
        items: [
          { kind: 'action', id: 'delete', label: 'Delete', destructive: true, onSelect: run },
        ],
      },
    ];
    const held = withheldMenuItems(items, REASON);
    expect(held.map((item) => item.id)).toEqual(['edit', 'rule', 'pin', 'sort', 'more', 'danger']);

    const [edit, separator, pin, sort, more, danger] = held;
    expect(edit).toMatchObject({ kind: 'action', label: 'Edit', icon: 'copy', disabled: REASON });
    expect(separator).toEqual({ kind: 'separator', id: 'rule' });
    expect(pin).toMatchObject({ kind: 'checkbox', checked: true, disabled: REASON });
    expect(sort).toMatchObject({
      kind: 'radio',
      value: 'a',
      options: [
        { id: 'a', disabled: REASON },
        { id: 'b', disabled: REASON },
      ],
    });
    expect(more).toMatchObject({
      kind: 'submenu',
      disabled: REASON,
      items: [{ id: 'copy', disabled: REASON }],
    });
    expect(danger).toMatchObject({
      kind: 'group',
      label: 'Danger',
      items: [{ id: 'delete', destructive: true, disabled: REASON }],
    });

    // Nothing they were given can run, whoever calls it.
    const calls: Array<() => void> = [];
    const collect = (entries: readonly MenuItem[]): void => {
      for (const entry of entries) {
        if (entry.kind === 'action') {
          calls.push(entry.onSelect);
        } else if (entry.kind === 'checkbox') {
          calls.push(() => {
            entry.onChange(false);
          });
        } else if (entry.kind === 'radio') {
          calls.push(() => {
            entry.onChange('b');
          });
        } else if (entry.kind === 'submenu' || entry.kind === 'group') {
          collect(entry.items);
        }
      }
    };

    collect(held);
    // edit, pin, sort, copy and delete
    expect(calls).toHaveLength(5);
    for (const call of calls) {
      call();
    }

    expect(run).not.toHaveBeenCalled();
  });

  it('leaves the items it was given as they were', () => {
    const items: readonly MenuItem[] = [
      { kind: 'action', id: 'edit', label: 'Edit', onSelect: () => undefined },
    ];
    withheldMenuItems(items, REASON);
    expect(items[0]).not.toHaveProperty('disabled');
  });
});
