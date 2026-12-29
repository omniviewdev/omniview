import type { CoverageAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';

/** Why the checks' findings are not there to read. */
export type Absent = 'off' | 'unchecked' | 'forgotten';

/** Why the checks of a connection do not cover a type: of the whole connection, or of the type alone. */
export type Uncovered = { readonly of: 'connection' | 'type'; readonly reason: string };

/**
 * Nothing where they cover it, which alone lets an empty answer read as clean: checks are on for the connection, what it holds is read, some check of the type is on, and no gap names the type. While what it holds is not read the gaps can be empty,
 * which covers nothing.
 */
export function uncovered(
  { off, unread = '', types, turnedOff }: CoverageAnswer,
  type: string,
): Uncovered | undefined {
  if (off) {
    return { of: 'connection', reason: 'off' };
  }

  if (unread !== '') {
    return { of: 'connection', reason: unread };
  }

  if (turnedOff.includes(type)) {
    return { of: 'type', reason: 'turned-off' };
  }

  const reason = types.find((one) => one.type === type)?.reason;
  return reason === undefined ? undefined : { of: 'type', reason };
}

/**
 * How many checks of a type are known not to judge an object: the ones that are stopped or refused, or that judged nothing of the type. `found` are the checks with a finding on the object, which did judge it.
 *
 * The host counts by type and check and names no object here: one that a check missed, or cannot decide of, among others it judged is not known.
 */
export function unjudged(
  { rows }: CoverageAnswer,
  type: string,
  found: ReadonlySet<string>,
): number {
  // A check that does not run on the type has no row of it, and lowers no verdict of the others.
  return rows.filter(
    (row) =>
      row.type === type &&
      !found.has(row.check) &&
      (row.quarantined ||
        row.refused.length > 0 ||
        (row.cleared === 0 &&
          (row.fired ?? 0) === 0 &&
          (row.skipped > 0 || Object.values(row.unknown).some((count) => (count ?? 0) > 0)))),
  ).length;
}
