import type { CoverageAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';

/** Why the checks of a connection do not cover a type: of the whole connection, or of the type alone. */
export type Uncovered = { readonly of: 'connection' | 'type'; readonly reason: string };

/**
 * Nothing where they cover it, which alone lets an empty answer read as clean: checks are on for the connection, what it holds is read, and no gap names the type. While what it holds is not read the gaps can be empty,
 * which covers nothing.
 */
export function uncovered({ off, unread = '', types }: CoverageAnswer, type: string): Uncovered | undefined {
  if (off) {
    return { of: 'connection', reason: 'off' };
  }

  if (unread !== '') {
    return { of: 'connection', reason: unread };
  }

  const reason = types.find((one) => one.type === type)?.reason;
  return reason === undefined ? undefined : { of: 'type', reason };
}
