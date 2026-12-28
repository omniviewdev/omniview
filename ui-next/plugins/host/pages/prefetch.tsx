import {
  Suspense,
  useState,
  useSyncExternalStore,
  type ComponentType,
  type ReactElement,
  type ReactNode,
} from 'react';
import type { Route } from '../../../shell';
import type { ContextV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { PlacementBoundary } from '../../../page';

// Prefetch on intent. A person who rests the pointer on a sidebar entry or a link, focuses one with the keyboard, or highlights a palette row is about to open a page. The page's own optional hook
// (`usePrefetch`, contract v1) reads what `usePage` will read, so that the click finds it: the host mounts the hook in a slot that draws nothing, for as long as the intent lasts (at most `INTENT_LIFETIME_MS`) and a moment after.
// Mounting the page's own hooks, and no second function that mimics them, gives the same keys, reference counts and cancellation on unmount (docs/ui-next/optimisations.md MNR-D7: live sources only for
// views on screen; a prefetch holds the acquisition the page would, and lets go when released).
//
// This module decides WHEN (`createPrefetcher`, a plain store with timers) and draws the slots (`PrefetchHost`). It knows no plugin, and it never reads: whether a route may be warmed at all (the page
// has a hook, the plugin is ready, the connection is connected: a prefetch never connects, records or claims) is the host's answer, given as `eligible` and `resolve`.

/** How long the pointer, or a link under it, must rest before anything is read. */
export const INTENT_DWELL_MS = 80;
/** How long a focus or a highlighted palette row must stay before anything is read: arrowing through rows does not warm each of them. */
export const INTENT_DEBOUNCE_MS = 120;
/** How long a slot stays after the intent ends. A slot is let go at once when its page opens: the page holds what it read. */
export const PREFETCH_RELEASE_MS = 2_000;
/**
 * How long the intents that hold a page may last with no new one taking hold of it. A pointer that rests longer, or a focus that stays, is no longer about to open anything, and a link or an entry that went away with the pointer or the
 * focus on it (Back, a closed tab, a tab that is hidden, a tree that is built again) never says that its intent ended: they all end then, as if each had said so, and the slot goes `PREFETCH_RELEASE_MS` later.
 */
export const INTENT_LIFETIME_MS = 10_000;
/** How many pages are warmed at once. The newest intent wins and the oldest slot is evicted. */
export const MAX_PREFETCHES = 2;

/** What showed the intent: the pointer resting on a sidebar entry, the focus on one, a highlighted row of the palette, the pointer resting on a link, the focus on a link. A focus and a highlight wait longer than a pointer. */
export type IntentSource = 'pointer' | 'focus' | 'palette' | 'link' | 'link-focus';

/** A page that is being warmed: the route, and its key (`routeKeyOf`). */
export type PrefetchRequest = { readonly key: string; readonly route: Route };

export type PrefetcherDeps = {
  /** True while the document is hidden: nothing is warmed for a person who is not looking. */
  readonly hidden?: (() => boolean) | undefined;
  /** True when the route's page is on screen or kept alive in a tab: it holds its own reads, and a second copy would only compete with it. Asked when the dwell ends. */
  readonly mounted?: ((routeKey: string) => boolean) | undefined;
  /** False for a route the host cannot warm (the page has no hook, its plugin is not ready, its connection is not connected). Asked when the dwell ends. */
  readonly eligible?: ((route: Route) => boolean) | undefined;
};

export type Prefetcher = {
  /**
   * The person shows (`on`) or ends (`off`) an intent to open `route`. `key` names what holds the intent (a sidebar entry, a link, the palette): one key holds one route, and a new `on` of the same
   * key moves it to the route it names now.
   */
  readonly intent: (key: string, route: Route, source: IntentSource, phase: 'on' | 'off') => void;
  /** A page opened for the route: its warm-up, if any, is let go, for the page holds what it read. */
  readonly opened: (routeKey: string) => void;
  readonly subscribe: (listener: () => void) => () => void;
  /** The slots now, oldest first. The same array for as long as no slot came or went. */
  readonly getSnapshot: () => readonly PrefetchRequest[];
  /** Stops every timer and lets every slot go. */
  readonly dispose: () => void;
};

/** One key for one route: the plugin, the page and the parameters, whatever order they were written in. */
export function routeKeyOf({ plugin, contribution, params }: Route): string {
  return JSON.stringify([
    plugin,
    contribution,
    Object.entries(params).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
  ]);
}

type Timer = ReturnType<typeof setTimeout>;
type Intent = { readonly route: Route; readonly routeKey: string; timer: Timer | undefined };
type Slot = {
  readonly request: PrefetchRequest;
  readonly owners: Set<string>;
  release: Timer | undefined;
  lifetime: Timer | undefined;
  used: number;
};

const NONE: readonly PrefetchRequest[] = Object.freeze([]);

const delayOf = (source: IntentSource): number =>
  source === 'pointer' || source === 'link' ? INTENT_DWELL_MS : INTENT_DEBOUNCE_MS;

/** One prefetcher for a window. Timers are the platform's; a test drives them with fake ones. */
export function createPrefetcher({ hidden, mounted, eligible }: PrefetcherDeps = {}): Prefetcher {
  const intents = new Map<string, Intent>();
  const slots = new Map<string, Slot>();
  const listeners = new Set<() => void>();
  let snapshot = NONE;
  let clock = 0;

  const publish = (): void => {
    snapshot = slots.size === 0 ? NONE : [...slots.values()].map((slot) => slot.request);
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const drop = (slot: Slot): void => {
    clearTimeout(slot.release);
    clearTimeout(slot.lifetime);
    slots.delete(slot.request.key);
  };

  const end = (key: string): void => {
    const intent = intents.get(key);
    if (intent === undefined) {
      return;
    }

    clearTimeout(intent.timer);
    intents.delete(key);
    const slot = slots.get(intent.routeKey);
    if (slot?.owners.delete(key) === true && slot.owners.size === 0) {
      clearTimeout(slot.lifetime);
      slot.lifetime = undefined;
      slot.release = setTimeout(() => {
        drop(slot);
        publish();
      }, PREFETCH_RELEASE_MS);
    }
  };

  const hold = (slot: Slot, key: string): void => {
    slot.owners.add(key);
    clock += 1;
    slot.used = clock;
    if (slot.release !== undefined) {
      clearTimeout(slot.release);
      slot.release = undefined;
    }

    // The lifetime counts from the last intent that took hold of the page.
    clearTimeout(slot.lifetime);
    slot.lifetime = setTimeout(() => {
      slot.lifetime = undefined;
      for (const owner of [...slot.owners]) {
        end(owner);
      }
    }, INTENT_LIFETIME_MS);
  };

  const fire = (key: string): void => {
    const intent = intents.get(key);
    if (intent === undefined) {
      return;
    }

    intent.timer = undefined;
    const existing = slots.get(intent.routeKey);
    if (existing !== undefined) {
      hold(existing, key);
      return;
    }

    if (
      hidden?.() === true ||
      mounted?.(intent.routeKey) === true ||
      eligible?.(intent.route) === false
    ) {
      intents.delete(key);
      return;
    }

    if (slots.size >= MAX_PREFETCHES) {
      let oldest: Slot | undefined;
      for (const slot of slots.values()) {
        if (oldest === undefined || slot.used < oldest.used) {
          oldest = slot;
        }
      }

      if (oldest !== undefined) {
        // The newest intent wins; the evicted route's own intent is over, so its later release cannot touch a slot made after it.
        for (const owner of oldest.owners) {
          intents.delete(owner);
        }

        drop(oldest);
      }
    }

    const slot: Slot = {
      request: { key: intent.routeKey, route: intent.route },
      owners: new Set(),
      release: undefined,
      lifetime: undefined,
      used: 0,
    };
    slots.set(intent.routeKey, slot);
    hold(slot, key);
    publish();
  };

  return {
    intent: (key, route, source, phase) => {
      if (phase === 'off') {
        end(key);
        return;
      }

      const routeKey = routeKeyOf(route);
      if (intents.get(key)?.routeKey === routeKey) {
        return;
      }

      end(key);
      const intent: Intent = { route, routeKey, timer: undefined };
      intents.set(key, intent);
      const existing = slots.get(routeKey);
      if (existing === undefined) {
        intent.timer = setTimeout(() => {
          fire(key);
        }, delayOf(source));
      } else {
        // The page is already warm: the person has come back to it, and there is nothing to wait for.
        hold(existing, key);
      }
    },
    opened: (routeKey) => {
      const slot = slots.get(routeKey);
      if (slot !== undefined) {
        // The intents that held it are over with it. One that stayed would make the next `on` of its key for the same page do nothing until an `off` that may never come.
        for (const owner of slot.owners) {
          intents.delete(owner);
        }

        drop(slot);
        publish();
      }
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    dispose: () => {
      for (const intent of intents.values()) {
        clearTimeout(intent.timer);
      }

      intents.clear();
      const had = slots.size > 0;
      for (const slot of slots.values()) {
        drop(slot);
      }

      if (had) {
        publish();
      }

      listeners.clear();
    },
  };
}

/** What the host builds for a route it can warm: the page's hook, and the context the page itself would be given (without the panel, the history and the delete of the page). */
export type ResolvedPrefetch = {
  readonly usePrefetch: (context: ContextV1) => void;
  readonly context: ContextV1;
};

type PrefetchHostProps = {
  readonly prefetcher: Prefetcher;
  /** The hook and the context of a route, or `undefined` for a route with none. Called once for each slot, when it is made. */
  readonly resolve: (route: Route) => ResolvedPrefetch | undefined;
  /** What the hooks run inside (the runtime's `ResourcePrefetchScope`, which makes the views a prefetch acquires linger for a short time). Absent: nothing. */
  readonly Scope?: ComponentType<{ readonly children: ReactNode }> | undefined;
};

const Passthrough = ({ children }: { readonly children: ReactNode }): ReactNode => children;
const silent = (): ReactNode => null;

/** The hook of a page, called the way the page's own is: unconditionally, in a component of its own. It draws nothing. */
function Warm({ usePrefetch, context }: ResolvedPrefetch): null {
  usePrefetch(context);
  return null;
}

function PrefetchSlot({
  request,
  resolve,
  Scope,
}: {
  readonly request: PrefetchRequest;
  readonly resolve: PrefetchHostProps['resolve'];
  readonly Scope: ComponentType<{ readonly children: ReactNode }>;
}): ReactElement | null {
  // Made once for the slot: the context is the one the route had when the intent began, and stays the same object for as long as the slot does.
  const [found] = useState(() => resolve(request.route));
  if (found === undefined) {
    return null;
  }

  // Errors are contained and silent here: a plugin's warm-up that fails is a page that is not warm, and the person's click shows the page's own failure.
  return (
    <PlacementBoundary
      placement={`${request.route.plugin} prefetch ${request.route.contribution}`}
      plugin={request.route.plugin}
      resetKey={request.key}
      fallback={silent}
    >
      <Suspense fallback={null}>
        <Scope>
          <Warm usePrefetch={found.usePrefetch} context={found.context} />
        </Scope>
      </Suspense>
    </PlacementBoundary>
  );
}

/** The slots of the window: one for each page being warmed, drawn nowhere. */
export function PrefetchHost({
  prefetcher,
  resolve,
  Scope = Passthrough,
}: PrefetchHostProps): ReactElement {
  const requests = useSyncExternalStore(prefetcher.subscribe, prefetcher.getSnapshot);
  return (
    <>
      {requests.map((request) => (
        <PrefetchSlot key={request.key} request={request} resolve={resolve} Scope={Scope} />
      ))}
    </>
  );
}
