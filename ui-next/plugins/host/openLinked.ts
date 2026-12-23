import type { MenuItem } from '@omniviewdev/kit';
import { openResource, PluginGraphClient } from '@omniviewdev/runtime/api';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { line } from '../../shell/core/notices/text';
import type { ExtensionBinding } from './extensionAuthority';
import type { LinkedObject, MenuActs } from './extensionMenu';

// The entries of a menu item that opens what its menu's object is linked to (`openLinked`): loaded with the first such menu, so that the entry of the window holds none of it. The host reads, names and opens each resource; the plugin that
// offers the item is told nothing of them.

/** The most resources one item lists; what there is beyond them is counted. */
const LISTED = 5;

/** The reference of the menu's object; a list's record of a row names it only in the connection the menu is in, and an adapter of the page's that fails names none. */
function referenceOf({ reference, connection }: LinkedObject): ResourceReference | undefined {
  if (typeof reference !== 'function') {
    return reference;
  }

  try {
    const evidence = reference();
    return evidence?.route.connection === connection ? evidence.record.reference : undefined;
  } catch {
    return undefined;
  }
}

/** Shows the Relationships section of the page in a tab, which lists every link of its object. */
function revealRelationships(tab: string): void {
  const page = [...document.querySelectorAll('[data-page-slot]')].find(one => one.getAttribute('data-tab-id') === tab);
  page?.querySelector('[data-detail-section="host/relationships"]')?.scrollIntoView({ block: 'start' });
}

/** The resources of the contributor's own of these types that the object is linked to, as menu items; none unless it is linked to each type, as the item's conditions say. */
export async function linkedEntries({ linked: object, name }: MenuActs, binding: ExtensionBinding, kinds: readonly string[], choose: (open: () => void) => void): Promise<readonly MenuItem[]> {
  const reference = object && referenceOf(object);
  if (reference === undefined) {
    return [];
  }

  const { plugin, connection, tab } = object!;
  const contributor = binding.offer.slice(0, binding.offer.indexOf('/'));

  const { asks } = await PluginGraphClient.Contribution(contributor, { pluginID: plugin, route: { connection }, reference }, { asks: kinds.map((kind, index) => ({ id: String(index), kinds: [kind] })) });
  if (!asks.every(ask => ask.linked === 'yes')) {
    return [];
  }

  const metadata = name(contributor);
  const entry = (id: string, label: string, open: () => void): MenuItem => ({ id: `extension:${binding.point}:${binding.offer}:${id}`, kind: 'action', label, metadata, onSelect: () => {
    choose(open);
  } });
  const nodes = asks.flatMap(ask => ask.nodes);
  const entries = nodes.slice(0, LISTED).map(({ resource }, index) => entry(String(index), `Open ${line(resource.reference.address.id, 64)}`, () => {
    openResource({ plugin: resource.pluginID, connection: resource.route.connection ?? '', reference: resource.reference });
  }));
  const beyond = nodes.length - LISTED;
  const cut = asks.some(ask => ask.truncated);
  if (cut || beyond > 0) {
    entries.push(entry('more', cut ? 'More…' : `+${String(beyond)} more`, () => {
      // On the object's own page the rest are in a section of it; elsewhere its page is opened.
      if (tab === undefined) {
        openResource({ plugin, connection, reference });
      } else {
        revealRelationships(tab);
      }
    }));
  }

  return entries;
}
