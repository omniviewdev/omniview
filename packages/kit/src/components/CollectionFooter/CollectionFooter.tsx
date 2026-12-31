import { useLayoutEffect, useRef, useState, type MouseEvent, type RefObject } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button, type ButtonTone } from '../Button';
import { widthOf, useMeasure } from '../../shared/useMeasure';
import type { IconName } from '../Icon';
import { StatusMark, type StatusRole } from '../Status';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { CollectionCount, grouped, type CollectionCountProps } from './CollectionCount';
import styles from './CollectionFooter.module.css';
import { useSelectionHold } from './selectionHold';

/** One command for the selected items. */
export type CollectionFooterAction = {
  /** Stable and unique among the commands. */
  readonly id: string;
  /** A verb in sentence case: the button's text, and the item's text in the menu the commands move into when the lane is narrow. */
  readonly label: string;
  readonly icon?: IconName | undefined;
  readonly tone?: ButtonTone | undefined;
  readonly busy?: boolean | undefined;
  /** Why the command is unavailable. The button stays focusable and says so; in the menu the item is unavailable with this as its tip. */
  readonly disabledReason?: string | undefined;
  readonly onSelect: () => void;
};

/** The one press that answers what the status says. */
export type CollectionFooterStatusAction = {
  readonly label: string;
  readonly onSelect: (event: MouseEvent<HTMLButtonElement>) => void;
};

/** The rows the person has chosen, and what to do with them. */
export type CollectionFooterSelection = {
  /** How many items are selected. "N selected" follows the count, with "Clear selection" after it, while it is above zero; at zero the footer draws none of it (design 13 N1). */
  readonly count: number;
  /** "Clear selection" was pressed. The button leaves the lane with the selection, so the caller moves the focus. */
  readonly onClear: (event: MouseEvent<HTMLButtonElement>) => void;
  /**
   * The commands for the selected items, at the end of the lane, drawn only while `count` is above zero. They are row-size buttons, which are as tall as the lane's line with its
   * padding, so that choosing a row does not make the footer taller. When the lane cannot hold the count, Clear selection and the commands side by side (however many there are), the commands become one "Actions" menu, so the lane never wraps and none is cut off.
   */
  readonly actions?: readonly CollectionFooterAction[] | undefined;
  /**
   * The selection ended (the count fell to zero) while the focus was on one of its controls, which left with it, and nothing took the focus: the caller says where it goes. It is not
   * called for "Clear selection", which the caller already answered with `onClear`. It receives the footer, to find the collection it closes (a `DataView` that drops the footer with the selection passes its own pane).
   */
  readonly onFocusLost?: ((footer: HTMLElement) => void) | undefined;
};

export type CollectionFooterProps = {
  /** How many items are on screen, after the search and the filters. */
  readonly shown: CollectionCountProps['shown'];
  readonly total: CollectionCountProps['total'];
  readonly noun: string;
  readonly plural: string;
  /** The collection has no count to report (it cannot yet): the lane carries the selection and what is ambient, and no count. */
  readonly withoutCount?: boolean | undefined;
  /** The selection of the collection: its count and, while there is one, its commands. */
  readonly selection?: CollectionFooterSelection | undefined;
  /** Columns the width dropped, not the person's choice: one muted note, named in its tip. The Columns chooser lists them as available. */
  readonly hiddenColumns?: { readonly names: readonly string[] } | undefined;
  /**
   * What the count leaves out, beside it: whose items are missing or old, and the one press that ends it. In the color of the text and with a mark, for it changes what the count means. It is read out with the count when it changes. Where the lane is narrow it is
   * cut, never its button nor the count, and its text is its tip.
   */
  readonly coverage?:
    | {
        readonly text: string;
        readonly mark?: StatusRole | undefined;
        /** `menu`: the id of the menu that the button opens (`useMenu`), in place of `onSelect`. */
        readonly action?:
          | CollectionFooterStatusAction
          | { readonly label: string; readonly menu: string }
          | undefined;
      }
    | undefined;
  /**
   * The ambient state of the data ("Refreshing…", "Updated just now"): one muted item at the end of the lane, after the hidden-columns note. It is not a
   * live region, because the page's own operation slot announces the work, so it is said once. `busy` marks the work under way (`aria-busy`). Its text is also its tip, for when the lane cuts it short.
   */
  readonly status?:
    | {
        readonly text: string;
        readonly busy?: boolean | undefined;
        readonly action?: CollectionFooterStatusAction | undefined;
      }
    | undefined;
} & DataAttributes;

/** Before the lane has a size (before layout, and in a test without one) it is taken as wide. */
const WIDE = 10_000;
/** The lane has to be this much wider than the commands were when they last overflowed before they are drawn as buttons again, so that a lane at the edge does not flip between the two. */
const SLACK = 8;

