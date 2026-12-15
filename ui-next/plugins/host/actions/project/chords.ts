import { createKeymapBindings, KEYMAP_DOCUMENT, type AcceptedAction, type KeymapBindings, type KeymapProblem } from '../../../../shell/chords/bindings';
import { useChordRoute } from '../../../../shell/chords/router';
import { isReservedChord, platformOf, resolveChord, type Platform } from '../../../../shell/core/chords';
import { actionCommand, isActionCommand, sameAction, type ActionIdentity } from '../../../../shell/core/keymap/document';
import { isRouted, type Context } from '../../../../shell/core/keymap/keymap';
import { isNativeWindow } from '../../../../shell/core/native';
import { createHostDocument, runtimeHostDocumentClient } from '../../../../shell/settings/hostDocument';
import type { ActionHost } from '../host';
import { triggerAction } from '../run';
import type { ActionItemV1 } from '../types';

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
    case 'instance': return target.reference?.address.type;
    case 'type': return target.typeTarget?.type;
    case 'connection':
    case 'plugin': return undefined;
  }
}

export function actionChordKey(item: ActionItemV1): ActionIdentity {
  const resourceType = resourceTypeOf(item);
  const key = { pluginID: item.ref.target.pluginID, action: item.ref.action, scope: item.descriptor.scope };
  return resourceType === undefined ? key : { ...key, resourceType };
}

const windowBindings = new WeakMap<Window, KeymapBindings>();

/** The store `keymapBindingsOf` made for a window, and what it made it for. A running window keeps its platform and its kind, so one store serves it; a test that changes either gets a store of its own. */
const madeBindings = new WeakMap<Window, { readonly bindings: KeymapBindings; readonly platform: 'mac' | 'other'; readonly nativeWindow: boolean }>();

/** Gives the window the store it uses, instead of the one over the host's settings that `keymapBindingsOf` makes: a test's, over memory. */
export function provideKeymapBindings(scope: Window, bindings: KeymapBindings | undefined): void {
  if (bindings === undefined) {
    windowBindings.delete(scope);
  } else {
    windowBindings.set(scope, bindings);
  }
}

/**
 * The window's one store of a person's bindings. Only asks: the window installs it as its keymap once, where it starts (`PluginHost`), so a page or a hook that reads the store never takes the keymap
 * away from the window when it goes.
 */
export function keymapBindingsOf(scope: Window): KeymapBindings {
  const existing = windowBindings.get(scope);
  if (existing !== undefined) {
    return existing;
  }

  const platform = platformOf(scope.navigator);
  const nativeWindow = isNativeWindow(scope);
  const made = madeBindings.get(scope);
  if (made?.platform === platform && made.nativeWindow === nativeWindow) {
    return made.bindings;
  }

  const created = createKeymapBindings(createHostDocument(runtimeHostDocumentClient(), KEYMAP_DOCUMENT), { platform, nativeWindow });
  madeBindings.set(scope, { bindings: created, platform, nativeWindow });
  return created;
}

export type ProjectedChord = { readonly item: ActionItemV1; readonly chord: string };

const EMPTY_CHORDS: readonly ProjectedChord[] = Object.freeze([]);

function actionFor(items: readonly ActionItemV1[], key: ActionIdentity): ActionItemV1 | undefined {
  let found: ActionItemV1 | undefined;
  for (const item of items) {
    if (item.ref.target.pluginID !== key.pluginID || item.ref.action !== key.action ||
        item.descriptor.scope !== key.scope || resourceTypeOf(item) !== key.resourceType) {
      continue;
    }

    if (found !== undefined && found !== item) {
      return undefined;
    }

    found = item;
  }

  if (found === undefined || found.disabledReason !== undefined || found.descriptor.hidden === true ||
      (found.descriptor.effect === 'read' && found.descriptor.confirmation !== undefined)) {
    return undefined;
  }

  return found;
}

/** A suggestion has no keyboard or palette presence unless the user accepted a binding. */
export function projectChords(items: readonly ActionItemV1[], bindings: readonly AcceptedAction[], platform: Platform): readonly ProjectedChord[] {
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

  return [...projected.values()].filter(one => one !== undefined);
}

const ACTION_CONTEXTS: readonly Context[] = ['list', 'detail', 'global'];

/** What the `actions` route runs: an action a person accepted, and a command that has no route of its own. */
const runsHere = (command: string): boolean => isActionCommand(command) || !isRouted(command);

/**
 * The `actions` route: what the window's keymap binds that no route of its own runs. An action the person accepted a chord for runs against the foreground target at the time of the press, not a captured
 * catalog frame; a host command the person gave a chord to (one without a route of its own) runs as the palette runs it.
 */
export function useActionChords(host: Pick<ActionHost, 'active' | 'current' | 'runner'> | undefined, run?: (command: string) => void): void {
  const bindings = keymapBindingsOf(window);
  useChordRoute('actions', (event, { keymap }) => {
    const hit = keymap.find(event, ACTION_CONTEXTS, runsHere);
    if (hit === undefined) {
      return;
    }

    if (!isActionCommand(hit.command)) {
      event.preventDefault();
      run?.(hit.command);
      return;
    }

    const binding = bindings.getSnapshot().actions.find(one => actionCommand(one) === hit.command);
    if (host === undefined || binding === undefined) {
      return;
    }

    const item = actionFor(host.active(), binding);
    if (item === undefined || !host.current(item)) {
      return;
    }

    event.preventDefault();
    triggerAction(host.runner, item, {
      current: () => bindings.getSnapshot().actions.some(one => one.revision === binding.revision && one.chord === binding.chord && sameAction(one, binding)) &&
        host.current(item) && actionFor(host.active(), binding) === item,
      watch: bindings.subscribe,
    });
  }, { enabled: host !== undefined || run !== undefined });
}
