import type { ColumnChooserColumn } from '@omniviewdev/kit';
import { OFFER_ORDER } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ArrangedItem, ChromeLayoutStore, ColumnLayouts } from '../../../page/columnLayout';
import { StatusItems, TopItems } from '../../../shell/chrome/kinds';
import type {
  ChromeBar,
  ChromeBindings,
  ChromeChoices,
  ChromeCustomizing,
} from '../../../shell/chrome/types';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import { commandActs } from '../extensions/extensionMenu';
import { contributorName } from '../notices/notices';
import { hintOf, hostOrder, type Ranked } from '../extensions/extensionOrder';
import {
  chromeItemsOf,
  hidingItem,
  itemsOfLayout,
  layoutOfItems,
  withChromeItems,
} from './arrange';
import { createChromeFacts } from './chromeFacts';
import type { HostItemStore } from '../../../shell/chrome/hostItems';
import type { ItemPlacement } from '../../../shell/chrome/itemFace';
import { hostOfferOf } from './hostOffers';
import { createItemController, type ChromeNavigation, type ItemController } from './items';
import { hasItems, pointOf } from './points';
import type { ChromeSources } from './useChromeBindings';
import { addListener, tellAll } from '../../../listen';

// The bars as the shell reads them (the status bar and the top row), made from the item controller and what a person can do with a bar: the controller says which items stand in a bar, and this adds Hide, the list of Customize layout and the report of an item that
// did not draw. The shell knows none of it: it is given `ChromeBindings` (`shell/chrome/types.ts`) and draws what they say, with the components that are here, in the same chunk as the controller. This module is what `useChromeBindings` reads after the window's first
// paint, for a window that has something to put in a bar, and nothing else in the window imports it.

const WAITING = 'Layout choices are loading';
const UNREADABLE = 'Layout choices could not be read';

type Parts = {
  readonly controller: ItemController;
  readonly authority: ExtensionAuthority;
  readonly layouts: ChromeLayoutStore;
  readonly hostItems: HostItemStore;
};

/**
 * What the list of Customize layout shows for one bar: the offers there are at its point now (the ones the person hid included: hiding does not turn an offer off, so it is still active) and the host's own items, in the order the bar draws them when
 * nothing was arranged, and what the person arranged. Made when the list asks, and made again only when the document, the host's items or the catalogue changed.
 */
function choicesOf(
  placement: ItemPlacement,
  { authority, layouts, hostItems }: Parts,
): () => ChromeChoices {
  const point = pointOf(placement);
  let kept:
    | {
        readonly document: unknown;
        readonly catalogue: unknown;
        readonly specs: unknown;
        readonly choices: ChromeChoices;
      }
    | undefined;
  return () => {
    const document = layouts.snapshot();
    const catalogue = authority.catalogue();
    const specs = hostItems.items(placement);
    if (kept?.document === document && kept.catalogue === catalogue && kept.specs === specs) {
      return kept.choices;
    }

    const bindings = authority.point(point);
    const hints = new Map(bindings.map((binding) => [binding.offer, hintOf(binding.declaration)]));
    const entries = catalogue.points.find((candidate) => candidate.point === point)?.entries ?? [];
    const rows: Array<Ranked & { readonly header: string }> = [
      ...entries
        .filter((entry) => entry.state === 'active')
        .map((entry) => ({
          id: entry.offer,
          hint: hints.get(entry.offer) ?? OFFER_ORDER.default,
          header: entry.label,
        })),
      // The catalogue is of what plugins add.
      ...bindings
        .filter((binding) => hostOfferOf(binding) !== undefined)
        .map(({ offer, declaration }) => ({
          id: offer,
          hint: hintOf(declaration),
          header: declaration.label,
        })),
      ...specs.map((spec) => ({
        id: spec.id,
        hint: spec.order ?? OFFER_ORDER.default,
        header: spec.label,
      })),
    ];
    const items: readonly ColumnChooserColumn[] = rows
      .sort(hostOrder)
      .map(({ id, header }) => ({ id, header }));
    const choices: ChromeChoices = {
      items,
      layout: layoutOfItems(chromeItemsOf(document, placement)),
      unwritable: document.writable ? undefined : layouts.unreadable() ? UNREADABLE : WAITING,
    };
    kept = { document, catalogue, specs, choices };
    return choices;
  };
}

