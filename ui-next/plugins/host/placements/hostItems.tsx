import type { PopoverWidth } from '@omniviewdev/kit';
import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { sameFace } from './face';
import type { BarFace, ItemPlacement } from './itemResult';

// The host's own items of the bars (the profiling indicator, a theme preview, and in time the connection's identity and what an agent was shown): not offers of a source in the extension authority, so they are not on the Extensions page, no switch or cap
// of extensions applies to them, and no module is read for them. A component of the window that has the state says the item with `useHostBarItem`, and the item controller merges these with what plugins offer (`items.ts`). A person
// arranges them as any other item of the bar (`arrange.ts`).

/** What a press on a host item does: draws content of the host's in a popover, as wide as the content needs (narrow where it says nothing), or calls a function. An item with neither is a mark only. */
export type HostPress =
  | {
      readonly kind: 'popover';
      readonly content: ReactNode;
      readonly width?: PopoverWidth | undefined;
    }
  | { readonly kind: 'press'; readonly run: () => void };

type Spec<P extends ItemPlacement> = {
  /** `host/<name>`: a qualified id, so that the layout document's ids are one kind. */
  readonly id: `host/${string}`;
  /** The bar it is in: a placement of the catalogue that takes items. */
  readonly point: P;
  /** Its name for the accessible name and the menus. */
  readonly label: string;
  /** Where it stands among the others before the person's own order: the hint an offer gives, 0 to 100, and 50 where there is none. */
  readonly order?: number;
  /** What it shows, typed as the result of the placement, so that a face the bar cannot draw is a type error. It is not checked at run time. */
  readonly face: BarFace<P>;
  readonly press?: HostPress;
};

export type HostBarSpec = { readonly [P in ItemPlacement]: Spec<P> }[ItemPlacement];

export type HostItemStore = {
  readonly subscribe: (listener: () => void) => () => void;
  /** The items of one bar: the same array until one of them changes. */
  readonly items: (point: ItemPlacement) => readonly HostBarSpec[];
  /** Adds an item, or replaces the one of the same id. An item that says the same as the one it replaces changes nothing. */
  readonly set: (spec: HostBarSpec) => void;
  readonly remove: (id: string) => void;
};

const NO_SPECS: readonly HostBarSpec[] = Object.freeze([]);

/** A press is the same while it draws the same content or calls the same function: a component that makes neither again for each render keeps its item as it is. */
function samePress(a: HostPress | undefined, b: HostPress | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  return a.kind === 'popover'
    ? b.kind === 'popover' && a.content === b.content && a.width === b.width
    : b.kind === 'press' && a.run === b.run;
}

const sameSpec = (a: HostBarSpec, b: HostBarSpec): boolean =>
  a.id === b.id &&
  a.point === b.point &&
  a.label === b.label &&
  a.order === b.order &&
  sameFace(a.face, b.face) &&
  samePress(a.press, b.press);

export function createHostItems(): HostItemStore {
  const specs = new Map<string, HostBarSpec>();
  const lists = new Map<ItemPlacement, readonly HostBarSpec[]>();
  const listeners = new Set<() => void>();

  const changed = (...points: ReadonlyArray<ItemPlacement | undefined>): void => {
    for (const point of points) {
      if (point !== undefined) {
        lists.delete(point);
      }
    }

    for (const listener of [...listeners]) {
      listener();
    }
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    items: (point) => {
      let list = lists.get(point);
      if (list === undefined) {
        const own = [...specs.values()].filter((spec) => spec.point === point);
        list = own.length === 0 ? NO_SPECS : Object.freeze(own);
        lists.set(point, list);
      }

      return list;
    },
    set: (spec) => {
      const before = specs.get(spec.id);
      if (before !== undefined && sameSpec(before, spec)) {
        return;
      }

      specs.set(spec.id, spec);
      changed(before?.point, spec.point);
    },
    remove: (id) => {
      const before = specs.get(id);
      if (before !== undefined) {
        specs.delete(id);
        changed(before.point);
      }
    },
  };
}

const HostItemsContext = createContext<HostItemStore | undefined>(undefined);

/** The one store of the window's host items. Everything that draws or says an item of a bar is inside it. */
export function ChromeItemsProvider({ children }: { readonly children: ReactNode }) {
  const [store] = useState(createHostItems);
  return <HostItemsContext.Provider value={store}>{children}</HostItemsContext.Provider>;
}

/** The window's host items, and nothing where there is no provider: a window with none has no host item. */
export const useChromeItems = (): HostItemStore | undefined => useContext(HostItemsContext);

/** Says one item of a bar while the component is mounted and `spec` is given: it is added on mount, changed when what it says changes (by content: the same face again is nothing), and removed on unmount. `undefined` is no item. */
export function useHostBarItem(spec: HostBarSpec | undefined): void {
  const store = useChromeItems();
  const id = spec?.id;
  useEffect(() => {
    if (store === undefined || id === undefined) {
      return undefined;
    }

    return () => {
      store.remove(id);
    };
  }, [store, id]);
  useEffect(() => {
    if (store !== undefined && spec !== undefined) {
      store.set(spec);
    }
  }, [store, spec]);
}
