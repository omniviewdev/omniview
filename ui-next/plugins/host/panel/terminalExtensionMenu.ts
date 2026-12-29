import type { MenuItem, MenuSource } from '@omniviewdev/kit';
import { isPlacementOf, subscribeExtensionRoot } from '@omniviewdev/runtime/internal/extensions-v2';
import type { PanelStore } from '../../../shell/core/panel';
import type { NoticesStore } from '../../../shell';
import type { TabsStore } from '../../../shell/core/tabs';
import { navigationOrigin, staleOrigin } from '../../../shell/core/tabs/state';
import { focusPage, focusPanel } from '../../../shell/panel/focus';
import type { TerminalSessions } from '../../../shell/panel/terminal/TerminalSessions';
import type { TerminalMenuOriginV1, TerminalMenuOutletV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type {
  ExtensionAuthority,
  ExtensionBinding,
  ExtensionDemand,
} from '../extensions/extensionAuthority';
import { commandsOf, runChosen, type CommandChosen } from '../extensions/extensionCommand';
import { evaluateExtensionFeature } from '../extensions/extensionFeature';
import {
  backendActionActs,
  contributedMenu,
  withContributions,
  type Contributed,
  type ExtensionActionHost,
  type MenuActs,
} from '../extensions/extensionMenu';
import {
  menuDestination,
  type ExtensionMenuNavigation,
} from '../extensions/extensionMenuNavigation';
import type { ResourceShells } from './resourceShells';

export type TerminalMenuOpening = {
  readonly key: number;
  readonly title: string;
  readonly origin: TerminalMenuOriginV1;
  readonly useOutlet: (origin: TerminalMenuOriginV1) => TerminalMenuOutletV1 | undefined;
  readonly publish: (
    outlet: TerminalMenuOutletV1 | undefined,
    navigation: ExtensionMenuNavigation | null,
  ) => void;
};
type Snapshot = { readonly opening: TerminalMenuOpening; readonly status?: string } | null;
export type TerminalExtensionMenu = {
  readonly open: (
    id: string,
    surface: TerminalMenuOriginV1['surface'],
    builtins: readonly MenuItem[],
  ) => readonly MenuItem[] | MenuSource;
  /** The plugin whose menu points this session's menu may add to, for the overlay of the places plugins extend to mark the session's screen with: the owner of a resource shell that places a menu point and has extensions bound to one. */
  readonly slot: (id: string) => string | undefined;
  readonly getSnapshot: () => Snapshot;
  readonly subscribe: (listener: () => void) => () => void;
  readonly dismiss: () => void;
};
type Dependencies = {
  readonly shells: ResourceShells;
  readonly panel: PanelStore;
  readonly sessions: TerminalSessions;
  readonly authority: ExtensionAuthority;
  readonly tabs?: Pick<TabsStore, 'getSnapshot' | 'subscribe'>;
  /** What a plugin is called, for the metadata of its items. */
  readonly name: (plugin: string) => string;
  /** Where a command tells what it came to. Absent: no command is offered in this menu. */
  readonly notices?: NoticesStore;
  readonly actions?: ExtensionActionHost | undefined;
  readonly evaluate?: typeof evaluateExtensionFeature;
};

/** The menu and its selected result own at most one adapter for this window. Opening native rows needs no I/O. What a terminal adds to the shared composition (`extensionMenu.ts`) is the proof that the session is the resource's own shell. */
export function createTerminalExtensionMenu({
  shells,
  panel,
  sessions,
  authority,
  tabs,
  notices,
  actions,
  name,
  evaluate = evaluateExtensionFeature,
}: Dependencies): TerminalExtensionMenu {
  const listeners = new Set<() => void>();
  let snapshot: Snapshot = null,
    retire: (() => void) | undefined,
    serial = 0;
  function show(next: Snapshot) {
    snapshot = next;
    for (const listener of listeners) {
      listener();
    }
  }

  return {
    getSnapshot: () => snapshot,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    dismiss() {
      retire?.();
    },
    slot(id) {
      const feed = sessions.feedOf(id);
      const bound = feed && shells.originOf(feed);
      const generation = bound?.entry.generation;
      return bound?.entry.contribution.panel?.sessions?.terminal?.useMenuOutlet !== undefined &&
        generation !== undefined &&
        authority.hasMenuBindings(bound.entry.id, generation)
        ? bound.entry.id
        : undefined;
    },
    open(id, surface, builtins) {
      retire?.();
      const feed = sessions.feedOf(id);
      const bound = feed && shells.originOf(feed);
      const useOutlet = bound?.entry.contribution.panel?.sessions?.terminal?.useMenuOutlet;
      const generation = bound?.entry.generation;
      if (
        !bound ||
        !feed ||
        !useOutlet ||
        generation === undefined ||
        !authority.hasMenuBindings(bound.entry.id, generation)
      ) {
        return builtins;
      }

      const { entry, route, connection, extensionScopeKey, verify } = bound;
      const launch = bound;
      const key = ++serial;
      const visit = {};
      const from = tabs && navigationOrigin(tabs.getSnapshot());
      const lifetime = new AbortController();
      const origin = Object.freeze({ surface, route, connection, extensionScopeKey }); // Exact owner input, not a spread of the private provenance.
      let tail: Contributed | undefined,
        stopTail: ((chosen?: string) => void) | undefined,
        placed: string | undefined;
      let phase: 'menu' | 'selected' | 'closed' = 'menu';
      let chosen: ExtensionBinding | undefined,
        invoked = false,
        started = false,
        verified = false;
      let witness: ReturnType<typeof launch.witnessOf>;
      const verifyFacts = async () =>
        witness !== undefined && (await witness.verify(lifetime.signal));
      let update: ((items: readonly MenuItem[] | null) => void) | undefined;
      let navigation: ExtensionMenuNavigation | null = null;
      const stops: Array<() => void> = [];
      const session = () => panel.selectors.session(panel.getSnapshot(), id);
      const current = () => {
        const state = panel.getSnapshot(),
          clicked = panel.selectors.session(state, id);
        // All session tabs of the shown tool are targets; a body must be on screen, even when its sibling pane is active.
        const visible =
          surface === 'session-tab'
            ? panel.selectors.shown(state)?.tool === 'terminal'
            : panel.selectors.isShown(state, id);
        return (
          phase !== 'closed' &&
          !document.hidden &&
          visible &&
          clicked?.tool === 'terminal' &&
          clicked.plugin === entry.id &&
          clicked.state === 'running' &&
          sessions.feedOf(id) === feed &&
          shells.originOf(feed) === bound &&
          bound.current() &&
          (!witness || witness.current()) &&
          authority.hasMenuBindings(entry.id, generation)
        );
      };

      if (!current()) {
        return builtins;
      }

      function close() {
        if (phase === 'closed') {
          return;
        }

        const menuOwnedFocus =
          phase === 'menu' && !!document.activeElement?.closest('[role="menu"]');
        phase = 'closed';
        lifetime.abort();
        for (const stop of stops.splice(0)) {
          stop();
        }

        tail?.retire();
        if (retire === close) {
          retire = undefined;
          show(null);
        }

        const dismiss = update;
        update = undefined;
        dismiss?.(null);
        if (menuOwnedFocus) {
          queueMicrotask(() => {
            // Kit restores a live trigger. A synchronous session close can remove that trigger in React's subsequent commit.
            if (document.activeElement === document.body && !document.hidden && !focusPanel()) {
              focusPage();
            }
          });
        }
      }

      const selected = (binding: ExtensionBinding, demand: ExtensionDemand) =>
        phase === 'selected' && chosen === binding && current() && authority.current(demand);

      // The view a row names must be the owner's own sidebar or detail tab, and the window must be able to open it from this shell.
      function destinationOf(binding: ExtensionBinding) {
        const d = binding.declaration;
        if (
          d.kind !== 'menu' ||
          d.action.kind !== 'openView' ||
          !d.action.point.startsWith(`${entry.id}/`)
        ) {
          return undefined;
        }

        const kind = authority.declaredPoint(d.action.point)?.declaration.placement;
        const target =
          kind !== undefined && isPlacementOf('view', kind)
            ? menuDestination(binding, authority.point(d.action.point), kind)
            : undefined;
        // Once an authorized navigation starts, its owner page may still be loading. It must independently admit the target.
        if (!target || (binding === chosen && started)) {
          return target;
        }

        if (tabs && staleOrigin(tabs.getSnapshot(), from)) {
          return undefined;
        }

        return (target.placement === 'sidebar'
          ? navigation?.canOpenSidebar(binding, connection)
          : navigation?.canOpenDetail(binding, launch)) === true
          ? target
          : undefined;
      }

      // The one choice of this opening. Capture the projection now, not after a round trip: changed predicates, fields, authority, or a replaced view that the row named, abort the demand.
      /** The one choice of this opening: whether it can be made. A choice that cannot closes the opening. */
      function begin(binding: ExtensionBinding, demand: ExtensionDemand): boolean {
        if (invoked || phase !== 'selected' || binding.declaration.kind !== 'menu') {
          close();
          return false;
        }

        invoked = true;
        chosen = binding;
        if (!selected(binding, demand)) {
          close();
          return false;
        }

        demand.signal.addEventListener('abort', close, { once: true });
        return true;
      }

      async function select(
        binding: ExtensionBinding,
        demand: ExtensionDemand,
        destination?: ExtensionBinding,
      ) {
        if (!begin(binding, demand)) {
          return;
        }

        const d = binding.declaration;
        if (d.kind === 'menu' && d.action.kind === 'info') {
          show({ opening, status: 'Loading information…' });
        }

        try {
          if (!(await verifyFacts()) || !selected(binding, demand)) {
            close();
            return;
          }

          if (destination) {
            started = true;
            const sourceCurrent = () => current() && authority.current(demand);
            if (
              !navigation ||
              !(destination.placement === 'sidebar'
                ? navigation.openSidebar(binding, connection, sourceCurrent)
                : navigation.openDetail(binding, launch, sourceCurrent))
            ) {
              close();
            }

            return;
          }

          const result = await evaluate(authority, demand, verifyFacts);
          if (!selected(binding, demand) || !(await verifyFacts()) || !selected(binding, demand)) {
            close();
            return;
          }

          show({ opening, status: 'text' in result ? result.text : 'Information unavailable.' });
        } catch {
          if (selected(binding, demand) && (await verifyFacts()) && selected(binding, demand)) {
            show({ opening, status: 'Information unavailable.' });
          } else {
            close();
          }
        }
      }

      // A command chosen here: the question the host asks first, then the run, then a notice in the contributor's name. Until it starts the opening holds it and ends with it, and with the session, the shell, the facts and the window it was chosen for, as it does for information: the facts are verified
      // before the code is given them. Once it has started it depends on none of them (a terminal has the window's one outlet, so the next menu opened here ends a command that has not started, and nothing ends one that has).
      function run(
        binding: ExtensionBinding,
        demand: ExtensionDemand,
        held: CommandChosen,
        notify: NoticesStore,
      ) {
        if (!begin(binding, demand)) {
          held.release();
          return;
        }

        window.removeEventListener('blur', close); // A person who looks away from the window does not drop the question that is showing.
        runChosen(
          {
            authority,
            notices: notify,
            current: () => phase === 'selected' && chosen === binding && current(),
            host: {
              name,
              openPage: (contributor, page, params, on) =>
                navigation?.openPage(contributor, page, params, on) === true,
              tells: async (contributor, since) =>
                (await navigation?.tells?.(contributor, since)) === true,
            },
            authorize: verifyFacts,
            ...held,
          },
          demand,
        );
      }

      const watch: MenuActs['watch'] = (changed) => tabs?.subscribe(changed) ?? (() => undefined);
      const acts: MenuActs = {
        current,
        name,
        watch,
        destination: destinationOf,
        info: (binding, demand) => {
          void select(binding, demand);
        },
        openView: (binding, demand, destination) => {
          void select(binding, demand, destination);
        },
        ...(notices === undefined
          ? {}
          : {
              command: {
                commands: commandsOf(authority),
                run: (binding: ExtensionBinding, demand: ExtensionDemand, held: CommandChosen) => {
                  run(binding, demand, held, notices);
                },
              },
            }),
        ...(actions === undefined
          ? {}
          : {
              action: backendActionActs(
                authority,
                actions,
                { current, watch },
                {
                  claim(binding, demand) {
                    if (!begin(binding, demand)) {
                      return false;
                    }

                    window.removeEventListener('blur', close); // The native consent window may take focus.
                    return true;
                  },
                  verify: verifyFacts,
                },
              ),
            }),
      };

      const opening: TerminalMenuOpening = {
        key,
        title: panel.selectors.sessionItem(panel.getSnapshot(), id)?.name ?? session()?.title ?? '',
        origin,
        useOutlet,
        publish(value, nav) {
          if (!verified || !current()) {
            close();
            return;
          }

          navigation = nav;
          const point = value && `${entry.id}/${value.outlet.point}`;
          if (
            value?.extensionScopeKey !== extensionScopeKey ||
            !point ||
            (placed !== undefined && placed !== point)
          ) {
            if (tail) {
              close();
            }

            return;
          }

          const root = value.extensionRoot;
          if (witness && witness.root !== root) {
            close();
            return;
          }

          if (!witness) {
            witness = launch.witnessOf(root);
            if (!witness) {
              return;
            }

            stops.push(subscribeExtensionRoot(root, close));
            if (!witness.current()) {
              close();
              return;
            }
          }

          // The first showing that offers something holds the lease. Each later showing places the owner's facts again, so that a change to them ends what they no longer allow, as a change to the record does by its witness.
          if (tail) {
            tail.replace(value.outlet.context);
            return;
          }

          tail = contributedMenu(
            authority,
            builtins,
            {
              owner: entry.id,
              ownerGeneration: generation,
              point,
              context: value.outlet.context,
              subject: id,
              connection,
              scopeKey: extensionScopeKey,
              visit,
              about: opening.title,
            },
            acts,
          );
          if (tail) {
            placed = point;
            const merged = withContributions(builtins, tail);
            update?.(merged.items);
            stopTail = merged.subscribe((items) => {
              update?.(items);
            });
          }
        },
      };
      return {
        items: builtins,
        subscribe(notify) {
          retire?.();
          retire = close;
          update = notify;
          const lost = () => {
            if (!current()) {
              close();
            }
          };

          const hide = () => {
            if (document.hidden) {
              close();
            }
          };

          document.addEventListener('visibilitychange', hide);
          window.addEventListener('pagehide', close);
          window.addEventListener('blur', close);
          stops.push(
            () => {
              document.removeEventListener('visibilitychange', hide);
              window.removeEventListener('pagehide', close);
              window.removeEventListener('blur', close);
            },
            panel.subscribe(lost),
            sessions.subscribeFeeds(lost),
            bound.onRetire(close),
            authority.subscribeMenuBindings(entry.id, generation, lost),
          );
          if (!current()) {
            close();
          } else {
            void verify(lifetime.signal).then(
              (ok) => {
                if (phase !== 'menu') {
                  return;
                }

                if (!ok) {
                  update = undefined;
                  close();
                  return;
                } // No verified projection was ever offered. Leave the native menu in place.

                if (!current()) {
                  close();
                  return;
                }

                verified = true;
                show({ opening });
              },
              () => {
                update = undefined;
                close();
              },
            );
          }

          return (choice?: string) => {
            update = undefined;
            stopTail?.(choice);
            if (!tail?.items.some((item) => item.id === choice) || phase !== 'menu' || !current()) {
              close();
              return;
            }

            phase = 'selected';
            const superseded = (e: FocusEvent) => {
              if (e.target instanceof Element && e.target.closest('[role="menu"]')) {
                close();
              }
            };

            document.addEventListener('focusin', superseded);
            stops.push(() => {
              document.removeEventListener('focusin', superseded);
            });
          };
        },
      };
    },
  };
}
