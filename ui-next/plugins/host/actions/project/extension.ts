import { isOfferedToPeople, type ActionItemV1 } from '../types';

/** The connection that a page's plugin lends to what a contributor runs on it. */
export type LentConnection = { readonly owner: string; readonly connection: string };

/**
 * Owner placement facts are not backend target evidence. Only the contributor's exact action can join: its plugin action, or,
 * with `lent`, its action on that owner's connection.
 */
export function projectExtensionAction(
  items: readonly ActionItemV1[],
  pluginID: string,
  id: string,
  lent?: LentConnection,
): ActionItemV1 | undefined {
  const scope = lent === undefined ? 'plugin' : 'connection';
  let match: ActionItemV1 | undefined;
  for (const item of items) {
    const {
      descriptor,
      ref: { action, target },
    } = item;
    if (
      action !== id ||
      descriptor.id !== id ||
      descriptor.scope !== scope ||
      target.pluginID !== pluginID ||
      target.route.connection !== (lent?.connection ?? '') ||
      (lent !== undefined && descriptor.connectionOwner !== lent.owner) ||
      target.reference !== undefined ||
      target.typeTarget !== undefined ||
      !isOfferedToPeople(descriptor)
    ) {
      continue;
    }

    if (match !== undefined) {
      return undefined;
    }

    match = item;
  }

  return match;
}
