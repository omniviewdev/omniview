import { memo, useMemo, type ReactElement, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Badge } from '../Badge';
import { Icon } from '../Icon';
import { KindTile } from '../KindTile';
import { EllipsisName } from '../MiddleEllipsis/MiddleEllipsis';
import { worstStatusRole, type StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import { nodeDetails } from './describe';
import type { GraphRect, GraphSceneIcon, GraphSceneNode } from './engine';
import styles from './FlowCard.module.css';
import {
  CARD_INSET,
  CHAR_WIDTH,
  DOCKED_LIMIT,
  flowPillBox,
  truncateMiddle,
  lengthOf,
} from './geometry';
import { GraphChips } from './GraphChips';
import { FailurePip, GraphStatus, statusDescription } from './GraphStatus';
import type { GraphZoom } from './levels';
import { nodeStatus } from './status';
import type { CanvasNode, GraphMark } from './types';
import { useProgressTarget } from './useProgressMotion';
import {
  FINDINGS_NOUN,
  nodeStatusLabel,
  statusRoleLabel,
  statusRollupLabel,
  unsaidReason,
  WORDS,
} from './words';

type FlowCardProps = {
  readonly node: GraphSceneNode;
  readonly zoom: GraphZoom;
  readonly selected?: boolean | undefined;
  readonly focused?: boolean | undefined;
  readonly hovered?: boolean | undefined;
  /** A delegated hover card owns this node's default tip, but not the tips of its parts. */
  readonly hover?: boolean | undefined;
  readonly muted?: boolean | undefined;
  readonly inGap?: boolean | undefined;
  /** The frame that `node.scope` names is drawn: its header says it to the eye, so the second line leaves it out. */
  readonly framed?: boolean | undefined;
  readonly onImageError: (src: string) => void;
};

type Activity = NonNullable<CanvasNode['activity']>;
type Observation = Pick<CanvasNode, 'state' | 'stateLabel' | 'activity' | 'mark'>;
const PRIORITY: Readonly<Record<Activity, number>> = {
  healthy: 0,
  progress: 1,
  attention: 2,
  error: 3,
};
const SIGNS: Readonly<Record<GraphMark, string>> = { added: '+', removed: '−', changed: '≠' };
const GRID_LIMIT = 8 * 3;
/** A status word takes the room of the third row: the card keeps its height. */
const GRID_LIMIT_WORDED = 8 * 2;

/** What a block of the overview may be filled with. A thing that only runs, is stopped or informs has no verdict to colour, so it stays neutral, as one without a status does. */
function blockTone(
  activity: Activity | undefined,
  role: StatusRole | undefined,
): Activity | undefined {
  const verdicts: Activity[] = [];
  for (const each of [activity, role]) {
    if (each === 'healthy' || each === 'progress' || each === 'attention' || each === 'error') {
      verdicts.push(each);
    }
  }

  return worstStatusRole(verdicts) as Activity | undefined;
}

/** A missing observation is not a verdict. The visible squares are only a sample, never the basis of the totals. */
function totals(members: readonly CanvasNode[]) {
  let worst: Activity | undefined;
  let failed = 0;
  let affected = 0;
  let observed = 0;
  for (const { activity } of members) {
    if (activity === undefined) {
      continue;
    }

    observed += 1;
    if (worst === undefined || PRIORITY[activity] > PRIORITY[worst]) {
      worst = activity;
    }

    if (activity === 'error') {
      failed += 1;
    }

    if (activity === 'error' || activity === 'attention') {
      affected += 1;
    }
  }

  const count = members.length;
  const size = `${String(count)} ${count === 1 ? 'member' : 'members'}`;
  const summary =
    failed > 0 || (observed > 0 && observed === count)
      ? `${size} · ${String(failed)} failed`
      : size;
  const report =
    affected > 0 ? `${summary}, ${String(affected)} of ${String(count)} not healthy` : summary;
  return { count, worst, summary, report };
}

function describe(node: Observation, activity = node.activity): string {
  const status =
    activity === undefined
      ? WORDS.state[node.state]
      : node.state === 'present' || node.state === 'group'
        ? WORDS.activity[activity]
        : `${WORDS.state[node.state]} · ${WORDS.activity[activity]}`;
  const state =
    node.stateLabel !== undefined && node.stateLabel.trim() !== '' ? node.stateLabel : status;
  return node.mark === undefined ? state : `${state}, ${WORDS.mark[node.mark]}`;
}

type ItemProps = {
  readonly box: GraphRect;
  readonly name: string | undefined;
  readonly label: string;
  /** Where the count of hidden connections ends, from the card's left edge. A card with leaves and hidden connections gives its artwork the room up to there. */
  readonly expansionEnd?: number | undefined;
  readonly children?: ReactNode;
} & DataAttributes;

/** Siblings, not nested hit areas: a docked leaf has its own target and its own name. All boxes are in world units. */
function Item({ box, name, label, expansionEnd, children, ...rest }: ItemProps) {
  return (
    <span
      {...dataAttributes(rest)}
      {...dataAttributes(tip(name))}
      className={styles.item}
      role="img"
      aria-label={label}
      style={{
        '--_x': `${box.x0}px`,
        '--_y': `${box.y0}px`,
        '--_width': `${box.x1 - box.x0}px`,
        '--_height': `${box.y1 - box.y0}px`,
        '--_expansion-end': expansionEnd === undefined ? undefined : `${expansionEnd}px`,
      }}
    >
      {children}
    </span>
  );
}

/** The scene already resolved the window's visuals in one subscription. Report failures back to that shared cache. */
function Art({
  icon,
  node,
  small,
  inGap,
  onImageError,
}: {
  readonly icon: GraphSceneIcon;
  readonly node: Observation;
  readonly small: boolean;
  readonly inGap: boolean;
  readonly onImageError: FlowCardProps['onImageError'];
}) {
  const { src, glyph } = icon;
  const sign =
    node.mark !== undefined
      ? SIGNS[node.mark]
      : node.state === 'removed'
        ? '−'
        : node.state === 'unknown'
          ? '?'
          : undefined;
  const clock = node.state === 'last-seen' && !inGap;
  return (
    <span
      className={styles.art}
      onErrorCapture={
        src === undefined
          ? undefined
          : () => {
              onImageError(src);
            }
      }
    >
      {src === undefined && icon.tone === undefined ? (
        <Icon name={glyph} size={small ? 12 : 16} />
      ) : (
        <KindTile
          icon={glyph}
          visual={icon}
          size={16}
          data-ov-picture={src === undefined ? undefined : icon.mode}
        />
      )}
      {sign !== undefined || clock ? (
        <span className={styles.sign}>{sign ?? <Icon name="clock" size={12} />}</span>
      ) : null}
    </span>
  );
}

/** The work under way turns only while the canvas animates, its card is in view and for as long after its last change as `useProgressMotion` says. `progressId` is the card or leaf it belongs to; without it the glyph is still. */
function Verdict({
  activity,
  progressId,
}: {
  readonly activity: Activity;
  readonly progressId?: string | undefined;
}) {
  const target = useProgressTarget(activity === 'progress' ? progressId : undefined);
  return (
    <span
      ref={target}
      className={statusPaintClass(styles.verdict, activity)}
      data-ov-role={activity}
    >
      <StatusGlyph role={activity} size={16} />
    </span>
  );
}

/** Waiting is a placement, not a verdict. Keep the card's status glyph for urgent members,
 * but put the action in screen space so even a parent drawn as a block has a readable button. */
export function WaitingPill({
  parent,
  count,
  activity,
  onTidy,
}: {
  readonly parent?: {
    readonly id: string;
    readonly label: string;
    readonly x: number;
    readonly y: number;
  };
  readonly count: number;
  readonly activity: 'attention' | 'error' | undefined;
  readonly onTidy: () => void;
}) {
  const label = WORDS.showWaiting(count, parent?.label);
  const status = activity === undefined ? undefined : WORDS.activity[activity];
  return (
    <button
      type="button"
      className={styles.waiting}
      data-ov-waiting={parent?.id ?? ''}
      data-ov-activity={activity}
      aria-label={label}
      aria-description={status}
      {...dataAttributes(tip(status === undefined ? label : `${label} · ${status}`))}
      style={{ '--_x': `${parent?.x ?? 0}px`, '--_y': `${parent?.y ?? 0}px` }}
      onClick={onTidy}
    >
      {activity === undefined ? null : <Verdict activity={activity} />}
      {WORDS.waitingPill(count)}
    </button>
  );
}

/** The open findings of a card: how many, and the highest step of the severity scale, drawn as the scale draws it everywhere. It sits on the top right corner, as the pip of the failures below sits on the top left. */
function Findings({ findings }: { readonly findings: NonNullable<CanvasNode['findings']> }) {
  return (
    <span className={styles.findings} data-ov-part="findings">
      <Badge
        severity={findings.severity}
        label={FINDINGS_NOUN}
        count={findings.count}
        focusable={false}
      />
    </span>
  );
}

/** The members that get a square, in their order. When not all fit, the worst come first: a card that says a state shows the members that have it. */
function sampleOf(members: readonly CanvasNode[], limit: number): readonly CanvasNode[] {
  if (members.length <= limit) {
    return members;
  }

  const rank = (member: CanvasNode): number => {
    const tone = blockTone(
      member.activity,
      member.status === undefined ? undefined : nodeStatus(member)?.role,
    );
    return tone === undefined ? PRIORITY.healthy : PRIORITY[tone];
  };

  return members
    .map((member) => ({ member, rank: rank(member) }))
    .sort((a, b) => b.rank - a.rank)
    .slice(0, limit)
    .map(({ member }) => member);
}

function MemberGrid({
  members,
  worded,
}: {
  readonly members: readonly CanvasNode[];
  readonly worded: boolean;
}) {
  const cells: ReactElement[] = [];
  const sample = sampleOf(members, worded ? GRID_LIMIT_WORDED : GRID_LIMIT);
  const shown = sample.length;
  for (let i = 0; i < shown; i += 1) {
    const member = sample.at(i)!;
    const status = member.status === undefined ? undefined : nodeStatus(member);
    const state = describe(member);
    const description = [
      member.label,
      state,
      unsaidReason(member.reason, member.stateLabel, status?.label, ...state.split(/, | · /)),
    ]
      .filter(Boolean)
      .join(', ');
    cells.push(
      <span
        key={member.id}
        className={styles.cell}
        data-ov-member={member.id}
        data-ov-activity={blockTone(member.activity, status?.role)}
        data-ov-state={member.state}
        {...dataAttributes(
          tip(status === undefined ? description : `${description}, ${nodeStatusLabel(status)}`),
        )}
      />,
    );
  }

  return (
    <span className={styles.sample}>
      <span className={styles.grid}>{cells}</span>
      {members.length > shown ? <span>{`+${String(members.length - shown)}`}</span> : null}
    </span>
  );
}

/** A short dock may fit only the end. Even there, keep the last character, not a row of identical prefixes. */
function dockName(text: string, box: GraphRect): string {
  const room = Math.max(2, Math.floor((box.x1 - box.x0 - 24) / CHAR_WIDTH));
  if (room >= 6 || text.length <= room) {
    return truncateMiddle(text, room);
  }

  const characters = Array.from(text);
  return characters.length <= room ? text : `…${characters.slice(1 - room).join('')}`;
}

/** Where the second line of a card begins, with the room after it, the glyph of a status and the gap after its word. */
const META_TAKEN = 64;
const META_CHAR_WIDTH = 6;

/** The parts of a second line that fit whole beside a status word, the first ones first. A stump of the kind says less than its icon does. */
function besideWord(line: string, word: string, box: GraphRect): string {
  let room = Math.floor((box.x1 - box.x0 - META_TAKEN) / META_CHAR_WIDTH) - lengthOf(word);
  const kept: string[] = [];
  for (const part of line.split(' · ')) {
    room -= lengthOf(part) + (kept.length === 0 ? 0 : 3);
    if (room < 0) {
      break;
    }

    kept.push(part);
  }

  return kept.join(' · ');
}

function Drawing({
  node,
  zoom,
  selected,
  focused,
  hovered,
  hover,
  muted,
  inGap = false,
  framed,
  onImageError,
}: FlowCardProps) {
  const { form, members, docked } = node;
  // Only non-dot flow nodes reach this layer. Their box is the same at every level.
  const box = node.box!;
  const rollup = useMemo(
    () =>
      members !== undefined && (form === 'stack' || form === 'summary')
        ? totals(members)
        : undefined,
    [form, members],
  );
  const activity = rollup?.worst ?? node.activity;
  const name = node.fullLabel ?? node.label;
  const stack = form === 'stack' && rollup !== undefined;
  const title =
    stack && node.kindLabel !== undefined && node.kindLabel.trim() !== '' ? node.kindLabel : name;
  const full = zoom === 'full';
  const small = form === 'pill';
  const hasDock = docked !== undefined && docked.length > 0;
  const hidden =
    node.hiddenConnections > 0
      ? `${String(node.hiddenConnections)} more ${node.hiddenConnections === 1 ? 'connection' : 'connections'}`
      : undefined;
  const expansion =
    full && hidden !== undefined ? flowPillBox(box, node.hiddenConnections, hasDock) : undefined;
  const card = full && form === 'card';
  const original = form === 'card' && node.state === 'present';
  const chips = full && original ? node.chips : undefined;
  const findings =
    full && original && node.findings !== undefined && node.findings.count > 0
      ? node.findings
      : undefined;
  const available = node.state === 'present' || node.state === 'group';
  const aggregate = available ? node.rollup : undefined;
  const failures = available ? node.failures : undefined;
  const status = node.status === undefined ? undefined : nodeStatus(node);
  const role = aggregate?.role ?? status?.role;
  const word =
    aggregate === undefined
      ? status?.label
      : aggregate.role === undefined
        ? undefined
        : statusRoleLabel(aggregate.role);
  // The number in progress stands on the line of the status, which has room for both; at a smaller zoom there is no such line.
  const counted =
    stack && full && aggregate?.moving !== undefined
      ? `${String(aggregate.moving)} of ${String(aggregate.total)}`
      : undefined;
  const statusText =
    word === undefined && aggregate === undefined && failures === undefined
      ? undefined
      : statusDescription(status, aggregate, failures);
  // The reason leads: the line may be cut, and the kind repeats the icon. What the card already says, by its status word or aloud by its state, is not said twice.
  const sublabel = node.fullSublabel ?? node.sublabel;
  const state = describe(node, activity);
  const secondLine = (reason: string | undefined, scope: string | undefined) =>
    rollup === undefined
      ? [reason, node.kindLabel, scope, sublabel].filter(Boolean).join(' · ')
      : '';
  const detail = secondLine(unsaidReason(node.reason, word), framed ? undefined : node.scope);
  const description =
    rollup?.report ??
    secondLine(
      unsaidReason(
        node.reason,
        word,
        node.stateLabel,
        node.status?.label,
        ...state.split(/, | · /),
      ),
      node.scope,
    );
  const tone = zoom === 'overview' ? blockTone(activity, role) : undefined;
  const alarm = tone === 'attention' || tone === 'error' ? tone : undefined;
  const spoken = [
    title,
    description,
    node.identifier,
    state,
    statusText,
    ...(original ? nodeDetails(node) : []),
    hidden,
    hasDock ? `${String(docked.length)} docked` : undefined,
  ]
    .filter(Boolean)
    .join(', ');
  // A pill has no room for a word beside its name: it keeps the glyph of its role, and the word stays in its name and tip. A word with no role has no glyph, so a pill has nothing to draw for it.
  const observation =
    word === undefined || zoom === 'overview' || (small && role === undefined) ? null : (
      <GraphStatus
        id={node.id}
        role={role}
        word={counted === undefined ? word : `${word}, ${counted}`}
        full={full && !small}
        quiet={hover && full}
      />
    );
  // A reason is worth a cut line. The kind is not.
  const beside =
    observation === null || word === undefined || unsaidReason(node.reason, word) !== undefined
      ? detail
      : besideWord(detail, word, box);
  const detailLine =
    full && !small && beside !== '' ? (
      <span
        className={styles.detail}
        data-ov-line="true"
        {...dataAttributes(
          tip(hover ? undefined : [detail, node.identifier].filter(Boolean).join(' · ')),
        )}
      >
        {beside}
      </span>
    ) : null;
  return (
    <>
      <Item
        box={box}
        name={hover ? undefined : [name, node.identifier, statusText].filter(Boolean).join(', ')}
        label={spoken}
        expansionEnd={hasDock && expansion !== undefined ? expansion.x1 - box.x0 : undefined}
        data-ov-id={node.id}
        data-ov-graph-node={hover ? node.id : undefined}
        data-ov-full-card={card ? 'true' : undefined}
        data-ov-has-expand={expansion === undefined ? undefined : 'true'}
        data-ov-form={form}
        data-ov-hue={node.hue}
        data-ov-state={node.state}
        data-ov-activity={activity}
        data-ov-status={role}
        data-ov-mark={node.mark}
        data-ov-centre={node.centre ? 'true' : undefined}
        data-ov-selected={selected ? 'true' : undefined}
        data-ov-focused={focused ? 'true' : undefined}
        data-ov-hovered={hovered ? 'true' : undefined}
        data-ov-muted={muted ? 'true' : undefined}
        data-ov-dimmed={node.dimmed ? 'true' : undefined}
        data-ov-block={zoom === 'overview' ? 'true' : undefined}
        data-ov-tone={tone}
        data-ov-has-dock={full && hasDock ? 'true' : undefined}
      >
        {zoom === 'overview' ? (
          alarm === undefined ? null : (
            <span
              className={statusPaintClass(styles.alarm, alarm)}
              data-ov-part="alarm"
              data-ov-role={alarm}
            >
              <StatusGlyph role={alarm} size={12} />
            </span>
          )
        ) : (
          <>
            <span className={styles.line}>
              <Art
                icon={node.icon}
                node={node}
                small={small}
                inGap={inGap}
                onImageError={onImageError}
              />
              <span className={styles.words}>
                <span className={styles.name}>
                  {/* Where the card has a hover card, that is titled with the full name: the name has no tip of its own there, and `data-ov-name` is what a card with nothing else says. */}
                  <EllipsisName
                    tail={small ? 4 : 6}
                    clipTip={!hover}
                    {...dataAttributes(
                      hover
                        ? { 'data-ov-name': name }
                        : tip(!stack && name !== node.label ? name : undefined),
                    )}
                  >
                    {stack ? title : node.label}
                  </EllipsisName>
                </span>
                {full && !small && observation !== null ? (
                  <span className={styles.meta}>
                    {observation}
                    {detailLine}
                  </span>
                ) : (
                  detailLine
                )}
              </span>
              {!full || small ? observation : null}
              {aggregate !== undefined &&
              (stack || !full) &&
              (counted === undefined || aggregate.observed < aggregate.total) ? (
                // The number affected beside their glyph, or the number in progress; with neither, the total, since "0 of 12" reads as none ready. An eye struck out says that not all were observed: the words would cut the name and the status.
                <span
                  className={
                    aggregate.affected === 0 || aggregate.role === undefined
                      ? styles.count
                      : statusPaintClass(styles.count, aggregate.role, true)
                  }
                  data-ov-part="status-rollup"
                  data-ov-role={aggregate.affected === 0 ? undefined : aggregate.role}
                  {...dataAttributes(tip(statusRollupLabel(aggregate)))}
                >
                  {aggregate.affected > 0 && aggregate.role !== undefined ? (
                    <StatusGlyph role={aggregate.role} size={12} />
                  ) : aggregate.observed < aggregate.total ? (
                    <Icon name="eye-off" size={12} />
                  ) : null}
                  {counted !== undefined
                    ? null
                    : aggregate.affected > 0
                      ? `${String(aggregate.affected)} of ${String(aggregate.total)}`
                      : aggregate.moving === undefined
                        ? String(aggregate.total)
                        : `${String(aggregate.moving)} of ${String(aggregate.total)}`}
                </span>
              ) : stack && counted === undefined ? (
                <span className={styles.count}>{String(rollup.count)}</span>
              ) : null}
              {activity === undefined ? null : (
                <Verdict
                  activity={activity}
                  progressId={
                    !inGap && node.state === 'present' && role !== 'progress' ? node.id : undefined
                  }
                />
              )}
            </span>
            {chips !== undefined && chips.length > 0 ? (
              <GraphChips chips={chips} room={box.x1 - box.x0 - CARD_INSET} />
            ) : null}
            {full && stack && members !== undefined ? (
              <MemberGrid members={members} worded={observation !== null} />
            ) : null}
            {full && form === 'summary' && aggregate !== undefined ? (
              <span className={styles.detail} data-ov-part="status-rollup">
                {statusRollupLabel(aggregate)}
              </span>
            ) : full && form === 'summary' && rollup !== undefined ? (
              <span className={styles.detail}>{rollup.summary}</span>
            ) : null}
            {findings === undefined ? null : <Findings findings={findings} />}
            {failures === undefined ? null : <FailurePip failures={failures} />}
          </>
        )}
      </Item>
      {expansion !== undefined && hidden !== undefined ? (
        <Item
          box={expansion}
          name={hidden}
          label={`${name}, ${hidden}`}
          data-ov-expand={node.id}
          data-ov-muted={muted ? 'true' : undefined}
          data-ov-dimmed={node.dimmed ? 'true' : undefined}
        >{`+${String(node.hiddenConnections)}`}</Item>
      ) : null}
      {full && hasDock
        ? node.dockedBoxes?.map((bounds, index) => {
            if (index === DOCKED_LIMIT) {
              const more = docked.length - DOCKED_LIMIT;
              return (
                <Item
                  key="more"
                  box={bounds}
                  name={`Show ${String(more)} more docked`}
                  label={`${name}, ${String(more)} more docked`}
                  data-ov-dock-more={node.id}
                  data-ov-muted={muted ? 'true' : undefined}
                  data-ov-dimmed={node.dimmed ? 'true' : undefined}
                >
                  {`+${String(more)}`}
                </Item>
              );
            }

            const leaf = docked.at(index)!;
            const visual = node.dockedVisuals!.at(index)!;
            const leafStatus = leaf.status === undefined ? undefined : nodeStatus(leaf);
            const leafWord = leafStatus === undefined ? undefined : nodeStatusLabel(leafStatus);
            const leafReason = unsaidReason(leaf.reason, leafWord, leaf.stateLabel);
            const leafName = [leaf.label, leafWord, leafReason].filter(Boolean).join(', ');
            return (
              <Item
                key={`leaf:${leaf.id}`}
                box={bounds}
                name={leafName}
                label={`${visual.kindLabel} ${leafName}, ${describe(leaf)}`}
                data-ov-id={leaf.id}
                data-ov-docked={node.id}
                data-ov-form="pill"
                data-ov-hue={visual.hue}
                data-ov-state={leaf.state}
                data-ov-activity={leaf.activity}
                data-ov-status={leafStatus?.role}
                data-ov-mark={leaf.mark}
                data-ov-muted={muted ? 'true' : undefined}
                data-ov-dimmed={leaf.dimmed ? 'true' : undefined}
              >
                <span className={styles.line}>
                  <Art
                    icon={visual.icon}
                    node={leaf}
                    small
                    inGap={inGap}
                    onImageError={onImageError}
                  />
                  <span className={styles.end}>
                    <bdi>{dockName(leaf.label, bounds)}</bdi>
                  </span>
                  {leafStatus?.role === undefined ? null : (
                    <GraphStatus
                      id={leaf.id}
                      role={leafStatus.role}
                      word={leafStatus.label}
                      full={false}
                    />
                  )}
                  {leaf.activity === undefined ? null : (
                    <Verdict
                      activity={leaf.activity}
                      progressId={
                        !inGap && leaf.state === 'present' && leafStatus?.role !== 'progress'
                          ? leaf.id
                          : undefined
                      }
                    />
                  )}
                </span>
              </Item>
            );
          })
        : null}
    </>
  );
}

export const FlowCard = memo(Drawing);
