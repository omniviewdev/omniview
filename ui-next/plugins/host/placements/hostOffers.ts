import { HOST_OWNER, HOST_POINTS } from '@omniviewdev/runtime/internal/extensions-v2';
import type { HostBars, HostOffer } from '../../../shell/chrome/hostBars';
import type { PreparedEdge } from '../../../shell/plugins-page/extensionTypes';
import type { ExtensionAuthority, ExtensionBinding } from '../extensions/extensionAuthority';
import { publishedProtocolOf } from '../extensions/extensionContract';

// What the window itself offers to its bars, as offers of the host's own source in the extension authority: an item of the window's stands in a bar, is ordered and is hidden as a plugin's is. Its code is the window's, so nothing is read for it, no switch turns it off and it
// takes no plugin's place. An item is offered only while it has something to show, so a window with nothing to show has no offer, and reads nothing to draw its bars.

const POINTS = { status: HOST_POINTS.statusBar, top: HOST_POINTS.topBar } as const;

const items = new WeakMap<ExtensionBinding['declaration'], HostOffer>();

/** The window's own item behind a binding, and nothing for a plugin's. */
export const hostOfferOf = ({ declaration }: ExtensionBinding): HostOffer | undefined =>
  items.get(declaration);

function edgeOf(bar: keyof typeof POINTS, key: string, item: HostOffer): PreparedEdge {
  const point = POINTS[bar];
  const offer: PreparedEdge['offer'] = {
    id: key,
    label: item.title,
    kind: 'item',
    protocol: point.protocol.id,
    requests: [],
    ...(item.order === undefined ? {} : { order: item.order }),
  };
  items.set(offer, item);
  return {
    name: `${HOST_OWNER}/${key}`,
    offer,
    edge: { offer: key, target: `${HOST_OWNER}/${point.id}` },
    protocol: publishedProtocolOf(point.protocol),
    when: '',
  };
}

/** Offers the window's own items to its bars until the answer is called, each for as long as its `watch` has something to show. Once for an authority: it is told of these items and no others. */
export function offerBars(authority: ExtensionAuthority, bars: HostBars): () => void {
  const offered = new AbortController();
  const shown = new Set<PreparedEdge>();
  const tell = () => {
    authority.setHostEdges([...shown]);
  };

  for (const bar of ['status', 'top'] as const) {
    for (const [key, item] of Object.entries<HostOffer>(bars[bar] ?? {})) {
      const edge = edgeOf(bar, key, item);
      item.watch((face) => {
        if (!offered.signal.aborted && shown.has(edge) !== (face !== null)) {
          if (face === null) {
            shown.delete(edge);
          } else {
            shown.add(edge);
          }

          tell();
        }
      }, offered);
    }
  }

  return () => {
    offered.abort();
    shown.clear();
    tell();
  };
}
