import { GraphHistoryAdminClient } from '@omniviewdev/runtime/api';
import type { GraphHistoryClearRequest, GraphHistoryConnectionClear, GraphHistoryRecordLoss, GraphHistoryTarget } from '@omniviewdev/runtime/models';

/** What the rows that clear a history ask of the host: which histories can be cleared and what stands of each, a person's choice to clear one, and what a person may do about a clearing that cannot go on. */
export type GraphHistoryClearClient = {
  /** Every connection the host knows a history of, whether its recording is on or off, with what stands of the clearing of it and the other connections that have the same history. */
  readonly list: () => Promise<readonly GraphHistoryConnectionClear[]>;
  /** A person's choice to clear the history of a connection, for the connections the request names too. Answers what stands of the connection after the choice: the host does the clearing a little at a time. */
  readonly clear: (request: GraphHistoryClearRequest) => Promise<GraphHistoryConnectionClear>;
  /** Asks the host to go on with the clearing of the histories of a connection now, and not at its next look. It claims nothing and changes nothing but when the host looks. Answers what stands of the connection. */
  readonly retry: (target: GraphHistoryTarget) => Promise<GraphHistoryConnectionClear>;
  /** A person's choice to stop a clearing that cannot go on: the history is left partly deleted, and recording goes on. Answers what stands of the connection; the host delivers the stop at its next look. */
  readonly stop: (target: GraphHistoryTarget) => Promise<GraphHistoryConnectionClear>;
  /** When the host found its record of choices and clearings unreadable and moved it aside, or an empty instant when it never did. */
  readonly lost: () => Promise<GraphHistoryRecordLoss>;
};

/** The host's service. */
export const hostClearClient: GraphHistoryClearClient = {
  list: async () => GraphHistoryAdminClient.ListClearable(),
  clear: async (request) => GraphHistoryAdminClient.ClearHistory(request),
  retry: async (target) => GraphHistoryAdminClient.RetryClearing(target),
  stop: async (target) => GraphHistoryAdminClient.StopClearing(target),
  lost: async () => GraphHistoryAdminClient.RecordLoss(),
};
