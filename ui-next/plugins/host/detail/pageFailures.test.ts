import type { MenuAction, MenuItem } from '@omniviewdev/kit';
import { describe, expect, it, vi } from 'vitest';
import { guardCommands, type CommandFailure } from './pageFailures';

// What the host does when a command of a page's header fails (ch16 S75, S85: a failed action of a page is a notice, a refused one is the page's own words): the plugin's `onSelect` is wrapped where the host draws
// the header, so a throw, or a promise that rejects (a plugin's handler is `async` and the contract types it as `() => void`), is reported with what failed and a way to ask again, and never reaches the window's
// error report. A command that works is called through untouched.

const error = new Error('boom');
const reporter = () => vi.fn<CommandFailure>();
const throws = (): void => {
  throw error;
};

/** The action with this ID, wherever it is among the groups and submenus of a menu. */
const actionOf = (items: readonly MenuItem[] | undefined, id: string): MenuAction | undefined => {
  for (const item of items ?? []) {
    if (item.kind === 'action' && item.id === id) {
      return item;
    }

    if (item.kind === 'group' || item.kind === 'submenu') {
      const inner = actionOf(item.items, id);
      if (inner !== undefined) {
        return inner;
      }
    }
  }

  return undefined;
};

const target = (id: string, label: string): MenuAction => ({
  kind: 'action',
  id,
  label,
  onSelect: throws,
});

describe('guardCommands', () => {
  it('leaves nothing alone that is nothing: a page with no commands has none', () => {
    expect(guardCommands(undefined, reporter())).toBeUndefined();
  });

  it('keeps everything a command says but the function that runs it: its words, its glyph, why it cannot run, that it is busy', () => {
    const onSelect = vi.fn();
    const guarded = guardCommands(
      {
        primary: {
          id: 'scale',
          label: 'Scale',
          icon: 'layers',
          onSelect,
          busy: true,
          disabledReason: 'Not now',
        },
      },
      reporter(),
    );
    expect(guarded?.primary).toMatchObject({
      id: 'scale',
      label: 'Scale',
      icon: 'layers',
      busy: true,
      disabledReason: 'Not now',
    });
    expect(guarded?.primary?.onSelect).not.toBe(onSelect);
  });

  it('guards every place a command is: the primary, the secondary ones, the danger one and the overflow menu, with the words of each', () => {
    const failed = reporter();
    const guarded = guardCommands(
      {
        primary: { id: 'a', label: 'A', onSelect: throws },
        secondary: [
          { id: 'b', label: 'B', onSelect: throws },
          { id: 'c', label: 'C', onSelect: throws },
        ],
        danger: { id: 'd', label: 'D', onSelect: throws },
        menu: [{ id: 'e', label: 'E', onSelect: throws, destructive: true, separatorBefore: true }],
      },
      failed,
    );
    guarded?.primary?.onSelect();
    guarded?.secondary?.[0]?.onSelect();
    guarded?.secondary?.[1]?.onSelect();
    guarded?.danger?.onSelect();
    guarded?.menu?.[0]?.onSelect?.();
    expect(failed.mock.calls.map((call) => call[2])).toEqual([
      { id: 'a', label: 'A' },
      { id: 'b', label: 'B' },
      { id: 'c', label: 'C' },
      { id: 'd', label: 'D' },
      { id: 'e', label: 'E' },
    ]);
    expect(guarded?.menu?.[0]).toMatchObject({ destructive: true, separatorBefore: true });
  });

  it('calls a command that works through, once, and reports nothing', () => {
    const onSelect = vi.fn();
    const failed = reporter();
    guardCommands({ primary: { id: 'a', label: 'A', onSelect } }, failed)?.primary?.onSelect();
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(failed).not.toHaveBeenCalled();
  });

  it('reports a command that throws, with the error, what failed and a way to ask again, and does not throw into the click', () => {
    const failed = reporter();
    const guarded = guardCommands(
      { primary: { id: 'a', label: 'Scale', onSelect: throws } },
      failed,
    );
    expect(() => {
      guarded?.primary?.onSelect();
    }).not.toThrow();
    expect(failed).toHaveBeenCalledTimes(1);
    expect(failed.mock.calls[0]?.[0]).toBe(error);
    expect(typeof failed.mock.calls[0]?.[1]).toBe('function');
    expect(failed.mock.calls[0]?.[2]).toEqual({ id: 'a', label: 'Scale' });
  });

  it("reports a command whose promise rejects, once it has: the contract types a handler as returning nothing, and a plugin's is async", async () => {
    const failed = reporter();
    const later: () => void = async () => {
      await Promise.resolve();
      throw error;
    };

    guardCommands(
      { primary: { id: 'a', label: 'Scale', onSelect: later } },
      failed,
    )?.primary?.onSelect();
    expect(failed).not.toHaveBeenCalled();
    await vi.waitFor(() => {
      expect(failed).toHaveBeenCalledTimes(1);
    });
    expect(failed.mock.calls[0]?.[0]).toBe(error);
  });

  it('reports nothing for a promise that resolves', async () => {
    const failed = reporter();
    const fine: () => void = async () => undefined;
    guardCommands(
      { primary: { id: 'a', label: 'Scale', onSelect: fine } },
      failed,
    )?.primary?.onSelect();
    await Promise.resolve();
    await Promise.resolve();
    expect(failed).not.toHaveBeenCalled();
  });

  it('gives a way to ask again that runs the same command again by the same path: a second failure is reported again', () => {
    const failed = reporter();
    const onSelect = vi.fn(throws);
    guardCommands({ primary: { id: 'a', label: 'Scale', onSelect } }, failed)?.primary?.onSelect();
    const retry = failed.mock.calls[0]?.[1];
    retry?.();
    expect(onSelect).toHaveBeenCalledTimes(2);
    expect(failed).toHaveBeenCalledTimes(2);
    expect(failed.mock.calls[1]?.[0]).toBe(error);
  });

  it('does not let a reporter that throws take the click down: a window must not lose its page to its own error report', () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const guarded = guardCommands(
      { primary: { id: 'a', label: 'Scale', onSelect: throws } },
      () => {
        throw new Error('the report failed');
      },
    );
    expect(() => {
      guarded?.primary?.onSelect();
    }).not.toThrow();
    expect(report).toHaveBeenCalledExactlyOnceWith(
      '[page] the report of a failed command failed',
      expect.any(Error),
    );
    report.mockRestore();
  });
});

