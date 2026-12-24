import { Icon, TabTooltip, isIconName } from '@omniviewdev/kit';
import type { TabId, TabsStore } from '../core/tabs';
import { SubjectGlyph } from '../SubjectGlyph';
import { useStripItem } from './hooks';
import { tabStates } from './words';

/** A plugin's glyph name is data from outside: a name the kit does not have draws the generic one. */
const FALLBACK_GLYPH = 'box';

/**
 * What the card of a tab of the strip says: the kit's `TabTooltip` over what the model and the host's context hold of the tab, and nothing worked out here: the title, the plugin and its icon, the connection by its name, the
 * tab's place under them (`Identity.place`) and the flags it is in. It subscribes to its own tab for as long as the card is open, so a rename or a flag shows at once. It takes the store as a property and not from the shell's
 * context: the window's hover host, which draws it, is above the shell's providers.
 */
export function TabCard({ store, id }: { readonly store: TabsStore; readonly id: TabId }) {
  const item = useStripItem(store, id);
  if (item === undefined) {
    return null;
  }

  const { context, identity } = item;
  const glyph = isIconName(item.icon) ? item.icon : FALLBACK_GLYPH;
  const { plugin, connection } = context;
  return (
    <TabTooltip
      data-shell-part="tabCard"
      title={identity.title}
      glyph={item.subject === undefined ? <Icon name={glyph} /> : <SubjectGlyph icon={glyph} subject={item.subject} />}
      plugin={plugin === undefined ? undefined : { name: plugin.name, icon: plugin.icon?.glyph, tone: plugin.icon?.tone, brand: plugin.icon?.brand }}
      connection={connection === undefined ? undefined : { name: connection.name, visual: connection.visual }}
      path={identity.place}
      status={tabStates(item)}
    />
  );
}
