import {
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { createSplitter, sizeKey, type Splitter } from '../../splitter';
import type { FacetVisual } from '../FacetLabel';
import { Icon } from '../Icon';
import { PluginIcon } from '../PluginIcon';
import { sortableItem, useSortable } from '../Sortable';
import type { StatusRole } from '../Status';
import type { StatusIndicator } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import {
  closes,
  contentOf,
  headerOf,
  movedPanes,
  overflows,
  PANE_MIN,
  resolvePanes,
  roomOf,
  type PaneStackState,
} from './panes';
import styles from './PaneStack.module.css';

export type { PaneStackState } from './panes';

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
  /** Its share of the height against the other panes', as a person made it. Absent: nobody sized the pane, so it is no higher than what is in it, and `defaultWeight` is its share. */
  readonly weight?: number | undefined;
  /** Its share until a person sizes it, and again after a double click on an edge. */
  readonly defaultWeight: number;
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
  /** The body. It owns its scrolling, and is not mounted while the pane is closed. */
  readonly children: ReactNode;
} & DataAttributes;

export type PaneStackProps = {
  /** From the top. */
  readonly panes: readonly PaneStackPane[];
  /** Every pane's weight and whether it is closed, once for a release, a key, a press or a reset, and never during a drag. The stack is controlled: it draws what `panes` says. */
  readonly onChange: (next: Readonly<Record<string, PaneStackState>>) => void;
  /** A header was dragged to another place, or Alt with Up or Down was pressed on its title: the pane, and the one it now stands before (none: it is the last). Nothing moves until `panes` says so. Absent: the order is fixed. */
  readonly onMove?: ((id: string, before: string | undefined) => void) | undefined;
} & DataAttributes;

type EdgeProps = {
  readonly root: RefObject<HTMLDivElement | null>;
  readonly above: PaneStackPane;
  readonly below: PaneStackPane;
  readonly controls: string;
  readonly sizes: ReadonlyMap<string, number>;
  /** What no pane takes of the height, which the pane below is given when the edge moves. */
  readonly spare: number;
  /** The stack's tracks with the pane above the edge at a height. */
  readonly tracks: (size: number) => string;
  readonly onMove: (size: number) => void;
  readonly onClose: (id: string) => void;
  readonly onReset: () => void;
};

/** What an edge was last drawn with, which its splitter asks at each event: the splitter lives as long as the edge, and a render's own values do not. */
type Drawn = Pick<EdgeProps, 'tracks' | 'onMove' | 'onClose' | 'onReset'> & {
  readonly above: string;
  readonly below: string;
  /** The height of the pane above, and what the edge divides: both panes and the height that no pane takes. */
  readonly now: number;
  readonly both: number;
};

/** The kit's splitter for an edge. The owner of the stack draws what it was told, so nothing here says that the model changed: the tracks are given back at once, and React writes the new ones before the next paint. */
function edgeSplitter(target: () => HTMLElement | null, drawn: () => Drawn): Splitter {
  const limits = () => ({ min: PANE_MIN, max: drawn().both - PANE_MIN });
  const close = (pane: string) => {
    drawn().onClose(pane);
    return false;
  };

  return createSplitter({
    axis: 'y',
    grow: 1,
    target,
    apply: (size) => {
      target()!.style.gridTemplateRows = size === null ? '' : drawn().tracks(size);
    },
    model: {
      measure: () => ({ size: drawn().now, ...limits() }),
      collapses: closes,
      collapsedSize: 0,
      other: {
        collapses: (raw) => closes(drawn().both - raw),
        size: () => drawn().both,
        collapse: () => close(drawn().below),
      },
      commit: (change) => {
        if ('collapse' in change) {
          return close(drawn().above);
        }

        drawn().onMove(Math.round(change.size));
        return false;
      },
      key: (key, shift) => {
        const answer = sizeKey(drawn().now, limits(), key, shift, 'ArrowDown', 'ArrowUp');
        if (answer === undefined) {
          return false;
        }

        if ('reset' in answer) {
          drawn().onReset();
        } else {
          drawn().onMove(answer.size);
        }

        return true;
      },
      reset: () => {
        drawn().onReset();
      },
    },
  });
}

/** The splitter of an edge, for as long as the edge is mounted. */
function useEdgeSplitter(root: RefObject<HTMLElement | null>, drawn: RefObject<Drawn>): Splitter {
  const [splitter] = useState(() =>
    edgeSplitter(
      () => root.current,
      () => drawn.current,
    ),
  );
  useLayoutEffect(
    () => () => {
      splitter.dispose();
    },
    [splitter],
  );

  return splitter;
}

