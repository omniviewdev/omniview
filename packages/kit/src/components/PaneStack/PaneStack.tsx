import {
  useId,
  useLayoutEffect,
  useRef,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { FacetVisual } from '../FacetLabel';
import { Icon } from '../Icon';
import { PluginIcon } from '../PluginIcon';
import { sortableItem, useSortable } from '../Sortable';
import type { StatusRole } from '../Status';
import type { StatusIndicator } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import styles from './PaneStack.module.css';

/** What a stack says of a pane when it changes. */
export type PaneStackState = {
  /** @deprecated The panes are one list and none has a height of its own: nothing reads it. */
  readonly weight?: number | undefined;
  readonly collapsed: boolean;
};

export type PaneStackPane = {
  /** Unique in the stack. */
  readonly id: string;
  /** The header, and the name of the pane's region. One or two words. */
  readonly title: string;
  /** Muted words after the title, for whose the pane is or what it is of ("from Acme"). They give way before the title does, and are part of the name of the pane's region. */
  readonly note?: string | undefined;
  /** Whose the pane is, where it is another's than the stack's: that owner's mark before the title, in a box of 16 px from the start, so that an image that arrives moves nothing. Decoration: the title says the name. */
  readonly mark?: Exclude<FacetVisual, StatusIndicator> | undefined;
  /** The header is a row that opens something, and the pane has nothing to open or close: it has no chevron, a press calls this, and `collapsed` is true. */
  readonly onPress?: ((event: MouseEvent<HTMLButtonElement>) => void) | undefined;
  /** @deprecated The panes are one list and none has a height of its own: nothing reads it. */
  readonly weight?: number | undefined;
  /** @deprecated The panes are one list and none has a height of its own: nothing reads it. */
  readonly defaultWeight?: number | undefined;
  readonly collapsed: boolean;
  /** What the pane still has to say while it is closed: a role and the word for it. Drawn only then. */
  readonly status?: { readonly role: StatusRole; readonly label: string } | undefined;
  /** The pane holds the page on screen. Its header is marked while it is closed. */
  readonly current?: boolean | undefined;
  /** Commands of an open pane, drawn while the pane has the pointer or the focus, and always where there is no hover. Always Tab stops. */
  readonly actions?: ReactNode;
  /** What always stands at the header's end. */
  readonly end?: ReactNode;
  /** `data-*` of the title's button while the pane is closed, when the title is all there is of it to focus. */
  readonly closedTitle?: DataAttributes | undefined;
  /** The body, as tall as what is in it: the stack scrolls, and a tree in it is `height="content"`. It is not mounted while the pane is closed. */
  readonly children: ReactNode;
} & DataAttributes;

export type PaneStackProps = {
  /** From the top. */
  readonly panes: readonly PaneStackPane[];
  /** Whether each pane is closed, once for a press or a key. The stack is controlled: it draws what `panes` says. */
  readonly onChange: (next: Readonly<Record<string, PaneStackState>>) => void;
  /** A header was dragged to another place, or Alt with Up or Down was pressed on its title: the pane, and the one it now stands before (none: it is the last). Nothing moves until `panes` says so. Absent: the order is fixed. */
  readonly onMove?: ((id: string, before: string | undefined) => void) | undefined;
} & DataAttributes;

/** Keeps the focus when the panes change places: an element that is moved in the document loses it. */
function useKeptFocus(order: string) {
  const focused = useRef<HTMLElement>(undefined);
  useLayoutEffect(() => {
    if (document.activeElement === document.body && focused.current?.isConnected === true) {
      focused.current.focus({ preventScroll: true });
    }
  }, [order]);
  return {
    onFocusCapture: ({ target }: { readonly target: EventTarget }) => {
      focused.current = target as HTMLElement;
    },
    onBlurCapture: ({ relatedTarget }: { readonly relatedTarget: EventTarget | null }) => {
      // A blur to nowhere may be the element that is being moved.
      if (relatedTarget !== null) {
        focused.current = undefined;
      }
    },
  };
}

/**
 * Any number of panes one above another, each with a header that opens and closes it. They are one list with one scroll bar, as a sidebar of the system is: an open pane is as tall as what is in it, a closed one is its
 * header, and the stack scrolls as a whole. On a title, Left closes, Right opens, and Up and Down go to the next title. With `onMove`, a header is dragged to another place, or moved with Alt and Up or Down. The caller
 * owns what is closed and the order. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Layout
 * @icon layers
 */
export function PaneStack({ panes, onChange, onMove, ...rest }: PaneStackProps) {
  const id = useId();
  // The id of a pane is any text, and a list of ids in the document is parted by spaces.
  const idOf = (pane: string) =>
    `${id}-${pane.replaceAll(/[\s%]/g, (sign) => `%${String(sign.charCodeAt(0))}`)}`;
  const titleOf = (pane: string) => `title-${idOf(pane)}`;
  const places = useKeptFocus(panes.map((pane) => pane.id).join('\u0000'));

  const sortable = useSortable({
    axis: 'block',
    enabled: onMove !== undefined && panes.length > 1,
    ignore: '[data-ov-part="pane-body"], [data-ov-part="pane-end"]',
    onMove: (moved, before) => {
      onMove?.(moved, before);
    },
  });
  // A pane that is opened comes into view, from its header down.
  const opened = useRef<string>(undefined);
  useLayoutEffect(() => {
    if (opened.current !== undefined) {
      const pane = opened.current;
      opened.current = undefined;
      document
        .getElementById(titleOf(pane))
        ?.closest('[data-ov-part="pane"]')
        ?.scrollIntoView({ block: 'nearest' });
    }
  });

  const setOpen = (target: string, open: boolean) => {
    onChange(
      Object.fromEntries(
        panes.map(({ id: pane, collapsed }) => [
          pane,
          { collapsed: pane === target ? !open : collapsed },
        ]),
      ),
    );
  };

  const toggle = (pane: PaneStackPane, open: boolean) => {
    if (pane.collapsed === open) {
      opened.current = open ? pane.id : undefined;
      setOpen(pane.id, open);
    }
  };

  const onTitleKey = (pane: PaneStackPane, at: number, event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
      return;
    }

    switch (event.key) {
      case 'ArrowLeft':
      case 'ArrowRight':
        if (pane.onPress !== undefined) {
          return;
        }

        toggle(pane, event.key === 'ArrowRight');
        break;
      case 'ArrowUp':
      case 'ArrowDown': {
        const next = panes[at + (event.key === 'ArrowDown' ? 1 : -1)];
        if (next !== undefined) {
          document.getElementById(titleOf(next.id))?.focus();
        }

        break;
      }

      default:
        return;
    }

    event.preventDefault();
  };

  return (
    <div
      {...dataAttributes(rest)}
      onFocusCapture={places.onFocusCapture}
      onBlurCapture={places.onBlurCapture}
      ref={sortable}
      className={styles.root}
      data-ov-part="pane-stack"
      data-ov-scrolls="rows"
    >
      {panes.map((pane, at) => {
        const open = !pane.collapsed;
        const bodyId = idOf(pane.id);
        const status = open ? undefined : pane.status;
        const statusId = `status-${bodyId}`;
        const noteId = `note-${bodyId}`;
        return (
          <section
            {...dataAttributes(pane)}
            {...dataAttributes(sortableItem(pane.id))}
            key={pane.id}
            className={styles.pane}
            aria-labelledby={
              pane.note === undefined ? titleOf(pane.id) : `${titleOf(pane.id)} ${noteId}`
            }
            data-ov-part="pane"
            data-ov-chooser=""
            data-ov-open={open ? 'true' : undefined}
            data-ov-press={pane.onPress === undefined ? undefined : 'true'}
          >
            <div
              className={styles.header}
              data-ov-part="pane-header"
              data-ov-current={pane.current === true && !open ? 'true' : undefined}
              data-ov-chosen={pane.current === true && !open ? '' : undefined}
            >
              <h2 className={styles.heading}>
                <button
                  {...dataAttributes(open ? {} : (pane.closedTitle ?? {}))}
                  type="button"
                  tabIndex={0}
                  id={titleOf(pane.id)}
                  className={styles.title}
                  aria-expanded={pane.onPress === undefined ? open : undefined}
                  aria-controls={open ? bodyId : undefined}
                  aria-describedby={status === undefined ? undefined : statusId}
                  aria-keyshortcuts={
                    onMove === undefined || panes.length < 2
                      ? undefined
                      : 'Alt+ArrowUp Alt+ArrowDown'
                  }
                  aria-current={
                    pane.current === true && !open
                      ? pane.onPress === undefined
                        ? 'true'
                        : 'page'
                      : undefined
                  }
                  onClick={(event) => {
                    if (pane.onPress === undefined) {
                      toggle(pane, !open);
                    } else {
                      pane.onPress(event);
                    }
                  }}
                  onAuxClick={
                    pane.onPress === undefined
                      ? undefined
                      : (event) => {
                          // The middle button alone: a right click asks for a menu.
                          if (event.button === 1) {
                            pane.onPress?.(event);
                          }
                        }
                  }
                  onKeyDown={(event) => {
                    onTitleKey(pane, at, event);
                  }}
                >
                  {pane.onPress === undefined ? (
                    <Icon name="chevron-right" size={12} />
                  ) : (
                    <span className={styles.gap} />
                  )}
                  {pane.mark === undefined ? null : (
                    <PluginIcon
                      src={pane.mark.image}
                      fallback={pane.mark.icon}
                      brand={pane.mark.brand}
                      tone={pane.mark.tone}
                      size={16}
                    />
                  )}
                  <span className={styles.words} data-ov-clip="">
                    {pane.title}
                  </span>
                </button>
              </h2>
              {pane.note === undefined ? null : (
                <span
                  id={noteId}
                  className={styles.note}
                  data-ov-part="pane-note"
                  {...dataAttributes(tip(`${pane.title} ${pane.note}`))}
                >
                  {pane.note}
                </span>
              )}
              {status === undefined ? null : (
                <span
                  id={statusId}
                  className={statusPaintClass(styles.status, status.role)}
                  data-ov-part="pane-status"
                  data-ov-role={status.role}
                  {...dataAttributes(tip(status.label))}
                >
                  <StatusGlyph role={status.role} motion="still" />
                  <span className={styles.words}>{status.label}</span>
                </span>
              )}
              <span className={styles.end} data-ov-part="pane-end">
                {open && pane.actions !== undefined ? (
                  <span className={styles.actions} data-ov-part="pane-actions">
                    {pane.actions}
                  </span>
                ) : null}
                {pane.end}
              </span>
            </div>
            {open ? (
              <div id={bodyId} className={styles.body} data-ov-part="pane-body">
                {pane.children}
              </div>
            ) : null}
          </section>
        );
      })}
    </div>
  );
}
