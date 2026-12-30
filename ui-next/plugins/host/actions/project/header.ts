import { isIconName, type PageHeaderCommands, type PageHeaderMenuItem } from '@omniviewdev/kit';
import { actionFace } from './face';
import { isOfferedToPeople, type ActionItemV1 } from '../types';

const notPending = () => false;
const PENDING_REASON = 'In progress';

/** Merge catalog commands without taking over the owner's command slots or the page's Refresh. */
export function projectHeader(
  own: PageHeaderCommands | undefined,
  items: readonly ActionItemV1[],
  scope: 'type' | 'instance',
  select: (item: ActionItemV1) => void,
  pending: (item: ActionItemV1) => boolean = notPending,
): PageHeaderCommands | undefined {
  if (items.length === 0) {
    return own;
  }

  const candidates = items.filter(
    ({ descriptor }) => descriptor.scope === scope && isOfferedToPeople(descriptor),
  );
  if (candidates.length === 0) {
    return own;
  }

  // Kit may move further secondary commands into overflow. Reserve all of their IDs too.
  const reserved = new Set(['refresh']);
  for (const command of [
    own?.primary,
    own?.danger,
    own?.utility,
    ...(own?.secondary ?? []),
    ...(own?.menu ?? []),
  ]) {
    if (command !== undefined) {
      reserved.add(command.id);
    }
  }

  candidates.sort(
    ({ descriptor: a }, { descriptor: b }) =>
      (a.group ?? '').localeCompare(b.group ?? '') ||
      (a.order ?? 0) - (b.order ?? 0) ||
      a.label.localeCompare(b.label) ||
      a.id.localeCompare(b.id),
  );

  let primary = own?.primary;
  let menu: PageHeaderMenuItem[] | undefined;
  let fallbackMenuIndex = 0;
  for (const item of candidates) {
    const {
      descriptor: { id, icon, effect, presentation },
      disabledReason,
    } = item;
    if (reserved.has(id)) {
      continue;
    }

    reserved.add(id);
    const { label, destructive } = actionFace(item.descriptor);
    const waiting = pending(item);
    const command = {
      id,
      label,
      icon: isIconName(icon) ? icon : undefined,
      onSelect: () => {
        select(item);
      },
    };
    if (
      own?.primary === undefined &&
      presentation?.primary === true &&
      effect !== 'destructive' &&
      (primary === undefined ||
        (primary.disabledReason !== undefined && disabledReason === undefined))
    ) {
      if (primary !== undefined) {
        const { disabledReason: disabled, ...fallback } = primary;
        menu ??= [...(own?.menu ?? [])];
        menu.splice(fallbackMenuIndex, 0, { ...fallback, disabled });
      } else if (disabledReason !== undefined) {
        // Keep the fallback's sorted position if an enabled primary replaces it.
        fallbackMenuIndex = menu?.length ?? own?.menu?.length ?? 0;
      }

      // The button keeps its face and label; the kit marks it aria-busy and the host ignores presses until the run settles.
      primary = { ...command, disabledReason, busy: waiting };
      continue;
    }

    menu ??= [...(own?.menu ?? [])];
    // Kit groups destructive entries last, including the owner's, behind its separator.
    menu.push({
      ...command,
      disabled: disabledReason ?? (waiting ? PENDING_REASON : undefined),
      destructive,
    });
  }

  if (primary === own?.primary && menu === undefined) {
    return own;
  }

  return { ...own, primary, menu: menu ?? own?.menu };
}
