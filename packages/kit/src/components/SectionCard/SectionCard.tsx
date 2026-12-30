import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import commandStyles from '../../shared/command.module.css';
import { PanelFrameContext, type PanelFrame } from '../../shared/panelFrame';
import { Count } from '../Count';
import type { FacetVisual } from '../FacetLabel';
import { useExpanded, type ExpandState } from '../Disclosure/useExpanded';
import { Icon } from '../Icon';
import { Line } from '../Line';
import { PluginIcon } from '../PluginIcon';
import { Status } from '../Status';
import type { StatusIndicator, StatusRole } from '../Status/roles';
import styles from './SectionCard.module.css';

export type SectionCardProps = {
  readonly title: string;
  /** The heading's level: 2 for a section of a page (the page's one h1 is its header's), 3 or 4 below. The look is the same. Default 2. */
  readonly level?: 2 | 3 | 4 | undefined;
  /** How many the section holds, in the count box of the kit after the title. Zero is a count. */
  readonly count?: number | undefined;
  /** A muted 12px fragment after the title and the count (a scope, a window of time): "last 24 hours". A number of things is `count`. */
  readonly meta?: string | undefined;
  /** The state of what the section holds, after the title: the glyph of its role and its words (`Status`). */
  readonly status?: { readonly role: StatusRole; readonly label: string } | undefined;
  /** Commands at the end of the lane (ghost, compact `Button`s or `IconButton`s). */
  readonly actions?: ReactNode;
  /** The body sits on the section's inset (12px on every side): key-value rows, chips, text. A table or a list sits flush, its own cells 12px in: no `pad`. */
  readonly pad?: boolean | undefined;
  /**
   * Makes the body collapsible: the lane draws a chevron toggle as its last control, and the body is not mounted while closed. The
   * title, the meta and the actions stay. Controlled (`open` and `onOpenChange`) or uncontrolled (`defaultOpen`, closed when absent).
   */
  readonly collapse?: ExpandState | undefined;
  /** Whose the section is, where it is another's than the page's: that owner's mark before the title, in a box of 16 px from the start, so that an image that arrives or fails moves nothing. Decoration: `meta` says the name, and the toggle's name ends with it. */
  readonly mark?: Exclude<FacetVisual, StatusIndicator> | undefined;
  /**
   * The body is this many rows of the density (`--ov-row-height`), three at the least, high whatever is in it, also before anything is, so that what comes late moves nothing. A body that holds more scrolls inside, and is then a region and a Tab stop named
   * by the title. The heading of such a section keeps to one line: the title gives way to the commands, and the owner's name to the title.
   */
  readonly rows?: number | undefined;
  readonly children?: ReactNode;
} & DataAttributes;

const ALWAYS_OPEN = { open: true } as const;

const HEADINGS = { 2: 'h2', 3: 'h3', 4: 'h4' } as const;

/** The fewest rows a body of a fixed height has: a state and its command do not fit in less. */
const LEAST_ROWS = 3;

/** A node that draws something: not absent, null, false or an empty string. */
const drawn = (node: ReactNode) =>
  node !== undefined && node !== null && node !== false && node !== '';

