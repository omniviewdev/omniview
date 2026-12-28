import type { DataTableLayout } from '@omniviewdev/kit';
import { MAX_COLUMNS, type ArrangedItem } from '../../../page/columnLayout';
import { MAIN_PANE, type ShellSidebar } from '../../../shell';

// Which trees of a sidebar are drawn, and in which order: the plugin's order with what the person chose over it (the `sidebars` of the layout document, the same in every window). An id the plugin has not now keeps its place and stays hidden or shown:
// it comes back as it was. An id the person has not seen stands after the one the plugin has before it, as a column of a table does.

/** The ids in the person's order, those that nothing has now among them. One of `last` that the person has not placed stands at the very end. */
function sealed(
  ids: readonly string[],
  items: readonly ArrangedItem[],
  last: ReadonlySet<string> | undefined,
): readonly string[] {
  if (items.length === 0) {
    return ids;
  }

  const list = items.map(({ id }) => id);
  ids.forEach((id, at) => {
    if (!list.includes(id)) {
      const before = ids[at - 1];
      list.splice(
        last?.has(id) ? list.length : before === undefined ? 0 : list.indexOf(before) + 1,
        0,
        id,
      );
    }
  });
  return list;
}

/** `items` with the ids that are there now in another order or hidden otherwise, and every other id in the place it has, in as many as the document keeps: of the ids nothing has now, the first are forgotten. */
function woven(
  all: readonly string[],
  order: readonly string[],
  hidden: ReadonlySet<string>,
): readonly ArrangedItem[] {
  const here = new Set(order);
  const next = [...order];
  const away = all.filter((id) => !here.has(id));
  const gone = new Set(away.slice(0, Math.max(0, all.length - MAX_COLUMNS)));
  return all
    .filter((id) => !gone.has(id))
    .map((id) => (here.has(id) ? (next.shift() ?? id) : id))
    .map((id) => (hidden.has(id) ? { id, hidden: true } : { id }));
}

type View = { readonly id: string; readonly title: string };

/** The trees that are shown, by id and in order, the main one always among them; and the list of them as the shell draws it. */
export function arrangeViews(
  views: readonly View[],
  items: readonly ArrangedItem[],
  most: number,
  write: ((items: readonly ArrangedItem[]) => void) | undefined,
  last?: ReadonlySet<string>,
): {
  readonly shown: readonly string[];
  readonly list: Omit<NonNullable<ShellSidebar['views']>, 'open' | 'onOpen' | 'onClose'>;
} {
  const ids = views.map(({ id }) => id);
  const all = sealed(ids, items, last);
  const hidden = new Set(
    items.flatMap(({ id, hidden: off }) => (off === true && id !== MAIN_PANE ? [id] : [])),
  );
  const known = all.filter((id) => ids.includes(id));
  const wanted = known.filter((id) => !hidden.has(id));
  // The main tree is not one of those that are counted.
  const main = wanted.indexOf(MAIN_PANE);
  const shown = wanted.filter((id, at) => id === MAIN_PANE || (at < main ? at : at - 1) < most);
  return {
    shown,
    list: {
      items: views.map(({ id, title }) => ({
        id,
        header: title,
        ...(id === MAIN_PANE ? { required: true } : {}),
      })),
      layout:
        items.length === 0
          ? undefined
          : { order: known, hidden: known.filter((id) => hidden.has(id)) },
      note:
        shown.length === wanted.length
          ? undefined
          : `The sidebar shows ${String(most)} views under its main one. Hide one to show another.`,
      onChange:
        write &&
        ((next: DataTableLayout) => {
          const off = new Set(
            [...hidden].filter((id) => !ids.includes(id)).concat(next.hidden ?? []),
          );
          write(next.order === undefined ? [] : woven(all, next.order, off));
        }),
      onMove:
        write &&
        ((id, before) => {
          const order = known.filter((one) => one !== id);
          const last = shown.findLast((one) => one !== id);
          order.splice(
            before === undefined
              ? last === undefined
                ? order.length
                : order.indexOf(last) + 1
              : order.indexOf(before),
            0,
            id,
          );
          write(woven(all, order, hidden));
        }),
    },
  };
}
