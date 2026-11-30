import type { MenuItem, MenuSource } from '@omniviewdev/kit';
import type { NoticesStore } from '../../shell';
import { subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel } from './detailPlacements';
import type { ExtensionAuthority, ExtensionBinding, ExtensionDemand } from './extensionAuthority';
import { carryOutCommand, commandsOf, noticeTitle, type CommandChosen, type ExtensionCommands } from './extensionCommand';
import { evaluateExtensionFeature } from './extensionFeature';
import { menuDestination, type DetailLaunch, type ExtensionMenuNavigation } from './extensionMenuNavigation';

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
  readonly visit: Record<string, unknown>;
  /**
   * What the menu is about, in the words a person reads: the owner's name for the row or card (`ListPageDefinition.rowLabel`, the fourth argument of `extensions.menu`), the title of the page for its own menus, a terminal's title. A command is chosen for this, and says so in its question and in its result.
   * Absent: the owner gave no name, and the question and the result say no subject. The key of the scope is never one: it is an identity, not a name (a uid, the hash of a read), and no person reads it.
   */
  readonly about?: string | undefined;
};

/** What a surface does with a choice and what it can reach. An act owns the demand it is given: it ends it, and the opening ends with it. */
export type MenuActs = {
  /** Whether the scope the menu was opened in still stands. */
  readonly current: () => boolean;
  /** Calls `changed` when what `current` and `destination` answer may be another answer. Answers the stop. */
  readonly watch: (changed: () => void) => () => void;
  /** The view that an item which opens one names, as the surface can reach it now: the same object for as long as it is the same view. `undefined`: the item names none, or the surface cannot reach it. */
  readonly destination: (binding: ExtensionBinding) => ExtensionBinding | undefined;
  /** `about` is what the item was chosen for, in the words a person reads (`MenuOpening.about`), or nothing when the surface has none: the notice that tells the answer says it, as a command's does. */
  readonly info: (binding: ExtensionBinding, demand: ExtensionDemand, about: string | undefined) => void;
  /** `destination` is the view the item named when the menu was offered, and the choice has checked that it is the one `destination(binding)` answers now. A surface that waits before it opens the view asks the demand again. */
  readonly openView: (binding: ExtensionBinding, demand: ExtensionDemand, destination: ExtensionBinding) => void;
  /**
   * What runs a command item: the window's record of what runs (`commands`: an item that runs is offered disabled, and chosen again it is ignored) and the run itself, which asks the person when the offer says so, runs the code and tells the person what came of it (`carryOutCommand`), and ends the demand it is
   * given. Absent: this surface runs no command, and none is offered.
   */
  readonly command?: { readonly commands: ExtensionCommands; readonly run: (binding: ExtensionBinding, demand: ExtensionDemand, chosen: CommandChosen) => void };
  /** What a contributor is called, for the metadata of each of its items. */
  readonly name: (contributor: string) => string;
};

/** The contributed items of one opening, as a source that keeps an open menu current (it only dismisses it, and says which commands run), and the end of the opening. */
export type Contributed = MenuSource & {
  readonly retire: () => void;
  /** Another menu opens: the opening ends, unless a command it chose has not started (its question is showing, its code is loading), which holds it until it starts or its choice ends. A scope that ends and a page that goes are `retire`. */
  readonly supersede: () => void;
  /** Whether the opening still lives: a menu that is closed with none of its items chosen, an item whose demand ended, and `retire` end it. */
  readonly live: () => boolean;
  /** The owner's menu facts changed while the opening lives. They are placed again: a choice whose input is no longer the same ends, and so does an open menu that offered an item they no longer allow. */
  readonly replace: (context: unknown) => void;
};

const contributorOf = (binding: ExtensionBinding) => binding.offer.slice(0, binding.offer.indexOf('/'));
const SEPARATOR: MenuItem = { id: 'extension:separator', kind: 'separator' };

/** Whether an item can be offered now: its scope stands, an item that opens a view has one to open, and a command is offered only where the surface runs one. */
export function menuScreen(acts: Pick<MenuActs, 'current' | 'destination' | 'command'>): (binding: ExtensionBinding) => boolean {
  return binding => acts.current() && binding.declaration.kind === 'menu' &&
    (binding.declaration.action.kind === 'info' || (binding.declaration.action.kind === 'command' && acts.command !== undefined) || acts.destination(binding) !== undefined);
}

/**
 * The eligible contributed items for one opening, in the authority's order. It holds one lease for the opening: it ends when the menu closes with none of these items chosen, when a chosen item's demand ends, and when `retire` is called.
 * An open menu is dismissed when an item it offered is withdrawn or the scope ends; one that a newcomer would join is left as it is until it opens again. `undefined` when nothing is eligible.
 */
