import { memo, useId, useMemo, type SyntheticEvent } from 'react';
import command from '../../shared/command.module.css';
import { dataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { STATUS_GLYPHS } from '../Status/roles';
import { tip } from '../TooltipHost';
import { FRAME_RADIUS } from './frameCrossings';
import type { FrameDecoration } from './frameDecoration';
import type { FrameLabel } from './frameLabels';
import styles from './FrameLayer.module.css';
import { BOLD_CHAR_WIDTH, CHAR_WIDTH, lengthOf, truncateMiddle } from './geometry';
import { GlyphPaths } from './GlyphPaths';
import shapes from './GraphShapes.module.css';
import { compare } from './model';
import { WORDS } from './words';

/** The layout reserves a common strip above columns or left of rows. These are already world coordinates in either direction. */
export const FrameBands = memo(function FrameBands({ bands }: Pick<FrameDecoration, 'bands'>) {
  return (
    <g>
      {bands.map(({ tier, label, box, heading, labelAt }) => (
        <g key={tier} className={styles.lane} data-ov-part="lane" data-ov-tier={tier}>
          <rect
            className={styles.band}
            x={box.x0}
            y={box.y0}
            width={box.x1 - box.x0}
            height={box.y1 - box.y0}
            rx={4}
          />
          <rect
            className={styles.heading}
            x={heading.x0}
            y={heading.y0}
            width={heading.x1 - heading.x0}
            height={heading.y1 - heading.y0}
            rx={4}
          />
          <text className={styles.laneName} x={labelAt.x} y={labelAt.y}>
            {label}
          </text>
        </g>
      ))}
    </g>
  );
});

const HUES = ['blue', 'purple', 'cyan'] as const;

/** The same boundary keeps its hue across toolbar choices: the fallback is by its place among the choices, which the toolbar does not change. */
function useHues(choices: FrameDecoration['choices']): ReadonlyMap<string, string> {
  return useMemo(() => {
    const result = new Map<string, string>();
    for (const [index, choice] of choices.entries()) {
      result.set(choice.id, choice.hue ?? HUES.at(index % HUES.length)!);
    }

    return result;
  }, [choices]);
}

type FillProps = Pick<FrameDecoration, 'groups' | 'choices' | 'runs'> & {
  readonly overview: boolean;
};

/** The tint of a frame, in the overview, and of each outline of a boundary. It lies under the lines and the cards, so that a line is never dimmed by the frame or the boundary it crosses. */
export const FrameFills = memo(function FrameFills({ groups, choices, runs, overview }: FillProps) {
  const hues = useHues(choices);
  return (
    <>
      {overview
        ? groups.map(({ id, box, hue }) => (
            <g key={id} className={styles.region} data-ov-part="frame-fill" data-ov-hue={hue}>
              <rect
                className={styles.fill}
                x={box.x0}
                y={box.y0}
                width={box.x1 - box.x0}
                height={box.y1 - box.y0}
                rx={FRAME_RADIUS}
              />
            </g>
          ))
        : null}
      {runs.map(({ id, part, box }) => (
        <g
          key={`${id}:${String(part)}`}
          className={styles.region}
          data-ov-part="boundary-fill"
          data-ov-hue={hues.get(id)}
        >
          <rect
            className={styles.boundaryFill}
            x={box.x0}
            y={box.y0}
            width={box.x1 - box.x0}
            height={box.y1 - box.y0}
            rx={FRAME_RADIUS}
          />
        </g>
      ))}
    </>
  );
});

/** Reserve the count, verdict and disclosure target before shortening a label. A larger overview face must fit the same outline. The words are drawn as long as they are: the estimate only places what follows them. */
function Frame({
  frame,
  overview,
  interactive,
}: {
  readonly frame: FrameLabel;
  readonly overview: boolean;
  readonly interactive: boolean;
}) {
  const { box, labelAt, activity, sublabel } = frame;
  const x = interactive ? box.x0 + 28 : labelAt.x;
  const unit = overview ? BOLD_CHAR_WIDTH * 1.5 : BOLD_CHAR_WIDTH;
  const count = String(frame.count);
  const countWidth = 10 + count.length * 7;
  const room = box.x1 - x - countWidth - 16 - (activity === undefined ? 0 : 20);
  const label = truncateMiddle(frame.label, Math.floor(room / unit));
  const labelWidth = Math.min(room, lengthOf(label) * unit);
  const noteWidth = overview || sublabel === undefined ? 0 : lengthOf(sublabel) * CHAR_WIDTH;
  const note = noteWidth > 0 && labelWidth + 8 + noteWidth <= room;
  const countX = x + labelWidth + (note ? 8 + noteWidth : 0) + 8;
  return (
    <g
      className={styles.region}
      data-ov-part="group"
      data-ov-group-id={frame.id}
      data-ov-kind={frame.kind}
      data-ov-hue={frame.hue}
      data-ov-nested={frame.depth > 0 ? 'true' : undefined}
      data-ov-activity={activity}
    >
      <rect
        className={styles.outline}
        x={box.x0}
        y={box.y0}
        width={box.x1 - box.x0}
        height={box.y1 - box.y0}
        rx={FRAME_RADIUS}
      />
      <text className={styles.name} x={x} y={labelAt.y}>
        {label}
      </text>
      {note ? (
        <text className={styles.note} x={x + labelWidth + 8} y={labelAt.y}>
          {sublabel}
        </text>
      ) : null}
      <rect
        className={styles.badge}
        x={countX}
        y={labelAt.y - 12}
        width={countWidth}
        height={16}
        rx={4}
      />
      <text className={styles.count} x={countX + countWidth / 2} y={labelAt.y}>
        {count}
      </text>
      {activity === undefined ? null : (
        <g
          className={shapes.glyph}
          data-ov-part="frame-activity"
          data-ov-role={activity}
          data-ov-glyph={STATUS_GLYPHS[activity]}
          transform={`translate(${String(countX + countWidth + 12)} ${String(labelAt.y - 4)})`}
        >
          <GlyphPaths name={STATUS_GLYPHS[activity]} size={16} />
        </g>
      )}
    </g>
  );
}

/** The tag anchor and multipart wording are both from the obstacle-aware, redacted run. */
const Boundaries = memo(function Boundaries({
  choices,
  runs,
}: Pick<FrameDecoration, 'choices' | 'runs'>) {
  const hues = useHues(choices);
  return (
    <g>
      {runs.map(({ box, tag, labelAt, id, part, parts, label, kind }) => (
        <g
          key={`${id}:${String(part)}`}
          className={styles.region}
          data-ov-part="boundary"
          data-ov-kind={kind}
          data-ov-hue={hues.get(id)}
          data-ov-parts={parts}
        >
          <rect
            className={styles.boundary}
            x={box.x0}
            y={box.y0}
            width={box.x1 - box.x0}
            height={box.y1 - box.y0}
            rx={FRAME_RADIUS}
          />
          <rect
            className={styles.tag}
            x={tag.x0}
            y={tag.y0}
            width={tag.x1 - tag.x0}
            height={tag.y1 - tag.y0}
            rx={3}
          />
          <text className={styles.tagName} x={labelAt.x} y={labelAt.y}>
            {label}
          </text>
        </g>
      ))}
    </g>
  );
});

type LayerProps = Pick<FrameDecoration, 'groups' | 'choices' | 'runs' | 'crossings'> & {
  readonly overview: boolean;
  readonly interactive: boolean;
};

/** Above the routes, below the cards: the outlines and the words. Crossing marks sit on the painted border, including the arcs at the four corners. */
export const FrameLayer = memo(function FrameLayer({
  groups,
  choices,
  runs,
  crossings,
  overview,
  interactive,
}: LayerProps) {
  return (
    <>
      {groups.map((frame) => (
        <Frame key={frame.id} frame={frame} overview={overview} interactive={interactive} />
      ))}
      {runs.length > 0 ? <Boundaries choices={choices} runs={runs} /> : null}
      {crossings.map(({ groupId, x, y, kind }) => (
        <g
          key={`${groupId}:${String(x)}:${String(y)}`}
          className={styles.crossing}
          data-ov-part="crossing"
          data-ov-kind={kind}
          transform={`translate(${String(x)} ${String(y)})`}
        >
          {kind === 'scope' ? (
            <circle r={3.5} />
          ) : (
            <rect x={-3} y={-3} width={6} height={6} transform="rotate(45)" />
          )}
        </g>
      ))}
    </>
  );
});

function keepOnControl(event: SyntheticEvent): void {
  event.stopPropagation();
}

type ControlProps = Pick<FrameDecoration, 'controls' | 'names'> & {
  readonly onCollapse: NonNullable<FrameDecoration['onCollapse']>;
};

/** A native disclosure, not a hit area in the aria-hidden SVG. Keep DOM order and keys stable when a frame becomes a summary. */
export const FrameControls = memo(function FrameControls({
  controls,
  names,
  onCollapse,
}: ControlProps) {
  const base = useId();
  const ordered = useMemo(() => [...controls].sort(([a], [b]) => compare(a, b)), [controls]);
  return (
    <>
      {ordered.map(([id, { box, label, collapsed, count, activity }], index) => {
        const action = WORDS.frameToggle(names.get(id) ?? label, collapsed);
        const members = WORDS.frameMembers(count);
        const descriptionId = `${base}-${String(index)}`;
        return (
          <button
            key={id}
            {...dataAttributes(tip(action))}
            type="button"
            tabIndex={0}
            className={`${command.root} ${styles.toggle}`}
            data-ov-shape="icon"
            data-ov-size="row"
            data-ov-variant="ghost"
            data-ov-part="frame-toggle"
            aria-label={action}
            aria-describedby={descriptionId}
            aria-expanded={!collapsed}
            style={{ '--_x': `${box.x0}px`, '--_y': `${box.y0}px` }}
            onPointerDown={keepOnControl}
            onPointerUp={keepOnControl}
            onDoubleClick={keepOnControl}
            onKeyDown={keepOnControl}
            onClick={(event) => {
              event.stopPropagation();
              onCollapse(id, !collapsed);
            }}
          >
            <Icon name={collapsed ? 'chevron-right' : 'chevron-down'} size={16} />
            <span id={descriptionId} hidden>
              {activity === undefined ? members : `${members}, ${WORDS.activity[activity]}`}
            </span>
          </button>
        );
      })}
    </>
  );
});
