import type { QueryClient } from '@tanstack/react-query';
import * as React from 'react';
import { Open } from '../resource/v2/plugin-graph-client';
import type { ObjectBinding } from './binding';
import { parseAppError } from '../errors/parseAppError';
import { loadingState, ownState, refusedState, type DataState } from './state';

/** What the host said a handle names: the subject of its object binding, or why it did not open. */
export type Opened = {
  readonly handle: string;
  readonly subject?: ObjectBinding['subject'];
  readonly error?: unknown;
  readonly again?: () => void;
};

/** A handle of a row of another plugin's type opens its page for the person and is not read: the binding is of its own plugin, and would ask for a connection of that name of its own. Nothing of what was named is kept or told. */
function ownTarget<Target extends { readonly pluginID: string }>(
  plugin: string,
  target: Target,
): Target {
  if (target.pluginID !== plugin) {
    throw Object.assign(
      new Error('A resource of another plugin is opened by its link and is not read.'),
      { code: 'FORBIDDEN', title: 'Not shared' },
    );
  }

  return target;
}

/** The resource that the handle of an object binding names, for the plugin of the binding, which is one of `of`: its own, or the one that lends it the row (`lent.ts`); `undefined` while the host is asked, and for a binding that has no handle. A handle that opened is asked once; one that did not is asked again by `again`. */
export function useOpenedHandle(
  queryClient: QueryClient,
  plugin: string | undefined,
  handle: string | undefined,
  of = plugin,
): Opened | undefined {
  const [held, setHeld] = React.useState<Opened>();
  const done = held !== undefined && held.handle === handle;
  React.useEffect(() => {
    if (plugin === undefined || handle === undefined || done) return;
    let current = true;
    queryClient
      .fetchQuery({
        queryKey: ['graph-handle', plugin, handle, of],
        queryFn: async () => ownTarget(of!, await Open(plugin, handle)),
        staleTime: Infinity,
      })
      .then(
        ({ route, reference }) => {
          if (current) setHeld({ handle, subject: { route, reference: reference! } });
        },
        (error: unknown) => {
          if (current)
            setHeld({
              handle,
              error,
              again: () => {
                setHeld(undefined);
              },
            });
        },
      );
    return () => {
      current = false;
    };
  }, [queryClient, plugin, handle, of, done]);
  return done ? held : undefined;
}

/** The state of a binding whose handle did not open: a handle that names nothing of this plugin's is an object that is not found, and anything else is a refusal. */
export const handleRefused = (error: unknown): DataState => {
  const problem = parseAppError(error);
  return problem.code === 'NOT_FOUND' ? ownState('not-found', loadingState) : refusedState(problem);
};
