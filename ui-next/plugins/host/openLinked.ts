import { line } from '../../shell/core/notices/text';
import type { LinkedMenu } from './extensionMenu';

// The entries of a menu item that opens what its menu's object is linked to (`openLinked`): loaded with the first such menu, so that the entry of the window holds none of it. The host names and opens each resource; the plugin that offers
// the item is told nothing of them.

/** The most resources one item lists; what there is beyond them is counted. */
const LISTED = 5;

export type LinkedEntry = { readonly id: string; readonly label: string; readonly open: () => void };

/** The resources of the contributor's own of these types that the object is linked to, as entries; none unless it is linked to each type, as the item's conditions say. */
export async function linkedEntries(linked: LinkedMenu, contributor: string, kinds: readonly string[]): Promise<readonly LinkedEntry[]> {
  const { asks } = await linked.read(contributor, kinds.map((kind, index) => ({ id: String(index), kinds: [kind] })));
  if (!asks.every(ask => ask.linked === 'yes')) {
    return [];
  }

  const nodes = asks.flatMap(ask => ask.nodes);
  const entries: LinkedEntry[] = nodes.slice(0, LISTED).map(({ resource: { pluginID, route, reference } }, index) =>
    ({ id: String(index), label: `Open ${line(reference.address.id, 64)}`, open: () => {
      linked.open(pluginID, route.connection ?? '', reference);
    } }));
  const beyond = Math.max(nodes.length - LISTED, 0);
  if (asks.some(ask => ask.truncated)) {
    entries.push({ id: 'more', label: 'More…', open: linked.more });
  } else if (beyond > 0) {
    entries.push({ id: 'more', label: `+${String(beyond)} more`, open: linked.more });
  }

  return entries;
}
