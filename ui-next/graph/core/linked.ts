import type { GraphHistoryNeighbourhood } from '@omniviewdev/runtime/models';
import type { GraphHistoryFollowed } from '@omniviewdev/runtime/api';

// What a page that shows links follows besides its own connection. A link opens or closes when keys change at either end of it, and the host tells a watch only of the connections it names (the window's follower names them: `GraphHistoryFollowOptions.links`), so the
// page names the connections that the links of what it has read reach. Pure: the same answer gives the same connections, in the same order.

/**
 * The connections, other than `centre`, that the links of an answer reach: the ends of its edges of the origin `keys`, once each, the ones nearest to the centre first and by name after them, so that the order is the same for the same answer and a bound that cuts keeps the
 * nearest. A stub stands for a resource the caller may not read and names no connection, so it reaches none. What the answer does not reach is not here: a link that opens to a connection that no link of the answer reaches is found by the next read.
 */
export function linkedConnectionsOf(read: Pick<GraphHistoryNeighbourhood, 'nodes' | 'edges'>, centre: GraphHistoryFollowed): readonly GraphHistoryFollowed[] {
  const reached = new Map<string, { readonly connection: GraphHistoryFollowed; depth: number }>();
  for (const edge of read.edges) {
    if (edge.origin !== 'keys') {
      continue;
    }

    for (const end of [edge.source, edge.target]) {
      const node = read.nodes[end];
      if (node === undefined || node.stub !== undefined) {
        continue;
      }

      const { pluginID } = node.resource;
      const connectionID = node.resource.route.connection;
      if (pluginID === '' || connectionID === '' || (pluginID === centre.pluginID && connectionID === centre.connectionID)) {
        continue;
      }

      const key = JSON.stringify([pluginID, connectionID]);
      const depth = Math.abs(node.depth);
      const held = reached.get(key);
      if (held === undefined) {
        reached.set(key, { connection: { pluginID, connectionID }, depth });
      } else if (depth < held.depth) {
        held.depth = depth;
      }
    }
  }

  const order = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);
  return [...reached.values()].sort((a, b) => a.depth - b.depth || order(a.connection.pluginID, b.connection.pluginID) || order(a.connection.connectionID, b.connection.connectionID)).map(({ connection }) => connection);
}
