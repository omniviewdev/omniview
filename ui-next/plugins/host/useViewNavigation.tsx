import { ConfirmDialog } from '@omniviewdev/kit';
import { useCallback, useState, useSyncExternalStore } from 'react';
import type { NoticesStore, TabsStore } from '../../shell';
import { navigationOrigin, sameRoute, staleOrigin, type CloseResult, type Confirm, type OpenResult, type TabId, type TabRoute, type TabResult, type NavigationOrigin, type OpenHow } from '../../shell/core/tabs';

export type OpenView = (route: TabRoute, how: OpenHow, source: 'sidebar' | 'link' | 'menu',
  allowed?: () => boolean, origin?: NavigationOrigin, arrived?: () => void) => void;

export type AskDiscard = (result: Confirm, run: () => void, declined?: () => void) => void;
type TabAction = OpenResult | CloseResult | TabResult;
type DiscardQuestion = { readonly action: Confirm['action']; readonly accept: () => void; readonly cancel: () => void };
export type TabNavigation = {
  readonly tabs: TabsStore;
  readonly ask: AskDiscard;
  readonly answered: (question: Confirm) => Promise<TabAction | undefined> | undefined;
  readonly getSnapshot: () => DiscardQuestion | null;
  readonly subscribe: (listener: () => void) => () => void;
};

/** All user entry points share one question and the exact affected visits. */
export function createTabNavigation(tabs: TabsStore): TabNavigation {
  let currentQuestion: DiscardQuestion | null = null;
  const listeners = new Set<() => void>();
  const publish = (next: DiscardQuestion | null) => {
    currentQuestion = next;
    for (const listener of listeners) {
      listener();
    }
  };

  const ask: AskDiscard = (result, run, declined) => {
    currentQuestion?.cancel();
    const before = tabs.getSnapshot();
    const visits = result.tabs.map(id => before.tabs[id]);
    const question = {
      action: result.action,
      accept: () => {
        if (currentQuestion !== question) {
          return;
        }

        publish(null);
        const current = tabs.getSnapshot();
        if (visits.every(visit => {
          if (!visit?.flags.unsaved) {
            return false;
          }

          const now = current.tabs[visit.id];
          return now?.location === visit.location && now.flags === visit.flags;
        })) {
          run();
        } else {
          declined?.();
        }
      },
      cancel: () => {
        if (currentQuestion !== question) {
          return;
        }

        publish(null);
        declined?.();
      },
    };
    publish(question);
  };

  const pending = new WeakMap<Confirm, Promise<TabAction | undefined>>();
  const askFor = (result: Confirm, run: () => TabAction | undefined) => {
    pending.set(result, new Promise(resolve => {
      ask(result, () => {
        resolve(run());
      }, () => {
        resolve(undefined);
      });
    }));
  };

  const userTabs: TabsStore = (() => {
    function one<Result extends CloseResult | TabResult>(id: TabId | undefined, run: (id: TabId | undefined, confirmed?: true) => Result): Result {
      const before = id === undefined ? navigationOrigin(tabs.getSnapshot()) : undefined;
      const target = id ?? before?.id ?? undefined;
      const result = run(target);
      if (result.status === 'confirm') {
        askFor(result, () => staleOrigin(tabs.getSnapshot(), before) ? undefined : run(target, true));
      }

      return result;
    }

    return {
      ...tabs,
      open: (destination, options) => {
        const result = tabs.open(destination, options);
        if (result.status === 'confirm') {
          const at = options?.origin ?? navigationOrigin(tabs.getSnapshot());
          askFor(result, () => tabs.open(destination, { ...options, origin: at, confirmed: true }));
        }

        return result;
      },
      navigate: (id, destination, options) => {
        const result = tabs.navigate(id, destination, options);
        if (result.status === 'confirm') {
          askFor(result, () => tabs.navigate(id, destination, { ...options, confirmed: true }));
        }

        return result;
      },
      close: (id, options) => one(id, (tab, confirmed) => tabs.close(tab, confirmed ? { ...options, confirmed } : options)),
      back: (id, options) => one(id, (tab, confirmed) => tabs.back(tab, confirmed ? { ...options, confirmed } : options)),
      forward: (id, options) => one(id, (tab, confirmed) => tabs.forward(tab, confirmed ? { ...options, confirmed } : options)),
      reload: (id, options) => one(id, (tab, confirmed) => tabs.reload(tab, confirmed ? { ...options, confirmed } : options)),
      closeMany: (scope, id, options) => {
        const before = tabs.getSnapshot();
        const target = id ?? before.active ?? undefined;
        const result = tabs.closeMany(scope, target, options);
        if (result.status === 'confirm') {
          askFor(result, () => {
            const current = tabs.getSnapshot();
            // Bulk close cannot pick up new visits or newly dirty tabs while the question is open.
            if (current.order !== before.order || current.order.some(key => {
              const was = before.tabs[key];
              const now = current.tabs[key];
              return now?.location !== was?.location || now?.flags.pinned !== was?.flags.pinned ||
                (now?.flags.unsaved && now.flags !== was?.flags);
            })) {
              return;
            }

            return tabs.closeMany(scope, target, { ...options, confirmed: true });
          });
        }

        return result;
      },
    };
  })();
  return {
    tabs: userTabs,
    ask,
    answered: (result): Promise<TabAction | undefined> | undefined => pending.get(result),
    getSnapshot: () => currentQuestion,
    subscribe: listener => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** A view press retains its initiating location and the caller's exact binding across confirmation. */
export function useViewNavigation(tabs: TabsStore, notices: NoticesStore, navigation: TabNavigation) {
  const { ask } = navigation;
  const confirm = useSyncExternalStore(navigation.subscribe, navigation.getSnapshot, navigation.getSnapshot);
  const [selection, setSelection] = useState(0);
  const open = useCallback<OpenView>((route, how, source, allowed, requestedOrigin, arrived) => {
    const origin = requestedOrigin ?? navigationOrigin(tabs.getSnapshot());
    function dispatch(confirmed: boolean): void {
      if (allowed && !allowed()) {
        return;
      }

      const options = { origin, confirmed, source };
      const result = how === 'here' && origin.id !== null
        ? tabs.navigate(origin.id, { route }, { ...options, history: 'push', reuse: false })
        : tabs.open({ route }, { ...options, how: how === 'here' ? 'new' : how });
      if (result.status === 'confirm') {
        ask(result, () => {
          dispatch(true);
        });
      } else if (result.status === 'refused') {
        notices.notify({ severity: 'error', title: 'Couldn\'t open view', detail: result.message, initiator: 'user' });
      } else if (arrived && result.status === 'done') {
        arrived();
      } else if (route.kind === 'extension-view' && how === 'here' && (result.status === 'noop' || result.status === 'done') && origin.location && sameRoute(origin.location.route, route)) {
        // Explicitly selecting a withdrawn view is fresh demand, without a second entry in history.
        setSelection(n => n + 1);
      }
    }

    dispatch(false);
  }, [tabs, notices, ask]);
  const action = confirm?.action;
  const message = action === 'close' ? 'Closing discards the changes in the selected tabs.'
    : action === 'reload' ? 'Reloading this tab discards its changes.' : 'Leaving this page discards its changes.';
  const dialog = confirm && <ConfirmDialog title="Discard unsaved changes?" message={message} confirmLabel="Discard" tone="danger" onConfirm={confirm.accept} onCancel={confirm.cancel} />;
  return { open, selection, dialog, userTabs: navigation.tabs };
}
