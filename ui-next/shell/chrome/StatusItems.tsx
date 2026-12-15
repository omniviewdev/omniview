import { Icon, PopoverPanel, RovingGroup, menuTrigger, tip, useMenu } from '@omniviewdev/kit';
import { useCallback, useId, useLayoutEffect, useRef, useState, useSyncExternalStore, type RefObject } from 'react';
import { flushSync } from 'react-dom';
import styles from './Chrome.module.css';
import { Customize } from './Customize';
import { barMenu, moreMenu } from './menus';
import { fitCount, PATH_FLOOR } from './overflow';
import { popoverContent, StatusItem } from './StatusItem';
import type { ChromeSeatProps } from './types';

// The status bar's contributed items: one toolbar, one tab stop, with the items the host says in the order it says them, and the More control after them when the bar is too narrow (`overflow.ts` is the rule). It is the whole of what the host seats in the bar,
// and the shell carries none of it: the host reads this code with the item controller after the window's first paint, and only for a bar that has something to arrange. Nothing is drawn for a bar with no item that is shown, and its own menu (Hide and Customize
// layout, and the list that Customize layout opens) stands for as long as the bar has anything to arrange, an item the person hid included, so that it can be brought back.

/** The keys of what the bar measures besides its items, which have their ids. They are not ids of any item: an id is `<plugin>/<offer>` or `host/<name>`. */
const PATH = '\u0000path';
const GROUP = '\u0000group';
const MORE = '\u0000more';

/**
 * How many items stand in the bar. The box of everything that takes part is measured by one `ResizeObserver`, which reports each size when it changes and costs nothing in between: the path, the group, each item (its width is kept until it is drawn again,
 * so an item that left the bar is not measured by being drawn to be measured) and More. What is left for the group is what it holds now and the path holds beyond its floor; `fitCount` says how many items that is. A change is applied before the frame
 * is painted (`flushSync` in the observer, the layout effect for a render), so no frame shows an overflowing bar.
 */
function useFit(ids: readonly string[], path: RefObject<HTMLElement | null>) {
  const [count, setCount] = useState(Number.POSITIVE_INFINITY);
  const sizes = useRef(new Map<string, number>());
  const elements = useRef(new Map<string, HTMLElement>());
  const keys = useRef(new Map<Element, string>());
  const watcher = useRef<ResizeObserver | null>(null);
  const latest = useRef({ ids, count });

  const settle = useCallback((now: boolean) => {
    const { ids: current, count: shown } = latest.current;
    const known = sizes.current;
    const pathWidth = known.get(PATH);
    const groupWidth = known.get(GROUP);
    if (pathWidth === undefined || groupWidth === undefined) {
      return;
    }

    const next = fitCount(current.map((id) => known.get(id)), pathWidth + groupWidth - PATH_FLOOR, known.get(MORE) ?? 0);
    if (next !== Math.min(shown, current.length)) {
      latest.current.count = next;
      if (now) {
        flushSync(() => {
          setCount(next);
        });
      } else {
        setCount(next);
      }
    }
  }, []);

  const measure = useCallback((key: string, element: HTMLElement | null) => {
    const before = elements.current.get(key);
    if (before === (element ?? undefined)) {
      return;
    }

    if (before !== undefined) {
      watcher.current?.unobserve(before);
      elements.current.delete(key);
      keys.current.delete(before);
    }

    if (element !== null) {
      elements.current.set(key, element);
      keys.current.set(element, key);
      watcher.current?.observe(element);
    }
  }, []);

  useLayoutEffect(() => {
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    measure(PATH, path.current);
    const observer = new ResizeObserver((changes) => {
      for (const change of changes) {
        const key = keys.current.get(change.target);
        if (key !== undefined) {
          sizes.current.set(key, change.borderBoxSize[0]?.inlineSize ?? change.contentRect.width);
        }
      }

      settle(true);
    });
    watcher.current = observer;
    for (const element of elements.current.values()) {
      observer.observe(element);
    }

    return () => {
      observer.disconnect();
      watcher.current = null;
    };
  }, [path, measure, settle]);

  // After every render: what the bar holds is what the host said, and an item that is gone has no width worth keeping.
  useLayoutEffect(() => {
    latest.current = { ids, count };
    const held = new Set(ids);
    for (const key of sizes.current.keys()) {
      if (key !== PATH && key !== GROUP && key !== MORE && !held.has(key)) {
        sizes.current.delete(key);
      }
    }

    settle(false);
  });

  const group = useCallback(
    (element: HTMLElement | null) => {
      measure(GROUP, element);
    },
    [measure],
  );
  const more = useCallback(
    (element: HTMLElement | null) => {
      measure(MORE, element);
    },
    [measure],
  );
  return { count, measure, group, more };
}

