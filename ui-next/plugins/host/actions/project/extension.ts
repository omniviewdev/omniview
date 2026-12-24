import type { ActionItemV1 } from '../types';

/** Owner placement facts are not backend target evidence. Only the contributor's exact plugin action can join. */
export function projectExtensionAction(items: readonly ActionItemV1[], pluginID: string, id: string): ActionItemV1 | undefined {
  let match: ActionItemV1 | undefined;
  for (const item of items) {
    const { descriptor, ref: { action, target } } = item;
    if (action !== id || descriptor.id !== id || descriptor.scope !== 'plugin' || target.pluginID !== pluginID ||
        target.route.connection !== '' || target.reference !== undefined || target.typeTarget !== undefined ||
        descriptor.hidden === true || (descriptor.effect === 'read' && descriptor.confirmation !== undefined)) {
      continue;
    }

    if (match !== undefined) {
      return undefined;
    }

    match = item;
  }

  return match;
}
