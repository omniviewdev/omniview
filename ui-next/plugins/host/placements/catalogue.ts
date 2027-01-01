import {
  HOST_GENERATION,
  HOST_OWNER,
  HOST_POINTS,
  type ExtensionHostPoint,
  type HostPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import {
  publishedProtocolOf,
  type DeclaredExtensionPoint,
  type PreparedPoint,
  type PreparedSource,
} from '../extensions/extensionContract';

// The host is a source of what the window can offer, as every installed plugin is: it declares the points the placement catalogue gives it (`host/status-bar`, `host/top-bar`) and holds what the window itself offers to them (`hostOffers.ts`). It is built from that catalogue and from nothing
// else, in one pass and with no manifest, no JSON, no module and nothing to wait for, so the authority holds it from the moment it exists and no inventory of installed plugins can withdraw it.

const NONE: readonly string[] = Object.freeze([]);

/** The point the host declares at a placement, as the authority holds the points of any source: what a plugin's manifest says of a point of its own, and the protocol the catalogue publishes for it. */
function declare(point: HostPoint): PreparedPoint {
  const declaration: ExtensionHostPoint = {
    id: point.id,
    label: point.label,
    protocol: point.protocol.id,
    kind: point.protocol.kind,
    placement: point.placement,
  };
  const info: DeclaredExtensionPoint = Object.freeze({
    point: `${HOST_OWNER}/${point.id}`,
    declaration: Object.freeze(declaration),
    sourceGeneration: HOST_GENERATION,
  });
  return Object.freeze({ info, protocol: publishedProtocolOf(point.protocol) });
}

/** The host's own source: every point the catalogue declares for the host, and no offer: the window gives its own when it has them (`setHostEdges`). One authority builds it once, and its generation is the build of the catalogue (`HOST_GENERATION`), which is fixed for as long as the window runs. */
export function hostSource(): PreparedSource {
  return Object.freeze({
    points: Object.freeze(Object.values(HOST_POINTS).map(declare)),
    edges: Object.freeze([]),
    features: NONE,
    views: NONE,
    facts: new Map(),
  });
}