/** A body of a fixed height: it scrolls what it holds beyond its rows, and is a Tab stop while it does. */
function RowsBody({
  id,
  title,
  rows,
  pad,
  children,
}: {
  readonly id: string | undefined;
  readonly title: string;
  readonly rows: number;
  readonly pad: boolean | undefined;
  readonly children: ReactNode;
}) {
  const body = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const [scrolls, setScrolls] = useState(false);
  // What it holds changes of itself (a read that answers inside it), so what is in it is watched for size, and not the props alone.
  useLayoutEffect(() => {
    const element = body.current!;
    const measure = () => {
      setScrolls(
        element.scrollHeight > element.clientHeight || element.scrollWidth > element.clientWidth,
      );
    };

    measure();
    // What comes wider than the card may leave the size of the content's own box as it was: what it holds is watched as it changes.
    const changes = new MutationObserver(measure);
    changes.observe(content.current!, { childList: true, subtree: true });
    const observer =
      typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
    observer?.observe(element);
    observer?.observe(content.current!);
    return () => {
      observer?.disconnect();
      changes.disconnect();
    };
  }, [children, rows]);
  return (
    <div
      ref={body}
      id={id}
      className={styles.body}
      data-ov-part="body"
      data-ov-rows=""
      data-ov-pad={pad === true ? 'true' : undefined}
      style={{ '--_rows': rows }}
      role={scrolls ? 'region' : undefined}
      aria-label={scrolls ? title : undefined}
      data-ov-scroll-region={scrolls ? '' : undefined}
      tabIndex={scrolls ? 0 : undefined}
    >
      <div ref={content}>{children}</div>
    </div>
  );
}

/** The chevron that opens and closes a body; `name` is what it says it opens. */
function Toggle({
  open,
  name,
  controls,
  onToggle,
}: {
  readonly open: boolean;
  readonly name: string;
  readonly controls: string | undefined;
  readonly onToggle: () => void;
}) {
  return (
    <button
      type="button"
      tabIndex={0}
      className={commandStyles.root}
      data-ov-shape="icon"
      data-ov-variant="ghost"
      data-ov-tone="neutral"
      data-ov-size="row"
      data-ov-part="toggle"
      aria-label={`${open ? 'Collapse' : 'Expand'} ${name}`}
      aria-expanded={open}
      aria-controls={controls}
      onClick={onToggle}
    >
      <Icon name={open ? 'chevron-up' : 'chevron-down'} />
    </button>
  );
}

/** The body of a card or of a part: as high as what it holds, or `rows` high from the start. */
function Body({
  id,
  title,
  rows,
  pad,
  frame,
  children,
}: {
  readonly id: string | undefined;
  readonly title: string;
  readonly rows: number | undefined;
  readonly pad?: boolean | undefined;
  readonly frame: PanelFrame;
  readonly children: ReactNode;
}) {
  if (rows === undefined) {
    return (
      <div
        id={id}
        className={styles.body}
        data-ov-part="body"
        data-ov-pad={pad === true ? 'true' : undefined}
      >
        {children}
      </div>
    );
  }

  return (
    <RowsBody id={id} title={title} rows={Math.max(LEAST_ROWS, rows)} pad={pad}>
      <PanelFrameContext value={frame}>{children}</PanelFrameContext>
    </RowsBody>
  );
}

/**
 * A section of a page as a bounded panel: a 1 px edge and the content fill, a heading lane (28 px, the inline fill, a 1 px rule under it) and a body. Never put one inside another.
 * The lane holds the title (13/16, 600, a real `h2`, `h3` or `h4`: the heading is the page's outline, so the card itself is a plain `div`),
 * an optional count in the count box of the kit and a muted fragment after it (a scope) on the title's baseline (a `Line`), and the commands at
 * the end: ghost, compact buttons, or a search field and a filter of the section, which are row size so that the lane keeps its height. When the
 * lane has no room for the title and the commands, the commands go under the title. A body with `pad` sits
 * on the 12 px inset; a table sits flush. A command in the lane keeps the lane at its height when it is a `row` size button (24 px): the lane
 * takes the button's padding back. With `collapse` the body unmounts while closed. A section that another than the page's owner fills says whose with `mark`, and one whose content comes late keeps its height with `rows`. Props are closed: no `className`,
 * no `style`; `data-*` passes through.
 * @category Layout
 * @icon container
 */