// A command that acts on one of several targets (action-target-menus): its `menu` holds the plugin's own items, and an overflow entry may hold items instead of a callback. What the host guards is every callback a person can press.
describe('guardCommands, the targets of a command', () => {
  it('guards the action of each target of a command, in groups and submenus at any depth, with the words of that target, and keeps the rest of the menu as it was given', () => {
    const failed = reporter();
    const guarded = guardCommands(
      {
        primary: {
          id: 'open',
          label: 'Open',
          onSelect: throws,
          menu: [
            { kind: 'group', id: 'replicas', label: 'Replicas', items: [target('a', 'replica a')] },
            { kind: 'separator', id: 'rule' },
            {
              kind: 'submenu',
              id: 'more',
              label: 'More',
              icon: 'box',
              items: [{ kind: 'group', id: 'deep', items: [target('b', 'replica b')] }],
            },
          ],
        },
      },
      failed,
    );
    const menu = guarded?.primary?.menu;
    actionOf(menu, 'a')?.onSelect();
    actionOf(menu, 'b')?.onSelect();
    expect(failed.mock.calls.map((call) => call[2])).toEqual([
      { id: 'a', label: 'replica a' },
      { id: 'b', label: 'replica b' },
    ]);
    expect(menu?.map((item) => item.kind)).toEqual(['group', 'separator', 'submenu']);
    expect(menu?.[0]).toMatchObject({ id: 'replicas', label: 'Replicas' });
    expect(menu?.[1]).toEqual({ kind: 'separator', id: 'rule' });
    expect(menu?.[2]).toMatchObject({ id: 'more', label: 'More', icon: 'box' });
  });

  it("guards the targets of a secondary command and of the danger one as it does the primary's", () => {
    const failed = reporter();
    const guarded = guardCommands(
      {
        secondary: [{ id: 's', label: 'S', onSelect: throws, menu: [target('s1', 'one')] }],
        danger: { id: 'd', label: 'D', onSelect: throws, menu: [target('d1', 'two')] },
      },
      failed,
    );
    actionOf(guarded?.secondary?.[0]?.menu, 's1')?.onSelect();
    actionOf(guarded?.danger?.menu, 'd1')?.onSelect();
    expect(failed.mock.calls.map((call) => call[2])).toEqual([
      { id: 's1', label: 'one' },
      { id: 'd1', label: 'two' },
    ]);
  });

  it('reports a target that fails with a way to ask for that same target again', () => {
    const failed = reporter();
    const onSelect = vi.fn(throws);
    const guarded = guardCommands(
      {
        primary: {
          id: 'open',
          label: 'Open',
          onSelect: throws,
          menu: [{ ...target('a', 'replica a'), onSelect }],
        },
      },
      failed,
    );
    actionOf(guarded?.primary?.menu, 'a')?.onSelect();
    failed.mock.calls[0]?.[1]();
    expect(onSelect).toHaveBeenCalledTimes(2);
    expect(failed).toHaveBeenCalledTimes(2);
  });

  it('guards a command that has no menu as before, and leaves it with none', () => {
    const guarded = guardCommands(
      { primary: { id: 'a', label: 'A', onSelect: throws } },
      reporter(),
    );
    expect(guarded?.primary).not.toHaveProperty('menu');
  });

  it('guards an overflow entry that holds items through those items, and leaves it a submenu entry with no callback of its own', () => {
    const failed = reporter();
    const guarded = guardCommands(
      {
        menu: [
          { id: 'copy', label: 'Copy name', onSelect: throws },
          {
            id: 'send',
            label: 'Send to',
            icon: 'external-link',
            separatorBefore: true,
            items: [target('a', 'replica a')],
          },
        ],
      },
      failed,
    );
    const [copy, send] = guarded?.menu ?? [];
    expect(send).toMatchObject({
      id: 'send',
      label: 'Send to',
      icon: 'external-link',
      separatorBefore: true,
    });
    expect(send).not.toHaveProperty('onSelect');
    expect(send?.items?.map((item) => item.id)).toEqual(['a']);
    actionOf(send?.items, 'a')?.onSelect();
    copy?.onSelect?.();
    expect(failed.mock.calls.map((call) => call[2])).toEqual([
      { id: 'a', label: 'replica a' },
      { id: 'copy', label: 'Copy name' },
    ]);
  });
});