/** The edge between two open panes. */
function Edge({
  root,
  above,
  below,
  controls,
  sizes,
  spare,
  tracks,
  onMove,
  onClose,
  onReset,
}: EdgeProps) {
  const now = sizes.get(above.id) ?? 0;
  const under = sizes.get(below.id) ?? 0;
  const both = now + under + spare;
  const state: Drawn = {
    now,
    both,
    tracks,
    onMove,
    onClose,
    onReset,
    above: above.id,
    below: below.id,
  };
  const drawn = useRef(state);
  useLayoutEffect(() => {
    drawn.current = state;
  });
  const splitter = useEdgeSplitter(root, drawn);
  return (
    <div
      className={styles.edge}
      role="separator"
      tabIndex={0}
      aria-orientation="horizontal"
      aria-label={`Resize ${above.title} and ${below.title}`}
      aria-controls={controls}
      aria-valuemin={PANE_MIN}
      aria-valuemax={both - PANE_MIN}
      aria-valuenow={now}
      aria-valuetext={`${above.title} ${String(now)} pixels, ${below.title} ${String(under)} pixels`}
      data-ov-part="pane-edge"
      onPointerDown={splitter.pointerDown}
      onPointerMove={splitter.pointerMove}
      onPointerUp={splitter.pointerUp}
      onPointerCancel={splitter.cancel}
      onLostPointerCapture={splitter.cancel}
      onKeyDown={splitter.key}
      onDoubleClick={splitter.reset}
    />
  );
}

const NO_CONTENTS: Readonly<Record<string, number>> = {};

/** The height of what is in each open body that nobody sized, followed while it is drawn. */
function useContents(
  root: RefObject<HTMLElement | null>,
  panes: readonly PaneStackPane[],
): Readonly<Record<string, number>> {
  const [contents, setContents] = useState(NO_CONTENTS);
  const wanted = panes
    .filter(({ weight, collapsed }) => weight === undefined && !collapsed)
    .map(({ id }) => id);
  const read = useRef<() => void>(() => undefined);
  const observer = useRef<ResizeObserver>(undefined);
  const watched = useRef<ReadonlySet<Element>>(new Set());
  useLayoutEffect(() => {
    const observing = new ResizeObserver(() => {
      read.current();
    });
    observer.current = observing;
    return () => {
      observing.disconnect();
      watched.current = new Set();
    };
  }, []);
  useLayoutEffect(() => {
    read.current = () => {
      const next: Record<string, number> = {};
      const parts = new Set<Element>();
      for (const pane of root.current?.children ?? []) {
        const id = pane.getAttribute('data-ov-sortable-item');
        const body = pane.querySelector(':scope > [data-ov-part="pane-body"]');
        if (id !== null && body !== null && wanted.includes(id)) {
          const content = contentOf(body);
          content.parts.forEach((part) => parts.add(part));
          // Nothing laid out says nothing of a height.
          if (content.height > 0) {
            next[id] = content.height;
          }
        }
      }

      for (const part of watched.current) {
        if (!parts.has(part)) {
          observer.current?.unobserve(part);
        }
      }

      for (const part of parts) {
        if (!watched.current.has(part)) {
          observer.current?.observe(part);
        }
      }

      watched.current = parts;
      setContents((before) =>
        Object.keys(before).length === Object.keys(next).length &&
        Object.entries(next).every(([id, height]) => before[id] === height)
          ? before
          : next,
      );
    };

    read.current();
  });
  return contents;
}

