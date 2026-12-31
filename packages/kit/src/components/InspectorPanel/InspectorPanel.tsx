import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Button } from '../Button';
import { Chip } from '../Chip';
import type { FormAction } from '../FormActions';
import type { IconName } from '../Icon';
import { IconButton } from '../IconButton';
import { KeyValue, type KeyValueRow } from '../KeyValue';
import { KindTile } from '../KindTile';
import { menuTrigger } from '../Menu';
import { Notice, type NoticeTone } from '../Notice';
import type { PageHeaderState } from '../PageHeader';
import { ResourceGlyph } from '../ResourceGlyph';
import { Status } from '../Status';
import { NoPageLine } from '../PageHeader/line';
import styles from './InspectorPanel.module.css';

/** One fact of the panel: its label and its value. */
export type InspectorPanelRow = {
  readonly label: string;
  /** Text, or a list of short texts (labels, groups) drawn as chips that wrap, one to an item. Absent, an empty string or an empty list: the missing value's dash, named "No <label in lower case>". */
  readonly value?: string | readonly string[] | undefined;
  /** The text in the code face (an identifier). Not applied to a list. */
  readonly mono?: boolean | undefined;
  /** Puts a Copy button after a text value, named "Copy <copyLabel>" ("Copy connection ID"), as the Copy button of a `PageHeader` fact is. It calls the panel's `onCopy` with the value. Not applied to a list or to a missing value. */
  readonly copyLabel?: string | undefined;
};

/** A message about the thing, in a box tinted by its tone, under the facts. It is not a live region. */
export type InspectorPanelNotice = {
  /** Default `info`. A tone is never the only cue: the glyph and the words carry it. */
  readonly tone?: NoticeTone | undefined;
  /** A bold lead sentence before the message. */
  readonly title?: string | undefined;
  readonly message: string;
};

/** The menu behind More actions: one the owner's view registered with `useMenu`. The panel registers nothing. */
export type InspectorPanelMenu = {
  /** What `useMenu` returned. */
  readonly id: string;
  /** Names the thing this panel shows to the menu's resolver, as the key of a row does. */
  readonly key: string;
};

export type InspectorPanelProps = {
  /** What the panel is about, in a few words: its heading, an `h2`. */
  readonly title: string;
  /** The user asks to close: the Close control. The panel never closes itself, and it takes no key: Escape and the focus are the region's that presents it. Absent: the panel is what its region holds when nothing else is, there is nothing to close, and no Close control is drawn. */
  readonly onClose?: (() => void) | undefined;
  /** A glyph in a 20 px tile before the title. Decoration: the title names the panel. */
  readonly icon?: IconName | undefined;
  /**
   * The thing's own glyph as the window's visual store has it, in the same 20 px place: drawn in place of `icon`'s plain tile and following the store when it changes. Until the store has one it draws the reference's `fallback`, else `icon`, else the generic box.
   */
  readonly visual?: VisualRef | undefined;
  /**
   * The owner's own mark in the same 20 px place, for a visual the kit has no part for (a plugin's icon, an avatar): it wins over `icon` and `visual`. It is decoration, hidden from assistive technology like the icon, so it carries no
   * text the title does not say.
   */
  readonly lead?: ReactNode;
  /** A muted line under the title, after the status: what the thing is, in a few words (an identifier). */
  readonly meta?: string | undefined;
  /** The state of the thing, first in the line under the title: the platform's own word, and the role that chooses its glyph. */
  readonly status?: PageHeaderState | undefined;
  /** A mark of the owner's own for a state that no role of the status has a glyph for (the window's static dot of a connection that records): one part, drawn in the line under the title, before the status and the meta. The owner gives a status or a mark, not both. */
  readonly stateMark?: ReactNode;
  /** The facts, in a key-value list. */
  readonly rows?: readonly InspectorPanelRow[] | undefined;
  /** A message about the thing, under the facts. */
  readonly notice?: InspectorPanelNotice | undefined;
  /** The command the panel is for: filled, in the footer, first. */
  readonly primary?: FormAction | undefined;
  /** More commands for the thing, in a menu of the owner's: a trigger in the footer, after the primary. */
  readonly menu?: InspectorPanelMenu | undefined;
  /** The footer whole, a `FormActions`, for a panel that is a form: what it is left by, what removes the thing (its `lead`) and what saves it stand in one lane that never scrolls. It takes the place of `primary` and `menu`. */
  readonly footer?: ReactNode;
  /** The caller copies, as for a `PageHeader` fact: the kit reaches no clipboard. Called with the value of a row that has a `copyLabel`; without it there is no Copy button. */
  readonly onCopy?: ((value: string) => void) | undefined;
  /**
   * What the panel has no row for, in the owner's own parts: the labels of the thing, the things it is related to. It is laid out in the body under the facts and the notice, 12 px from them, and scrolls with them; the body is a Tab stop
   * when the whole of it overflows, as it is for the facts alone.
   */
  readonly children?: ReactNode;
} & DataAttributes;

