import type { PageHeaderCommands } from '@omniviewdev/kit';
import { useLayoutEffect, useMemo, useState, useSyncExternalStore, type ReactElement } from 'react';
import { useActionHost } from './context';
import type { ActionHost } from './host';
import { projectHeader } from './project/header';
import { actionPendingKey, followActive, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1, ActionTargetV1 } from './types';

type Capture = () => (() => boolean) | undefined;
const idle = () => () => undefined;
const EMPTY: readonly ActionItemV1[] = [];
const noActions = () => EMPTY;
const noPending = () => undefined;

function catalogReader(store: ActionStore, target: ActionTargetV1) {
  let revision: number | undefined;
  let items = EMPTY;
  return () => {
    const next = store.snapshot();
    if (revision !== next) {
      revision = next;
      items = store.items(target);
    }

    return items;
  };
}

function createHeaderAuthority() {
  let committed: { host: ActionHost; target: ActionTargetV1 | undefined; lost: boolean } | undefined;
  // The window runner has at most one invocation.
  let observer: (() => void) | undefined;

  return {
    bind(host: ActionHost | undefined, target: ActionTargetV1 | undefined, lost: boolean) {
      committed = host === undefined ? undefined : { host, target, lost };
    },
    unbind() {
      committed = undefined;
      observer?.();
    },
    changed() {
      // Filter/readiness evidence can change without replacing the action target.
      observer?.();
    },
    select(host: ActionHost, target: ActionTargetV1, item: ActionItemV1, capture: Capture) {
      const binding = committed;
      if (binding?.target !== target || binding.host !== host || !host.store.current(item)) {
        return;
      }

      // The control already shows this run waiting on the host.
      if (host.runner.pending(item)) {
        return;
      }

      const stillHere = capture();
      if (!stillHere?.()) {
        return;
      }

      const newest = followActive(host, item);
      triggerAction(host.runner, item, {
        current: () => committed?.host === host && stillHere(),
        follow: () => committed?.lost === true ? 'gone' : newest(),
        watch: (changed) => {
          observer = changed;
          const unsubscribe = host.subscribe(changed);
          return () => {
            unsubscribe();
            observer = undefined;
          };
        },
      });
    },
  };
}

/** Read the page's retained catalog. The page owns the target's publication and authority. */
export function useActionHeader(
  own: PageHeaderCommands | undefined,
  scope: 'type' | 'instance',
  target: ActionTargetV1 | undefined,
  capture: Capture,
  /** The page says its object is not there. */
  lost = false,
): PageHeaderCommands | undefined {
  const host = useActionHost();
  const store = target === undefined ? undefined : host?.store;
  const getSnapshot = useMemo(() => store === undefined || target === undefined ? noActions : catalogReader(store, target), [store, target]);
  const items = useSyncExternalStore(store?.subscribe ?? idle, getSnapshot);
  const runner = host?.runner;
  const waiting = useSyncExternalStore(runner?.subscribe ?? idle, runner?.getPending ?? noPending);
  const [authority] = useState(createHeaderAuthority);
  useLayoutEffect(() => {
    authority.bind(host, target, lost);
  }, [authority, host, target, lost]);
  useLayoutEffect(() => () => {
    authority.unbind();
  }, [authority]);
  useLayoutEffect(() => {
    authority.changed();
  });

  return useMemo(() => {
    if (host === undefined || target === undefined) {
      return own;
    }

    return projectHeader(own, items, scope, (item) => {
      authority.select(host, target, item, capture);
    }, (item) => waiting?.has(actionPendingKey(item)) === true);
  }, [authority, capture, host, items, own, scope, target, waiting]);
}

/** Compose below the list's filter gate without replacing its existing menu owner. */
export function ListActionHeader({ own, target, capture, children }: {
  readonly own: PageHeaderCommands | undefined;
  readonly target: ActionTargetV1 | undefined;
  readonly capture: Capture;
  readonly children: (commands: PageHeaderCommands | undefined) => ReactElement;
}) {
  const commands = useActionHeader(own, 'type', target, capture);
  return children(commands);
}
