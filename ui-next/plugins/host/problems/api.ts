import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import * as service from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/service';
import type { FindingApi } from '../../../shell/checks/api';
import type { SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { ResolvedAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';

/** The host's problems service as the window calls it: every request is one JSON text, which the service reads strictly. */
export type ProblemsApi = {
  readonly search: (encoded: string) => PromiseLike<SearchAnswer | null>;
  /** What resolved, where a test answers it: a window reads the host's own, which is loaded with what shows it. */
  readonly resolved?: ((encoded: string) => PromiseLike<ResolvedAnswer | null>) | undefined;
  readonly publish: (encoded: string) => PromiseLike<unknown>;
  /** Calls `changed` when the list may be another, and `reconnected` when the window reaches its host again. Answers the function that stops both. */
  readonly onChange: (changed: () => void, reconnected: () => void) => () => void;
  /** What the sheet of a finding asks, loaded with the first sheet. */
  readonly findings: () => Promise<FindingApi>;
};

/** The service's own calls and event. Needs the Wails runtime, so nothing tests it: the store's tests use a fake. */
export const productionProblemsApi: ProblemsApi = {
  search: async (encoded) => service.Search(encoded),
  publish: async (encoded) => service.Publish(encoded),
  findings: async () => (await import('../../../shell/checks/api')).productionFindingApi,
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