/** The note's tip: which columns, and where to get them. */
function hiddenTip(names: readonly string[]): string {
  const many = names.length !== 1;
  return `${names.join(', ')} ${many ? 'fit' : 'fits'} a wider list. Choose ${many ? 'them' : 'it'} in Columns.`;
}

/** What the count prints, as one string: when it changes, the lane's content is another width. */
function countKey(
  shown: CollectionCountProps['shown'],
  total: CollectionCountProps['total'],
  noun: string,
  plural: string,
): string {
  return JSON.stringify([shown, total, noun, plural]);
}

function itemsOf(actions: readonly CollectionFooterAction[]): readonly MenuItem[] {
  return actions.map((action) => ({
    kind: 'action',
    id: action.id,
    label: action.label,
    icon: action.icon,
    destructive: action.tone === 'danger' ? true : undefined,
    disabled: action.disabledReason,
    onSelect: action.onSelect,
  }));
}

/**
 * The menu the commands become in a narrow lane. An open one is published the commands as they change, so it stays open and in place while they dim, wake or take other words, and what it runs is the command as it is now.
 */
function useCommandMenu(
  actions: readonly CollectionFooterAction[] | undefined,
  width: number,
  lane: RefObject<HTMLElement | null>,
): { readonly menu: string; readonly open: boolean } {
  const latest = useRef(actions);
  const listener = useRef<(items: readonly MenuItem[] | null) => void>(undefined);
  const [open, setOpen] = useState(false);
  useLayoutEffect(() => {
    latest.current = actions;
    const tell = listener.current;
    if (tell === undefined) {
      return;
    }

    if (actions !== undefined) {
      tell(itemsOf(actions));
      return;
    }

    // The button the menu stands on left with the commands: the menu goes, and its focus goes to Clear selection where that stays, else the selection's end answers for it.
    tell(null);
    if (document.activeElement === document.body) {
      lane.current?.querySelector<HTMLElement>('[data-ov-selection] > button')?.focus();
    }
  }, [actions, lane]);
  const menu = useMenu(() => {
    const shown = latest.current ?? [];
    return {
      items: itemsOf(shown),
      subscribe: (tell) => {
        listener.current = tell;
        setOpen(true);
        // The commands can have changed between the opening and this.
        if (latest.current !== shown) {
          tell(itemsOf(latest.current ?? []));
        }

        return () => {
          listener.current = undefined;
          setOpen(false);
        };
      },
    };
    // A lane of another width has moved the button: an open menu would stand away from it, so it is dismissed.
  }, width);
  return { menu, open };
}

/**
 * The footer of a collection (design 13 G1 to G5, N1, FT1): one flex lane, 12/16 muted tabular text, the count and the selection in its
 * leading cluster, which is a live region, and ambient status and the selection's commands in the trailing one. A healthy collection prints the count and nothing
 * else: no provenance, no legend, no sentence. It is the last lane of its pane, 33 px high with its separator, and its text starts on
 * the table's first-cell rail. A selection adds "N selected", "Clear selection" and its commands to the same lane, which keeps its height and, while it holds a selection, its one
 * line. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon panel-bottom
 */
