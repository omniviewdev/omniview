import { Icon, Popover, SearchField, Text, tip } from '@omniviewdev/kit';
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import type { TabId, TabsState } from '../core/tabs';
import { useTabLabels, type TabLabels } from '../labels';
import { useTabs } from './context';
import { useTabIds, useTabsSelector } from './hooks';
import styles from './AllTabs.module.css';
import { TabGlyph } from './Tab';
import { tabName } from './words';

const snapshot = (state: TabsState) => state;

/**
 * Whether some face of the strip would be out of view in the room the strip has WITHOUT the button: the button's own room is counted back in, so its coming cannot send it away again. Read again when the
 * strip's room changes, and when its tabs or their labels do.
 */
function useOverflow(scroller: RefObject<HTMLElement | null>, ids: readonly TabId[], labels: TabLabels): boolean {
  const [overflows, setOverflows] = useState(false);
  useLayoutEffect(() => {
    const element = scroller.current;
    if (element === null) {
      return undefined;
    }

    const read = () => {
      // The button's width and the strip's 4 px gap before it.
      const button = element.parentElement?.querySelector<HTMLElement>('[data-all-tabs]');
      setOverflows(element.scrollWidth > element.clientWidth + (button ? button.offsetWidth + 4 : 0) + 1);
    };

    read();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const resize = new ResizeObserver(read);
    resize.observe(element);
    return () => {
      resize.disconnect();
    };
  }, [scroller, ids, labels]);
  return overflows;
}

/** The list of all tabs (ch16 S49), behind a button at the end of the strip while some face is out of view. The faces are at their narrowest by then, so its coming takes room from the scroller and none from a face. */
export default function AllTabs({ scroller }: { readonly scroller: RefObject<HTMLElement | null> }) {
  const store = useTabs();
  const overflows = useOverflow(scroller, useTabIds(store), useTabLabels());
  const [open, setOpen] = useState(false);
  return overflows || open ? <Button open={open} onOpenChange={setOpen} /> : null;
}

/** The button and the popover it opens. */
function Button({ open, onOpenChange }: { readonly open: boolean; readonly onOpenChange: (open: boolean) => void }) {
  const seat = useRef<HTMLSpanElement>(null);
  // The button goes when every face is in view again. Where the keyboard was on it (a list closed by Escape), it goes to the tab on screen and not to the page.
  useLayoutEffect(() => {
    const element = seat.current;
    return () => {
      if (element?.contains(document.activeElement)) {
        element.parentElement?.querySelector<HTMLElement>('[role=tab][tabindex="0"]')?.focus({ preventScroll: true });
      }
    };
  }, []);
  return (
    <span ref={seat} className={styles.seat} data-all-tabs="">
      <Popover label="All tabs" face={<Icon name="chevron-down" />} iconOnly width="wide" align="end" open={open} onOpenChange={onOpenChange}>
        <List onDone={() => {
          onOpenChange(false);
        }} />
      </Popover>
    </span>
  );
}

/** The rows of the list: every tab in the strip's order, narrowed to those whose title, kind, qualifier, connection or plugin hold each word typed. */
function List({ onDone }: { readonly onDone: () => void }) {
  const store = useTabs();
  const state = useTabsSelector(store, snapshot);
  const [query, setQuery] = useState('');
  const root = useRef<HTMLDivElement>(null);
  // Where the keyboard goes once the row it was on is gone: the one that took its place.
  const refocus = useRef<number | null>(null);
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const rows = state.order.flatMap((id) => {
    const item = store.selectors.stripItem(state, id);
    const face = state.tabs[id]?.face;
    if (item === undefined || face === undefined) {
      return [];
    }

    const where = [item.identity.qualifier, face.context?.connection?.name, face.scope?.label].find(Boolean) ?? '';
    const text = [item.identity.title, item.identity.qualifier, face.scope?.label, face.context?.connection?.name, face.pluginName].join(' ').toLowerCase();
    return words.every((word) => text.includes(word)) ? [{ id, item, where }] : [];
  });
  // The keyboard starts in the search: a frame after the list is there, when the popover has been shown and has taken the focus itself. A person who is already on a row is left there.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      if (root.current !== null && !root.current.contains(document.activeElement)) {
        root.current.querySelector('input')?.focus();
      }
    });
    return () => {
      cancelAnimationFrame(frame);
    };
  }, []);
  const buttons = () => Array.from(root.current?.querySelectorAll<HTMLButtonElement>('[data-tab-row]') ?? []);

  useLayoutEffect(() => {
    if (refocus.current !== null) {
      const found = buttons();
      (found[Math.min(refocus.current, found.length - 1)] ?? root.current?.querySelector('input'))?.focus();
      refocus.current = null;
    }
  });

  const go = (id: TabId) => {
    store.activate(id);
    onDone();
  };

  // The row at `at` is closed: the keyboard stays in the list.
  const close = (id: TabId, at: number) => {
    refocus.current = at;
    // A tab with unsaved changes is asked about first, over the page: the list gets out of the way of the question.
    if (store.close(id).status === 'confirm') {
      onDone();
    }
  };

  const onKeyDown = (event: KeyboardEvent) => {
    const found = buttons();
    const at = found.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === 'ArrowDown' || (event.key === 'ArrowUp' && at >= 0)) {
      event.preventDefault();
      const next = at + (event.key === 'ArrowDown' ? 1 : -1);
      (next < 0 ? root.current?.querySelector('input') : found[Math.min(next, found.length - 1)])?.focus();
    } else if ((event.key === 'Delete' || event.key === 'Backspace') && at >= 0) {
      event.preventDefault();
      const row = rows[at];
      if (row) {
        close(row.id, at);
      }
    }
  };

  return (
    <div ref={root} className={styles.root} onKeyDown={onKeyDown}>
      <SearchField label="Search tabs" placeholder="Search tabs" value={query} onValueChange={setQuery} onSubmit={() => {
        if (rows[0]) {
          go(rows[0].id);
        }
      }} />
      {rows.length === 0 ? <Text tone="muted">No tab matches</Text> : null}
      <ul className={styles.list} aria-label="All tabs">
        {rows.map(({ id, item, where }, at) => (
          <li key={id} className={styles.row}>
            <button type="button" tabIndex={0} className={styles.go} data-tab-row="" aria-label={tabName(item)} aria-description={item.note} {...tip(item.note)} aria-current={id === state.active ? 'page' : undefined} onClick={() => {
              go(id);
            }}>
              <TabGlyph item={item} />
              <span className={styles.title} dir="auto"><Text>{item.identity.title}</Text></span>
              {where === '' ? null : <span className={styles.where} dir="auto"><Text variant="caption" tone="muted">{where}</Text></span>}
              {item.unsaved ? <Icon name="dot" /> : null}
            </button>
            <button type="button" tabIndex={0} className={styles.close} aria-label={`Close ${item.identity.title}`} onClick={() => {
              close(id, at);
            }}>
              <Icon name="close" />
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
