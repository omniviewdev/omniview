import { useBinding } from '@omniviewdev/runtime/ui/v2';
import { useState } from 'react';

/** The document of the schema of a type, while the binding vouches for it: the binding keeps its last answer through a failure, so after one only a later answer is taken. `pending`: no answer either way yet. `unread`: there is no schema to be had now, though the type may have one. A type that is `undefined` reads nothing. */
export function useVouchedSchema(
  plugin: string,
  connection: string,
  type: string | undefined,
): { readonly document: unknown; readonly pending: boolean; readonly unread: boolean } {
  const { data, state, generation } = useBinding(
    type === undefined ? undefined : { source: 'schema', plugin, connection, type },
  );
  const vouched = state.phase === 'ready' && state.freshness !== 'stale';
  const [doubted, setDoubted] = useState(0);
  if (!vouched && doubted !== generation) {
    setDoubted(generation);
  }

  const answered = vouched && generation > doubted && data !== undefined;
  const pending =
    !answered &&
    (state.phase === 'idle' ||
      state.phase === 'loading' ||
      (state.phase === 'ready' && data === undefined));
  return {
    document: answered && data.status === 'available' ? data.document?.schema : undefined,
    pending,
    unread: answered ? data.status !== 'available' && data.status !== 'absent' : !pending,
  };
}
