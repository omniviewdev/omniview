import { isIconName, type PageHeaderCommands, type PageHeaderMenuItem } from '@omniviewdev/kit';
import type { ActionItemV1 } from '../types';

/** Merge catalog commands without taking over the owner's command slots or the page's Refresh. */
export function projectHeader(
  own: PageHeaderCommands | undefined,
  items: readonly ActionItemV1[],
  scope: 'type' | 'instance',
  select: (item: ActionItemV1) => void,
): PageHeaderCommands | undefined {
  if (items.length === 0) {
    return own;
  }

  const candidates = items.filter(({ descriptor }) => descriptor.scope === scope && !descriptor.hidden
    && !(descriptor.effect === 'read' && descriptor.confirmation !== undefined));
  if (candidates.length === 0) {
    return own;
  }

  // Kit may move further secondary commands into overflow. Reserve all of their IDs too.
  const reserved = new Set(['refresh']);
  for (const command of [own?.primary, own?.danger, own?.utility, ...(own?.secondary ?? []), ...(own?.menu ?? [])]) {
    if (command !== undefined) {
      reserved.add(command.id);
    }
  }

  candidates.sort(({ descriptor: a }, { descriptor: b }) =>
    (a.group ?? '').localeCompare(b.group ?? '') || (a.order ?? 0) - (b.order ?? 0)
    || a.label.localeCompare(b.label) || a.id.localeCompare(b.id));

  let primary = own?.primary;
  let menu: PageHeaderMenuItem[] | undefined;
  for (const item of candidates) {
    const { descriptor: { id, label, icon, effect, presentation }, disabledReason } = item;
    if (reserved.has(id)) {
      continue;
    }

    reserved.add(id);
    const command = { id, label, icon: isIconName(icon) ? icon : undefined, onSelect: () => {
      select(item); 
    } };
    if (primary === undefined && presentation?.primary === true && effect !== 'destructive') {
      primary = { ...command, disabledReason };
    } else {
      menu ??= [...(own?.menu ?? [])];
      // Kit groups destructive entries last, including the owner's, behind its separator.
      menu.push({ ...command, disabled: disabledReason, destructive: effect === 'destructive' });
    }
  }

  if (primary === own?.primary && menu === undefined) {
    return own;
  }

  return { ...own, primary, menu: menu ?? own?.menu };
}
