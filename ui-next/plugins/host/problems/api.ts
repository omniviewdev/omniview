import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import * as service from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/service';
import type { ProblemsApi } from '../../../shell/panel/problems/hostProblems';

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