export function contributedMenu(authority: ExtensionAuthority, own: readonly MenuItem[], opening: MenuOpening, acts: MenuActs): Contributed | undefined {
  const { point, owner, ownerGeneration, scopeKey, subject, connection, visit } = opening;
  // The page was loaded for one generation of the owner and places only that generation's points. The authority refuses a point that is not a menu's, and an owner that is not ready.
  if (authority.declaredPoint(point)?.sourceGeneration !== ownerGeneration) {
    return undefined;
  }

  const holder = {};
  const place = (context: unknown) => authority.setPlacement(holder, { point, owner, placement: 'context-menu', scopeKey, ready: true, visible: true, subject, connection, visit, context });
  const placement = place(opening.context);
  if (!placement) {
    return undefined;
  }

  const reachable = menuScreen(acts);
  // An item that opens a view names the one it could reach when it was first offered, and opens that one or nothing: a view that was replaced since is another view. Every gate runs this screen: the listing, the choice and the demand that is waiting.
  const named = new Map<ExtensionBinding, ExtensionBinding | undefined>();
  const screen = (binding: ExtensionBinding) => {
    if (!reachable(binding)) {
      return false;
    }

    const now = acts.destination(binding);
    if (!named.has(binding)) {
      named.set(binding, now);
    }

    return named.get(binding) === now;
  };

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

  // An open menu is dismissed when an item it offered is withdrawn. Once an item is chosen only its demand counts: asking the authority is what ends a demand that no longer holds.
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
    if (offered.some(binding => !now.includes(binding))) {
      retire();
    }
  };

  // A command runs once at a time for each item and what it was chosen for, from whichever menu chose it (`ExtensionCommands`): the item of a run that is under way is offered disabled until the run ends, wherever the person is by then, and chosen again it is ignored. A command that has not started holds its opening; one that has depends on none.
  const key = (binding: ExtensionBinding) => JSON.stringify([binding.point, binding.offer, binding.contributorGeneration, subject, connection ?? null, scopeKey]);
  const commandOf = (binding: ExtensionBinding) => binding.declaration.kind === 'menu' && binding.declaration.action.kind === 'command' ? acts.command : undefined;
  const busy = (binding: ExtensionBinding) => commandOf(binding)?.commands.running(key(binding)) === true;
  let holding = false;

  // A stale item does nothing: beginning its demand is the authority's recheck of the lease, the facts and the surface's screen, as it is for every choice.
  const choose = (binding: ExtensionBinding) => {
    const command = commandOf(binding);
    const end = command?.commands.begin(key(binding));
    if (command && end === undefined) {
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
    if (command && end) {
      holding = true;
      command.run(binding, demand, { release: end, about: opening.about });
    } else if (declaration.kind === 'menu' && declaration.action.kind === 'info') {
      acts.info(binding, demand, opening.about);
    } else {
      acts.openView(binding, demand, named.get(binding)!); // The screen passed: an item that opens a view names one.
    }
  };

  const reserved = new Set(own.flatMap(item => 'label' in item && typeof item.label === 'string' ? [item.label] : []));
  const rows = offered.map(binding => ({ binding, label: bindingLabel(binding, offered, reserved), metadata: acts.name(contributorOf(binding)) }));
  const itemsNow = (): MenuItem[] => rows.map(({ binding, label, metadata }): MenuItem => ({
    id: `extension:${binding.point}:${binding.offer}`, kind: 'action', label, metadata, ...(busy(binding) ? { disabled: 'Running…' } : {}),
    onSelect: () => {
      choose(binding);
    },
  }));
  const items = itemsNow();
  // An open menu says which items run: it is drawn again when a run starts or ends while it is open.
  const runningNow = () => offered.map(busy).join();
  let drawn = runningNow();
  const redraw = () => {
    const now = runningNow();
    if (!ended && update !== undefined && now !== drawn) {
      drawn = now;
      update([...own, SEPARATOR, ...itemsNow()]);
    }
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
      if (acts.command) {
        stops.push(acts.command.commands.subscribe(redraw));
      }

      // The view an item opens is an offer at another point, which can be withdrawn or switched off while the menu is open without a word of the menu's own point: it is followed too.
      const opens = new Set(offered.flatMap(({ declaration }) => declaration.kind === 'menu' && declaration.action.kind === 'openView' ? [declaration.action.point] : []));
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
        if (!items.some(item => item.id === selected)) {
          retire();
        }
      };
    },
  };
}

