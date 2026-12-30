import type { AcceptedAction, KeymapProblem } from '../../../../shell/chords/bindings';
import { useChordRoute } from '../../../../shell/chords/router';
import { keymapBindingsOf } from '../../../../shell/chords/windowBindings';
import { isReservedChord, resolveChord, type Platform } from '../../../../shell/core/chords';
import {
  actionCommand,
  isActionCommand,
  sameAction,
  type ActionIdentity,
} from '../../../../shell/core/keymap/document';
import { createKeymap, isRouted, type Context } from '../../../../shell/core/keymap/keymap';
import { builtinRows } from '../../../../shell/core/keymap/schemes';
import type { ActionHost } from '../host';
import { followActive, triggerAction } from '../run';
import { isOfferedToPeople, type ActionItemV1 } from '../types';

/**
 * Accepted action chords live in the settings category `keymap`, with the person's choices for host commands (`shell/chords/bindings.ts`). An action keeps the identity P4 gave it: never the target or its
 * evidence, which are not saved. A plugin's suggestion has no keyboard or palette presence until the person accepts it.
 */

/** What a person is told when an edit of a shortcut is not saved. The first four are the sentences the Action Shortcuts page already said. */
export const KEYMAP_PROBLEMS: Readonly<Record<KeymapProblem, string>> = {
  invalid: 'Choose a supported shortcut key.',
  reserved: 'This shortcut is reserved by Omniview or your platform.',
  collision: 'Another action already uses this shortcut.',
  changed: 'This shortcut changed. Review it and try again.',
  conflict: 'This shortcut changed. Review it and try again.',
  storage: 'Could not save your shortcut preferences.',
};

function resourceTypeOf(item: ActionItemV1): string | undefined {
  const target = item.ref.target;
  switch (item.descriptor.scope) {
    case 'instance':
      return target.reference?.address.type;
    case 'type':
      return target.typeTarget?.type;
    case 'connection':
    case 'plugin':
      return undefined;
  }
}

export function actionChordKey(item: ActionItemV1): ActionIdentity {
  const resourceType = resourceTypeOf(item);
  const key = {
    pluginID: item.ref.target.pluginID,
    action: item.ref.action,
    scope: item.descriptor.scope,
  };
  return resourceType === undefined ? key : { ...key, resourceType };
}

export type ProjectedChord = { readonly item: ActionItemV1; readonly chord: string };

const EMPTY_CHORDS: readonly ProjectedChord[] = Object.freeze([]);

function actionFor(items: readonly ActionItemV1[], key: ActionIdentity): ActionItemV1 | undefined {
  let found: ActionItemV1 | undefined;
  for (const item of items) {
    if (
      item.ref.target.pluginID !== key.pluginID ||
      item.ref.action !== key.action ||
      item.descriptor.scope !== key.scope ||
      resourceTypeOf(item) !== key.resourceType
    ) {
      continue;
    }

    if (found !== undefined && found !== item) {
      return undefined;
    }

    found = item;
  }

  if (
    found === undefined ||
    found.disabledReason !== undefined ||
    !isOfferedToPeople(found.descriptor)
  ) {
    return undefined;
  }

  return found;
}

/** A suggestion has no keyboard or palette presence unless the user accepted a binding. */
export function projectChords(
  items: readonly ActionItemV1[],
  bindings: readonly AcceptedAction[],
  platform: Platform,
): readonly ProjectedChord[] {
  if (items.length === 0 || bindings.length === 0) {
    return EMPTY_CHORDS;
  }

  const projected = new Map<string, ProjectedChord | undefined>();
  for (const binding of bindings) {
    const physical = resolveChord(binding.chord, platform);
    if (physical === undefined || isReservedChord(binding.chord)) {
      continue;
    }

    const item = actionFor(items, binding);
    if (item !== undefined) {
      projected.set(physical, projected.has(physical) ? undefined : { item, chord: binding.chord });
    }
  }

  return [...projected.values()].filter((one) => one !== undefined);
}

const ACTION_CONTEXTS: readonly Context[] = ['list', 'detail', 'global'];

/** What the `actions` route runs: an action a person accepted, and a command that has no route of its own. */
const runsHere = (command: string): boolean => isActionCommand(command) || !isRouted(command);

/**
 * The `actions` route: what the window's keymap binds that no route of its own runs. An action the person accepted a chord for runs against the foreground target at the time of the press, not a captured
 * catalog frame; a host command the person gave a chord to (one without a route of its own) runs as the palette runs it.
 * An action whose plugin is not there any more holds no key: what the host has on it for the tabs runs.
 */
export function useActionChords(
  host: Pick<ActionHost, 'active' | 'current' | 'gone' | 'pin' | 'runner'> | undefined,
  run?: (command: string) => void,
  pluginGone?: (plugin: string) => boolean,
): void {
  const bindings = keymapBindingsOf(window);
  useChordRoute(
    'actions',
    (event, { keymap, platform, nativeWindow }) => {
      const hit = keymap.find(event, ACTION_CONTEXTS, runsHere);
      if (hit === undefined) {
        return;
      }

      if (!isActionCommand(hit.command)) {
        event.preventDefault();
        run?.(hit.command);
        return;
      }

      const binding = bindings
        .getSnapshot()
        .actions.find((one) => actionCommand(one) === hit.command);
      if (host === undefined || binding === undefined) {
        return;
      }

      const item = actionFor(host.active(), binding);
      if (item === undefined && pluginGone?.(binding.pluginID) === true) {
        const { base, commands } = bindings.getSnapshot();
        const free = createKeymap({
          platform,
          nativeWindow,
          defaults: builtinRows(base),
          commands,
        }).route('tabs', event);
        if (free !== undefined) {
          event.preventDefault();
          run?.(free.command);
        }

        return;
      }

      if (item === undefined || !host.current(item)) {
        return;
      }

      event.preventDefault();
      const here = host.pin();
      triggerAction(host.runner, item, {
        current: () =>
          here() &&
          bindings
            .getSnapshot()
            .actions.some(
              (one) =>
                one.revision === binding.revision &&
                one.chord === binding.chord &&
                sameAction(one, binding),
            ),
        follow: followActive(host, item),
        watch: bindings.subscribe,
      });
    },
    { enabled: host !== undefined || run !== undefined },
  );
}
