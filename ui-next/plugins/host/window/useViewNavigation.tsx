import { ConfirmDialog } from '@omniviewdev/kit';
import { useCallback, useState, useSyncExternalStore } from 'react';
import type { NoticesStore, TabsStore } from '../../../shell';
import { keptNames } from '../../../shell/core/keptDrafts';
import { line } from '../../../shell/core/notices/text';
import {
  navigationOrigin,
  sameRoute,
  staleOrigin,
  type CloseResult,
  type Confirm,
  type OpenResult,
  type TabId,
  type TabRoute,
  type TabResult,
  type NavigationOrigin,
  type OpenHow,
  type Tab,
} from '../../../shell/core/tabs';

export type OpenView = (
  route: TabRoute,
  how: OpenHow,
  source: 'sidebar' | 'link' | 'menu',
  allowed?: () => boolean,
  origin?: NavigationOrigin,
  arrived?: () => void,
) => void;

export type AskDiscard = (result: Confirm, run: () => void, declined?: () => void) => void;
type TabAction = OpenResult | CloseResult | TabResult;
/** `saving`: a run of one of these tabs' pages is out, and may still write whatever is answered. */
type DiscardQuestion = {
  readonly action: Confirm['action'];
  readonly saving: boolean;
  readonly tabs: readonly TabId[];
  readonly accept: () => void;
  readonly cancel: () => void;
};
export type TabNavigation = {
  readonly tabs: TabsStore;
  readonly ask: AskDiscard;
  /** A run of the tab's page went to the host; what it returns says that the host has answered. */
  readonly writing: (id: TabId) => () => void;
  readonly answered: (question: Confirm) => Promise<TabAction | undefined> | undefined;
  readonly getSnapshot: () => DiscardQuestion | null;
  readonly subscribe: (listener: () => void) => () => void;
};

/** The app's own question about these tabs, in its question window: whether their changes may be lost. */
export type AskApp = (
  tabs: ReadonlyArray<{ readonly id: string; readonly title: string }>,
) => Promise<boolean>;

const NAMED = 3;
const NAME_LENGTH = 80;

/** Whether a tab is asked about only for text that the window keeps: it may show another page by now. */
const keptAlone = (tab: Tab): boolean =>
  !tab.flags.reported && !tab.flags.holding && keptNames(tab.id).length > 0;

/** The names that the page's own question lists, each one line of a plugin's words, and the count of the rest: the host's question bounds them too. */
function listed(tabs: readonly Tab[]): string {
  const names = tabs
    .slice(0, NAMED)
    .map((tab) => line(calledInQuestion(tab), NAME_LENGTH))
    .join(', ');
  return tabs.length > NAMED ? `${names} and ${String(tabs.length - NAMED)} more` : names;
}

/** What a question about closing calls a tab: its title, or for one that may show another page by now the text and what it was typed about. */
const calledInQuestion = (tab: Tab): string =>
  keptAlone(tab) ? keptNames(tab.id).join(', ') : tab.face.title;

/**
 * All user entry points share one question and the exact affected visits. A close asks in the app's question window where it has one, as a close of the window does; every other question, and every one where there
 * is no such window, is asked over the page.
 */
