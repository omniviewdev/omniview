import { ResolveTarget } from './client';
import type { GraphHistoryCatalog, GraphHistoryCatalogRequest, GraphHistoryStatementRequest, GraphHistoryStatementResult } from './graph-history';
import { withCurrentAuthority, type Cancellable, type GraphHistoryReads } from './graph-history-authority';
import * as GraphQueryClient from './graph-query-client';

// The reads of the graph history that a window makes, made once: `GraphQueryClient`'s calls under the names the window's pages read them by, each answering the client's own promise that can be cancelled, and every read that names a resource made with
// the authority that is current for its connection and kind (`withCurrentAuthority`). A saved tab or a link names a resource by an address whose authority was current when it was made, and the host refuses a read whose address carries another,
// so the Graph page, the Relationships section and the history handles of a window all read this way.
//
// The factory takes no principal. The window is the caller of every read it makes, and the host attributes the call to the window (`GraphQueryService`): a principal written into the call by the page would be text the host could not trust. What a plugin's
// own pages read, as the plugin and in its connections, is bound host-side.

/** The reads of the graph history that the host's pages make: the reads of `GraphHistoryReads`, a statement and the catalog. Each answers a promise that can be cancelled. */
export type GraphReads = GraphHistoryReads & {
  /** One read-only statement, run over what the connection records. */
  readonly statement: (request: GraphHistoryStatementRequest) => Cancellable<GraphHistoryStatementResult>;
  /** What the history of the connection holds: its kinds, relationships and label keys, with how many of each. */
  readonly catalog: (request: GraphHistoryCatalogRequest) => Cancellable<GraphHistoryCatalog>;
};

/**
 * The window's reads of the graph history over `GraphQueryClient`, with the authority that is current applied. Each read is the client's own call, made when a page asks, and answers the client's promise itself, so that the page can end a read it no longer wants:
 * an `async` wrapper would drop its `cancel`.
 */
export function createGraphReads(): GraphReads {
  return withCurrentAuthority<GraphReads>(
    {
      info: GraphQueryClient.Info,
      neighbourhood: GraphQueryClient.Neighbourhood,
      changes: GraphQueryClient.Changes,
      coverage: GraphQueryClient.Coverage,
      history: GraphQueryClient.History,
      actionRuns: GraphQueryClient.actionRuns,
      find: GraphQueryClient.Find,
      statement: GraphQueryClient.Statement,
      catalog: GraphQueryClient.Catalog,
    },
    { resolve: ResolveTarget },
  );
}
