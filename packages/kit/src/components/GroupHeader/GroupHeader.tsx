import { useId, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Count } from '../Count';
import { useExpanded, type ExpandState } from '../Disclosure/useExpanded';
import { Icon } from '../Icon';
import { MiddleEllipsis } from '../MiddleEllipsis';
import styles from './GroupHeader.module.css';

export type GroupHeaderProps = {
  /** The group's name, in Title Case, four words at most. */
  readonly title: string;
  /** The heading's level: 3 below the title of a page, 4 below that. The look is the same. Default 3. */
  readonly level?: 3 | 4 | undefined;
  /** The group can fold: a chevron in the disclosure slot, the title is its trigger, the body is mounted only while open. Without it the body is always there. Default false. */
  readonly collapsible?: boolean | undefined;
  /** How many of the rows of the group changed, in the count box of the kit after the title. Drawn only while the group is folded, where the rows cannot show it. Zero draws nothing. */
  readonly count?: number | undefined;
  /** A control after the title, before the line (a "Restore defaults" link). A sibling of the heading, so its own Tab stop. */
  readonly aside?: ReactNode;
  /** How far the line runs: `end` (default) to the edge of the pane, past the container's `--ov-page-pad`; `none` stops at the content box. */
  readonly bleed?: 'none' | 'end' | undefined;
  /** The rows of the group (and its nested groups). */
  readonly children: ReactNode;
} & ExpandState &
  DataAttributes;

/** A node that draws something: not absent, null, false or an empty string. */
const drawn = (node: ReactNode) =>
  node !== undefined && node !== null && node !== false && node !== '';

/**
 * A titled separator: a heading (one line, cut in its middle where the lane has no room, so that what follows it stays; optionally the trigger that folds the group, with its chevron in the disclosure slot) and a one-pixel line that runs from the title
 * to the edge of the pane, over the rows of the group. Rows start at the title's text (one indentation step); a group nested in the body therefore has its chevron under its parent's title. Controlled
 * (`open` and `onOpenChange`) or uncontrolled (`defaultOpen`; a collapsible group starts folded unless told). The container pads its content by `--ov-page-pad`, which the
 * line cancels. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Layout
 * @icon chevron-right
 */
export function GroupHeader({
  title,
  level = 3,
  collapsible = false,
  count,
  aside,
  bleed = 'end',
  children,
  open: controlled,
  defaultOpen,
  onOpenChange,
  ...rest
}: GroupHeaderProps) {
  const {
    open: expanded,
    toggle,
    triggerId,
    bodyId,
  } = useExpanded({ open: controlled, defaultOpen, onOpenChange });
  const titleId = useId();
  const Heading = level === 4 ? 'h4' : 'h3';
  const open = !collapsible || expanded;
  const hasBody = open && drawn(children);
  const folded = collapsible && !expanded;
  return (
    <section
      {...dataAttributes(rest)}
      className={styles.root}
      aria-labelledby={collapsible ? undefined : titleId}
      data-ov-part="group-header"
      data-ov-open={collapsible ? String(expanded) : undefined}
    >
      <div className={styles.bar} data-ov-part="bar">
        <Heading className={styles.heading} data-ov-part="heading">
          {collapsible ? (
            <button
              type="button"
              tabIndex={0}
              id={triggerId}
              className={styles.trigger}
              aria-expanded={expanded}
              aria-controls={hasBody ? bodyId : undefined}
              onClick={toggle}
            >
              <span className={styles.slot} data-ov-part="slot">
                <Icon name="chevron-right" size={12} />
              </span>
              <span className={styles.title}>
                <MiddleEllipsis>{title}</MiddleEllipsis>
              </span>
            </button>
          ) : (
            <span id={titleId} className={styles.label}>
              <MiddleEllipsis>{title}</MiddleEllipsis>
            </span>
          )}
        </Heading>
        {folded && count !== undefined && count > 0 ? <Count value={count} /> : null}
        {drawn(aside) ? (
          <div className={styles.aside} data-ov-part="aside">
            {aside}
          </div>
        ) : null}
        <span
          className={styles.line}
          aria-hidden="true"
          data-ov-part="line"
          data-ov-bleed={bleed === 'end' ? 'end' : undefined}
        />
      </div>
      {hasBody ? (
        <div
          id={collapsible ? bodyId : undefined}
          className={styles.body}
          role={collapsible ? 'region' : undefined}
          aria-labelledby={collapsible ? triggerId : undefined}
          data-ov-part="body"
        >
          {children}
        </div>
      ) : null}
    </section>
  );
}
