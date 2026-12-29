import type { HostConnection } from '../../../shell/connections/types';
import { faceOf, loginActOf } from '../../../shell/connections/words';
import type { PlaceMark } from '../../../shell/frame/types';

// What a place says of itself in the row: one thing, the worst.

/** What a connection says of itself that needs a look. A state that is well, or on its way, or that a person chose says nothing. */
export function connectionMark(connection: HostConnection): PlaceMark | undefined {
  const { word } = faceOf(connection);
  if (connection.moved !== undefined) {
    return { kind: 'moved', word };
  }

  if (connection.busy !== undefined) {
    return undefined;
  }

  if (loginActOf(connection) !== undefined) {
    return { kind: 'signIn', word };
  }

  return ['forbidden', 'certificate', 'unreachable', 'failed'].includes(connection.state)
    ? { kind: 'failed', word }
    : undefined;
}

export const UNSAVED: PlaceMark = { kind: 'unsaved', word: 'Unsaved changes' };
export const SHELL: PlaceMark = { kind: 'shell', word: 'A terminal is open' };