/**
 * The bar is the trigger of its own menu (a right click on it, or the menu key on a control of it), and the kit's menu host finds a trigger by its attributes. The footer is the shell's element and this part a guest of it: the attributes are set on it while the
 * bar has something to arrange and taken off when it has not or the part goes, so a bar that has nothing is the bar it was.
 */
function useBarTrigger(footer: RefObject<HTMLElement | null>, menu: string, on: boolean): void {
  useLayoutEffect(() => {
    const element = footer.current;
    if (element === null || !on) {
      return undefined;
    }

    const attributes = { ...menuTrigger(menu, undefined, 'context'), 'data-ov-menu-label': 'Status bar' };
    for (const [name, value] of Object.entries(attributes)) {
      element.setAttribute(name, value);
    }

    return () => {
      for (const name of Object.keys(attributes)) {
        element.removeAttribute(name);
      }
    };
  }, [footer, menu, on]);
}

export function StatusItems({ bar, path, footer }: ChromeSeatProps) {
  const ids = useSyncExternalStore(bar.subscribe, bar.ids);
  const { count, measure, group: measureGroup, more: measureMore } = useFit(ids, path);
  const drawn = ids.slice(0, count);
  const held = ids.slice(count);
  const [opened, setOpened] = useState<string | undefined>(undefined);
  const [customizing, setCustomizing] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  // The control the bar's menu was opened from: Customize layout gives the focus back to it when its list closes.
  const opener = useRef<Element | null>(null);
  const panel = useId();
  const list = useId();
  const overflow = useMenu(() => moreMenu(bar, held, setOpened), held.join('\u0001'));
  const menu = useMenu(
    (key) =>
      barMenu(bar, key, () => {
        opener.current = document.activeElement;
        setCustomizing(true);
      }),
    bar,
  );
  useBarTrigger(footer, menu, bar.arrangeable());
  // The control that has the focus, for as long as it has it: an item the person hides, or one that leaves for More, takes the focus with it and no event says so, so the focus is put back on the toolbar.
  const group = useRef<HTMLDivElement | null>(null);
  const attach = useCallback(
    (element: HTMLDivElement | null) => {
      group.current = element;
      measureGroup(element);
    },
    [measureGroup],
  );
  const focused = useRef<Element | null>(null);
  useLayoutEffect(() => {
    const lost = focused.current;
    if (lost === null || lost.isConnected) {
      return;
    }

    focused.current = null;
    const { activeElement, body } = lost.ownerDocument;
    if (activeElement === null || activeElement === body) {
      group.current?.querySelector<HTMLElement>('button, [data-roving-item]')?.focus({ preventScroll: true });
    }
  });

  const shown = opened !== undefined && held.includes(opened) ? bar.entry(opened) : undefined;
  const content = shown === undefined ? undefined : popoverContent(shown);
  return (
    <>
      {ids.length === 0 ? null : (
        <div
          ref={attach}
          className={styles.group}
          data-shell-part="barGroup"
          onFocus={(event) => {
            focused.current = event.target instanceof Element ? event.target : null;
          }}
          onBlur={() => {
            focused.current = null;
          }}
        >
          <RovingGroup role="toolbar" label="Status items" gap={4} align="center" data-shell-part="barItems">
            {drawn.map((id) => (
              <StatusItem key={id} bar={bar} id={id} menu={menu} measure={measure} />
            ))}
            {held.length === 0 ? null : (
              <span ref={measureMore} className={styles.slot} data-bar-more="">
                <button
                  ref={button}
                  type="button"
                  className={styles.item}
                  aria-label="More"
                  data-shell-part="barMore"
                  {...tip('More')}
                  {...menuTrigger(overflow)}
                >
                  <Icon name="ellipsis" />
                </button>
              </span>
            )}
          </RovingGroup>
        </div>
      )}
      {customizing ? (
        <PopoverPanel
          id={list}
          label="Customize layout"
          anchor={footer}
          width={280}
          align="end"
          onClose={(restoreFocus) => {
            setCustomizing(false);
            if (restoreFocus && opener.current instanceof HTMLElement && opener.current.isConnected) {
              opener.current.focus({ preventScroll: true });
            }
          }}
        >
          <Customize bar={bar} />
        </PopoverPanel>
      ) : null}
      {shown === undefined || content === undefined ? null : (
        <PopoverPanel
          id={panel}
          label={shown.label}
          anchor={button}
          width={280}
          align="end"
          onClose={(restoreFocus) => {
            setOpened(undefined);
            if (restoreFocus) {
              button.current?.focus({ preventScroll: true });
            }
          }}
        >
          {content}
        </PopoverPanel>
      )}
    </>
  );
}
