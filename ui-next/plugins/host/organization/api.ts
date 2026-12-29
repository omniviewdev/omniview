import { BINDING_VERSION } from '../../../../packages/omniviewdev-runtime/src/viewdata/binding';
import { openWhenFree } from '../../../../packages/omniviewdev-runtime/src/viewdata/retry';
// The service and the view are the host's own, and not exported from the runtime that plugins import.
import * as Organization from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/organization/desktop/service';
import type { OrganizationApi } from './store';
import type { SaidPage } from './types';

/** The one binding of the organization store to the host. It adapts and decides nothing. */
export const organizationHost: OrganizationApi = {
  follow: (page, told) => {
    const stop = new AbortController();
    const binding = JSON.stringify({
      binding: BINDING_VERSION,
      source: 'organization',
      read: 'home',
      page,
    });
    // With the first window that follows, not with the application's start.
    openWhenFree(
      async () =>
        (
          await import('../../../../packages/omniviewdev-runtime/src/viewdata/answerView')
        ).openAnswerView(
          { request: { binding }, pluginID: '', resourceType: '' },
          'organization',
          stop.signal,
        ),
      stop.signal,
    ).then(
      (view) => {
        if (stop.signal.aborted) {
          void view?.close();
          return;
        }

        let held: unknown;
        const tell = (): void => {
          const { answer, state } = view.getSnapshot();
          if (
            state.phase === 'failed' ||
            state.phase === 'denied' ||
            state.phase === 'unavailable'
          ) {
            held = undefined;
            told(undefined);
          } else if (answer !== undefined && answer !== held) {
            held = answer;
            told(answer as unknown as SaidPage);
          }
        };

        const unsubscribe = view.subscribe(tell);
        stop.signal.addEventListener('abort', () => {
          unsubscribe();
          void view.close();
        });
        tell();
      },
      () => {
        if (!stop.signal.aborted) {
          told(undefined);
        }
      },
    );
    return () => {
      stop.abort();
    };
  },
  opened: async (plugin, key) => Organization.Opened(plugin, key),
  putAway: async (plugin, key, away) => Organization.PutAway(plugin, key, away),
  confirm: async (noted) => Organization.Confirm(noted),
};
