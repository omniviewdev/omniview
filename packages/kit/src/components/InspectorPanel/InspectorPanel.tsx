import { useId } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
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
import { Status } from '../Status';
import styles from './InspectorPanel.module.css';

/** One fact of the panel: its label and its value. */
export type InspectorPanelRow = {
  readonly label: string;
  /** Text, or a list of short texts (labels, groups) drawn as chips that wrap, one to an item. Absent, an empty string or an empty list: the missing value's dash, named "No <label in lower case>". */
  readonly value?: string | readonly string[] | undefined;
  /** The text in the code face (an identifier). Not applied to a list. */
  readonly mono?: boolean | undefined;
};

/** A message about the thing, in a box tinted by its tone, under the facts. */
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
  readonly key?: string | undefined;
};

export type InspectorPanelProps = {
  /** What the panel is about, in a few words: its heading, an `h2`. */
  readonly title: string;
  /** The user asks to close: the Close control. The panel never closes itself, and it takes no key: Escape and the focus are the region's that presents it. */
  readonly onClose: () => void;
  /** A glyph in a 20 px tile before the title. Decoration: the title names the panel. */
  readonly icon?: IconName | undefined;
  /** A muted line under the title, after the status: what the thing is, in a few words (an identifier). */
  readonly meta?: string | undefined;
  /** The state of the thing, first in the line under the title: the platform's own word, and the role that chooses its glyph. */
  readonly status?: PageHeaderState | undefined;
  /** The facts, in a key-value list. */
  readonly rows?: readonly InspectorPanelRow[] | undefined;
  /** A message about the thing, under the facts. */
  readonly notice?: InspectorPanelNotice | undefined;
  /** The command the panel is for: filled, in the footer, first. */
  readonly primary?: FormAction | undefined;
  /** More commands for the thing, in a menu of the owner's: a trigger in the footer, after the primary. */
  readonly menu?: InspectorPanelMenu | undefined;
} & DataAttributes;

/** The rows of the key-value list: a list of texts becomes chips, and an empty one is a missing value. */
function factRows(rows: readonly InspectorPanelRow[]): readonly KeyValueRow[] {
  return rows.map(({ label, value, mono }) => {
    if (typeof value === 'string' || value === undefined) {
      return { label, value, mono };
    }

    return {
      label,
      value:
        value.length === 0 ? undefined : (
          <ul className={styles.chips}>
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
 * The quick view of one thing, a panel for the right-hand side of a window (the mock's inspector drawer, its `.sheet`): a header (an icon when there is one, the title, a meta line that holds the status and a few
 * words, and Close at the end), a body (a key-value list of facts, and a notice under it) that is the one thing that scrolls, and a footer for the primary action and a menu trigger. It is data only: the owner hands
 * it the record, text and lists of text, and the part lays it out, so nothing of it is drawn another way (no render props). A new record replaces the old by changing the props, and the elements stay where they are.
 *
 * It fills the box it is given and draws nothing around it: the region that presents it owns the width, the edge, the landmark and its name, the focus and the keys. As `SheetFrame` does, it asks to close through
 * `onClose` and does nothing else: Escape is the region's, so the part never takes it, and a key it does not handle goes on to the region. Close is the first control; the body, when it holds anything, is a Tab stop
 * of its own, a region named by the title (the facts may be longer than the box, and a scroller that holds no control could not be scrolled from the keyboard otherwise); then come the primary action and the menu
 * trigger, and a primary action that cannot run says why and stays a Tab stop. The menu is the owner's (`useMenu`): the trigger only names it, and the window's `MenuHost` opens it.
 *
 * The mock's `.sheet` is this drawer, and `Sheet` is the modal dialog: the two stay apart. Props are closed: no `className`, no `style`; `data-*` passes through to the root.
 */
export function InspectorPanel({ title, onClose, icon, meta, status, rows, notice, primary, menu, ...rest }: InspectorPanelProps) {
  const titleId = useId();
  const hasMeta = meta !== undefined && meta !== '';
  const hasBody = (rows !== undefined && rows.length > 0) || notice !== undefined;
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="inspector-panel">
      <div className={styles.header} data-ov-part="header" data-ov-icon={icon === undefined ? undefined : 'true'}>
        {icon === undefined ? null : <KindTile icon={icon} data-ov-part="icon" />}
        <h2 id={titleId} className={styles.title} data-ov-part="title">
          {title}
        </h2>
        {status === undefined && !hasMeta ? null : (
          <div className={styles.meta} data-ov-part="meta">
            {status === undefined ? null : status.role === 'progress' ? (
              <Status role="progress" queued={status.queued}>
                {status.label}
              </Status>
            ) : (
              <Status role={status.role}>{status.label}</Status>
            )}
            {hasMeta ? <span className={styles.text}>{meta}</span> : null}
          </div>
        )}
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
      </div>
      <div className={styles.body} data-ov-part="body" role={hasBody ? 'region' : undefined} aria-labelledby={hasBody ? titleId : undefined} tabIndex={hasBody ? 0 : undefined}>
        {rows === undefined ? null : <KeyValue rows={factRows(rows)} />}
        {notice === undefined ? null : (
          <Notice tone={notice.tone} title={notice.title}>
            {notice.message}
          </Notice>
        )}
      </div>
      {primary === undefined && menu === undefined ? null : (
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
            <Button icon="ellipsis" data-ov-part="menu" data-ov-menu-label={`Actions for ${title}`} {...menuTrigger(menu.id, menu.key)}>
              More actions
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
