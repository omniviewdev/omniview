import {
  createSelectors,
  type AreaKey,
  type TabId,
  type TabsState,
  type TabsStore,
} from '../core/tabs';

/**
 * The tab model as the row of one place sees it: the tabs of that place alone, in their order. What a tab does is the window's model's; the order, and a move in it, are said among the tabs that are drawn.
 * `of` says the place of a tab, `here` the place on screen.
 */
export function areaTabs(
  store: TabsStore,
  of: (tab: TabId) => AreaKey,
  here: () => AreaKey,
): TabsStore {
  // Its own: the names of the tabs are told apart among those that are drawn.
  const selectors = createSelectors();
  let last:
    | { readonly from: TabsState; readonly area: AreaKey; readonly to: TabsState }
    | undefined;
  const getSnapshot = (): TabsState => {
    const from = store.getSnapshot();
    const area = here();
    if (last?.from === from && last.area === area) {
      return last.to;
    }

    const order = from.order.filter((id) => of(id) === area);
    const same =
      last !== undefined &&
      last.to.order.length === order.length &&
      order.every((id, at) => last?.to.order[at] === id);
    last = {
      from,
      area,
      to: { ...from, order: same && last !== undefined ? last.to.order : Object.freeze(order) },
    };
    return last.to;
  };

  const goto = (n: number) => store.activate(getSnapshot().order[n - 1] ?? '');
  const offset = (delta: number) => {
    const { order, active } = getSnapshot();
    const at = active === null ? -1 : order.indexOf(active);
    return at < 0 || order.length === 0
      ? store.activate(order[0] ?? '')
      : store.activate(order[(at + delta + order.length) % order.length]);
  };

  return {
    ...store,
    getSnapshot,
    selectors,
    goto,
    next: () => offset(1),
    previous: () => offset(-1),
    last: () => goto(getSnapshot().order.length),
    reorder: (id, to, options) => {
      const { order } = store.getSnapshot();
      const drawn = getSnapshot().order.filter((one) => one !== id);
      const others = order.filter((one) => one !== id);
      // It lands before the tab that it is drawn before, or after the last that is drawn.
      const before = drawn[to];
      const end = drawn.at(-1);
      const at =
        before !== undefined
          ? others.indexOf(before)
          : end === undefined
            ? others.length
            : others.indexOf(end) + 1;
      return store.reorder(id, at, options);
    },
  };
}
