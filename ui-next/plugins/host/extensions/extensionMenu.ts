import type { MenuItem, MenuSource } from '@omniviewdev/kit';
import type { Away } from '../detail/serverAway';
import { onlyShows } from '../../../page/heldMenu';
import { HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { matches } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/typeselect';

import type { NoticesStore } from '../../../shell';
import type { ActionHost } from '../actions/host';
import { projectExtensionAction, type LentConnection } from '../actions/project/extension';
import type { ActionItemV1 } from '../actions/types';
import { subscribeDetailTarget } from '../detail/detailMenuTarget';
import { bindingLabel } from '../detail/detailPlacements';
import type { ExtensionAuthority, ExtensionBinding, ExtensionDemand } from './extensionAuthority';
import type { ExtensionSource } from './extensionContract';
import {
  commandKey,
  commandsOf,
  noticeTitle,
  runChosen,
  type CommandChosen,
  type ExtensionCommands,
} from './extensionCommand';
import { opensLinked, commandActionOf } from './extensionDeclarations';
import { evaluateExtensionFeature } from './extensionFeature';
import { grantsOf } from '../../loader/requirement';
import {
  menuDestination,
  tabPlacementOf,
  type DetailLaunch,
  type ExtensionMenuNavigation,
} from './extensionMenuNavigation';

// The one way a contributor's items join a menu the owner has placed, whatever the menu is: a page header's overflow, a terminal's. A surface says what it is (an opening and its acts); the authority says which items are eligible, in its
// own order and within its caps; this turns them into items after the owner's own and carries a choice back to the surface. Nothing a contributor wrote runs until an item is chosen, and then only what the surface's act runs.

/** One showing of an owner's menu point: where the owner placed it and in which live scope. */
export type MenuOpening = {
  readonly owner: string;
  readonly ownerGeneration: string;
  readonly point: string;
  readonly context: unknown;
  readonly subject: string;
  readonly connection?: string | undefined;
  readonly scopeKey: string;
  /** The resource the menu is of, at a point of the host. */
  readonly resource?: { readonly plugin: string; readonly key: string } | undefined;
  readonly visit: Record<string, unknown>;
  /**
   * What the menu is about, in the words a person reads: the owner's name for the row or card (`ListPageDefinition.rowLabel`, the fourth argument of `extensions.menu`), the title of the page for its own menus, a terminal's title. A command is chosen for this, and says so in its question and in its result.
   * Absent: the owner gave no name, and the question and the result say no subject. The key of the scope is never one: it is an identity, not a name (a uid, the hash of a read), and no person reads it.
   */
  readonly about?: string | undefined;
};

export type ExtensionActionHost = Pick<ActionHost, 'store' | 'runner'>;
/** A backend action as an item of a menu has it: what runs, and the object it is planned on, where the action accepts chosen objects. */
type BackendItem = { readonly item: ActionItemV1; readonly planned?: ResourceReference };
type BackendActions = {
  /** `lent` is the connection of the page's plugin, where the menu is on one: an action that runs on it by a grant joins too. `object` is what the menu is on. */
  readonly resolve: (
    binding: ExtensionBinding,
    lent?: LentConnection,
    object?: LinkedObject,
  ) => BackendItem | undefined;
  readonly retained: (item: ActionItemV1) => boolean;
  readonly subscribe: (listener: () => void) => () => void;
  readonly run: (
    binding: ExtensionBinding,
    demand: ExtensionDemand,
    chosen: BackendItem,
  ) => Promise<void>;
};
type ActionOrigin = {
  readonly claim: (binding: ExtensionBinding, demand: ExtensionDemand) => boolean;
  readonly verify: () => Promise<boolean>;
};

/** What a surface does with a choice and what it can reach. An act owns the demand it is given: it ends it, and the opening ends with it. */
export type MenuActs = {
  /** Whether the scope the menu was opened in still stands. */
  readonly current: () => boolean;
  /** Calls `changed` when the surface's scope or destinations change. Answers the stop. */
  readonly watch: (changed: () => void) => () => void;
  /** The view that an item which opens one names, as the surface can reach it now: the same object for as long as it is the same view. `undefined`: the item names none, or the surface cannot reach it. */
  readonly destination: (binding: ExtensionBinding) => ExtensionBinding | undefined;
  /** `about` is what the item was chosen for, in the words a person reads (`MenuOpening.about`), or nothing when the surface has none: the notice that tells the answer says it, as a command's does. */
  readonly info: (
    binding: ExtensionBinding,
    demand: ExtensionDemand,
    about: string | undefined,
  ) => void;
  /** `destination` is the view the item named when the menu was offered, and the choice has checked that it is the one `destination(binding)` answers now. A surface that waits before it opens the view asks the demand again. */
  readonly openView: (
    binding: ExtensionBinding,
    demand: ExtensionDemand,
    destination: ExtensionBinding,
  ) => void;
  /**
   * What runs a command item: the window's record of what runs (`commands`: an item that runs is offered disabled, and chosen again it is ignored) and the run itself, which asks the person when the offer says so, runs the code and tells the person what came of it (`runChosen`), and ends the demand it is
   * given. Absent: this surface runs no command, and none is offered.
   */
  readonly command?: {
    readonly commands: ExtensionCommands;
    readonly run: (
      binding: ExtensionBinding,
      demand: ExtensionDemand,
      chosen: CommandChosen,
    ) => void;
  };
  /** A named backend action uses the host runner and never loads contributor code. */
  readonly action?: BackendActions;
  /** What a contributor is called, for the metadata of each of its items. */
  readonly name: (contributor: string) => string;
  /** The object the menu is of; absent where the surface does not know its reference, which then offers no item that opens what is linked. */
  readonly linked?: LinkedObject | undefined;
  /** Why what is sent to the server is not to be pressed for now: the server of the object's connection does not answer. What asks it nothing stays. */
  readonly away?: Away | undefined;
  /** Whether the window has a page for a resource: what it has none for is not to be chosen. */
  readonly opens?: ExtensionMenuNavigation['opensResource'];
};

/** The contributed items of one opening, as a source that keeps an open menu current (it only dismisses it, and says which commands run), and the end of the opening. */
export type Contributed = MenuSource & {
  readonly retire: () => void;
  /** Another menu opens: the opening ends unless it holds an execution choice. Losing its scope always retires it. */
  readonly supersede: () => void;
  /** Whether the opening still lives: a menu that is closed with none of its items chosen, an item whose demand ended, and `retire` end it. */
  readonly live: () => boolean;
  /** The owner's menu facts changed while the opening lives. They are placed again: a choice whose input is no longer the same ends, and so does an open menu that offered an item they no longer allow. */
  readonly replace: (context: unknown) => void;
};

/**
 * The object a menu is of, where the surface may know its reference: what an item that opens what is linked to it (`openLinked`) reads from. It is asked for and not held: a list's menu names the object its row is when it reads. `tab` is the
 * tab of the object's own page, whose Relationships section lists every link.
 */
export type LinkedObject = {
  readonly plugin: string;
  readonly connection: string;
  readonly reference: () => ResourceReference | undefined;
  /** The tab the object's page is in: a list's menu asks once it has opened it, which may be a tab that had it already. */
  readonly tab?: string | (() => string | null) | undefined;
};

const contributorOf = (binding: ExtensionBinding) =>
  binding.offer.slice(0, binding.offer.indexOf('/'));
const SEPARATOR: MenuItem = { id: 'extension:separator', kind: 'separator' };

type MenuTargets = {
  readonly views: Map<ExtensionBinding, ExtensionBinding>;
  actions?: Map<ExtensionBinding, BackendItem>;
};

/** The connection of the page's plugin that a menu on one may lend: the plugin of the resource at a point of the host, else the owner of the point. */
export function lentTo(
  resource: MenuOpening['resource'],
  owner: string,
  connection: string | undefined,
): LentConnection | undefined {
  return connection ? { owner: resource?.plugin ?? owner, connection } : undefined;
}

/** Screen before applying placement caps. An opening pins its exact destination or catalog observation. */
export function menuScreen(
  acts: Pick<MenuActs, 'current' | 'destination' | 'command' | 'action' | 'linked'>,
  pinned?: MenuTargets,
  lent?: LentConnection,
): (binding: ExtensionBinding) => boolean {
  return (binding) => {
    const { declaration } = binding;
    if (!acts.current() || declaration.kind !== 'menu') {
      return false;
    }

    switch (declaration.action.kind) {
      case 'info':
        return true;
      case 'openLinked':
        return acts.linked?.reference() !== undefined;
      case 'command':
        return acts.command !== undefined;
      case 'openView': {
        const destination = acts.destination(binding);
        if (destination === undefined) {
          return false;
        }

        const before = pinned?.views.get(binding);
        if (before !== undefined) {
          return destination === before;
        }

        pinned?.views.set(binding, destination);
        return true;
      }

      case 'action': {
        const before = pinned?.actions?.get(binding);
        if (before !== undefined) {
          return acts.action?.retained(before.item) === true;
        }

        const item = acts.action?.resolve(binding, lent, acts.linked);
        if (item === undefined) {
          return false;
        }

        if (pinned) {
          (pinned.actions ??= new Map()).set(binding, item);
        }

        return true;
      }
    }
  };
}

/**
 * The eligible contributed items for one opening, in the authority's order. It holds one lease for the opening: it ends when the menu closes with none of these items chosen, when a chosen item's demand ends, and when `retire` is called.
 * An open menu is dismissed when an item it offered is withdrawn or the scope ends; one that a newcomer would join is left as it is until it opens again. `undefined` when nothing is eligible.
 */
export function contributedMenu(
  authority: ExtensionAuthority,
  own: readonly MenuItem[],
  opening: MenuOpening,
  acts: MenuActs,
): Contributed | undefined {
  const { point, owner, ownerGeneration, scopeKey, subject, connection, visit, resource } = opening;
  // The page was loaded for one generation of the owner and places only that generation's points. The authority refuses a point that is not a menu's, and an owner that is not ready.
  const declared = authority.declaredPoint(point);
  if (declared?.sourceGeneration !== ownerGeneration) {
    return undefined;
  }

  const holder = {};
  const at = owner === HOST_OWNER ? 'resource-item' : 'context-menu';
  const place = (context: unknown) =>
    authority.setPlacement(holder, {
      point,
      owner,
      placement: at,
      scopeKey,
      ready: true,
      visible: true,
      subject,
      connection,
      visit,
      resource,
      context,
    });
  const placement = place(opening.context);
  if (!placement) {
    return undefined;
  }

  const pinned: MenuTargets = { views: new Map() };
  const screen = menuScreen(acts, pinned, lentTo(resource, owner, connection));

  const offered = authority.eligible(placement, screen);
  if (offered.length === 0) {
    authority.endPlacement(placement);
    return undefined;
  }

  const stops: Array<() => void> = [];
  let update: ((items: readonly MenuItem[] | null) => void) | undefined;
  let ended = false;
  const retire = () => {
    if (ended) {
      return;
    }

    ended = true;
    for (const stop of stops.splice(0)) {
      stop();
    }

    authority.endPlacement(placement);
    update?.(null);
  };

  // An open menu is dismissed when an item it offered is withdrawn. A menu of the host's points stays, with that item off in its place: what a resource is changes while a person reads its menu, and nothing under the pointer may move to another action.
  // Once an item is chosen only its demand counts: asking the authority is what ends a demand that no longer holds.
  let withdrawn: ReadonlySet<ExtensionBinding> = new Set();
  let chosen: ExtensionDemand | undefined;
  const check = () => {
    if (chosen) {
      authority.current(chosen);
      return;
    }

    if (ended) {
      return;
    }

    const now = authority.eligible(placement, screen);
    const gone = new Set(offered.filter((binding) => !now.includes(binding)));
    if (owner !== HOST_OWNER) {
      if (gone.size) {
        retire();
      }
    } else if (
      gone.size !== withdrawn.size ||
      [...gone].some((binding) => !withdrawn.has(binding))
    ) {
      withdrawn = gone;
      update?.(itemsNow());
    }
  };

  // Local commands are busy per offer and subject. Backend actions are busy per contributor and exact action, even across offers.
  const actionKey = (binding: ExtensionBinding, { item }: BackendItem) =>
    JSON.stringify([
      item.ref.target.pluginID,
      binding.contributorGeneration,
      item.ref.action,
      item.ref.target.route.connection,
    ]);
  const runnerOf = (binding: ExtensionBinding) =>
    commandActionOf(binding.declaration) === undefined ? undefined : acts.command;
  const actionItems = pinned.actions;
  const actionRuns = actionItems === undefined ? undefined : commandsOf(authority);
  const busy = (binding: ExtensionBinding) => {
    const item = actionItems?.get(binding);
    return item === undefined
      ? runnerOf(binding)?.commands.running(commandKey(binding, opening)) === true
      : actionRuns?.running(actionKey(binding, item)) === true;
  };

  let holding = false;

  // A stale item does nothing: beginning its demand is the authority's recheck of the lease, the facts and the surface's screen, as it is for every choice.
  const choose = (binding: ExtensionBinding, open?: () => void) => {
    const command = runnerOf(binding);
    const item = actionItems?.get(binding);
    if (item?.item.disabledReason !== undefined || withdrawn.has(binding)) {
      return;
    }

    const end =
      item === undefined
        ? command?.commands.begin(commandKey(binding, opening))
        : actionRuns?.begin(actionKey(binding, item));
    if ((command !== undefined || item !== undefined) && end === undefined) {
      return;
    }

    const demand = authority.beginDemand(placement, binding, screen);
    if (!demand) {
      end?.();
      retire();
      return;
    }

    chosen = demand;
    const over = () => {
      retire();
    };

    // The item stays busy until the run ends (`chosen.release`), which is not when its demand does: a command that has started has ended its demand.
    if (demand.signal.aborted) {
      end?.();
      over();
      return;
    }

    demand.signal.addEventListener('abort', over, { once: true });
    const { declaration } = binding;
    if (open) {
      // The demand was the recheck that the item is still offered; nothing of the contributor runs.
      authority.endDemand(demand);
      open();
    } else if (command && end) {
      holding = true;
      command.run(binding, demand, { release: end, about: opening.about });
    } else if (item && end && acts.action) {
      holding = true;
      // The busy reservation ends at settlement; the runner may still hold the demand for a result.
      void acts.action.run(binding, demand, item).then(end, end);
    } else if (declaration.kind === 'menu' && declaration.action.kind === 'info') {
      acts.info(binding, demand, opening.about);
    } else if (declaration.kind === 'menu' && declaration.action.kind === 'openView') {
      acts.openView(binding, demand, pinned.views.get(binding)!);
    }
  };

  const reserved = new Set(
    own.flatMap((item) => ('label' in item && typeof item.label === 'string' ? [item.label] : [])),
  );
  const rows = offered.map((binding) => ({
    binding,
    label: bindingLabel(binding, offered, reserved),
    metadata: acts.name(contributorOf(binding)),
  }));
  // The items that open what is linked are one row for each contributor, there from the start, whose submenu is filled when it first opens: an open menu never changes its height.
  const openersOf = (contributor: string) =>
    offered.filter(
      (binding) => opensLinked(binding.declaration) && contributorOf(binding) === contributor,
    );
  const linkedItems = new Map<string, readonly MenuItem[]>();
  const state = (label: string): readonly MenuItem[] => [
    {
      id: 'extension:linked:state',
      kind: 'action',
      label,
      disabled: true,
      onSelect: () => undefined,
    },
  ];
  const reading = state('Reading…');
  const itemsNow = (): MenuItem[] =>
    rows.flatMap(({ binding, label, metadata }): MenuItem | readonly MenuItem[] => {
      if (opensLinked(binding.declaration)) {
        const contributor = contributorOf(binding);
        return openersOf(contributor)[0] === binding
          ? onlyShows({
              id: `extension:linked:${contributor}`,
              kind: 'submenu',
              label: 'Open linked',
              metadata,
              items: linkedItems.get(contributor) ?? reading,
              onOpen: () => {
                readLinked(contributor);
              },
            })
          : [];
      }

      const backend = actionItems?.get(binding)?.item;
      // An action of a plugin's own server, or a command that asks before it changes something, is sent; a copy, a note and a view are not.
      const sent =
        backend !== undefined || commandActionOf(binding.declaration)?.confirm !== undefined;
      const item: MenuItem = {
        id: `extension:${binding.point}:${binding.offer}`,
        kind: 'action',
        label,
        metadata,
        disabled: withdrawn.has(binding)
          ? 'No longer applies.'
          : busy(binding)
            ? 'Running…'
            : ((sent ? acts.away?.now() : undefined) ?? backend?.disabledReason),
        destructive: backend
          ? backend.descriptor.effect === 'destructive'
          : commandActionOf(binding.declaration)?.confirm?.destructive === true,
        onSelect: () => {
          choose(binding);
        },
      };
      // What opens a view or says a note runs nothing: it stays usable on a row that nothing may be done to.
      return binding.declaration.kind === 'menu' &&
        (binding.declaration.action.kind === 'openView' ||
          binding.declaration.action.kind === 'info')
        ? onlyShows(item)
        : item;
    });
  const items = itemsNow();
  // An open menu says which items run: it is drawn again when a run starts or ends while it is open.
  const runningNow = () => `${offered.map(busy).join()}|${acts.away?.now() ?? ''}`;
  let drawn = runningNow();
  const redraw = () => {
    const now = runningNow();
    if (!ended && update !== undefined && now !== drawn) {
      drawn = now;
      update(itemsNow());
    }
  };

  const readLinked = (contributor: string) => {
    if (linkedItems.has(contributor)) {
      return;
    }

    linkedItems.set(contributor, reading);
    void import('./openLinked')
      .then(async ({ linkedEntries }) =>
        linkedEntries(acts, authority, openersOf(contributor), choose),
      )
      .catch(() => state('Could not be read'))
      .then((entries) => {
        if (!ended) {
          linkedItems.set(contributor, entries);
          update?.(itemsNow());
        }
      });
  };

  return {
    items,
    retire,
    supersede: () => {
      if (!holding) {
        retire();
      }
    },
    live: () => !ended,
    replace(context) {
      if (!ended) {
        place(context);
        check();
      }
    },
    subscribe(notify) {
      if (ended) {
        notify(null);
        return () => undefined;
      }

      update = notify;
      stops.push(authority.subscribePoint(point, check), acts.watch(check));
      if (acts.away) {
        stops.push(acts.away.subscribe(redraw));
      }

      if (acts.command) {
        stops.push(acts.command.commands.subscribe(redraw));
      }

      if (acts.action && actionRuns) {
        stops.push(acts.action.subscribe(check));
        if (actionRuns !== acts.command?.commands) {
          stops.push(actionRuns.subscribe(redraw));
        }
      }

      // The view an item opens is an offer at another point, which can be withdrawn or switched off while the menu is open without a word of the menu's own point: it is followed too.
      const opens = new Set(
        offered.flatMap(({ declaration }) =>
          declaration.kind === 'menu' && declaration.action.kind === 'openView'
            ? [declaration.action.point]
            : [],
        ),
      );
      if (opens.size > 0) {
        stops.push(subscribeDetailTarget(authority, check));
        for (const destination of opens) {
          stops.push(authority.subscribePoint(destination, check));
        }
      }

      check();
      redraw(); // A run may have started or ended since the items were made.
      return (selected) => {
        update = undefined;
        // An entry of a submenu is none of the items listed here.
        if (
          !selected?.startsWith('extension:linked:') &&
          !itemsNow().some((item) => item.id === selected)
        ) {
          retire();
        }
      };
    },
  };
}

/** The owner's items, a separator, then the contributed ones. The source is the contributed one's: it dismisses, and draws the items again when a command starts or ends, or the links are read. */
export function withContributions(own: readonly MenuItem[], contributed: Contributed): MenuSource {
  const joined = (added: readonly MenuItem[]) =>
    added.length === 0 ? own : [...own, SEPARATOR, ...added];
  return {
    items: joined(contributed.items),
    subscribe: (update) =>
      contributed.subscribe((added) => {
        update(added && joined(added));
      }),
  };
}

/** Another menu opens: every opening of `openings` but `except` ends, unless a command it chose has not started yet, and the ones that ended are forgotten. */
export function supersedeOthers(
  openings: Set<{ readonly menu: Contributed }>,
  except?: { readonly menu: Contributed },
): void {
  for (const open of openings) {
    if (open !== except) {
      open.menu.supersede();
      if (!open.menu.live()) {
        openings.delete(open);
      }
    }
  }
}

/** The information item of a surface with no place of its own for the answer: the contributor's notice, titled with the item and what it was chosen for (`<item> · <subject>`, the item alone when the surface has no words for the subject), said only while the choice still stands. An answer is told in full as the notice's details. */
export function infoNotice(
  authority: ExtensionAuthority,
  notices: NoticesStore,
  current: () => boolean,
): MenuActs['info'] {
  return (binding, demand, about) => {
    const producer = notices.forSource(contributorOf(binding));
    const title = noticeTitle(binding.declaration.label, about);
    const say = (text: string, severity: 'info' | 'warning') => {
      if (current() && authority.current(demand)) {
        producer.notify({
          title,
          detail: text,
          ...(severity === 'info' ? { details: text } : {}),
          severity,
          initiator: 'user',
        });
      }
    };

    void evaluateExtensionFeature(authority, demand)
      .then(
        (result) => {
          if ('text' in result) {
            say(result.text, 'info');
          }
        },
        () => {
          say('Information unavailable.', 'warning');
        },
      )
      .finally(() => {
        authority.endDemand(demand);
      });
  };
}

/**
 * The command act of a surface that has no place of its own to say that a command runs: the person is told through the window's notices, and an item that runs is offered disabled in every menu of the window (`commandsOf`). `reach` is the window's navigation as the surface has it,
 * for a command that opens a page of its own plugin.
 */
export function commandActs(
  authority: ExtensionAuthority,
  notices: NoticesStore,
  current: () => boolean,
  name: MenuActs['name'],
  reach: () => ExtensionMenuNavigation | null,
): NonNullable<MenuActs['command']> {
  const commands = commandsOf(authority);
  const host = {
    name,
    openPage: (
      contributor: string,
      page: string,
      params: Readonly<Record<string, string>>,
      on: string | undefined,
    ) => reach()?.openPage(contributor, page, params, on) === true,
    tells: async (contributor: string, since: number) =>
      (await reach()?.tells?.(contributor, since)) === true,
  };
  return {
    commands,
    run: (_binding, demand, chosen) => {
      runChosen({ authority, notices, host, current, ...chosen }, demand);
    },
  };
}

/** The reference the host is sent for a chosen object: it reads it strictly, and a page's may hold more, so only its own members go. None without an incarnation, which the host takes no reference without. */
export function chosenReference({
  address: { provider, authority, type, scope, id },
  incarnation,
}: ResourceReference): ResourceReference | undefined {
  return incarnation
    ? {
        address: {
          provider,
          authority,
          type,
          scope: scope.map(({ dimension, value }) => ({ dimension, value })),
          id,
        },
        incarnation,
      }
    : undefined;
}

/** Whether a plugin asks to change a type of another: the host lends the change only of such a type. */
export function asksUpdate(
  requires: ExtensionSource['requires'],
  owner: string | undefined,
  type: string,
): boolean {
  const connection = requires?.connections?.find(({ plugin }) => plugin === owner);
  return (
    connection !== undefined &&
    grantsOf(connection).some(
      ({ operations, resource_types }) =>
        operations?.includes('update') === true &&
        resource_types?.some((pattern) => matches(pattern, type)) === true,
    )
  );
}

/** Only retained catalogs are read. A page's or shell's connection is not passed to the contributor, but for its action that borrows that connection, by a grant. */
export function backendActionActs(
  authority: ExtensionAuthority,
  { store, runner }: ExtensionActionHost,
  { current, watch }: Pick<MenuActs, 'current' | 'watch'>,
  origin?: ActionOrigin,
): BackendActions {
  return {
    resolve(binding, lent, object) {
      const action = authority.backendActionOf(binding);
      if (action === undefined) {
        return undefined;
      }

      const { pluginID, id, requires } = action;
      const item =
        projectExtensionAction(
          store.items({ pluginID, route: { connection: '' } }),
          pluginID,
          id,
        ) ??
        (lent === undefined
          ? undefined
          : projectExtensionAction(
              store.items({ pluginID, route: { connection: lent.connection }, owner: lent.owner }),
              pluginID,
              id,
              lent,
            ));
      const accepts = item?.descriptor.accepts;
      if (item === undefined || accepts === undefined) {
        return item && { item };
      }

      // An action that accepts objects is offered on one of an accepted type of the lent connection, and nowhere else. The host plans it.
      const reference =
        lent && object?.plugin === lent.owner && object.connection === lent.connection
          ? object.reference()
          : undefined;
      const planned = reference && chosenReference(reference);
      if (
        !planned ||
        !accepts.types.includes(planned.address.type) ||
        !asksUpdate(requires, lent?.owner, planned.address.type)
      ) {
        return undefined;
      }

      return { item, planned };
    },
    retained: store.current,
    subscribe: store.subscribe,
    async run(binding, demand, { item, planned }) {
      const release = () => {
        authority.endDemand(demand);
      };

      let handedOff = false;
      try {
        if (origin && (!origin.claim(binding, demand) || !(await origin.verify()))) {
          return;
        }

        const allowed = () => current() && authority.current(demand);
        if (!allowed()) {
          return;
        }

        handedOff = true;
        // A run on a chosen object holds to the page and the offer, not to the row it was chosen on, as from the selection bar: its row can leave the list while the host has it, and the host reads the object itself and says where it is gone.
        const stands = () => current() && authority.point(binding.point).includes(binding);
        await runner.runAction(item, {
          ...(planned === undefined
            ? { current: allowed, signal: demand.signal }
            : {
                current: stands,
                signal: authority.contributorOf(binding)?.signal,
                planned: [planned],
                watch: (changed: () => void) => {
                  const stops = [watch(changed), authority.subscribePoint(binding.point, changed)];
                  return () => {
                    for (const stop of stops) {
                      stop();
                    }
                  };
                },
              }),
          release,
          ...(origin === undefined ? {} : { authorize: origin.verify }),
        });
      } finally {
        if (!handedOff) {
          release();
        }
      }
    },
  };
}

/** What a menu does with a choice on a page that has no strip of its own (a list, a custom page): information is told as a notice, a command is run, and a view opens in the sidebar where the window can open it. */
export function sidebarActs(
  authority: ExtensionAuthority,
  scope: Pick<MenuActs, 'current' | 'watch'> & { readonly connection: string | undefined },
  navigation: ExtensionMenuNavigation | null,
  notices: NoticesStore,
  name: MenuActs['name'],
  actions?: ExtensionActionHost,
): MenuActs {
  const { current, watch, connection } = scope;
  return {
    opens: navigation?.opensResource,
    current,
    watch,
    destination(binding) {
      const { declaration } = binding;
      if (declaration.kind !== 'menu' || declaration.action.kind !== 'openView') {
        return undefined;
      }

      // A menu of the host's has no plugin of its own: whether the window has the sidebar it names is the window's to say (`canOpenSidebar`).
      const point = declaration.action.point;
      const sidebar = menuDestination(
        binding,
        authority.point(point),
        'sidebar',
        binding.placement === 'resource-item' ? point.slice(0, point.indexOf('/')) : undefined,
      );
      return sidebar && navigation?.canOpenSidebar(binding, connection) ? sidebar : undefined;
    },
    info: infoNotice(authority, notices, current),
    openView(binding, demand) {
      if (
        !navigation?.openSidebar(binding, connection, () => current() && authority.current(demand))
      ) {
        authority.endDemand(demand);
      }
    },
    command: commandActs(authority, notices, current, name, () => navigation),
    ...(actions === undefined ? {} : { action: backendActionActs(authority, actions, scope) }),
    name,
  };
}

/**
 * What the menu of a list's row does with a choice: what the row's `sidebar` acts do, and an item that opens a tab opens the row's own detail page (`detail`: the page the list says the row's object has) in the tab the menu was opened in, with the tab selected when the page is ready. The page's `current`
 * ends with that move, so what the choice holds to afterwards is the origin's (`detail.current`).
 */
export function rowActs(
  authority: ExtensionAuthority,
  navigation: ExtensionMenuNavigation | null,
  sidebar: MenuActs,
  detail: DetailLaunch,
): MenuActs {
  return {
    ...sidebar,
    destination(binding) {
      const { declaration } = binding;
      const tab =
        declaration.kind === 'menu' && declaration.action.kind === 'openView'
          ? menuDestination(
              binding,
              authority.point(declaration.action.point),
              tabPlacementOf(binding),
            )
          : undefined;
      if (!tab) {
        return sidebar.destination(binding);
      }

      return navigation?.canOpenDetail(binding, detail) ? tab : undefined;
    },
    openView(binding, demand, destination) {
      if (destination.placement === 'sidebar') {
        sidebar.openView(binding, demand, destination);
      } else if (!navigation?.openDetail(binding, detail, detail.current)) {
        authority.endDemand(demand);
      }
    },
  };
}
