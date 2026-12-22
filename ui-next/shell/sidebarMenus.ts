import type { MenuItem, MenuRadioOption } from '@omniviewdev/kit';
import type { ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import { countValue } from './core/count';

// The collapsed sidebar's menus, as data (a kit `useMenu` definition is a function of these, called when a flyout opens), as `railMenus.ts` is for the rail. A group of the tree is a flyout that lists its
// children: its entries with their glyphs and counts, the current one checked, and its groups as submenus. Choosing an entry says which one, through the same callback as the tree.

/** Whether a node is the entry of the page on screen, or a group that holds it: the collapsed column marks that node. */
export function holdsCurrent(node: ShellTreeNode, current: string | undefined): boolean {
  return current !== undefined && (node.id === current || (node.children?.some((child) => holdsCurrent(child, current)) ?? false));
}

/**
 * The items of a group's flyout: each run of entries is one radio group whose value is the current entry (checked when it is among them), each group a submenu of its own. An exact count is drawn in the
 * kit's count box; an estimate or a count still on its way is not drawn, as the menu has no slot for either.
 */
export function flyoutItems(nodes: readonly ShellTreeNode[], current: string | undefined, choose: (id: string) => void): readonly MenuItem[] {
  const items: MenuItem[] = [];
  let run: MenuRadioOption[] = [];
  const close = () => {
    if (run.length > 0) {
      items.push({ kind: 'radio', id: `entries:${String(items.length)}`, value: current ?? '', options: run, onChange: choose });
      run = [];
    }
  };

  for (const node of nodes) {
    const { count, countApproximate } = countValue(node.count);
    const entry = { id: node.id, label: node.label, icon: node.icon, visual: { visual: node.visual, fallback: node.icon }, ...(count === null || countApproximate ? {} : { count }) };
    if (node.children === undefined) {
      run.push(entry);
    } else {
      close();
      items.push({ kind: 'submenu', ...entry, items: flyoutItems(node.children, current, choose) });
    }
  }

  close();
  return items;
}
