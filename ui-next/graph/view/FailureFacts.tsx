import { KeyValue } from '@omniviewdev/kit';
import { ConnectionLabel } from '../../shell/ConnectionLabel';
import type { GraphSnapshot } from '../core/model';
import { FAILURE } from '../words';

/** What is known of a read that failed: what was read, why it failed, of which connection. */
export function FailureFacts({
  state: { connections },
  rows,
}: {
  readonly state: Pick<GraphSnapshot, 'connections'>;
  readonly rows: ReadonlyArray<{
    readonly label: string;
    readonly value: string;
    readonly mono?: boolean;
  }>;
}) {
  const current = connections.kind === 'ready' ? connections.current : undefined;
  return (
    <KeyValue
      rows={rows.map(({ label, value, mono }) => ({
        label,
        value:
          label === FAILURE.connection && current !== undefined ? (
            <ConnectionLabel connection={current} />
          ) : (
            value
          ),
        mono,
      }))}
    />
  );
}
