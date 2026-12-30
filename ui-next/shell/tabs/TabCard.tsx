import { TabTooltip } from '@omniviewdev/kit';
import type { TabId, TabsStore } from '../core/tabs';
import { useStripItem } from './hooks';
import { TabGlyph } from './Tab';
import { tabStates } from './words';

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
  const { plugin, connection } = context;
  return (
    <TabTooltip
      data-shell-part="tabCard"
      title={identity.title}
      glyph={<TabGlyph item={item} />}
      note={item.note}
      plugin={
        plugin === undefined
          ? undefined
          : {
              name: plugin.name,
              icon: plugin.icon?.glyph,
              tone: plugin.icon?.tone,
              brand: plugin.icon?.brand,
            }
      }
      connection={
        connection === undefined
          ? undefined
          : {
              // Where only the page says the name, the context has none.
              name: connection.name === '' ? item.scope : connection.name,
              visual: connection.visual,
            }
      }
      path={identity.place}
      status={tabStates(item)}
    />
  );
}