/** Whether the list of Customize layout is open, for one bar: one store, so that the bar's own menu and the palette's command open the same list. It remembers the control that had the focus when it was asked for, which takes the focus back when the list closes. */
function customizeOf(): ChromeBar['customize'] {
  let state: ChromeCustomizing | undefined;
  const listeners = new Set<() => void>();
  const set = (next: ChromeCustomizing | undefined) => {
    state = next;
    tellAll(listeners);
  };

  return {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => state,
    open: () => {
      if (state === undefined) {
        set({ from: document.activeElement });
      }
    },
    close: () => {
      if (state !== undefined) {
        set(undefined);
      }
    },
  };
}

function barOf(placement: ItemPlacement, parts: Parts): ChromeBar {
  const { controller, authority, layouts, hostItems } = parts;
  const store = controller.bar(placement);
  const write = (items: readonly ArrangedItem[]) => {
    layouts.writer()(withChromeItems(layouts.snapshot(), placement, items));
  };

  return {
    // The controller tells of what is drawn. What there is to arrange is more than that: an item the person hid comes and goes with nothing drawn.
    subscribe: (listener) => {
      const stops = [
        store.subscribe(listener),
        hostItems.subscribe(listener),
        authority.subscribePoint(pointOf(placement), listener),
      ];
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    ids: store.ids,
    entry: store.entry,
    arrangeable: () => hasItems(authority, hostItems, placement),
    activate: (id) => {
      controller.activate(placement, id);
    },
    hide: (id) => {
      write(hidingItem(chromeItemsOf(layouts.snapshot(), placement), id));
    },
    failed: (id, error) => {
      controller.failed(placement, id, error);
    },
    arrangement: {
      // The list is drawn from the document and from what the bar holds: it is told when either changes, and the catalogue is read when it asks and never followed.
      subscribe: (listener) => {
        const stops = [layouts.subscribe(listener), store.subscribe(listener)];
        return () => {
          for (const stop of stops) {
            stop();
          }
        };
      },
      getSnapshot: choicesOf(placement, parts),
      write: (next) => {
        write(itemsOfLayout(next));
      },
    },
    customize: customizeOf(),
  };
}

/** The bars a window draws, from its item controller: each bar and the component that draws its items. */
export function createChromeBindings(parts: Parts): ChromeBindings {
  return {
    statusBar: { bar: barOf('status-bar', parts), Items: StatusItems },
    topBar: { bar: barOf('top-bar', parts), Items: TopItems },
  };
}

/** What a window that has what the bars are made from starts them with. */
export type ChromeStart = {
  readonly authority: ExtensionAuthority;
  readonly layouts: Pick<ColumnLayouts, 'chrome'>;
  readonly hostItems: HostItemStore;
  /** The window's other sources as they are at the moment it is asked: its tabs, notices and plugins are the window's for as long as it lives, and a command that opens a page asks for the navigation of the moment it runs. */
  readonly now: () => ChromeSources;
  /** Calls `changed` whenever the navigation that `now` gives is another one: an item that opens a view is a button only where the window has somewhere to open it. Answers the stop. */
  readonly navigated: (changed: () => void) => () => void;
};

/** An item controller for the window, started, and the bars it makes; `stop` lets go of it. The controller starts working when it is made. */
export function startChrome({ authority, layouts, hostItems, now, navigated }: ChromeStart): {
  readonly bindings: ChromeBindings;
  readonly stop: () => void;
} {
  const { tabs, notices, plugins } = now();
  const navigation: ChromeNavigation = { current: () => now().navigation, subscribe: navigated };
  // What runs a command is the one every surface is given: the window's record of what runs, and the run itself, which asks the person when the offer says so, runs the code and tells them in the contributor's name. A bar is the window's own: its scope never ends before the window does.
  const command = commandActs(
    authority,
    notices,
    () => true,
    (plugin) => contributorName(plugins.getSnapshot(), authority, plugin),
    navigation.current,
  );
  const controller = createItemController({
    authority,
    facts: createChromeFacts(tabs),
    layouts: layouts.chrome,
    hostItems,
    command,
    navigation,
  });
  return {
    bindings: createChromeBindings({ controller, authority, layouts: layouts.chrome, hostItems }),
    stop: () => {
      controller.dispose();
    },
  };
}
