import { isHostActionID, isOfferedToPeople, type ActionItemV1 } from '../types';
import type { AcceptedAction } from '../../../../shell/chords/bindings';
import type { ActionIdentity } from '../../../../shell/core/keymap/document';
import { actionChordKey } from './chords';

export type ActionShortcutRow = {
  readonly id: string;
  readonly key: ActionIdentity;
  readonly available: boolean;
  readonly label: string;
  readonly ambiguousLabel?: true;
  readonly suggestion?: string | undefined;
  readonly binding?: AcceptedAction;
};

export const shortcutRowID = ({ pluginID, action, scope, resourceType }: ActionIdentity): string =>
  JSON.stringify([pluginID, action, scope, resourceType]);

/** Keep suggestions distinct from accepted bindings, including bindings outside the current context. */
export function projectShortcutSettings(
  items: readonly ActionItemV1[],
  bindings: readonly AcceptedAction[],
): readonly ActionShortcutRow[] {
  const rows = new Map<string, ActionShortcutRow>();
  for (const item of items) {
    const { descriptor } = item;
    // A host entry has no resource type to bind a chord to, and the generic run refuses its id: no chord can run it, so the list has no row for it.
    if (!isOfferedToPeople(descriptor) || isHostActionID(descriptor.id)) {
      continue;
    }

    const key = actionChordKey(item);
    const id = shortcutRowID(key);
    const existing = rows.get(id);
    if (existing === undefined) {
      const label = descriptor.label.trim();
      rows.set(id, {
        id,
        key,
        available: true,
        label: label === '' ? key.action : label,
        suggestion: descriptor.keybinding,
      });
    } else if (existing.suggestion !== descriptor.keybinding) {
      rows.set(id, { ...existing, suggestion: undefined });
    }
  }

  for (const binding of bindings) {
    const id = shortcutRowID(binding);
    const current = rows.get(id);
    rows.set(
      id,
      current === undefined
        ? { id, key: binding, available: false, label: binding.action, binding }
        : { ...current, binding },
    );
  }

  const repeated = new Map<string, boolean>();
  for (const { label } of rows.values()) {
    repeated.set(label, repeated.has(label));
  }

  const named = Array.from(rows.values(), (row): ActionShortcutRow =>
    repeated.get(row.label) === true ? { ...row, ambiguousLabel: true } : row,
  );
  return named.sort(
    (left, right) =>
      left.label.localeCompare(right.label) ||
      left.key.pluginID.localeCompare(right.key.pluginID) ||
      left.id.localeCompare(right.id),
  );
}