export function SectionCard({
  title,
  level = 2,
  count,
  meta,
  status,
  actions,
  pad,
  collapse,
  mark,
  rows,
  children,
  ...rest
}: SectionCardProps) {
  const Heading = HEADINGS[level];
  const { open, toggle, bodyId } = useExpanded(collapse ?? ALWAYS_OPEN);
  const hasBody = (rows !== undefined || drawn(children)) && open;
  const by = mark !== undefined && meta !== undefined && meta !== '' ? meta : undefined;
  const whose = by === undefined ? '' : `, from ${by}`;
  const frame = useMemo(() => ({ title, by }), [title, by]);
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-area="group"
      data-ov-part="section-card"
      data-ov-framed={rows === undefined ? undefined : ''}
    >
      <div className={styles.lane} data-ov-part="lane">
        <Line as="div" gap={8} data-ov-part="group">
          {mark === undefined ? null : (
            <span className={styles.mark} data-ov-part="mark" aria-hidden="true">
              <PluginIcon
                src={mark.image}
                fallback={mark.icon}
                brand={mark.brand}
                tone={mark.tone}
                size={16}
              />
            </span>
          )}
          <Heading className={styles.heading} data-ov-part="heading" data-ov-clip="">
            {title}
          </Heading>
          {status === undefined ? null : (
            <Status role={status.role} data-ov-part="status" data-ov-clip="">
              {status.label}
            </Status>
          )}
          {count === undefined ? null : <Count value={count} />}
          {meta !== undefined && meta !== '' ? (
            <span className={styles.meta} data-ov-part="meta">
              {meta}
            </span>
          ) : null}
        </Line>
        {drawn(actions) || collapse !== undefined ? (
          <div className={styles.actions} data-ov-part="actions">
            {actions}
            {collapse === undefined ? null : (
              <Toggle
                open={open}
                name={`${title}${whose}`}
                controls={hasBody ? bodyId : undefined}
                onToggle={toggle}
              />
            )}
          </div>
        ) : null}
      </div>
      {hasBody ? (
        <Body
          id={collapse === undefined ? undefined : bodyId}
          title={title}
          rows={rows}
          pad={pad}
          frame={frame}
        >
          {children}
        </Body>
      ) : null}
    </div>
  );
}

export type SectionPartProps = {
  readonly title: string;
  /** Whose the part is, where the card does not say it beside the part's own title: the toggle's name ends with it. */
  readonly by?: string | undefined;
  /** Commands at the end of the part's heading, before its toggle. */
  readonly actions?: ReactNode;
  /** As a `SectionCard`'s: the body is not mounted while closed. */
  readonly collapse?: ExpandState | undefined;
  /** As a `SectionCard`'s: the body is this many rows high from the start, and scrolls what is beyond them. */
  readonly rows?: number | undefined;
  readonly children?: ReactNode;
};

/**
 * A part of a `SectionCard`, under what the card holds: a rule, a heading of its own (an `h3`) with its commands, and a body that opens below, so that nothing above it moves. For what belongs to the card and is more than the card always shows. Only
 * inside the body of a `SectionCard`.
 */
export function SectionPart({ title, by, actions, collapse, rows, children }: SectionPartProps) {
  const { open, toggle, bodyId } = useExpanded(collapse ?? ALWAYS_OPEN);
  const hasBody = (rows !== undefined || drawn(children)) && open;
  const frame = useMemo(() => ({ title, by }), [title, by]);
  return (
    <div className={styles.part} data-ov-part="section-part">
      <div className={styles.partLane} data-ov-part="lane">
        <h3 className={styles.heading} data-ov-part="heading" data-ov-clip="">
          {title}
        </h3>
        {drawn(actions) || collapse !== undefined ? (
          <div className={styles.actions} data-ov-part="actions">
            {actions}
            {collapse === undefined ? null : (
              <Toggle
                open={open}
                name={by === undefined ? title : `${title}, from ${by}`}
                controls={hasBody ? bodyId : undefined}
                onToggle={toggle}
              />
            )}
          </div>
        ) : null}
      </div>
      {hasBody ? (
        <Body
          id={collapse === undefined ? undefined : bodyId}
          title={title}
          rows={rows}
          frame={frame}
        >
          {children}
        </Body>
      ) : null}
    </div>
  );
}