/** Keeps the focus and what each body is scrolled to when the panes change places: an element that is moved in the document loses both. */
function usePlaces(root: RefObject<HTMLElement | null>, order: string) {
  const tops = useRef(new WeakMap<Element, number>());
  const focused = useRef<HTMLElement>(undefined);
  useLayoutEffect(() => {
    for (const element of root.current?.querySelectorAll('[data-ov-part="pane-body"] *') ?? []) {
      const top = tops.current.get(element);
      if (top !== undefined && element.scrollTop !== top) {
        element.scrollTop = top;
      }
    }

    if (document.activeElement === document.body && focused.current?.isConnected === true) {
      focused.current.focus();
    }
  }, [root, order]);
  return {
    onScrollCapture: ({ target }: { readonly target: EventTarget }) => {
      if (target instanceof Element) {
        tops.current.set(target, target.scrollTop);
      }
    },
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
 * Any number of panes one above another in a box of a definite height, each with a header that opens and closes it, and an edge between two open ones that divides their height. A closed pane is its header. A pane that
 * nobody sized is no higher than what is in it. An open body has at least four rows: where that is more than the box, the stack scrolls, and there are no edges. Drag an
 * edge, or use its arrow keys (Shift for more, Home, End), and double click it or press Enter for the default; a drag that ends far under a pane's least height closes the pane. On a title, Left closes, Right opens, and
 * Up and Down go to the next title. With `onMove`, a header is dragged to another place, or moved with Alt and Up or Down. The caller owns the shares, what is closed and the order. Props are closed: no `className`, no
 * `style`; `data-*` passes through.
 * @category Layout
 * @icon layers
 */
export function PaneStack({ panes, onChange, onMove, ...rest }: PaneStackProps) {
  const root = useRef<HTMLDivElement>(null);
  const id = useId();
  // The id of a pane is any text, and a list of ids in the document is parted by spaces.
  const idOf = (pane: string) =>
    `${id}-${pane.replaceAll(/[\s%]/g, (sign) => `%${String(sign.charCodeAt(0))}`)}`;
  const titleOf = (pane: string) => `title-${idOf(pane)}`;
  const [height, setHeight] = useState(0);
  useLayoutEffect(() => {
    const element = root.current!;
    const measure = () => {
      setHeight(element.clientHeight);
    };

    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, []);

  const contents = useContents(root, panes);
  const held = panes.map((pane) => ({
    id: pane.id,
    weight: pane.weight,
    defaultWeight: pane.defaultWeight,
    collapsed: pane.collapsed,
    content: contents[pane.id],
  }));
  // Until the stack is measured, and where nothing is laid out, the panes share what there is.
  const sizes = height === 0 ? undefined : resolvePanes(height, held);
  const scrolling = sizes !== undefined && overflows(height, held);
  const spare =
    sizes === undefined || scrolling
      ? 0
      : roomOf(height, held) - [...sizes.values()].reduce((sum, size) => sum + size, 0);
  const tracksOf = (track: (pane: PaneStackPane) => string) =>
    `${panes.map((pane, at) => `${String(headerOf(at))}px ${track(pane)}`).join(' ')} 1fr`;
  const tracks = tracksOf((pane) =>
    sizes === undefined && !pane.collapsed
      ? `minmax(0, ${String(pane.weight ?? pane.defaultWeight)}fr)`
      : `${String(sizes?.get(pane.id) ?? 0)}px`,
  );
  const places = usePlaces(root, panes.map((pane) => pane.id).join('\u0000'));

  const sortable = useSortable({
    axis: 'block',
    enabled: onMove !== undefined && panes.length > 1,
    ignore: '[data-ov-part="pane-body"], [data-ov-part="pane-edge"], [data-ov-part="pane-end"]',
    onMove: (moved, before) => {
      onMove?.(moved, before);
    },
  });
  const attach = useCallback(
    (element: HTMLDivElement | null) => {
      root.current = element;
      return sortable(element);
    },
    [sortable],
  );

  // In a stack that scrolls, the pane that takes the focus or is opened comes into view whole: it is at most a header and four rows.
  const opened = useRef<string>(undefined);
  const reveal = (pane: string) => {
    document
      .getElementById(titleOf(pane))
      ?.closest('[data-ov-part="pane"]')
      ?.scrollIntoView({ block: 'nearest' });
  };

  useLayoutEffect(() => {
    if (opened.current !== undefined) {
      const pane = opened.current;
      opened.current = undefined;
      if (scrolling) {
        reveal(pane);
      }
    }
  });

  const change = (next: (pane: PaneStackPane) => PaneStackState) => {
    onChange(Object.fromEntries(panes.map((pane) => [pane.id, next(pane)])));
  };

  const setOpen = (target: string, open: boolean) => {
    change(({ id: pane, weight, collapsed }) => ({
      weight,
      collapsed: pane === target ? !open : collapsed,
    }));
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
      onScrollCapture={places.onScrollCapture}
      ref={attach}
      className={styles.root}
      style={{ '--_tracks': tracks }}
      data-ov-part="pane-stack"
      data-ov-scrolls={scrolling ? 'true' : undefined}
    >
      {panes.map((pane, at) => {
        const open = !pane.collapsed;
        const above =
          open && sizes !== undefined && !scrolling
            ? panes.slice(0, at).findLast((one) => !one.collapsed)
            : undefined;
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
            onFocus={
              scrolling
                ? () => {
                    reveal(pane.id);
                  }
                : undefined
            }
          >
            <div
              className={styles.header}
              style={{ '--_height': `${String(headerOf(at))}px` }}
              data-ov-part="pane-header"
              data-ov-current={pane.current === true && !open ? 'true' : undefined}
              data-ov-chosen={pane.current === true && !open ? '' : undefined}
            >
              {above === undefined || sizes === undefined ? null : (
                <Edge
                  key={above.id}
                  root={root}
                  above={above}
                  below={pane}
                  controls={idOf(above.id)}
                  sizes={sizes}
                  spare={spare}
                  tracks={(size) => {
                    const both = (sizes.get(above.id) ?? 0) + (sizes.get(pane.id) ?? 0) + spare;
                    return tracksOf(
                      ({ id: one }) =>
                        `${String(one === above.id ? size : one === pane.id ? both - size : (sizes.get(one) ?? 0))}px`,
                    );
                  }}
                  onMove={(size) => {
                    onChange(movedPanes(held, sizes, above.id, pane.id, size, spare));
                  }}
                  onClose={(target) => {
                    // The edge that was pressed goes away with the pane, so the title takes the focus it had.
                    document.getElementById(titleOf(target))?.focus();
                    setOpen(target, false);
                  }}
                  onReset={() => {
                    change(({ collapsed }) => ({ weight: undefined, collapsed }));
                  }}
                />
              )}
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