export function createTabNavigation(tabs: TabsStore, askApp?: AskApp): TabNavigation {
  let currentQuestion: DiscardQuestion | null = null;
  const listeners = new Set<() => void>();
  // The question that the app's window shows, and the tabs it names: no dialog of the page is drawn for it.
  let elsewhere: DiscardQuestion | null = null;
  let shown: Parameters<AskApp>[0] = [];
  const publish = (next: DiscardQuestion | null) => {
    currentQuestion = next;
    for (const listener of listeners) {
      listener();
    }
  };

  // How many runs of each tab's page are out. A question that says a save is on its way is taken back when the last of them lands.
  const out = new Map<TabId, number>();
  const writing = (id: TabId): (() => void) => {
    out.set(id, (out.get(id) ?? 0) + 1);
    let landed = false;
    return () => {
      if (landed) {
        return;
      }

      landed = true;
      const left = (out.get(id) ?? 1) - 1;
      if (left > 0) {
        out.set(id, left);
        return;
      }

      out.delete(id);
      if (currentQuestion?.saving === true && !currentQuestion.tabs.some((tab) => out.has(tab))) {
        currentQuestion.cancel();
      }
    };
  };

  const ask: AskDiscard = (result, run, declined) => {
    // While the app's window asks, that question stays the one that is answered: asking the host for it again brings its window to the front, and what
    // was asked for now is not done. Replacing it here would leave a yes in that window with nothing to do.
    if (askApp !== undefined && elsewhere !== null && currentQuestion === elsewhere) {
      askApp(shown).catch(() => undefined);
      declined?.();
      return;
    }

    currentQuestion?.cancel();
    const before = tabs.getSnapshot();
    const visits = result.tabs.map((id) => before.tabs[id]);
    const question = {
      action: result.action,
      saving: result.tabs.some((id) => out.has(id)),
      tabs: result.tabs,
      accept: () => {
        if (currentQuestion !== question) {
          return;
        }

        publish(null);
        const current = tabs.getSnapshot();
        if (
          visits.every((visit) => {
            if (!visit?.flags.unsaved) {
              return false;
            }

            const now = current.tabs[visit.id];
            return now?.location === visit.location && now.flags === visit.flags;
          })
        ) {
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
    // The app's window has one sentence for a close: a tab with a save on its way is asked about over the page, which says it.
    if (askApp !== undefined && result.action === 'close' && !question.saving) {
      publish(null);
      elsewhere = currentQuestion = question;
      shown = result.tabs.flatMap((id) => {
        const tab = before.tabs[id];
        return tab ? [{ id, title: calledInQuestion(tab) }] : [];
      });
      askApp(shown).then(
        (yes) => {
          (yes ? question.accept : question.cancel)();
        },
        () => {
          // The host could open no window for it: it is asked over the page.
          if (currentQuestion === question) {
            elsewhere = null;
            publish(question);
          }
        },
      );
      return;
    }

    publish(question);
  };

  const pending = new WeakMap<Confirm, Promise<TabAction | undefined>>();
  const askFor = (result: Confirm, run: () => TabAction | undefined) => {
    pending.set(
      result,
      new Promise((resolve) => {
        ask(
          result,
          () => {
            resolve(run());
          },
          () => {
            resolve(undefined);
          },
        );
      }),
    );
  };

  const userTabs: TabsStore = (() => {
    function one<Result extends CloseResult | TabResult>(
      id: TabId | undefined,
      run: (id: TabId | undefined, confirmed?: true) => Result,
    ): Result {
      const before = id === undefined ? navigationOrigin(tabs.getSnapshot()) : undefined;
      const target = id ?? before?.id ?? undefined;
      const result = run(target);
      if (result.status === 'confirm') {
        askFor(result, () =>
          staleOrigin(tabs.getSnapshot(), before) ? undefined : run(target, true),
        );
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
      close: (id, options) =>
        one(id, (tab, confirmed) =>
          tabs.close(tab, confirmed ? { ...options, confirmed } : options),
        ),
      back: (id, options) =>
        one(id, (tab, confirmed) =>
          tabs.back(tab, confirmed ? { ...options, confirmed } : options),
        ),
      forward: (id, options) =>
        one(id, (tab, confirmed) =>
          tabs.forward(tab, confirmed ? { ...options, confirmed } : options),
        ),
      reload: (id, options) =>
        one(id, (tab, confirmed) =>
          tabs.reload(tab, confirmed ? { ...options, confirmed } : options),
        ),
      closeMany: (scope, id, options) => {
        const before = tabs.getSnapshot();
        const target = id ?? before.active ?? undefined;
        const result = tabs.closeMany(scope, target, options);
        if (result.status === 'confirm') {
          askFor(result, () => {
            const current = tabs.getSnapshot();
            // Bulk close cannot pick up new visits or newly dirty tabs while the question is open.
            if (
              current.order !== before.order ||
              current.order.some((key) => {
                const was = before.tabs[key];
                const now = current.tabs[key];
                return (
                  now?.location !== was?.location ||
                  now?.flags.pinned !== was?.flags.pinned ||
                  (now?.flags.unsaved && now.flags !== was?.flags)
                );
              })
            ) {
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
    writing,
    answered: (result): Promise<TabAction | undefined> | undefined => pending.get(result),
    getSnapshot: () => (currentQuestion === elsewhere ? null : currentQuestion),
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** A view press retains its initiating location and the caller's exact binding across confirmation. */
export function useViewNavigation(
  tabs: TabsStore,
  notices: NoticesStore,
  navigation: TabNavigation,
) {
  const { ask } = navigation;
  const confirm = useSyncExternalStore(
    navigation.subscribe,
    navigation.getSnapshot,
    navigation.getSnapshot,
  );
  const [selection, setSelection] = useState(0);
  const open = useCallback<OpenView>(
    (route, how, source, allowed, requestedOrigin, arrived) => {
      const origin = requestedOrigin ?? navigationOrigin(tabs.getSnapshot());
      function dispatch(confirmed: boolean): void {
        if (allowed && !allowed()) {
          return;
        }

        const options = { origin, confirmed, source };
        const result =
          how === 'here' && origin.id !== null
            ? tabs.navigate(origin.id, { route }, { ...options, history: 'push', reuse: false })
            : tabs.open({ route }, { ...options, how: how === 'here' ? 'new' : how });
        if (result.status === 'confirm') {
          ask(result, () => {
            dispatch(true);
          });
        } else if (result.status === 'refused') {
          notices.notify({
            severity: 'error',
            title: "Couldn't open view",
            detail: result.message,
            initiator: 'user',
          });
        } else if (arrived && result.status === 'done') {
          arrived();
        } else if (
          route.kind === 'extension-view' &&
          how === 'here' &&
          (result.status === 'noop' || result.status === 'done') &&
          origin.location &&
          sameRoute(origin.location.route, route)
        ) {
          // Explicitly selecting a withdrawn view is fresh demand, without a second entry in history.
          setSelection((n) => n + 1);
        }
      }

      dispatch(false);
    },
    [tabs, notices, ask],
  );
  const action = confirm?.action;
  let message = 'Leaving this page discards its changes.';
  if (confirm?.saving === true) {
    message = 'A change is on its way and may still be written. Unsaved edits are lost.';
  } else if (action === 'close') {
    const asked = (confirm?.tabs ?? []).flatMap((id) => {
      const tab = tabs.getSnapshot().tabs[id];
      return tab ? [tab] : [];
    });
    message = `Closing discards the changes in ${asked.some(keptAlone) ? listed(asked) : 'the selected tabs'}.`;
  } else if (action === 'reload') {
    message = 'Reloading this tab discards its changes.';
  }

  const dialog = confirm && (
    <ConfirmDialog
      title="Discard unsaved changes?"
      message={message}
      confirmLabel="Discard"
      tone="danger"
      onConfirm={confirm.accept}
      onCancel={confirm.cancel}
    />
  );
  return { open, selection, dialog, userTabs: navigation.tabs };
}
