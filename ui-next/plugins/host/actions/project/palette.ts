import { previewLabel } from './face';
import type { PaletteCandidate, PaletteScope } from '../../../../shell';
import { kindOfPrefix } from '../../../../shell/core/palette';
import { needsParameters } from '../../../../shell/core/actions/parameters';
import { canPreview, isHostActionID, isOfferedToPeople, type ActionItemV1 } from '../types';
import { compareText } from '../../../../shell/core/values';

export const RUN_PALETTE_ACTION = 'host.action.run';
/** Opens the parameters dialog of an action that declares a dry run, with its preview started. The argument is the row's, as `RUN_PALETTE_ACTION`'s is. */
export const PREVIEW_PALETTE_ACTION = 'host.action.preview';
/** Accepts the chord an action suggests, as the row's Accept asks. The argument is the row's, as `RUN_PALETTE_ACTION`'s is. */
export const ACCEPT_PALETTE_ACTION = 'host.action.accept';

const contexts = {
  plugin: 'Plugin',
  connection: 'Connection',
  type: 'Resource type',
  instance: 'Focused resource',
} as const;

function offered(
  { descriptor, ref: { target } }: ActionItemV1,
  { kind, plugin, chips }: PaletteScope,
): boolean {
  if ((kind !== 'all' && kind !== 'commands') || (plugin !== null && target.pluginID !== plugin)) {
    return false;
  }

  const { presentation, scope } = descriptor;
  if (
    !isOfferedToPeople(descriptor) ||
    !(presentation?.palette ?? (scope === 'type' || scope === 'connection'))
  ) {
    return false;
  }

  const address = target.reference?.address;
  return chips.every((chip) => {
    switch (chip.kind) {
      case 'plugin':
        return target.pluginID === chip.id;
      case 'scope':
        return target.route.connection === chip.id;
      case 'type':
        return (address?.type ?? target.typeTarget?.type) === chip.id;
      case 'resource':
        return address?.id === chip.id;
    }
  });
}

function byDimension(left: readonly string[], right: readonly string[]): number {
  return compareText(left[0], right[0]);
}

/** Qualified by target, not display words or generation, so refresh preserves the focused row. */
function qualifiedId({ ref: { action, target }, descriptor: { scope } }: ActionItemV1): string {
  const parts: unknown[] = [target.pluginID, target.route.connection, scope, action];
  if (target.reference) {
    const { address, incarnation } = target.reference;
    parts.push(
      address.provider,
      address.authority,
      address.type,
      address.id,
      incarnation ?? '',
      address.scope.map(({ dimension, value }) => [dimension, value]).sort(byDimension),
    );
  } else if (target.typeTarget) {
    const { provider, authority, type, scope: constraints } = target.typeTarget;
    parts.push(
      provider,
      authority,
      type,
      constraints
        .map((entry) =>
          entry.match === 'any'
            ? [entry.dimension, 'any']
            : [entry.dimension, 'oneOf', ...entry.values.slice().sort()],
        )
        .sort(byDimension),
    );
  }

  return `action:${JSON.stringify(parts)}`;
}

/**
 * The host's actions first, then each plugin's together, in the order the plugin first appears. An `order` is a plugin's own, so it places an action only among those of
 * the same owner; a row carries none, and rows of equal score keep this order, after the host's commands.
 */
function byOwner(items: readonly ActionItemV1[]): ActionItemV1[] {
  const owners = new Map<string, number>();
  return items
    .map((item) => {
      const {
        action,
        target: { pluginID },
      } = item.ref;
      let owner = isHostActionID(action) ? 0 : owners.get(pluginID);
      if (owner === undefined) {
        owner = owners.size + 1;
        owners.set(pluginID, owner);
      }

      return { item, owner };
    })
    .sort(
      (a, b) =>
        a.owner - b.owner || (a.item.descriptor.order ?? 0) - (b.item.descriptor.order ?? 0),
    )
    .map(({ item }) => item);
}

/** Project only currently eligible host items. Descriptor keybinding suggestions are not active shortcuts. */
export function projectPalette(
  items: readonly ActionItemV1[],
  scope: PaletteScope,
  receipts: Pick<WeakMap<ActionItemV1, number>, 'get'>,
  shortcuts?: ReadonlyMap<ActionItemV1, string>,
  suggestions?: ReadonlyMap<ActionItemV1, string>,
): PaletteCandidate[] {
  const rows: PaletteCandidate[] = [];
  for (const item of byOwner(items.filter((one) => offered(one, scope)))) {
    const receipt = receipts.get(item);
    if (receipt === undefined) {
      continue;
    }

    const id = qualifiedId(item);
    const { label, scope: level, description, keywords, icon, effect } = item.descriptor;
    // A keyword is one word (the host admits no other), so a space keeps each apart: the matcher ranks a whole one as a name of the row, below an exact title, and
    // draws none. A word that starts as a prefix the palette reads names nothing.
    const words = keywords?.filter((word) => kindOfPrefix(word.charAt(0)) === undefined);
    const named =
      words === undefined || words.length === 0
        ? undefined
        : { aliases: words.join(' '), aliasesYield: true };
    rows.push({
      id,
      kind: 'command',
      noun: 'Action',
      title: label,
      context: contexts[level],
      keywords: description,
      ...named,
      icon,
      tone: effect === 'destructive' ? 'red' : undefined,
      unavailable: item.disabledReason,
      shortcut: shortcuts?.get(item),
      suggestion:
        suggestions?.has(item) === true
          ? {
              chord: suggestions.get(item) ?? '',
              accept: { id: ACCEPT_PALETTE_ACTION, arg: [id, receipt] },
            }
          : undefined,
      command: { id: RUN_PALETTE_ACTION, arg: [id, receipt], requireReselection: true },
    });
    // With no parameters the action runs without a dialog, so a second row opens one to preview in.
    if (canPreview(item) && !needsParameters(item.descriptor)) {
      rows.push({
        id: `${id}:preview`,
        kind: 'command',
        noun: 'Action',
        title: previewLabel(label),
        context: contexts[level],
        keywords: description,
        ...named,
        icon,
        unavailable: item.disabledReason,
        command: { id: PREVIEW_PALETTE_ACTION, arg: [id, receipt], requireReselection: true },
      });
    }
  }

  return rows;
}

/** Resolve a palette receipt against current foreground items, never against data carried by the row. */
export function findPaletteAction(
  items: readonly ActionItemV1[],
  scope: PaletteScope,
  id: string,
): ActionItemV1 | undefined {
  return items.find((item) => offered(item, scope) && qualifiedId(item) === id);
}
