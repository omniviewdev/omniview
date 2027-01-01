import type { PopoverWidth } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import {
  HOST_OWNER,
  OFFER_ORDER,
  PLACEMENTS,
  PLACEMENTS_BY_KIND,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type {
  ArrangedItem,
  ChromeLayoutSnapshot,
  ChromeLayoutStore,
} from '../../../page/columnLayout';
import { line } from '../../../shell/core/notices/text';
import {
  EXTENSION_INPUT_CHANGED,
  type ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionDemand,
  type ExtensionOutlet,
  type ExtensionPlacement,
} from '../extensions/extensionAuthority';
import { commandKey } from '../extensions/extensionCommand';
import { commandActionOf, openViewActionOf } from '../extensions/extensionDeclarations';
import { messageOf, tell } from '../extensions/extensionDiagnostics';
import type { MenuActs } from '../extensions/extensionMenu';
import type { ExtensionMenuNavigation } from '../extensions/extensionMenuNavigation';
import { arranged, hintOf, type Arranged } from '../extensions/extensionOrder';
import {
  EXTENSION_DEADLINE_MS,
  loadExtensionFeature,
  type Feature,
} from '../extensions/extensionRoleLoader';
import { arrangeBar, arrangementOf, chromeItemsOf } from './arrange';
import type { ChromeFacts, ChromeFactsStore } from './chromeFacts';
import type { HostBarSpec, HostItemStore } from '../../../shell/chrome/hostItems';
import { sameFace } from '../../../shell/chrome/face';
import { hostOfferOf } from './hostOffers';
import { readItem, refusal, type ItemRead } from './itemResult';
import { type BarFace, type ItemPlacement } from '../../../shell/chrome/itemFace';
import { addListener } from '../../../listen';

// The items of the window's bars (the status bar and the top row): what plugins offer at the host's points `host/status-bar` and `host/top-bar`, kept live, and what the host itself says (`hostItems.tsx`), as one set of entries for each bar, in the order a
// person arranged. One controller for the window, no React: the shell reads it as an external store. It owns, for every placement of the catalogue that takes items, one lease of the extension authority (so a placement added to the catalogue needs no code here),
// and for every offer the authority admits at it, one `watch` of the contributor's code that runs while the item is drawn and stops when it is not.
//
// WHEN. Nothing is read, begun or called before the window's first paint (the catalogue's `load: idle-after-paint`: two animation frames, then an idle moment) or while the layout document's first read is out (a hidden item never loads, even for the moment the document
// takes to arrive). A hidden window runs nothing: its leases are closed, which aborts every `watch`, and it holds no timer or frame; what the bars showed stays, and everything starts again when it is shown. At most `ITEM_LANE` loads and first calls are in flight.
//
// WHAT. A value is read against the placement's `result` before anything of it is kept (`itemResult.ts`); one that cannot be drawn, a `watch` that throws and a first value that does not come in `EXTENSION_DEADLINE_MS` are failures of stage `evaluate`, and the
// item draws its failure look. A failed item is not run again by a timer: it runs again when its input changes, when it is shown after a hide, or when its plugin reloads.
//
// HOW OFTEN. One paint for each animation frame and at most four a second for one item, the last value kept; the first value in the next frame. A face that is the same as the one shown changes nothing, and an item has one frozen entry for as long as it says
// the same, so a paint of one item replaces that item's entry alone. The controller holds at most one timer or one frame at a time, for the earliest thing it waits for (a publish, or a first value's deadline), and none when it waits for nothing.
//
// PRESS. An item that carries a command is chosen by a press and by nothing else: the press takes a lease of its own, as the opening of a menu does for the item it offers, and the run is the one every surface has (`carryOutCommand`, through the `command` the window gives
// the controller). The item shows its busy mark for as long as the command runs, and a press while it runs does nothing. No chord, no timer and no `watch` has a part in it.
//
// OPEN. An item that opens a view is a button only while the window has somewhere to open it: the view is a local offer of its contributor, bound to the sidebar point the item names, and the window can open it only in the sidebar it has mounted now, the shown plugin's, for
// the connection of the tab on screen (`ExtensionMenuNavigation.canOpenSidebar`). Anywhere else the item is a mark, never a button that does nothing. The controller asks again when the window's navigation or the connection changes, and never loads the view: the window does,
// when the person arrives at it, and the module of the view is not read for an item that is only drawn.

/** At most this many loads and first calls of an item's `watch` are in flight at once. */
export const ITEM_LANE = 4;
/** The least time between two paints of one item: at most four a second. */
export const ITEM_REPAINT_MS = 250;
/** How long the window may take to be idle before the gate opens anyway. */
const IDLE_TIMEOUT_MS = 1000;
const UNANSWERED = `It did not answer within ${String(EXTENSION_DEADLINE_MS / 1000)} s.`;

/** What a bar draws of one item. */
export type BarEntry = {
  /** The qualified id of the offer (`<plugin>/<offer>`), or the host's (`host/<name>`): the id the layout document files the person's arrangement under. */
  readonly id: string;
  /** The offer's label, or the host item's: its accessible name and its name in a menu. */
  readonly label: string;
  /** What it shows. Nothing for an item that failed, which draws its failure look. */
  readonly face: BarFace | undefined;
  readonly failed: boolean;
  /** What a press does: nothing, draws information in a popover, or acts (runs a command, or opens the view that the item names, where the window has somewhere to open it). */
  readonly press: 'none' | 'popover' | 'press';
  /** Its command runs now: the bar draws its busy mark, whatever the item emitted, and a press does nothing until the run ends. */
  readonly busy: boolean;
  /** What a host item's popover draws. */
  readonly content?: ReactNode;
  /** How wide a host item's popover is; narrow where it says nothing. */
  readonly width?: PopoverWidth | undefined;
};

/** One bar as an external store. `ids` is the same array until an item comes, goes or changes its place; `entry` is the same object until that item changes, so each item reads its own and a paint of one renders no other. */
export type BarStore = {
  readonly subscribe: (listener: () => void) => () => void;
  /** The ids of the entries in the order they are drawn, without the ones a person hid. */
  readonly ids: () => readonly string[];
  readonly entry: (id: string) => BarEntry | undefined;
};

export type ItemController = {
  readonly bar: (placement: ItemPlacement) => BarStore;
  /** What a press on an item that acts does: the function of one of the window's own, or the command of an offer's item, which asks the question its offer declares, runs the code and tells the person what came of it. */
  readonly activate: (placement: ItemPlacement, id: string) => void;
  /** Closes the leases, stops every `watch`, and lets go of the window. */
  readonly dispose: () => void;
  /** The drawing of an item threw: recorded in the offer's name, at stage `render`; one of the host's own is said on the console, as a boundary says what nothing records. */
  readonly failed: (placement: ItemPlacement, id: string, error: unknown) => void;
};

/** The window's navigation as it is now, and when it changes (the page on screen, the sidebar that is mounted): what an item that opens a view asks whether there is somewhere to open it, and opens it with. `null` while the window has none. */
export type ChromeNavigation = {
  readonly current: () => ExtensionMenuNavigation | null;
  readonly subscribe: (listener: () => void) => () => void;
};

export type ItemControllerOptions = {
  readonly authority: ExtensionAuthority;
  /** The facts of the chrome points: the tab on screen. */
  readonly facts: ChromeFactsStore;
  /** The order and hiding a person chose for the bars. */
  readonly layouts: ChromeLayoutStore;
  readonly hostItems: HostItemStore;
  /** What runs a command: the window's record of what runs and the run itself, as every surface that offers commands is given them (`commandActs`). A press on an item that carries a command is run by it. */
  readonly command: NonNullable<MenuActs['command']>;
  /** Where an item that opens a view opens it. */
  readonly navigation: ChromeNavigation;
};

/** What an item shows or its failure: frozen, and compared by content. */
type Look = { readonly face: BarFace | undefined; readonly failed: boolean };
const BLANK: Look = Object.freeze({ face: undefined, failed: false });
const FAILED: Look = Object.freeze({ face: undefined, failed: true });
const sameLook = (a: Look, b: Look): boolean => a.failed === b.failed && sameFace(a.face, b.face);

/** The `watch` of one demand: it begins with the demand and ends with it. */
type Run = {
  readonly demand: ExtensionDemand;
  ended: boolean;
  /** A valid value has come (or `undefined`, which hides the item). */
  answered: boolean;
  began: number;
  /** When its first value is due, until it comes. */
  deadline: number | undefined;
};

type Item = {
  readonly binding: ExtensionBinding;
  readonly placement: ItemPlacement;
  /** What the bar shows of it now. */
  shown: Look;
  /** What it is to show: the last value that was emitted, or its failure, or nothing after its input changed. It is shown at the next frame the item may repaint at. */
  want: Look;
  /** When `shown.face` was shown. */
  at: number;
  run: Run | undefined;
  /** The entry made for `shown`, until `shown` changes. */
  entry: BarEntry | undefined;
  /** The sentence of the failure that was last said of it, so that a watch that emits the same wrong value a hundred times a second is said once. */
  reported: string | undefined;
  /** What its command is recorded under while it runs, for an item that carries one. */
  readonly key: string | undefined;
  /** Whether its command runs now: what its entry says. */
  busy: boolean;
  /** The item names a view to open. */
  readonly opens: boolean;
  /** The window has somewhere to open that view now: what its entry says. */
  openable: boolean;
};

type View = { readonly ids: readonly string[]; readonly entries: ReadonlyMap<string, BarEntry> };
const NO_VIEW: View = Object.freeze({ ids: Object.freeze([]), entries: new Map() });
const NO_ITEMS: readonly ArrangedItem[] = Object.freeze([]);

/** One bar: its lease, what the person arranged for it, the items the authority admits at it and what it shows. */
type Slot = {
  readonly placement: ItemPlacement;
  /** `host/<point>`. */
  readonly point: string;
  /** What the person's arrangement is filed under in the authority (`ExtensionOutlet.place`). */
  readonly place: string;
  readonly holder: Record<string, unknown>;
  token: ExtensionPlacement | undefined;
  /** The items of this bar in the layout document, and what the authority was told of them. */
  list: readonly ArrangedItem[];
  held: Arranged | undefined;
  readonly items: Map<ExtensionBinding, Item>;
  view: View;
};

/** Thrown to a reader of a value that its `watch` has ended, by the check that reads call after each step a trap could withdraw it in. */
const WITHDRAWN = new Error('The watch ended.');

/** After the window's first paint: two animation frames, then an idle callback where the engine has one (WebKit has none: the next task). The answer cancels it. */
function afterPaint(then: () => void): () => void {
  let cancel: () => void = () => undefined;
  const first = requestAnimationFrame(() => {
    const second = requestAnimationFrame(() => {
      if (typeof requestIdleCallback === 'function') {
        const idle = requestIdleCallback(then, { timeout: IDLE_TIMEOUT_MS });
        cancel = () => {
          cancelIdleCallback(idle);
        };
      } else {
        const task = setTimeout(then, 0);
        cancel = () => {
          clearTimeout(task);
        };
      }
    });
    cancel = () => {
      cancelAnimationFrame(second);
    };
  });
  cancel = () => {
    cancelAnimationFrame(first);
  };

  return () => {
    cancel();
  };
}

const pressOf = (binding: ExtensionBinding, openable: boolean): BarEntry['press'] => {
  const { declaration } = binding;
  if (
    hostOfferOf(binding)?.run !== undefined ||
    commandActionOf(declaration) !== undefined ||
    (openViewActionOf(declaration) !== undefined && openable)
  ) {
    return 'press';
  }

  return declaration.kind === 'item' && declaration.action?.kind === 'info' ? 'popover' : 'none';
};

class Items implements ItemController {
  readonly #authority: ExtensionAuthority;
  readonly #layouts: ChromeLayoutStore;
  readonly #hostItems: HostItemStore;
  readonly #command: ItemControllerOptions['command'];
  readonly #navigation: ChromeNavigation;
  readonly #factsStore: ChromeFactsStore;
  /** One for the controller's life: a lease that is placed again with another visit is closed and made anew, and so is every demand of it. */
  readonly #visit: Record<string, unknown> = {};
  readonly #slots: readonly Slot[];
  readonly #bars: ReadonlyMap<ItemPlacement, BarStore>;
  readonly #listeners = new Set<() => void>();
  readonly #stops: Array<() => void> = [];
  readonly #hostEntries = new WeakMap<HostBarSpec, BarEntry>();
  /** The loads and first calls waiting for the lane, in the order they came. */
  readonly #entering = new Set<() => void>();
  /** The leases that presses took, until their commands end. */
  readonly #leases = new Set<ExtensionPlacement>();
  #lane = 0;
  #facts: ChromeFacts;
  #snapshot: ChromeLayoutSnapshot | undefined;
  #waiting: boolean;
  #hidden: boolean;
  #open = false;
  #cancelGate: (() => void) | undefined;
  #frame: number | undefined;
  #timer: ReturnType<typeof setTimeout> | undefined;
  /** When the timer fires. */
  #at: number | undefined;
  #queued = false;
  #disposed = false;

  constructor({
    authority,
    facts,
    layouts,
    hostItems,
    command,
    navigation,
  }: ItemControllerOptions) {
    this.#authority = authority;
    this.#layouts = layouts;
    this.#hostItems = hostItems;
    this.#command = command;
    this.#navigation = navigation;
    this.#factsStore = facts;
    this.#facts = facts.getSnapshot();
    this.#hidden = document.hidden;
    this.#waiting = layouts.waiting();
    this.#slots = PLACEMENTS_BY_KIND.item.map((placement): Slot => ({
      placement,
      point: `${HOST_OWNER}/${PLACEMENTS[placement].hostPoint.id}`,
      place: `chrome/${placement}`,
      holder: {},
      token: undefined,
      list: NO_ITEMS,
      held: undefined,
      items: new Map(),
      view: NO_VIEW,
    }));
    this.#bars = new Map(
      this.#slots.map((slot) => [
        slot.placement,
        {
          subscribe: this.#subscribe,
          ids: () => slot.view.ids,
          entry: (id: string) => slot.view.entries.get(id),
        },
      ]),
    );
    this.#stops.push(
      facts.subscribe(this.#onFacts),
      layouts.subscribe(this.#onLayout),
      hostItems.subscribe(() => {
        this.#commit();
      }),
      // What runs is told by whoever runs it, and a bar draws the busy mark of its items for it.
      command.commands.subscribe(() => {
        this.#commit();
      }),
      // Where a view can be opened is the window's navigation, which changes with the page on screen.
      navigation.subscribe(() => {
        this.#commit();
      }),
      // What the authority admits at a point changes when an offer comes or goes, is turned off or reloads: it says so, and nothing here polls.
      ...this.#slots.map((slot) => authority.subscribePoint(slot.point, this.#reconcileSoon)),
    );
    document.addEventListener('visibilitychange', this.#onVisibility);
    this.#applyLayout();
    if (!this.#hidden) {
      this.#place();
      this.#gate();
    }
  }

  bar(placement: ItemPlacement): BarStore {
    return this.#bars.get(placement)!;
  }

  activate(placement: ItemPlacement, id: string): void {
    const press = this.#hostItems.items(placement).find((spec) => spec.id === id)?.press;
    if (press?.kind === 'press') {
      press.run();
      return;
    }

    const slot = this.#slots.find((candidate) => candidate.placement === placement)!;
    for (const item of slot.items.values()) {
      if (item.binding.offer === id && slot.view.entries.has(id)) {
        const own = hostOfferOf(item.binding);
        if (own !== undefined) {
          own.run?.();
        } else if (item.key !== undefined) {
          this.#press(slot, item, item.key);
        } else if (item.openable) {
          this.#openView(slot, item);
        }

        return;
      }
    }
  }

  dispose(): void {
    if (this.#disposed) {
      return;
    }

    this.#disposed = true;
    for (const stop of this.#stops) {
      stop();
    }

    document.removeEventListener('visibilitychange', this.#onVisibility);
    this.#cancelGate?.();
    this.#cancelGate = undefined;
    for (const lease of this.#leases) {
      this.#authority.endPlacement(lease);
    }

    this.#leases.clear();
    this.#close();
    this.#idle();
    this.#listeners.clear();
  }

  failed(placement: ItemPlacement, id: string, error: unknown): void {
    for (const slot of this.#slots) {
      if (slot.placement === placement) {
        for (const item of slot.items.values()) {
          if (item.binding.offer === id && hostOfferOf(item.binding) === undefined) {
            this.#authority.diagnostics.failed(item.binding, 'render', error);
            return;
          }
        }
      }
    }

    console.error(`[placements] ${id} at ${placement} failed to render`, error);
  }

  readonly #subscribe = (listener: () => void): (() => void) =>
    addListener(this.#listeners, listener);

  // ── the window ───────────────────────────────────────────────────────────────

  readonly #onVisibility = (): void => {
    if (document.hidden === this.#hidden) {
      return;
    }

    this.#hidden = document.hidden;
    if (this.#hidden) {
      this.#cancelGate?.();
      this.#cancelGate = undefined;
      this.#close();
      this.#idle();
      return;
    }

    // The tab may have changed while the window was hidden: nothing was told of it.
    this.#facts = this.#factsStore.getSnapshot();
    this.#place();
    if (this.#open) {
      this.#reconcile();
    } else {
      this.#gate();
    }
  };

  readonly #onFacts = (): void => {
    const facts = this.#factsStore.getSnapshot();
    if (facts !== this.#facts) {
      this.#facts = facts;
      if (!this.#hidden) {
        // The authority ends the demand of every item whose projected input changed, and keeps the rest; what each point may show changes with the facts, and it does not say so.
        this.#place();
        this.#reconcileSoon();
      }
    }
  };

  readonly #onLayout = (): void => {
    const changed = this.#applyLayout();
    const waiting = this.#layouts.waiting();
    if (changed || waiting !== this.#waiting) {
      this.#waiting = waiting;
      this.#reconcileSoon();
    }
  };

  /** What the person arranged, told to the authority before any demand begins, so that an offer they hid is never one. */
  #applyLayout(): boolean {
    const snapshot = this.#layouts.snapshot();
    if (snapshot === this.#snapshot) {
      return false;
    }

    this.#snapshot = snapshot;
    for (const slot of this.#slots) {
      const list = chromeItemsOf(snapshot, slot.placement);
      if (list !== slot.list) {
        slot.list = list;
        const arrangement = arrangementOf(list);
        this.#authority.setArrangement(slot.place, arrangement);
        slot.held = arranged(arrangement);
      }
    }

    this.#commit();
    return true;
  }

  /** What a bar's lease is placed as: the host's point, no connection and no scope key of its own, and the facts as they are. */
  #outlet({ point, placement, place }: Slot): ExtensionOutlet {
    return {
      point,
      owner: HOST_OWNER,
      placement,
      ready: true,
      visible: true,
      visit: this.#visit,
      subject: HOST_OWNER,
      place,
      context: this.#facts,
    };
  }

  /** The leases, with the facts as they are. Placing one again with the same visit keeps it and checks every demand of it: the authority ends the ones whose input is not what it was (`EXTENSION_INPUT_CHANGED`). */
  #place(): void {
    for (const slot of this.#slots) {
      slot.token = this.#authority.setPlacement(slot.holder, this.#outlet(slot));
    }
  }

  /**
   * A press on an item that carries a command. The record of what runs is taken first, so that a second press does nothing; then one lease of its own at the item's point, with the facts as they are, and a demand of it: the item's `watch` goes on under the lease it has, and a
   * choice is checked as every choice is, when it is made. The run is the one of every surface: it asks the question the offer declares, runs the code and tells the person, and ends the demand; the lease and the busy mark end with it.
   */
  #press(slot: Slot, item: Item, key: string): void {
    const end = this.#command.commands.begin(key);
    if (end === undefined) {
      return;
    }

    const lease = this.#authority.setPlacement({}, this.#outlet(slot));
    const demand =
      lease === undefined ? undefined : this.#authority.beginDemand(lease, item.binding);
    if (lease === undefined || demand === undefined) {
      end();
      if (lease !== undefined) {
        this.#authority.endPlacement(lease);
      }

      return;
    }

    this.#leases.add(lease);
    this.#command.run(item.binding, demand, {
      release: () => {
        end();
        this.#leases.delete(lease);
        this.#authority.endPlacement(lease);
      },
      about: undefined,
    });
  }

  /**
   * A press on an item that opens a view. As every choice is, it is checked when it is made: it takes a lease of its own at the item's point, with the facts as they are, and begins a demand of it, which the authority refuses when the item no longer applies (its
   * conditions, the person's hiding). The window then opens the view the item names in the sidebar it has mounted, for the connection of the tab on screen, or opens nothing where it has none. The lease ends with the call: what the navigation waits for after it, the person's answer
   * to a question about unsaved changes, is held to the destination it was chosen for when it comes (`openSidebar` asks the window again), and the item's own `watch` is untouched.
   */
  #openView(slot: Slot, item: Item): void {
    const navigation = this.#navigation.current();
    if (navigation === null) {
      return;
    }

    const lease = this.#authority.setPlacement({}, this.#outlet(slot));
    if (lease === undefined) {
      return;
    }

    try {
      if (this.#authority.beginDemand(lease, item.binding) !== undefined) {
        navigation.openSidebar(item.binding, this.#facts.connection, () => !this.#disposed);
      }
    } finally {
      this.#authority.endPlacement(lease);
    }
  }

  /** The leases end, and with them every demand and every `watch`. */
  #close(): void {
    for (const slot of this.#slots) {
      this.#authority.setPlacement(slot.holder, undefined);
      slot.token = undefined;
    }
  }

  /** Whether a demand may begin: the window's first paint is behind it, it is shown, and the layout document has been read or has run out of time. */
  #running(): boolean {
    return this.#open && !this.#hidden && !this.#disposed && !this.#layouts.waiting();
  }

  #gate(): void {
    if (!this.#open && this.#cancelGate === undefined) {
      this.#cancelGate = afterPaint(() => {
        this.#cancelGate = undefined;
        this.#open = true;
        this.#reconcile();
      });
    }
  }

  // ── the demands ──────────────────────────────────────────────────────────────

  readonly #reconcileSoon = (): void => {
    if (!this.#queued) {
      this.#queued = true;
      queueMicrotask(() => {
        this.#queued = false;
        this.#reconcile();
      });
    }
  };

  /** Makes what runs what the authority admits now: a demand for each item it shows that has none, and nothing for one it does not. */
  #reconcile(): void {
    if (!this.#running()) {
      return;
    }

    for (const slot of this.#slots) {
      const { token } = slot;
      if (token === undefined) {
        continue;
      }

      const eligible = this.#authority.eligible(token);
      const shown = new Set(eligible);
      for (const item of slot.items.values()) {
        if (!shown.has(item.binding)) {
          if (item.run !== undefined) {
            this.#authority.endDemand(item.run.demand);
          }

          slot.items.delete(item.binding);
        }
      }

      for (const binding of eligible) {
        let item = slot.items.get(binding);
        if (item === undefined) {
          const key =
            commandActionOf(binding.declaration) === undefined
              ? undefined
              : commandKey(binding, { subject: HOST_OWNER });
          const opens = openViewActionOf(binding.declaration) !== undefined;
          item = {
            binding,
            placement: slot.placement,
            shown: BLANK,
            want: BLANK,
            at: 0,
            run: undefined,
            entry: undefined,
            reported: undefined,
            // Where it opens is asked of the window with what every bar shows, at the end of this.
            key,
            busy: key !== undefined && this.#command.commands.running(key),
            opens,
            openable: false,
          };
          slot.items.set(binding, item);
        }

        if (item.run === undefined) {
          this.#begin(item, token);
        }
      }
    }

    this.#commit();
    this.#arm();
  }

  #begin(item: Item, token: ExtensionPlacement): void {
    // Nothing is begun twice for one offer at a lease: a second demand retires the first. Nothing here begins a demand while one is live.
    const demand = this.#authority.beginDemand(token, item.binding);
    if (demand === undefined) {
      return; // Not now (its input cannot be made, or it is crowded out): the next change of what the authority admits asks again.
    }

    const run: Run = { demand, ended: false, answered: false, began: 0, deadline: undefined };
    item.run = run;
    demand.signal.addEventListener(
      'abort',
      () => {
        this.#ended(item, run);
      },
      { once: true },
    );
    const own = hostOfferOf(item.binding);
    if (own === undefined) {
      void this.#start(item, run);
      return;
    }

    // The window's own code: there is nothing to read, and what it says is typed.
    own.watch(
      (face) => {
        if (!run.ended) {
          this.#want(item, face === null ? BLANK : Object.freeze({ face, failed: false }));
        }
      },
      { signal: demand.signal },
    );
  }

  /** The demand ended: its offer was withdrawn or hidden, its lease closed, its contributor reloaded, or its input changed. */
  #ended(item: Item, run: Run): void {
    run.ended = true;
    run.deadline = undefined;
    if (item.run === run) {
      item.run = undefined;
    }

    // A face belongs to its input: what another connection's value was is not shown for this one. Every other end keeps it, which is what a window shown again has until its `watch` says something.
    if (run.demand.signal.reason === EXTENSION_INPUT_CHANGED) {
      item.reported = undefined;
      this.#want(item, BLANK);
    }

    this.#reconcileSoon();
  }

  async #start(item: Item, run: Run): Promise<void> {
    const release = await this.#enter(run.demand.signal);
    if (release === undefined) {
      return;
    }

    try {
      const feature = await this.#load(item, run);
      if (feature !== undefined && this.#live(run)) {
        this.#call(item, run, feature);
      }
    } finally {
      release();
    }
  }

  /** The lane: at most `ITEM_LANE` loads and first calls at a time. Nothing once the demand has ended. */
  async #enter(signal: AbortSignal): Promise<(() => void) | undefined> {
    return new Promise((resolve) => {
      const waiting = this.#entering;
      const take = () => {
        signal.removeEventListener('abort', leave);
        waiting.delete(take);
        this.#lane++;
        let released = false;
        resolve(() => {
          if (!released) {
            released = true;
            this.#lane--;
            waiting.values().next().value?.();
          }
        });
      };

      function leave() {
        waiting.delete(take);
        resolve(undefined);
      }

      if (signal.aborted) {
        leave();
      } else if (this.#lane < ITEM_LANE) {
        take();
      } else {
        waiting.add(take);
        signal.addEventListener('abort', leave, { once: true });
      }
    });
  }

  async #load(item: Item, run: Run): Promise<Feature | undefined> {
    try {
      return await loadExtensionFeature(
        this.#authority,
        run.demand,
        item.binding.declaration.id,
        run.demand.signal,
      );
    } catch {
      // The loader said why it failed, in the record of the offer; a demand that was withdrawn meanwhile is nobody's failure.
      if (this.#live(run)) {
        this.#want(item, FAILED);
      }

      return undefined;
    }
  }

  /** Whether the demand still holds, as the authority says it at this moment. */
  #live(run: Run): boolean {
    return !run.ended && !this.#disposed && this.#authority.current(run.demand);
  }

  #call(item: Item, run: Run, feature: Feature): void {
    const { demand } = run;
    run.began = performance.now();
    run.deadline = run.began + EXTENSION_DEADLINE_MS;
    this.#arm();
    let returned: unknown;
    try {
      returned = feature(
        demand.input,
        (value: unknown) => {
          this.#emitted(item, run, value);
        },
        demand.signal,
      );
    } catch (thrown) {
      this.#fail(item, run, thrown);
      return;
    }

    // A `watch` written as an `async` function that fails has thrown too.
    if (returned instanceof Promise) {
      returned.catch((thrown: unknown) => {
        if (this.#live(run)) {
          this.#fail(item, run, thrown);
        }
      });
    }
  }

  #emitted(item: Item, run: Run, value: unknown): void {
    if (run.ended) {
      return;
    }

    let read: ItemRead;
    try {
      read = readItem(item.placement, value, () => {
        if (run.ended) {
          throw WITHDRAWN;
        }
      });
    } catch (thrown) {
      // Only what the contributor's own value threw (a proxy's trap) is its failure: a read that was withdrawn is nobody's.
      if (thrown !== WITHDRAWN) {
        this.#fail(item, run, thrown);
      }

      return;
    }

    if ('refused' in read) {
      this.#fail(item, run, undefined, refusal(read.refused));
      return;
    }

    if (!run.answered || item.reported !== undefined) {
      // The first valid value ends the wait for one, and a valid value after a failure ends the failure: the record of the step says it is not failing any more.
      this.#authority.diagnostics.timed(item.binding, 'evaluate', performance.now() - run.began);
    }

    run.answered = true;
    run.deadline = undefined;
    item.reported = undefined;
    this.#want(
      item,
      read.face === undefined ? BLANK : Object.freeze({ face: read.face, failed: false }),
    );
  }

  /** A failure of stage `evaluate`, said once in the record of the offer for as long as it is the same, and drawn as the item's failure look. The `watch` is left running: a later valid value ends it. */
  #fail(item: Item, run: Run, thrown: unknown, message?: string): void {
    run.deadline = undefined;
    const said = message ?? messageOf(thrown);
    if (item.reported !== said) {
      item.reported = said;
      this.#authority.diagnostics.failed(item.binding, 'evaluate', thrown, message);
    }

    this.#want(item, FAILED);
  }

  // ── what is shown ────────────────────────────────────────────────────────────

  #want(item: Item, look: Look): void {
    if (!sameLook(look, item.want)) {
      item.want = look;
      this.#arm();
    }
  }

  /** When an item may show what it is to: now (at the next frame) for a first face, a failure or its going, and `ITEM_REPAINT_MS` after its last face for another face. Nothing when it shows it already. */
  #due(item: Item, now: number): number | undefined {
    if (sameLook(item.want, item.shown)) {
      return undefined;
    }

    return item.shown.face !== undefined && item.want.face !== undefined
      ? item.at + ITEM_REPAINT_MS
      : now;
  }

  /** The one thing the controller waits for: a frame when something may be shown now, else a timer for the earliest of what may be shown later and a first value's deadline, else nothing. */
  #arm(): void {
    if (this.#hidden || this.#disposed) {
      this.#idle();
      return;
    }

    const now = performance.now();
    let frame = false;
    let wake = Infinity;
    for (const slot of this.#slots) {
      for (const item of slot.items.values()) {
        const due = this.#due(item, now);
        if (due !== undefined) {
          if (due <= now) {
            frame = true;
          } else {
            wake = Math.min(wake, due);
          }
        }

        if (item.run?.deadline !== undefined) {
          wake = Math.min(wake, item.run.deadline);
        }
      }
    }

    if (frame) {
      this.#clear();
      this.#frame ??= requestAnimationFrame(this.#onFrame);
    } else if (wake === Infinity) {
      this.#idle();
    } else if (this.#at !== wake || this.#timer === undefined) {
      this.#idle();
      this.#at = wake;
      this.#timer = setTimeout(this.#onTimer, Math.max(0, Math.ceil(wake - now)));
    }
  }

  #clear(): void {
    clearTimeout(this.#timer);
    this.#timer = undefined;
    this.#at = undefined;
  }

  #idle(): void {
    this.#clear();
    if (this.#frame !== undefined) {
      cancelAnimationFrame(this.#frame);
      this.#frame = undefined;
    }
  }

  readonly #onTimer = (): void => {
    this.#timer = undefined;
    this.#at = undefined;
    const now = performance.now();
    for (const slot of this.#slots) {
      for (const item of slot.items.values()) {
        const { run } = item;
        if (run?.deadline !== undefined && run.deadline <= now) {
          this.#fail(item, run, undefined, UNANSWERED);
        }
      }
    }

    this.#arm();
  };

  /** One paint for the frame: every item that may show what it is to now shows it, and whoever reads the bars is told once. */
  readonly #onFrame = (): void => {
    this.#frame = undefined;
    const now = performance.now();
    let changed = false;
    for (const slot of this.#slots) {
      for (const item of slot.items.values()) {
        if (sameLook(item.want, item.shown)) {
          item.want = item.shown;
          continue;
        }

        const due = this.#due(item, now);
        // What is shown is rechecked at display: a face of a demand that does not hold is nobody's.
        if (
          due === undefined ||
          due > now ||
          (item.want.face !== undefined &&
            item.run !== undefined &&
            !this.#authority.current(item.run.demand))
        ) {
          continue;
        }

        item.shown = item.want;
        item.entry = undefined;
        if (item.shown.face !== undefined) {
          item.at = now;
        }

        changed = true;
      }
    }

    if (changed) {
      this.#commit();
    }

    this.#arm();
  };

  // ── what the bars read ───────────────────────────────────────────────────────

  #entryOf(item: Item): BarEntry {
    const { binding, shown } = item;
    item.entry ??= Object.freeze({
      id: binding.offer,
      label: line(binding.declaration.label, 256),
      face: shown.face,
      failed: shown.failed,
      press: pressOf(binding, item.openable),
      busy: item.busy,
    });
    return item.entry;
  }

  #hostEntryOf(spec: HostBarSpec): BarEntry {
    let entry = this.#hostEntries.get(spec);
    if (entry === undefined) {
      const { press } = spec;
      entry = Object.freeze({
        id: spec.id,
        label: spec.label,
        face: spec.face,
        failed: false,
        press: press === undefined ? 'none' : press.kind,
        busy: false,
        ...(press?.kind === 'popover'
          ? { content: press.content, ...(press.width === undefined ? {} : { width: press.width }) }
          : {}),
      });
      this.#hostEntries.set(spec, entry);
    }

    return entry;
  }

  /** What each bar shows, from what the items show and the host says, in the person's order; whoever reads is told when any of it changed. */
  #commit(): void {
    let changed = false;
    for (const slot of this.#slots) {
      const candidates: Array<{
        readonly id: string;
        readonly hint: number;
        readonly entry: BarEntry;
      }> = [];
      for (const item of slot.items.values()) {
        const busy = item.key !== undefined && this.#command.commands.running(item.key);
        // Somewhere to open the view it names: in the sidebar the window has mounted, for the connection of the tab on screen.
        const openable =
          item.opens &&
          this.#navigation.current()?.canOpenSidebar(item.binding, this.#facts.connection) === true;
        if (busy !== item.busy || openable !== item.openable) {
          item.busy = busy;
          item.openable = openable;
          item.entry = undefined;
        }

        if (item.shown.face !== undefined || item.shown.failed) {
          candidates.push({
            id: item.binding.offer,
            hint: hintOf(item.binding.declaration),
            entry: this.#entryOf(item),
          });
        }
      }

      for (const spec of this.#hostItems.items(slot.placement)) {
        candidates.push({
          id: spec.id,
          hint: spec.order ?? OFFER_ORDER.default,
          entry: this.#hostEntryOf(spec),
        });
      }

      const ordered = arrangeBar(candidates, slot.held, slot.placement);
      const same =
        ordered.length === slot.view.ids.length &&
        ordered.every(
          ({ id, entry }, i) => slot.view.ids[i] === id && slot.view.entries.get(id) === entry,
        );
      if (!same) {
        const ids =
          ordered.length === slot.view.ids.length &&
          ordered.every(({ id }, i) => slot.view.ids[i] === id)
            ? slot.view.ids
            : Object.freeze(ordered.map(({ id }) => id));
        slot.view = { ids, entries: new Map(ordered.map(({ id, entry }) => [id, entry])) };
        changed = true;
      }
    }

    if (changed) {
      tell(this.#listeners);
    }
  }
}

export function createItemController(options: ItemControllerOptions): ItemController {
  return new Items(options);
}
