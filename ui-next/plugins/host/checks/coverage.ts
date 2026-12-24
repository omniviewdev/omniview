import type { CoverageAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';

/** Why the checks of a connection do not cover a type: of the whole connection, or of the type alone. */
export type Uncovered = { readonly of: 'connection' | 'type'; readonly reason: string };

/**
 * Nothing where they cover it, which alone lets an empty answer read as clean: checks are on for the connection, what it holds is read, some check of the type is on, and no gap names the type. While what it holds is not read the gaps can be empty,
 * which covers nothing.
 */
export function uncovered({ off, unread = '', types, turnedOff }: CoverageAnswer, type: string): Uncovered | undefined {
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

/** The checks of a type that did not judge every object of it, and whether none of them judged any. */
export type Unjudged = { readonly checks: number; readonly all: boolean };

/**
 * Nothing where every check of the type judged what it was given. The host counts by type and check and holds nothing of an object that no check found anything on, so that a check is said to have missed one object only
 * where it judged none.
 */
export function unjudged({ rows }: CoverageAnswer, type: string): Unjudged | undefined {
  let checks = 0;
  let all = true;
  for (const row of rows) {
    if (row.type === type && (row.quarantined || row.refused.length > 0 || row.skipped > 0 || Object.values(row.unknown).some((count) => (count ?? 0) > 0))) {
      checks += 1;
      all &&= row.cleared === 0 && (row.fired ?? 0) === 0;
    }
  }

  return checks === 0 ? undefined : { checks, all };
}