/** The rows of the key-value list: a list of texts becomes chips, an empty one is a missing value, and a text with a `copyLabel` gets its Copy button. */
function factRows(
  rows: readonly InspectorPanelRow[],
  onCopy: InspectorPanelProps['onCopy'],
): readonly KeyValueRow[] {
  return rows.map(({ label, value, mono, copyLabel }) => {
    if (typeof value === 'string' || value === undefined) {
      return {
        label,
        mono,
        value:
          copyLabel === undefined || onCopy === undefined || value === undefined || value === '' ? (
            value
          ) : (
            <span className={styles.copyable}>
              {value}
              <IconButton
                icon="copy"
                label={`Copy ${copyLabel}`}
                variant="ghost"
                size="row"
                onClick={() => {
                  onCopy(value);
                }}
              />
            </span>
          ),
      };
    }

    return {
      label,
      value:
        value.length === 0 ? undefined : (
          <ul className={styles.chips} role="list">
            {value.map((text, index) => (
              <li key={`${String(index)}:${text}`}>
                <Chip data-ov-clip="">{text}</Chip>
              </li>
            ))}
          </ul>
        ),
    };
  });
}

/**
 * The quick view of one thing, a panel for the right-hand side of a window (the mock's inspector drawer, its `.sheet`): a header (an icon, the title, a meta line that holds the status and a few words, and Close), a
 * body (a key-value list of facts and a notice under it, and the owner's own parts after them) that is the one thing that scrolls, and a footer for the primary action and a menu trigger. The facts are data: the owner hands the part text and
 * lists of text, and the part lays them out. What it has no row for goes in as `children`. A new record replaces the old by changing the props, and the elements stay where they are.
 *
 * It fills the box it is given and draws nothing around it, so the region that presents it does what the part leaves out: it names itself (the landmark: the part has none, its body is a plain group), takes the focus
 * on an element of its own (`tabIndex={-1}`) when the panel opens, closes on Escape pressed from inside it (the part takes no key, and a key it does not handle goes on up to the region), and gives the focus back to
 * the opener when it closes. As `SheetFrame` does, the part asks to close through `onClose` and does nothing else; without `onClose` it has no Close control, rather than one that does nothing. The notice is not a live region: a record swapped in later is not announced, and the owner says it
 * where that matters. Close is the first control. The body is a Tab stop, a group named by the title, only while its content overflows it (a scroller that holds no control could not be scrolled from the keyboard
 * otherwise); then come the primary action, which says why when it cannot run, and the menu trigger. The menu is the owner's (`useMenu`): the trigger only names it.
 *
 * `Sheet` is the modal dialog and this is the drawer of the mock's `.sheet`: the two stay apart. Props are closed: no `className`, no `style`; `data-*` passes through to the root.
 * @category Page structure
 * @icon panel-right-open
 */
