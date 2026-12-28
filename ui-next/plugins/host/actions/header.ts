import type { PageHeaderCommands } from '@omniviewdev/kit';
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactElement,
} from 'react';
import { preloadDialogPart } from './dialogPart';
import { useActionHost } from './context';
import type { ActionHost } from './host';
import { projectHeader } from './project/header';
import { places, sameAction, type Take } from './places';
import { actionPendingKey, followActive, triggerAction, type Typed } from './run';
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
  let committed:
    | { host: ActionHost; target: ActionTargetV1 | undefined; lost: boolean; capture: Capture }
    | undefined;
  // The window runner has at most one invocation.
  let observer: (() => void) | undefined;

  return {
    bind(
      host: ActionHost | undefined,
      target: ActionTargetV1 | undefined,
      lost: boolean,
      capture: Capture,
    ) {
      committed = host === undefined ? undefined : { host, target, lost, capture };
    },
    unbind() {
      committed = undefined;
      observer?.();
    },
    changed() {
      // Filter/readiness evidence can change without replacing the action target.
      observer?.();
    },
    /** How the action of a lapsed form is opened anew on this page, where the page is on screen and offers it on the same object. */
    find(item: ActionItemV1): Take | 'gone' | undefined {
      const now = committed;
      if (now !== undefined && item.ref.target.reference !== undefined && now.host.gone(item)) {
        return 'gone';
      }

      const next =
        now?.target === undefined
          ? undefined
          : now.host.store.items(now.target).find((one) => sameAction(one, item));
      return now === undefined || next === undefined
        ? undefined
        : () => {
            const still = now.capture();
            return !still?.()
              ? undefined
              : (typed) => {
                  this.run(now.host, next, still, typed);
                };
          };
    },
    select(host: ActionHost, target: ActionTargetV1, item: ActionItemV1, capture: Capture) {
      const binding = committed;
      if (binding?.target !== target || binding.host !== host || !host.store.current(item)) {
        return;
      }

      // The control already shows this run waiting on the host.
      if (host.runner.pending(item)) {
        host.runner.raise(item.ref.target.pluginID);
        return;
      }

      const stillHere = capture();
      if (!stillHere?.()) {
        return;
      }

      this.run(host, item, stillHere, undefined);
    },
    run(host: ActionHost, item: ActionItemV1, stillHere: () => boolean, draft: Typed | undefined) {
      const newest = followActive(host, item);
      // A page that is not run for a while, as one of a held connection or of a tab that is behind, has let go of its binding: the person has not left it.
      const stays = host.stays();
      triggerAction(host.runner, item, {
        current: () => committed?.host === host && stillHere(),
        follow: () => (committed?.lost === true ? 'gone' : newest()),
        watch: (changed) => {
          observer = changed;
          const unsubscribe = host.subscribe(changed);
          return () => {
            unsubscribe();
            observer = undefined;
          };
        },
        draft,
        stays,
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
  /** The object the page shows. While it names no target for it, what was offered stays drawn, and a choice of it goes to `capture`, which refuses it. */
  shown?: string,
): PageHeaderCommands | undefined {
  const host = useActionHost();
  const store = target === undefined ? undefined : host?.store;
  const getSnapshot = useMemo(
    () => (store === undefined || target === undefined ? noActions : catalogReader(store, target)),
    [store, target],
  );
  const items = useSyncExternalStore(store?.subscribe ?? idle, getSnapshot);
  // A page that reads its object again, or whose record is between two versions, names no target for a moment. No control leaves the header for that: it would take the person's focus with it.
  const [kept, setKept] = useState<readonly [string, readonly ActionItemV1[]]>();
  // Items are of one target, so they are new for another object.
  if (shown !== undefined && target !== undefined && kept?.[1] !== items) {
    setKept([shown, items]);
  }

  const offered = target !== undefined ? items : kept?.[0] === shown ? kept?.[1] : undefined;
  // The part that draws a dialog is asked for as soon as the header offers an action.
  const offers = offered !== undefined && offered.length > 0;
  useEffect(() => {
    if (offers) {
      preloadDialogPart();
    }
  }, [offers]);

  // The provider is asked of the actions the header draws, for as long as it draws them: without an answer such an action is never on. An answer is of one version of the object, so a new one is asked of again.
  const armed =
    offered?.some(({ descriptor }) => descriptor.availability?.provider !== undefined) === true;
  const held = useRef<(() => void) | undefined>(undefined);
  useLayoutEffect(() => {
    // A page that names no target for a moment keeps the answer it has; the new hold is taken before the old one goes, so that the same version is not asked of twice.
    if (target !== undefined) {
      const next = armed ? store?.requestAccess(target) : undefined;
      held.current?.();
      held.current = next;
    }
  }, [armed, store, target]);
  useLayoutEffect(
    () => () => {
      held.current?.();
      held.current = undefined;
    },
    [],
  );
  const runner = host?.runner;
  const waiting = useSyncExternalStore(runner?.subscribe ?? idle, runner?.getPending ?? noPending);
  const [authority] = useState(createHeaderAuthority);
  useLayoutEffect(() => {
    authority.bind(host, target, lost, capture);
  }, [authority, host, target, lost, capture]);
  useLayoutEffect(
    () => () => {
      authority.unbind();
    },
    [authority],
  );
  useLayoutEffect(() => {
    authority.changed();
  });
  useLayoutEffect(() => places.stand((item) => authority.find(item)));

  return useMemo(() => {
    if (host === undefined || offered === undefined) {
      return own;
    }

    return projectHeader(
      own,
      offered,
      scope,
      (item) => {
        if (target === undefined) {
          capture();
        } else {
          authority.select(host, target, item, capture);
        }
      },
      (item) => waiting?.has(actionPendingKey(item)) === true,
    );
  }, [authority, capture, host, offered, own, scope, target, waiting]);
}

/** Compose below the list's filter gate without replacing its existing menu owner. */
export function ListActionHeader({
  own,
  target,
  capture,
  children,
}: {
  readonly own: PageHeaderCommands | undefined;
  readonly target: ActionTargetV1 | undefined;
  readonly capture: Capture;
  readonly children: (commands: PageHeaderCommands | undefined) => ReactElement;
}) {
  const commands = useActionHeader(own, 'type', target, capture);
  return children(commands);
}