/** The owner's items, a separator, then the contributed ones. The source is the contributed one's: it dismisses, and draws the items again when a command starts or ends. */
export function withContributions(own: readonly MenuItem[], contributed: Contributed): MenuSource {
  return { items: [...own, SEPARATOR, ...contributed.items], subscribe: contributed.subscribe };
}

/** Another menu opens: every opening of `openings` but `except` ends, unless a command it chose has not started yet, and the ones that ended are forgotten. */
export function supersedeOthers(openings: Set<{ readonly menu: Contributed }>, except?: { readonly menu: Contributed }): void {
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
export function infoNotice(authority: ExtensionAuthority, notices: NoticesStore, current: () => boolean): MenuActs['info'] {
  return (binding, demand, about) => {
    const producer = notices.forSource(contributorOf(binding));
    const title = noticeTitle(binding.declaration.label, about);
    const say = (text: string, severity: 'info' | 'warning') => {
      if (current() && authority.current(demand)) {
        producer.notify({ title, detail: text, ...(severity === 'info' ? { details: text } : {}), severity, initiator: 'user' });
      }
    };

    void evaluateExtensionFeature(authority, demand).then(
      result => {
        if ('text' in result) {
          say(result.text, 'info');
        }
      },
      () => {
        say('Information unavailable.', 'warning');
      },
    ).finally(() => {
      authority.endDemand(demand);
    });
  };
}

/**
 * The command act of a surface that has no place of its own to say that a command runs: the person is told through the window's notices, and an item that runs is offered disabled in every menu of the window (`commandsOf`). `reach` is the window's navigation as the surface has it,
 * for a command that opens a page of its own plugin.
 */
export function commandActs(authority: ExtensionAuthority, notices: NoticesStore, current: () => boolean, name: MenuActs['name'], reach: () => ExtensionMenuNavigation | null): NonNullable<MenuActs['command']> {
  const commands = commandsOf(authority);
  const host = { name, openPage: (contributor: string, page: string, params: Readonly<Record<string, string>>, on: string | undefined) => reach()?.openPage(contributor, page, params, on) === true };
  return { commands, run: (_binding, demand, chosen) => {
    void carryOutCommand({ authority, commands, notices, host, current, ...chosen }, demand);
  } };
}

/** What a menu does with a choice on a page that has no strip of its own (a list, a custom page): information is told as a notice, a command is run, and a view opens in the sidebar where the window can open it. */
export function sidebarActs(
  authority: ExtensionAuthority,
  scope: Pick<MenuActs, 'current' | 'watch'> & { readonly connection: string | undefined },
  navigation: ExtensionMenuNavigation | null,
  notices: NoticesStore,
  name: MenuActs['name'],
): MenuActs {
  const { current, watch, connection } = scope;
  return {
    current,
    watch,
    destination(binding) {
      const { declaration } = binding;
      if (declaration.kind !== 'menu' || declaration.action.kind !== 'openView') {
        return undefined;
      }

      const sidebar = menuDestination(binding, authority.point(declaration.action.point), 'sidebar');
      return sidebar && navigation?.canOpenSidebar(binding, connection) ? sidebar : undefined;
    },
    info: infoNotice(authority, notices, current),
    openView(binding, demand) {
      if (!navigation?.openSidebar(binding, connection, () => current() && authority.current(demand))) {
        authority.endDemand(demand);
      }
    },
    command: commandActs(authority, notices, current, name, () => navigation),
    name,
  };
}

/**
 * What the menu of a list's row does with a choice: what the row's `sidebar` acts do, and an item that opens a tab opens the row's own detail page (`detail`: the page the list says the row's object has) in the tab the menu was opened in, with the tab selected when the page is ready. The page's `current`
 * ends with that move, so what the choice holds to afterwards is the origin's (`detail.current`).
 */
export function rowActs(authority: ExtensionAuthority, navigation: ExtensionMenuNavigation | null, sidebar: MenuActs, detail: DetailLaunch): MenuActs {
  return {
    ...sidebar,
    destination(binding) {
      const { declaration } = binding;
      const tab = declaration.kind === 'menu' && declaration.action.kind === 'openView' ? menuDestination(binding, authority.point(declaration.action.point), 'detail-tab') : undefined;
      if (!tab) {
        return sidebar.destination(binding);
      }

      return navigation?.canOpenDetail(binding, detail) ? tab : undefined;
    },
    openView(binding, demand, destination) {
      if (destination.placement !== 'detail-tab') {
        sidebar.openView(binding, demand, destination);
      } else if (!navigation?.openDetail(binding, detail, detail.current)) {
        authority.endDemand(demand);
      }
    },
  };
}
