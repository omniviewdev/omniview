import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import * as DevtoolsService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/devtools/servicewrapper';
import type { Action, DevPluginsClient } from './core/types';

// The development service as the page uses it: the generated binding, over the seam the page is written against (`DevPluginsClient`). Plugin code runs in this realm and imports `@omniviewdev/runtime` and its entries, so a binding exported from any of them is one every
// plugin can call: this one is not exported from them (the service is the host's own, `backend/pkg/plugin/devtools`), and is imported from here, as the host's other private bindings are (`shell/credentials-page/service.ts`). That keeps the calls out of the shared
// modules; it is NOT an access check, and the service cannot tell the host's page from a plugin's code. The audit gate keeps denying the methods that start, stop and build to a remote view-only browser; the reads are allowed.

/** A call of the generated binding: a promise that can be cancelled. */
type Cancellable<T> = Promise<T> & { readonly cancel: () => Promise<void> };

/** Gives a started call up when the signal says: the call is cancelled, and what it rejects with is the cancellation. */
async function abortable<T>(call: Cancellable<T>, signal: AbortSignal): Promise<T> {
  const cancel = (): void => {
    void call.cancel().catch(() => undefined);
  };

  signal.addEventListener('abort', cancel, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', cancel);
  }
}

/** The host's events of the service: its snapshot changed, and a batch of the output of every plugin. */
export const CHANGED_EVENT = 'plugin/devtools/changed';
export const LOG_EVENT = 'plugin/devserver/log';

const RUNS: Readonly<Record<Action, (id: string) => Promise<unknown>>> = {
  /* eslint-disable @typescript-eslint/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
  start: (id) => DevtoolsService.Start(id),
  stop: (id) => DevtoolsService.Stop(id),
  restart: (id) => DevtoolsService.Restart(id),
  rebuild: (id) => DevtoolsService.Rebuild(id),
  reload: (id) => DevtoolsService.Reload(id),
  /* eslint-enable @typescript-eslint/promise-function-async */
};

export const devPluginsClient: DevPluginsClient = {
  // A signal that has ended starts no call: the check comes before the call, which begins as it is made.
  list: async (signal) => {
    signal.throwIfAborted();
    return abortable(DevtoolsService.List(), signal);
  },
  run: async (action, id) => RUNS[action](id),
  tail: async (id, limit, signal) => {
    signal.throwIfAborted();
    return abortable(DevtoolsService.Tail(id, limit), signal);
  },
  logs: async (id, after, limit, signal) => {
    signal.throwIfAborted();
    return abortable(DevtoolsService.Logs(id, after, limit), signal);
  },
  onChanged: (listener) => Events.On(CHANGED_EVENT, ({ data }) => {
    listener(data);
  }),
  onLog: (listener) => Events.On(LOG_EVENT, ({ data }) => {
    listener(data);
  }),
  onReconnect: (listener) => onEventsReconnect(listener),
};
