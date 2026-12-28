import { useId, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { useExpanded, type ExpandState } from '../Disclosure/useExpanded';
import { Icon, type IconName } from '../Icon';
import { IconButton } from '../IconButton';
import styles from './Notice.module.css';

/** The state a notice reports, by the roles of the design: its border, fill and glyph take the role. A tone is never the only cue: the glyph and the words carry it. */
export type NoticeTone = 'info' | 'success' | 'warning' | 'error';

/** The rest of a message, held back behind a button at the end of the line until the person opens it: the notice stays one line until then. Controlled (`open` and `onOpenChange`) or uncontrolled (`defaultOpen`). */
export type NoticeDetails = {
  /** What is held back. It wraps under the message. */
  readonly text: string;
  /** What the button that opens it says ("More"): one fixed name, since whether the text is shown is for `aria-expanded` to say. */
  readonly label: string;
} & ExpandState;

/** Lets the person close the notice. */
export type NoticeDismiss = {
  /** The accessible name of the close button ("Dismiss"). */
  readonly label: string;
  /** The person closed the notice. The notice does not go away by itself: the caller stops drawing it, and remembers that if it is not to come back. */
  readonly onDismiss: () => void;
};

export type NoticeProps = {
  /** Picks the status glyph and the colors. Default `info`. */
  readonly tone?: NoticeTone | undefined;
  /** A glyph that says what the notice is about, in place of its tone's own: `eye-off` before the time of a view nobody observed, `history` before one that is older than the history. The tone still colours it, and a glyph is never the only cue: the title and the description say it. */
  readonly icon?: IconName | undefined;
  /** A bold lead before the message: a time ("Dec 7, 20:02") or a few words. With no message the title is the whole banner. */
  readonly title?: string | undefined;
  /** The message. It wraps. Absent when the title says it all. */
  readonly children?: string | undefined;
  /** The sentence the notice does not draw: what a screen reader reads after the title. It is never the notice's tip: a tip is a name, and a notice draws its title. A notice that says what it must in its title and its command has its explanation here, off the page. */
  readonly description?: string | undefined;
  /** Makes the notice a live region: `alert` for a problem that appears after an action, `status` for a result. Absent, it is plain content. */
  readonly live?: 'alert' | 'status' | undefined;
  /** Commands at the end (compact `Button`s such as Retry): at most two. */
  readonly actions?: ReactNode;
  /** The rest of the message, behind a button before the commands. */
  readonly details?: NoticeDetails | undefined;
  /** A close button after the commands. */
  readonly dismiss?: NoticeDismiss | undefined;
} & DataAttributes;

const GLYPHS: Readonly<Record<NoticeTone, IconName>> = {
  info: 'status-info',
  success: 'status-success',
  warning: 'status-warning',
  error: 'status-error',
};

/**
 * An inline message in a box tinted by its tone: a 16 px status glyph, 13/16 text (a bold title and the message) and the commands at
 * the end. It is a live region only when asked (`live`). `details` holds back the rest of the message behind a disclosure button, and
 * `dismiss` adds a close button. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon triangle-alert
 */
export function Notice({
  tone = 'info',
  icon,
  title,
  children,
  description,
  live,
  actions,
  details,
  dismiss,
  ...rest
}: NoticeProps) {
  const descriptionId = useId();
  const explanation = description?.trim() === '' ? undefined : description?.trim();
  const hasTitle = title !== undefined && title !== '';
  const { open, toggle, bodyId } = useExpanded({
    open: details?.open,
    defaultOpen: details?.defaultOpen,
    onOpenChange: details?.onOpenChange,
  });
  const hasActions =
    actions !== undefined && actions !== null && actions !== false && actions !== '';
  const showsDetails = details !== undefined && open;
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="notice"
      data-ov-tone={tone}
      role={live}
      aria-describedby={explanation === undefined ? undefined : descriptionId}
    >
      {explanation === undefined ? null : (
        <span id={descriptionId} hidden>
          {explanation}
        </span>
      )}
      <span className={styles.glyph}>
        <Icon name={icon ?? GLYPHS[tone]} />
      </span>
      <div className={styles.body} data-ov-part="message" data-ov-selectable>
        {hasTitle ? <strong className={styles.title}>{title}</strong> : null}
        {hasTitle && children !== undefined && children !== '' ? ' ' : null}
        {children}
        {showsDetails ? (
          <span id={bodyId} className={styles.details} data-ov-part="details">
            {details.text}
          </span>
        ) : null}
      </div>
      {hasActions || details !== undefined || dismiss !== undefined ? (
        <div className={styles.actions} data-ov-part="actions">
          {details === undefined ? null : (
            <Button
              variant="ghost"
              size="compact"
              aria-expanded={open}
              aria-controls={showsDetails ? bodyId : undefined}
              onClick={toggle}
            >
              {details.label}
            </Button>
          )}
          {hasActions ? actions : null}
          {dismiss === undefined ? null : (
            <IconButton
              icon="close"
              label={dismiss.label}
              variant="ghost"
              onClick={dismiss.onDismiss}
            />
          )}
        </div>
      ) : null}
    </div>
  );
}
