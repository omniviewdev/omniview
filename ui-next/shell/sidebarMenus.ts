import type { MenuItem, MenuRadioOption } from '@omniviewdev/kit';
import type { ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import { countValue } from './core/count';
import type { TreeIntent } from './Tree';

// The collapsed sidebar's menus, as data (a kit `useMenu` definition is a function of these, called when a flyout opens), as `railMenus.ts` is for the rail. A group of the tree is a flyout that lists its
// children: its entries with their glyphs and counts, the current one checked, and its groups as submenus. Choosing an entry says which one, through the same callback as the tree.

/** Whether a node is the entry of the page on screen, or a group that holds it: the collapsed column marks that node. */
export function holdsCurrent(node: ShellTreeNode, current: string | undefined): boolean {
  return (
    current !== undefined &&
    (node.id === current || (node.children?.some((child) => holdsCurrent(child, current)) ?? false))
  );
}

/** The groups a group's flyout can show the entries of (itself and those inside it, each a submenu), sorted as the tree tells its open groups. */
export function flyoutGroups(node: ShellTreeNode, excluded: string | undefined): readonly string[] {
  const groups: string[] = [];
  const visit = (group: ShellTreeNode) => {
    if (group.children !== undefined) {
      if (group.id !== excluded) {
        groups.push(group.id);
      }

      group.children.forEach(visit);
    }
  };

  visit(node);
  return groups.sort();
}

/**
 * The items of a group's flyout: each run of entries is one radio group whose value is the current entry (checked when it is among them), each group a submenu of its own. An exact count is drawn in the
 * kit's count box; an estimate or a count still on its way is not drawn, as the menu has no slot for either.
 */
export function flyoutItems(
  nodes: readonly ShellTreeNode[],
  current: string | undefined,
  choose: (id: string) => void,
  intent: TreeIntent,
): readonly MenuItem[] {
  const items: MenuItem[] = [];
  let run: MenuRadioOption[] = [];
  const close = () => {
    if (run.length > 0) {
      items.push({
        kind: 'radio',
        id: `entries:${String(items.length)}`,
        value: current ?? '',
        options: run,
        onChange: choose,
      });
      run = [];
    }
  };

  for (const node of nodes) {
    const { count, countApproximate } = countValue(node.count);
    const entry = {
      id: node.id,
      label: node.label,
      icon: node.icon,
      ...(node.identity === undefined
        ? { visual: { visual: node.visual, fallback: node.icon } }
        : { identity: node.identity, connected: node.connected }),
      ...(count === null || countApproximate ? {} : { count }),
    };
    if (node.children === undefined) {
      run.push({
        ...entry,
        onIntent: (phase, how) => {
          intent(node.id, phase, how);
        },
      });
    } else {
      close();
      items.push({
        kind: 'submenu',
        ...entry,
        items: flyoutItems(node.children, current, choose, intent),
      });
    }
  }

  close();
  return items;
}