export function InspectorPanel({
  title,
  onClose,
  icon,
  visual,
  lead,
  meta,
  status,
  stateMark,
  rows,
  notice,
  primary,
  menu,
  footer,
  onCopy,
  children,
  ...rest
}: InspectorPanelProps) {
  const titleId = useId();
  const hasMeta = meta !== undefined && meta !== '';
  const hasMark = stateMark !== undefined && stateMark !== null && stateMark !== false;
  // A lead that draws nothing (absent, null, false) is no lead: the icon, or the visual, is drawn.
  const led = lead !== undefined && lead !== null && lead !== false;
  const body = useRef<HTMLDivElement>(null);
  const [scrolls, setScrolls] = useState(false);

  // Whether the content overflows the body: read before the first paint, and again when the body or anything in it changes size (the region gives it another height, a record with more facts). The observer
  // is made again with the record, because what it watches is the body's children.
  useLayoutEffect(() => {
    const element = body.current;
    if (element === null) {
      return undefined;
    }

    const measure = () => {
      setScrolls(element.scrollHeight > element.clientHeight);
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(measure);
    observer.observe(element);
    for (const child of element.children) {
      observer.observe(child);
    }

    return () => {
      observer.disconnect();
    };
  }, [rows, notice, children]);

  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="inspector-panel">
      <div
        className={styles.header}
        data-ov-part="header"
        data-ov-icon={icon === undefined && visual === undefined && !led ? undefined : 'true'}
      >
        {led ? (
          <span className={styles.lead} data-ov-part="icon" aria-hidden="true">
            {lead}
          </span>
        ) : visual === undefined ? (
          icon === undefined ? null : (
            <KindTile icon={icon} data-ov-part="icon" />
          )
        ) : (
          <ResourceGlyph
            visual={visual.visual}
            type={visual.type}
            fallback={
              visual.fallback === undefined ? (icon ?? fallbackOf(visual)) : fallbackOf(visual)
            }
            marked={visual.marked}
            size={20}
            data-ov-part="icon"
          />
        )}
        <h2 id={titleId} className={styles.title} data-ov-part="title">
          {title}
        </h2>
        {status === undefined && !hasMeta && !hasMark ? null : (
          <div className={styles.meta} data-ov-part="meta">
            {hasMark ? stateMark : null}
            {status === undefined ? null : status.role === 'progress' ? (
              <Status
                role="progress"
                queued={status.queued}
                refinement={status.refinement}
                motion={status.motion}
              >
                {status.label}
              </Status>
            ) : (
              <Status role={status.role} refinement={status.refinement}>
                {status.label}
              </Status>
            )}
            {hasMeta ? meta : null}
          </div>
        )}
        {onClose === undefined ? null : (
          <IconButton
            icon="close"
            label="Close"
            variant="ghost"
            size="row"
            data-ov-part="close"
            onClick={() => {
              onClose();
            }}
          />
        )}
      </div>
      <div
        ref={body}
        className={styles.body}
        data-ov-part="body"
        role={scrolls ? 'group' : undefined}
        aria-labelledby={scrolls ? titleId : undefined}
        data-ov-scroll-region={scrolls ? '' : undefined}
        tabIndex={scrolls ? 0 : undefined}
      >
        {rows === undefined ? null : <KeyValue rows={factRows(rows, onCopy)} />}
        {notice === undefined ? null : (
          <Notice tone={notice.tone} title={notice.title}>
            {notice.message}
          </Notice>
        )}
        <NoPageLine>{children}</NoPageLine>
      </div>
      {footer !== undefined && footer !== null && typeof footer !== 'boolean' && footer !== '' ? (
        <div className={styles.lane} data-ov-part="footer">
          {footer}
        </div>
      ) : primary === undefined && menu === undefined ? null : (
        <div className={styles.footer} data-ov-part="footer">
          {primary === undefined ? null : (
            <Button
              variant="primary"
              icon={primary.icon}
              busy={primary.busy}
              disabledReason={primary.disabledReason}
              data-ov-part="primary"
              onClick={() => {
                primary.onSelect();
              }}
            >
              {primary.label}
            </Button>
          )}
          {menu === undefined ? null : (
            <Button
              icon="ellipsis"
              data-ov-part="menu"
              data-ov-menu-label={`Actions for ${title}`}
              {...menuTrigger(menu.id, menu.key)}
            >
              More actions
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
