// The calls of a v2 session that are not about its lines: a page of its catalog, the values of one of its dimensions, and a new selection. The host holds the catalog and the selection (the plugin owns them); nothing of the catalog is kept here but the sources the session
// itself lists.

import type { CancellablePromise } from '@wailsio/runtime';
import type { Facet, FacetValue, SourcePage } from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/models';
import {
  ListFacetValues,
  ListSources,
  UpdateSelection,
} from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/servicewrapper';
import type { LogFacet, LogFacetValue, LogFacetValuePage, LogSelectionResult, LogSessionCatalog, LogSourcePage, LogSourceQuery, LogSourceRow, LogSourceVisual, LogSourceVisualInput } from './logSessionTypes';
import { filtersWire, nonNegativeInteger, parseSource, selectionWire } from './logSessionWire';
import { encodeRequestJSON } from './resource/v2/requestJSON';

/** What a page holds when the caller says nothing (the host takes at most 200). */
const PAGE_SIZE = 50;
const MAX_PAGE_SIZE = 200;

/** What the calls of the catalog need of their session. */
export interface CatalogSession {
  readonly plugin: string;
  readonly connection: string;
  readonly id: string;
  /** The session has more than one origin: its sources are named by origin and id. */
  readonly several: boolean;
  /** Settles when the call that opens the session has answered: it rejects with that call's failure. */
  readonly ready: Promise<void>;
  readonly isClosed: () => boolean;
  /** A source's visual keys, as the session holds them for its own list. */
  readonly visualOf: (source: LogSourceVisualInput) => LogSourceVisual | undefined;
}

const closed = (): Error => new Error('The log session is closed.');

const countOf = (value: number | null | undefined): number | undefined => value ?? undefined;

const valueOf = ({ value, count }: FacetValue): LogFacetValue => ({ value, count: countOf(count) });

const facetOf = ({ key, values, more }: Facet): LogFacet => ({ key, values: values.map(valueOf), more });

/** The sources of a page that this runtime can place: one in a state it does not know is left out. */
function rowsOf(page: SourcePage, several: boolean, visualOf: CatalogSession['visualOf']): LogSourceRow[] {
  const rows: LogSourceRow[] = [];
  for (const info of page.sources) {
    const source = parseSource(info, several);
    if (source !== undefined) {
      const visual = visualOf(source);
      rows.push({
        id: source.id,
        label: source.label,
        labels: source.labels,
        kind: source.kind,
        default: source.default,
        state: source.state,
        message: source.message,
        code: source.code,
        waitingReason: source.waitingReason,
        selected: source.selected,
        pinned: source.pinned,
        ...(visual === undefined ? {} : { visual }),
      });
    }
  }
  return rows;
}

/**
 * The calls of a session's catalog. Each waits for the call that opens the session (the host does not know a session until it is made), fails with that call's failure when it failed and with "The log session is closed." once the session is closed,
 * and, for a call that takes a signal, is cancelled when the signal aborts and rejects with the signal's reason.
 */
export function createCatalog(session: CatalogSession): LogSessionCatalog {
  const { plugin, connection, id, several } = session;
  const routing = [plugin, connection, id];

  /** Makes a call once the session is open, and reads its answer. One listener on the signal serves the wait and the call, and is removed when either ends. */
  const guarded = <Answer, Read>(signal: AbortSignal | undefined, call: () => CancellablePromise<Answer>, read: (answer: Answer) => Read): Promise<Read> =>
    new Promise<Read>((resolve, reject) => {
      if (signal?.aborted === true) {
        reject(signal.reason);
        return;
      }
      let running: CancellablePromise<Answer> | undefined;
      const abort = (): void => {
        reject(signal?.reason);
        if (running !== undefined) {
          void Promise.resolve(running.cancel()).catch(() => undefined);
        }
      };
      signal?.addEventListener('abort', abort, { once: true });
      void (async () => {
        try {
          await session.ready;
          if (signal?.aborted === true) {
            return;
          }
          if (session.isClosed()) {
            throw closed();
          }
          running = call();
          resolve(read(await running));
        } catch (error) {
          reject(session.isClosed() ? closed() : error);
        } finally {
          signal?.removeEventListener('abort', abort);
        }
      })();
    });

  return {
    list: async (query: LogSourceQuery, cursor: string | undefined, signal?: AbortSignal): Promise<LogSourcePage> => {
      const limit = query.limit ?? PAGE_SIZE;
      if (!Number.isInteger(limit) || limit < 1 || limit > MAX_PAGE_SIZE) {
        throw new RangeError(`limit must be a whole number from 1 to ${String(MAX_PAGE_SIZE)}`);
      }
      const encoded = encodeRequestJSON({ text: query.text ?? '', where: filtersWire(query.where ?? []), states: [...(query.states ?? [])], cursor: cursor ?? '', limit }, routing);
      return guarded(signal, () => ListSources(plugin, connection, id, encoded), (page): LogSourcePage => {
        if (page === null) {
          throw new Error('The log provider returned no page of sources.');
        }
        return {
          sources: rowsOf(page, several, session.visualOf),
          next: page.next === '' ? undefined : page.next,
          revision: page.revision,
          total: countOf(page.total),
          matching: countOf(page.matching),
          facets: page.facets?.map(facetOf),
        };
      });
    },

    facetValues: async (key: string, text: string, cursor: string | undefined, signal?: AbortSignal): Promise<LogFacetValuePage> => {
      const encoded = encodeRequestJSON({ key, text, cursor: cursor ?? '', limit: PAGE_SIZE }, routing);
      return guarded(signal, () => ListFacetValues(plugin, connection, id, encoded), (page): LogFacetValuePage => {
        if (page === null) {
          throw new Error('The log provider returned no page of values.');
        }
        return { values: page.values.map(valueOf), next: page.next === '' ? undefined : page.next };
      });
    },

    select: async (selection, limit?: number): Promise<LogSelectionResult> => {
      // A limit of 0 is the one the session has: the host leaves the limit as it is.
      const encoded = encodeRequestJSON({ selection: selectionWire(selection, several), limit: limit === undefined ? 0 : nonNegativeInteger('limit', limit) }, routing);
      return guarded(undefined, () => UpdateSelection(plugin, connection, id, encoded), (result): LogSelectionResult => {
        if (result === null) {
          throw new Error('The log provider returned no answer to the selection.');
        }
        return { revision: result.revision, limit: result.limit };
      });
    },
  };
}