export function CollectionFooter({
  shown,
  total,
  noun,
  plural,
  withoutCount,
  selection,
  hiddenColumns,
  coverage,
  status,
  ...rest
}: CollectionFooterProps) {
  const chosen = selection !== undefined && selection.count > 0 ? selection : undefined;
  // What the selection's lane has to say comes before the width note: the commands and the reason one is unavailable are needed, the note is also in the Columns chooser.
  const hidden =
    chosen !== undefined || hiddenColumns === undefined || hiddenColumns.names.length === 0
      ? undefined
      : hiddenColumns.names;
  const ambient = status === undefined || status.text.trim() === '' ? undefined : status;
  const actions =
    chosen?.actions === undefined || chosen.actions.length === 0 ? undefined : chosen.actions;

  const lane = useRef<HTMLDivElement>(null);
  const width = useMeasure(lane, widthOf, WIDE);
  const { menu, open } = useCommandMenu(actions, width, lane);

  // The commands are buttons while they fit. When the lane overflows with them, it remembers how wide they needed to be (for this set of commands, with what shares the lane with them), and draws one menu until the lane is that wide again. A change to either is measured again.
  const lead = [
    withoutCount === true ? '' : countKey(shown, total, noun, plural),
    chosen?.count,
  ].join('\u0000');
  const set =
    actions === undefined
      ? ''
      : `${lead}\u0002${actions.map((action) => `${action.id}\u0000${action.label}`).join('\u0001')}`;
  const [needed, setNeeded] = useState<
    { readonly set: string; readonly width: number } | undefined
  >(undefined);
  // While the menu is open the lane stays as it is: commands that change their words are not measured again, which would take away the button the menu stands on.
  const collapsed =
    actions !== undefined && (open || (needed?.set === set && width < needed.width + SLACK));
  useLayoutEffect(() => {
    const element = lane.current;
    if (
      element !== null &&
      actions !== undefined &&
      !collapsed &&
      element.scrollWidth > element.clientWidth
    ) {
      setNeeded({ set, width: element.scrollWidth });
    }
  }, [width, set, collapsed, actions]);

  // Where the focus is: on one of the selection's controls, which the end of the selection takes away with it.
  const hold = useSelectionHold(lane, chosen !== undefined, selection?.onFocusLost);

  // The commands change representation with the lane's width. A focused one leaves with its representation, and its replacement, in the same group, takes the focus. Focus that was elsewhere stays.
  const drawn = useRef(collapsed);
  useLayoutEffect(() => {
    if (drawn.current === collapsed) {
      return;
    }

    drawn.current = collapsed;
    const group = hold.held.current;
    const active = document.activeElement;
    if (
      group?.getAttribute('data-ov-part') === 'selection-actions' &&
      group.isConnected &&
      (active === null || active === document.body)
    ) {
      group.querySelector<HTMLElement>('button')?.focus();
    }
  }, [collapsed, hold.held]);

  return (
    <div
      {...dataAttributes(rest)}
      ref={lane}
      className={styles.root}
      data-ov-selecting={chosen === undefined ? undefined : ''}
      data-ov-covering={coverage === undefined ? undefined : ''}
      onFocus={hold.onFocus}
      onBlur={hold.onBlur}
    >
      <span className={styles.start}>
        <span className={styles.cluster} data-ov-cluster="lead" role="status">
          {withoutCount === true ? null : (
            <CollectionCount shown={shown} total={total} noun={noun} plural={plural} />
          )}
          {chosen === undefined ? null : (
            <span className={styles.selected}>{`${grouped(chosen.count)} selected`}</span>
          )}
          {coverage === undefined ? null : (
            <span className={styles.coverage} data-ov-part="coverage" data-ov-tip={coverage.text}>
              {coverage.mark === undefined ? null : <StatusMark role={coverage.mark} />}
              <span className={styles.note}>{coverage.text}</span>
            </span>
          )}
        </span>
        {coverage?.action === undefined ? null : 'menu' in coverage.action ? (
          <Button size="row" chevron {...menuTrigger(coverage.action.menu)}>
            {coverage.action.label}
          </Button>
        ) : (
          <Button size="row" onClick={coverage.action.onSelect}>
            {coverage.action.label}
          </Button>
        )}
        {chosen === undefined ? null : (
          <span className={styles.clear} data-ov-selection="">
            <Button variant="ghost" size="row" onClick={chosen.onClear}>
              Clear selection
            </Button>
          </span>
        )}
      </span>
      {hidden === undefined && ambient === undefined && actions === undefined ? null : (
        <span className={styles.cluster} data-ov-cluster="end">
          {hidden === undefined ? null : (
            <span className={styles.note} data-ov-tip={hiddenTip(hidden)}>
              {`${hidden.length} ${hidden.length === 1 ? 'column' : 'columns'} hidden at this width`}
            </span>
          )}
          {ambient === undefined ? null : (
            <span
              className={styles.note}
              data-ov-part="status"
              data-ov-tip={ambient.text}
              aria-busy={ambient.busy === true ? 'true' : undefined}
            >
              {ambient.text}
            </span>
          )}
          {ambient?.action === undefined ? null : (
            <Button variant="ghost" size="row" onClick={ambient.action.onSelect}>
              {ambient.action.label}
            </Button>
          )}
          {actions === undefined ? null : (
            <span
              className={styles.actions}
              role="group"
              aria-label="Selection actions"
              data-ov-part="selection-actions"
              data-ov-selection=""
            >
              {collapsed ? (
                <Button
                  size="row"
                  chevron
                  data-ov-menu-label="Selection actions"
                  {...menuTrigger(menu)}
                >
                  Actions
                </Button>
              ) : (
                actions.map((action) => (
                  <Button
                    key={action.id}
                    size="row"
                    icon={action.icon}
                    tone={action.tone}
                    busy={action.busy}
                    disabledReason={action.disabledReason}
                    data-ov-tip={action.disabledReason}
                    onClick={action.onSelect}
                  >
                    {action.label}
                  </Button>
                ))
              )}
            </span>
          )}
        </span>
      )}
    </div>
  );
}
