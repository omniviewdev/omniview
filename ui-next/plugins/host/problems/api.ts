import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import * as service from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/service';
import type { FindingApi } from '../checks/api';
import type { ResolvedAnswer, SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';

/** The host's problems service as the window calls it: every request is one JSON text, which the service reads strictly. */
export type ProblemsApi = {
  readonly search: (encoded: string) => PromiseLike<SearchAnswer | null>;
  readonly resolved: (encoded: string) => PromiseLike<ResolvedAnswer | null>;
  readonly publish: (encoded: string) => PromiseLike<unknown>;
  /** Calls `changed` when the list may be another, and `reconnected` when the window reaches its host again. Answers the function that stops both. */
  readonly onChange: (changed: () => void, reconnected: () => void) => () => void;
  /** What the sheet of a finding asks, loaded with the first sheet. */
  readonly findings: () => Promise<FindingApi>;
};

/** The service's own calls and event. Needs the Wails runtime, so nothing tests it: the store's tests use a fake. */
export const productionProblemsApi: ProblemsApi = {
  search: async (encoded) => service.Search(encoded),
  resolved: async (encoded) => service.Resolved(encoded),
  publish: async (encoded) => service.Publish(encoded),
  findings: async () => (await import('../checks/api')).productionFindingApi,
  onChange: (changed, reconnected) => {
    const stops = [
      Events.On('problems:changes', () => {
        changed();
      }),
      onEventsReconnect(reconnected),
    ];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
};
