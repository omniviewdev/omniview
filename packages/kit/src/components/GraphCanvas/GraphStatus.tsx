import { dataAttributes } from '../../shared/dataAttributes';
import type { StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import type { GraphSceneNode } from './engine';
import styles from './FlowCard.module.css';
import { useProgressTarget } from './useProgressMotion';
import {
  nodeStatusLabel,
  statusFailuresLabel,
  statusRoleLabel,
  statusRollupDescription,
} from './words';

function failureDescription({ count, role }: NonNullable<GraphSceneNode['failures']>): string {
  return `${statusFailuresLabel(count)} (${statusRoleLabel(role)})`;
}

/** The ancestor's own observation and the failures below it are independent. */
export function statusDescription(
  status: GraphSceneNode['status'],
  rollup: GraphSceneNode['rollup'],
  failures: GraphSceneNode['failures'],
): string | undefined {
  const own =
    rollup !== undefined
      ? statusRollupDescription(rollup)
      : status === undefined
        ? undefined
        : nodeStatusLabel(status);
  if (failures === undefined) {
    return own;
  }

  const below = failureDescription(failures);
  return own === undefined ? below : `${own}, ${below}`;
}

/** At compact zoom, and on a pill, the glyph stands alone. Without a role there is only the caller's word. A `quiet` one has no tip: the card's hover card says it. A glyph in progress turns while `useProgressMotion` allows it, for the card or leaf `id`. */
export function GraphStatus({
  id,
  role,
  word,
  full,
  quiet,
}: {
  readonly id: string;
  readonly role: StatusRole | undefined;
  readonly word: string;
  readonly full: boolean;
  readonly quiet?: boolean | undefined;
}) {
  const target = useProgressTarget(role === 'progress' ? id : undefined);
  return (
    <span
      ref={target}
      className={statusPaintClass(styles.status, role)}
      data-ov-part="status"
      data-ov-role={role}
      {...dataAttributes(tip(quiet ? undefined : word))}
    >
      {role === undefined ? null : <StatusGlyph role={role} size={12} />}
      {full || role === undefined ? (
        <span className={styles.statusWord} data-ov-part="status-word">
          {word}
        </span>
      ) : null}
    </span>
  );
}

/** The pip counts up to this many failures and says "99+" beyond it, so that its width has a bound: the count of a card's leaves stands clear of it (`flowPillBox`). The tip says the whole number. */
const PIP_LIMIT = 99;

export function FailurePip({
  failures,
}: {
  readonly failures: NonNullable<GraphSceneNode['failures']>;
}) {
  return (
    <span
      className={statusPaintClass(styles.pip, failures.role, true)}
      data-ov-part="status-failures"
      data-ov-role={failures.role}
      {...dataAttributes(tip(failureDescription(failures)))}
    >
      <StatusGlyph role={failures.role} size={12} />
      {failures.count > PIP_LIMIT ? `${String(PIP_LIMIT)}+` : String(failures.count)}
    </span>
  );
}
