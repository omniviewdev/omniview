import { useCallback, useLayoutEffect, useRef, type RefCallback } from 'react';
import { bindSortable, ITEM_ATTRIBUTE, type SortableOptions } from './sortable';

export { sortableStep } from './sortable';

/** The attribute of an item of a sortable container: spread it on the element that is dragged, with the id the container tells `onMove`. */
export type SortableItemAttributes = { readonly 'data-ov-sortable-item': string };

/** The attribute that makes an element an item of a sortable container: `<button {...sortableItem(id)} />`. The id is unique in the container. */
export function sortableItem(id: string): SortableItemAttributes {
  return { [ITEM_ATTRIBUTE]: id };
}

/**
 * Makes the items of a container sortable: give the returned ref to the container, and each item `sortableItem(id)`. A press on an item that travels 6 px drags it along the axis with a marker where
 * a release would drop it, and Alt with the arrows of the axis moves the item that has the focus one place; `onMove` is told the item and the item it now stands before (none: last), once. The list
 * is the caller's: nothing is reordered here, and the DOM keeps its order until the caller renders another. Pointer and keyboard handlers sit on the container, so a list of any length has two.
 * The container carries `data-ov-sorting` while a drag runs and the item dragged `data-ov-sortable-dragging`, for the stylesheets that draw them (a kit `RailItem` does); a touch is left to scroll, and so is a press that begins on an element
 * `ignore` names (a grip with a drag of its own, inside an item), and `keys: false` leaves Alt with the arrows to whoever else wants them. A container that draws only the first of a longer
 * list (the rest is in an overflow menu) gives the whole list as `order`, so that a key or a drop at its end moves along the list and not along the items drawn.
 * @category Behaviors
 * @icon grip-vertical
 */
export function useSortable(options: SortableOptions): RefCallback<HTMLElement> {
  const latest = useRef(options);
  useLayoutEffect(() => {
    latest.current = options;
  });
  return useCallback((element: HTMLElement | null) => {
    if (element === null) {
      return undefined;
    }

    return bindSortable(element, () => latest.current);
  }, []);
}
