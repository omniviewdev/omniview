import { Icon, PopoverPanel, RovingGroup, menuTrigger, tip, useMenu } from '@omniviewdev/kit';
import {
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type RefObject,
} from 'react';
import { BarItem, popoverContent } from './BarItem';
import { Customize } from './Customize';
import type { BarKind } from './kinds';
import { barMenu, moreMenu } from './menus';
import type { ChromeSeatProps } from './types';
import { useFit } from './useFit';

// The items of a bar: one toolbar, one tab stop, with the items the host says in the order it says them, and the More control after them when the bar is too narrow (`overflow.ts` is the rule). The status bar's and the top row's are this one part, and what differs
// between them is the bar's `kind` (`kinds.tsx`): the look of an item, the floor of what yields and how many items stand before the rest are in More. It is the whole of what the host seats in a bar, and the shell carries none of it: the host reads this code with the
// item controller after the window's first paint, and only for a window whose bars have something to arrange. Nothing is drawn for a bar with no item that is shown, and its own menu (Hide and Customize layout, and the list that Customize layout opens) stands for as
// long as the bar has anything to arrange, an item the person hid included, so that it can be brought back.

/**
 * The bar is the trigger of its own menu (a right click on it, or the menu key on a control of it), and the kit's menu host finds a trigger by its attributes. The region is the shell's element and this part a guest of it: the attributes are set on it while the
 * bar has something to arrange and taken off when it has not or the part goes, so a bar that has nothing is the bar it was.
 */
function useBarTrigger(
  region: RefObject<HTMLElement | null>,
  menu: string,
  on: boolean,
  name: string,
): void {
  useLayoutEffect(() => {
    const element = region.current;
    if (element === null || !on) {
      return undefined;
    }

    const attributes = { ...menuTrigger(menu, undefined, 'context'), 'data-ov-menu-label': name };
    for (const [attribute, value] of Object.entries(attributes)) {
      element.setAttribute(attribute, value);
    }

    return () => {
      for (const attribute of Object.keys(attributes)) {
        element.removeAttribute(attribute);
      }
    };
  }, [region, menu, on, name]);
}

type BarItemsProps = ChromeSeatProps & { readonly kind: BarKind };

export function BarItems({ bar, kind, yields, region }: BarItemsProps) {
  const ids = useSyncExternalStore(bar.subscribe, bar.ids);
  const { count, measure, group: measureGroup, more: measureMore } = useFit(ids, yields, kind);
  const drawn = ids.slice(0, count);
  const held = ids.slice(count);
  const [opened, setOpened] = useState<string | undefined>(undefined);
  const customizing = useSyncExternalStore(bar.customize.subscribe, bar.customize.getSnapshot);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useId();
  const list = useId();
  const overflow = useMenu(() => moreMenu(bar, held, setOpened), held.join('\u0001'));
  const menu = useMenu((key) => barMenu(bar, key, bar.customize.open), bar);
  // Each is a read of its own: the compiler keeps what a plain call answered for as long as the bar is the same.
  const arrangeable = useSyncExternalStore(bar.subscribe, bar.arrangeable);
  useBarTrigger(region, menu, arrangeable, kind.region);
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
      group.current
        ?.querySelector<HTMLElement>('button, [data-roving-item]')
        ?.focus({ preventScroll: true });
    }
  });

  const shown = useSyncExternalStore(bar.subscribe, () =>
    opened !== undefined && held.includes(opened) ? bar.entry(opened) : undefined,
  );
  const content = shown === undefined ? undefined : popoverContent(shown);
  return (
    <>
      {ids.length === 0 ? null : (
        <div
          ref={attach}
          className={kind.group}
          data-shell-part="barGroup"
          onFocus={(event) => {
            focused.current = event.target instanceof Element ? event.target : null;
          }}
          onBlur={() => {
            focused.current = null;
          }}
        >
          <RovingGroup
            role="toolbar"
            label={kind.toolbar}
            gap={4}
            align="center"
            data-shell-part="barItems"
          >
            {drawn.map((id) => (
              <BarItem key={id} bar={bar} kind={kind} id={id} menu={menu} measure={measure} />
            ))}
            {held.length === 0 ? null : (
              <span ref={measureMore} className={kind.slot} data-bar-more="">
                <button
                  ref={button}
                  type="button"
                  className={kind.item}
                  aria-label="More"
                  data-shell-part="barMore"
                  {...tip('More')}
                  {...menuTrigger(overflow)}
                >
                  <Icon name="ellipsis" size={kind.glyph} />
                </button>
              </span>
            )}
          </RovingGroup>
        </div>
      )}
      {customizing === undefined ? null : (
        <PopoverPanel
          id={list}
          label="Customize layout"
          anchor={region}
          width={280}
          align="end"
          onClose={(restoreFocus) => {
            bar.customize.close();
            if (
              restoreFocus &&
              customizing.from instanceof HTMLElement &&
              customizing.from.isConnected
            ) {
              customizing.from.focus({ preventScroll: true });
            }
          }}
        >
          <Customize bar={bar} />
        </PopoverPanel>
      )}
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
