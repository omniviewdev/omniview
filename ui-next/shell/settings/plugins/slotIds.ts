// How a plugin's settings views are named. A category or setting of a plugin declares `page: "plugin:<id>"` or `editor: "plugin:<id>"`; the host qualifies it with the plugin whose page it is (`plugin:<pluginId>:<id>`), so a name can only ever reach
// the plugin that declared it. A name of the host's (`host:…`) or of another plugin's on a plugin's page names nothing.

import { SETTINGS_VIEW_ID } from '../../../plugins/contract/settingsViews';

const PREFIX = 'plugin:';
/** The id a plugin gives a view: one segment, no separator of the key. */
export const SLOT_ID = SETTINGS_VIEW_ID;
const QUALIFIED = /^plugin:([^:]+):([A-Za-z0-9][A-Za-z0-9._-]{0,63})$/;

export const qualifiedSlotKey = (pluginId: string, id: string): string =>
  `${PREFIX}${pluginId}:${id}`;

/** The plugin and view a qualified key names. */
export function parseSlotKey(
  key: string,
): { readonly pluginId: string; readonly id: string } | undefined {
  const match = QUALIFIED.exec(key);
  return match === null ? undefined : { pluginId: match[1] ?? '', id: match[2] ?? '' };
}

/**
 * The key a declared `page` or `editor` is looked up under. On a page of the host the declared name itself; on a page of a plugin only a `plugin:<id>` name counts, qualified with that plugin, and anything else
 * (a `host:` slot, a name that already carries a plugin) names nothing.
 */
export function slotKeyOf(
  pluginId: string | undefined,
  declared: string | undefined,
): string | undefined {
  if (declared === undefined || declared === '') {
    return undefined;
  }

  if (pluginId === undefined) {
    return declared;
  }

  if (!declared.startsWith(PREFIX)) {
    return undefined;
  }

  const id = declared.slice(PREFIX.length);
  return SLOT_ID.test(id) ? qualifiedSlotKey(pluginId, id) : undefined;
}
